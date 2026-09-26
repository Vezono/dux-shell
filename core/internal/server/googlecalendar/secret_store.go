package googlecalendar

import (
	"context"
	"fmt"
	"time"

	"github.com/AvengeMedia/DankMaterialShell/core/internal/log"
	"github.com/godbus/dbus/v5"
)

// secretStore persists OAuth credentials (refresh tokens, and the user-
// supplied client secret) in the freedesktop.org Secret Service (GNOME
// Keyring / KWallet), never in settings.json or in memory longer than
// needed. Mirrors the D-Bus session shape used by
// internal/server/network/secret_service.go, with its own schema so the
// two do not collide.
const (
	secretServiceBusName        = "org.freedesktop.secrets"
	secretServicePath           = "/org/freedesktop/secrets"
	secretServiceIface          = "org.freedesktop.Secret.Service"
	secretServiceSessionIface   = "org.freedesktop.Secret.Session"
	secretCollectionIface       = "org.freedesktop.Secret.Collection"
	secretItemIface             = "org.freedesktop.Secret.Item"
	secretPromptIface           = "org.freedesktop.Secret.Prompt"
	secretDefaultCollectionPath = "/org/freedesktop/secrets/aliases/default"
	secretXdgSchema             = "com.avengemedia.dms.GoogleCalendar"
)

const (
	keyRefreshToken  = "refresh_token"
	keyClientID      = "client_id"
	keyClientSecret  = "client_secret"
)

type secretStore struct {
	conn        *dbus.Conn
	svc         dbus.BusObject
	sessionPath dbus.ObjectPath
}

func openSecretStore() (*secretStore, error) {
	c, err := dbus.SessionBus()
	if err != nil {
		return nil, err
	}

	svc := c.Object(secretServiceBusName, dbus.ObjectPath(secretServicePath))

	var sessionPath dbus.ObjectPath
	call := svc.Call(secretServiceIface+".OpenSession", 0, "plain", dbus.MakeVariant(""))
	if call.Err != nil {
		return nil, call.Err
	}
	if err := call.Store(new(dbus.Variant), &sessionPath); err != nil {
		return nil, err
	}

	return &secretStore{conn: c, svc: svc, sessionPath: sessionPath}, nil
}

func (s *secretStore) close() {
	s.conn.Object(secretServiceBusName, s.sessionPath).Call(secretServiceSessionIface+".Close", 0)
}

func (s *secretStore) unlock(items []dbus.ObjectPath) error {
	var prompt dbus.ObjectPath
	var unlocked []dbus.ObjectPath
	call := s.svc.Call(secretServiceIface+".Unlock", 0, items)
	if call.Err != nil {
		return call.Err
	}
	if err := call.Store(&unlocked, &prompt); err != nil {
		return err
	}
	if prompt == "/" {
		return nil
	}

	if err := s.conn.AddMatchSignal(
		dbus.WithMatchInterface(secretPromptIface),
		dbus.WithMatchObjectPath(prompt),
	); err != nil {
		return err
	}
	defer s.conn.RemoveMatchSignal(
		dbus.WithMatchInterface(secretPromptIface),
		dbus.WithMatchObjectPath(prompt),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	ch := make(chan *dbus.Signal, 10)
	s.conn.Signal(ch)

	go func() {
		defer s.conn.RemoveSignal(ch)
		for {
			select {
			case v := <-ch:
				if v.Path == prompt && v.Name == secretPromptIface+".Completed" {
					cancel()
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	promptObj := s.conn.Object(secretServiceBusName, prompt)
	if err := promptObj.Call(secretPromptIface+".Prompt", 0, "").Store(); err != nil {
		cancel()
		return err
	}

	<-ctx.Done()
	if ctx.Err() == context.DeadlineExceeded {
		promptObj.Call(secretPromptIface+".Dismiss", 0)
		return fmt.Errorf("timed out waiting for unlock prompt")
	}
	return nil
}

// lookup returns the secret for (accountID, key), or "" if not found.
func (s *secretStore) lookup(accountID, key string) string {
	attrs := map[string]string{"account_id": accountID, "key": key}

	var unlocked, locked []dbus.ObjectPath
	call := s.svc.Call(secretServiceIface+".SearchItems", 0, attrs)
	if call.Err != nil {
		log.Debugf("[GoogleCalendar] secret lookup failed: %v", call.Err)
		return ""
	}
	if err := call.Store(&unlocked, &locked); err != nil {
		return ""
	}

	if len(unlocked) == 0 && len(locked) > 0 {
		if err := s.unlock(locked); err != nil {
			log.Debugf("[GoogleCalendar] failed to unlock secret item: %v", err)
			return ""
		}
		unlocked = locked
	}
	if len(unlocked) == 0 {
		return ""
	}

	item := s.conn.Object(secretServiceBusName, unlocked[0])
	var secret struct {
		Session     dbus.ObjectPath
		Parameters  []byte
		Value       []byte
		ContentType string
	}
	call = item.Call(secretItemIface+".GetSecret", 0, s.sessionPath)
	if call.Err != nil {
		return ""
	}
	if err := call.Store(&secret); err != nil {
		return ""
	}
	return string(secret.Value)
}

// store persists the secret for (accountID, key), replacing any existing item.
func (s *secretStore) store(accountID, key, label, value string) error {
	coll := s.conn.Object(secretServiceBusName, dbus.ObjectPath(secretDefaultCollectionPath))

	if err := s.unlock([]dbus.ObjectPath{dbus.ObjectPath(secretDefaultCollectionPath)}); err != nil {
		return fmt.Errorf("failed to unlock default collection: %w", err)
	}

	props := map[string]dbus.Variant{
		"org.freedesktop.Secret.Item.Label": dbus.MakeVariant(label),
		"org.freedesktop.Secret.Item.Attributes": dbus.MakeVariant(map[string]string{
			"xdg:schema": secretXdgSchema,
			"account_id": accountID,
			"key":        key,
		}),
	}
	secret := struct {
		Session     dbus.ObjectPath
		Parameters  []byte
		Value       []byte
		ContentType string
	}{s.sessionPath, []byte{}, []byte(value), "text/plain"}

	var itemPath, promptPath dbus.ObjectPath
	call := coll.Call(secretCollectionIface+".CreateItem", 0, props, secret, true)
	if call.Err != nil {
		return call.Err
	}
	if err := call.Store(&itemPath, &promptPath); err != nil {
		return err
	}
	if itemPath == "/" {
		return fmt.Errorf("collection requires a prompt to create item")
	}
	return nil
}

// deleteAll removes every stored secret for accountID (refresh token, etc).
func (s *secretStore) deleteAll(accountID string) {
	attrs := map[string]string{"account_id": accountID}

	var unlocked, locked []dbus.ObjectPath
	call := s.svc.Call(secretServiceIface+".SearchItems", 0, attrs)
	if call.Err != nil {
		return
	}
	if err := call.Store(&unlocked, &locked); err != nil {
		return
	}
	for _, path := range append(unlocked, locked...) {
		item := s.conn.Object(secretServiceBusName, path)
		item.Call(secretItemIface+".Delete", 0)
	}
}
