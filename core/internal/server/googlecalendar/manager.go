package googlecalendar

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"sync/atomic"
	"time"

	"github.com/AvengeMedia/DankMaterialShell/core/internal/log"
	"github.com/AvengeMedia/dankgo/syncmap"
)

const (
	pollInterval    = 5 * time.Minute
	pollBackoffCap  = 20 * time.Minute
	oauthFlowClient = "_oauth_client" // pseudo account id storing the shared client id/secret
)

// accountState is the in-memory state kept per connected account.
type accountState struct {
	account       Account
	calendars     []Calendar
	events        map[string][]Event // calendarID -> events
	syncTokens    map[string]string  // calendarID -> next sync token
	lastErr       string
	tokenSourceMu sync.Mutex
	cachedToken   *cachedToken
}

// Manager owns Google Calendar accounts: OAuth, token storage, background
// sync, and the merged event cache served to QML. Mirrors the shape of
// internal/server/tailscale.Manager (context/cancel, mutex-guarded state,
// Subscribe/Unsubscribe fan-out, IsAvailable).
type Manager struct {
	ctx    context.Context
	cancel context.CancelFunc

	mu       sync.RWMutex
	accounts map[string]*accountState

	provider Provider
	secrets  func() (*secretStore, error)

	subscribers syncmap.Map[string, chan Update]
	pendingAuth syncmap.Map[string, *authSession]

	available            atomic.Bool
	availabilityCallback atomic.Pointer[func(bool)]
	closed               atomic.Bool

	pollWG sync.WaitGroup
}

// NewManager constructs a Manager and starts its background sync loop.
// Google Calendar's capability is available as soon as the Secret Service
// is reachable (needed to store credentials) — unlike tailscale, it is not
// gated on an external daemon being installed.
func NewManager() *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		ctx:      ctx,
		cancel:   cancel,
		accounts: make(map[string]*accountState),
		secrets:  openSecretStore,
	}
	m.provider = NewGoogleProvider(m.clientForAccount)

	for _, acct := range loadAccounts() {
		m.accounts[acct.ID] = &accountState{
			account:    acct,
			events:     make(map[string][]Event),
			syncTokens: make(map[string]string),
		}
	}

	m.probeAvailability()

	m.pollWG.Add(1)
	go m.pollLoop()

	return m
}

// probeAvailability checks the Secret Service is reachable once at
// startup; it is re-checked lazily whenever a secret operation is
// attempted, so a keyring that starts later (e.g. unlocked after login)
// is picked up without a dedicated watcher.
func (m *Manager) probeAvailability() {
	store, err := m.secrets()
	if err != nil {
		log.Debugf("[GoogleCalendar] Secret Service not reachable yet: %v", err)
		return
	}
	store.close()
	m.markAvailable()
}

func (m *Manager) markAvailable() {
	if m.available.Swap(true) {
		return
	}
	if cb := m.availabilityCallback.Load(); cb != nil {
		(*cb)(true)
	}
}

// SetAvailabilityCallback registers a callback fired when the manager
// transitions from unavailable to available. Must be set before the
// manager has a chance to detect the Secret Service.
func (m *Manager) SetAvailabilityCallback(cb func(bool)) {
	m.availabilityCallback.Store(&cb)
}

// IsAvailable reports whether the Google Calendar capability should be
// advertised to clients (Secret Service reachable, regardless of whether
// any account is yet connected — the settings UI needs it to start auth).
func (m *Manager) IsAvailable() bool {
	if m.available.Load() {
		return true
	}
	m.probeAvailability()
	return m.available.Load()
}

func (m *Manager) pollLoop() {
	defer m.pollWG.Done()

	backoff := pollInterval
	timer := time.NewTimer(0) // sync immediately on startup
	defer timer.Stop()

	for {
		select {
		case <-m.ctx.Done():
			return
		case <-timer.C:
		}

		if m.hasAnyAccount() {
			if ok := m.syncAll(); ok {
				backoff = pollInterval
			} else {
				backoff = min(backoff*2, pollBackoffCap)
			}
			timer.Reset(backoff)
		} else {
			// No accounts connected: nothing to poll, check back at the
			// normal cadence in case one gets added without a restart
			// (StartAuth also triggers an immediate syncAll on success).
			timer.Reset(pollInterval)
		}
	}
}

func (m *Manager) hasAnyAccount() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.accounts) > 0
}

// syncAll polls every connected account's calendars once. Returns false if
// any account failed, so the caller can back off.
func (m *Manager) syncAll() bool {
	m.mu.RLock()
	states := make([]*accountState, 0, len(m.accounts))
	for _, st := range m.accounts {
		states = append(states, st)
	}
	m.mu.RUnlock()

	allOK := true
	for _, st := range states {
		if err := m.syncAccount(st); err != nil {
			log.Warnf("[GoogleCalendar] sync failed for %s: %v", st.account.Email, err)
			allOK = false
		}
	}
	m.broadcast()
	return allOK
}

func (m *Manager) syncAccount(st *accountState) error {
	ctx, cancel := context.WithTimeout(m.ctx, 30*time.Second)
	defer cancel()

	calendars, err := m.provider.ListCalendars(ctx, st.account)
	if err != nil {
		m.mu.Lock()
		st.lastErr = err.Error()
		m.mu.Unlock()
		return err
	}

	m.mu.Lock()
	st.calendars = calendars
	m.mu.Unlock()

	var firstErr error
	for _, cal := range calendars {
		m.mu.RLock()
		syncToken := st.syncTokens[cal.ID]
		m.mu.RUnlock()

		events, nextToken, err := m.provider.ListEvents(ctx, st.account, cal.ID, syncToken)
		if err != nil {
			// A full resync clears the token and retries once; any other
			// error is recorded and the previous cached events are kept.
			if syncToken != "" {
				m.mu.Lock()
				delete(st.syncTokens, cal.ID)
				m.mu.Unlock()
				events, nextToken, err = m.provider.ListEvents(ctx, st.account, cal.ID, "")
			}
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
		}

		applyCalendarMeta(events, cal)

		m.mu.Lock()
		if syncToken == "" {
			st.events[cal.ID] = events
		} else {
			st.events[cal.ID] = mergeEventDelta(st.events[cal.ID], events)
		}
		if nextToken != "" {
			st.syncTokens[cal.ID] = nextToken
		}
		st.lastErr = ""
		m.mu.Unlock()
	}

	return firstErr
}

// stampCalendarMeta fills in name/color for a single freshly created or
// updated event from the account's cached calendar list, so it renders
// correctly immediately rather than waiting for the next poll.
func (m *Manager) stampCalendarMeta(st *accountState, calendarID string, e *Event) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, cal := range st.calendars {
		if cal.ID == calendarID {
			e.CalendarName = cal.Name
			e.Color = cal.Color
			return
		}
	}
}

// applyCalendarMeta stamps each event with its owning calendar's display
// name and color, in place, so QML can render per-calendar colors without
// a separate calendar lookup alongside the event cache.
func applyCalendarMeta(events []Event, cal Calendar) {
	for i := range events {
		events[i].CalendarName = cal.Name
		events[i].Color = cal.Color
	}
}

// mergeEventDelta applies an incremental sync-token page (which lists only
// changed/deleted events) onto the previously cached full event list.
// Google's API represents "deleted" simply as the event being absent from
// a full refetch, so for pure incremental pages we upsert by ID — a
// removed event surfaces on the next full resync boundary (410 Gone) or
// is filtered client-side by date range regardless.
func mergeEventDelta(existing []Event, delta []Event) []Event {
	byID := make(map[string]Event, len(existing))
	for _, e := range existing {
		byID[e.ID] = e
	}
	for _, e := range delta {
		byID[e.ID] = e
	}
	merged := make([]Event, 0, len(byID))
	for _, e := range byID {
		merged = append(merged, e)
	}
	return merged
}

func (m *Manager) broadcast() {
	if m.closed.Load() {
		return
	}
	update := m.snapshot()
	m.subscribers.Range(func(_ string, ch chan Update) bool {
		select {
		case ch <- update:
		default:
		}
		return true
	})
}

// snapshot returns a copy of the current accounts + merged event cache.
func (m *Manager) snapshot() Update {
	m.mu.RLock()
	defer m.mu.RUnlock()

	u := Update{
		Accounts: make([]Account, 0, len(m.accounts)),
		Events:   make(map[string]map[string][]Event, len(m.accounts)),
		Errors:   make(map[string]string),
	}
	for id, st := range m.accounts {
		u.Accounts = append(u.Accounts, st.account)
		u.Events[id] = st.events
		if st.lastErr != "" {
			u.Errors[id] = st.lastErr
		}
	}
	return u
}

// Subscribe creates a buffered channel for the given client ID.
func (m *Manager) Subscribe(clientID string) chan Update {
	ch := make(chan Update, 8)
	m.subscribers.Store(clientID, ch)
	// Seed the new subscriber with current state immediately.
	select {
	case ch <- m.snapshot():
	default:
	}
	return ch
}

// Unsubscribe removes and closes the subscriber channel.
func (m *Manager) Unsubscribe(clientID string) {
	if val, ok := m.subscribers.LoadAndDelete(clientID); ok {
		close(val)
	}
}

// GetState returns a copy of the current accounts + event cache.
func (m *Manager) GetState() Update {
	return m.snapshot()
}

// Close stops the sync loop and any pending auth listeners.
func (m *Manager) Close() {
	m.closed.Store(true)
	m.cancel()
	m.pollWG.Wait()

	m.pendingAuth.Range(func(id string, sess *authSession) bool {
		sess.close()
		m.pendingAuth.Delete(id)
		return true
	})
	m.subscribers.Range(func(key string, ch chan Update) bool {
		close(ch)
		m.subscribers.Delete(key)
		return true
	})
}

// RemoveAccount disconnects an account: deletes its stored tokens and
// drops it from the in-memory cache and the persisted account list.
func (m *Manager) RemoveAccount(accountID string) {
	m.mu.Lock()
	delete(m.accounts, accountID)
	remaining := make([]Account, 0, len(m.accounts))
	for _, st := range m.accounts {
		remaining = append(remaining, st.account)
	}
	m.mu.Unlock()

	saveAccounts(remaining)

	if store, err := m.secrets(); err == nil {
		store.deleteAll(accountID)
		store.close()
	}

	m.broadcast()
}

// ListCalendars returns the cached calendar list for accountID.
func (m *Manager) ListCalendars(accountID string) []Calendar {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if st, ok := m.accounts[accountID]; ok {
		return st.calendars
	}
	return nil
}

// ListEvents returns the cached events for a calendar.
func (m *Manager) ListEvents(accountID, calendarID string) []Event {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if st, ok := m.accounts[accountID]; ok {
		return st.events[calendarID]
	}
	return nil
}

// Refresh forces an immediate sync. An empty accountID refreshes all
// accounts; otherwise only the named one.
func (m *Manager) Refresh(accountID string) {
	if accountID == "" {
		go m.syncAll()
		return
	}
	m.mu.RLock()
	st, ok := m.accounts[accountID]
	m.mu.RUnlock()
	if !ok {
		return
	}
	go func() {
		if err := m.syncAccount(st); err != nil {
			log.Warnf("[GoogleCalendar] refresh failed for %s: %v", st.account.Email, err)
		}
		m.broadcast()
	}()
}

// CreateEvent, UpdateEvent and DeleteEvent round-trip synchronously to
// Google, then update the cache and broadcast on success.
func (m *Manager) CreateEvent(accountID, calendarID string, e Event) (Event, error) {
	st, ok := m.accountState(accountID)
	if !ok {
		return Event{}, errAccountNotFound(accountID)
	}
	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	defer cancel()

	created, err := m.provider.CreateEvent(ctx, st.account, calendarID, e)
	if err != nil {
		return Event{}, err
	}
	m.stampCalendarMeta(st, calendarID, &created)

	m.mu.Lock()
	st.events[calendarID] = append(st.events[calendarID], created)
	m.mu.Unlock()
	m.broadcast()
	return created, nil
}

func (m *Manager) UpdateEvent(accountID, calendarID string, e Event) (Event, error) {
	st, ok := m.accountState(accountID)
	if !ok {
		return Event{}, errAccountNotFound(accountID)
	}
	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	defer cancel()

	updated, err := m.provider.UpdateEvent(ctx, st.account, calendarID, e)
	if err != nil {
		return Event{}, err
	}
	m.stampCalendarMeta(st, calendarID, &updated)

	m.mu.Lock()
	events := st.events[calendarID]
	for i, ev := range events {
		if ev.ID == updated.ID {
			events[i] = updated
			break
		}
	}
	m.mu.Unlock()
	m.broadcast()
	return updated, nil
}

func (m *Manager) DeleteEvent(accountID, calendarID, eventID string) error {
	st, ok := m.accountState(accountID)
	if !ok {
		return errAccountNotFound(accountID)
	}
	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	defer cancel()

	if err := m.provider.DeleteEvent(ctx, st.account, calendarID, eventID); err != nil {
		return err
	}

	m.mu.Lock()
	events := st.events[calendarID]
	for i, ev := range events {
		if ev.ID == eventID {
			st.events[calendarID] = append(events[:i], events[i+1:]...)
			break
		}
	}
	m.mu.Unlock()
	m.broadcast()
	return nil
}

func (m *Manager) accountState(accountID string) (*accountState, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st, ok := m.accounts[accountID]
	return st, ok
}

func deriveAccountID(email string) string {
	sum := sha256.Sum256([]byte(email))
	return "google:" + hex.EncodeToString(sum[:])[:16]
}
