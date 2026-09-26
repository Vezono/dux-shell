package googlecalendar

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/AvengeMedia/DankMaterialShell/core/internal/log"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

const oauthScope = "https://www.googleapis.com/auth/calendar"

// authSession tracks one in-flight OAuth loopback flow.
type authSession struct {
	cfg      *oauth2.Config
	verifier string
	listener net.Listener
	srv      *http.Server
	once     sync.Once
}

func (s *authSession) close() {
	s.once.Do(func() {
		if s.srv != nil {
			s.srv.Close()
		}
	})
}

func newSessionID() string {
	b := make([]byte, 16)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func generatePKCEVerifier() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// SetOAuthClient persists the user-supplied Google OAuth Client ID/Secret
// in the Secret Service, keyed under a pseudo-account so it survives
// restarts. Neither value goes into settings.json.
func (m *Manager) SetOAuthClient(clientID, clientSecret string) error {
	store, err := m.secrets()
	if err != nil {
		return fmt.Errorf("secret service unavailable: %w", err)
	}
	defer store.close()

	if err := store.store(oauthFlowClient, keyClientID, "DMS Google Calendar OAuth Client ID", clientID); err != nil {
		return err
	}
	return store.store(oauthFlowClient, keyClientSecret, "DMS Google Calendar OAuth Client Secret", clientSecret)
}

func (m *Manager) getOAuthClient() (clientID, clientSecret string, err error) {
	store, err := m.secrets()
	if err != nil {
		return "", "", fmt.Errorf("secret service unavailable: %w", err)
	}
	defer store.close()

	clientID = store.lookup(oauthFlowClient, keyClientID)
	clientSecret = store.lookup(oauthFlowClient, keyClientSecret)
	if clientID == "" || clientSecret == "" {
		return "", "", fmt.Errorf("no OAuth client configured — save a Client ID/Secret first")
	}
	return clientID, clientSecret, nil
}

// HasOAuthClient reports whether a Client ID/Secret has been saved.
func (m *Manager) HasOAuthClient() bool {
	_, _, err := m.getOAuthClient()
	return err == nil
}

// StartAuth opens a loopback listener, builds the Google consent URL, and
// returns it for the caller (QML) to open in the user's browser via
// Qt.openUrlExternally — this package never launches a browser itself.
func (m *Manager) StartAuth() (authURL string, sessionID string, err error) {
	clientID, clientSecret, err := m.getOAuthClient()
	if err != nil {
		return "", "", err
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", fmt.Errorf("failed to open loopback listener: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/callback", port)

	cfg := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		RedirectURL:  redirectURI,
		Scopes:       []string{oauthScope, "https://www.googleapis.com/auth/userinfo.email"},
		Endpoint:     google.Endpoint,
	}

	verifier := generatePKCEVerifier()
	sessionID = newSessionID()
	sess := &authSession{cfg: cfg, verifier: verifier, listener: listener}
	m.pendingAuth.Store(sessionID, sess)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		m.handleAuthCallback(sess, sessionID, w, r)
	})
	sess.srv = &http.Server{Handler: mux}

	go func() {
		// Serve exactly one callback, then tear down; also self-cancels
		// after 5 minutes so an abandoned flow doesn't leak a listener.
		go func() {
			select {
			case <-time.After(5 * time.Minute):
				sess.close()
				m.pendingAuth.Delete(sessionID)
			case <-m.ctx.Done():
				sess.close()
			}
		}()
		if err := sess.srv.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Debugf("[GoogleCalendar] auth callback server stopped: %v", err)
		}
	}()

	authURL = cfg.AuthCodeURL("state", oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "consent"),
		oauth2.S256ChallengeOption(verifier))
	return authURL, sessionID, nil
}

// CancelAuth aborts a pending auth flow (e.g. user closed the browser tab).
func (m *Manager) CancelAuth(sessionID string) {
	if sess, ok := m.pendingAuth.LoadAndDelete(sessionID); ok {
		sess.close()
	}
}

func (m *Manager) handleAuthCallback(sess *authSession, sessionID string, w http.ResponseWriter, r *http.Request) {
	defer func() {
		m.pendingAuth.Delete(sessionID)
		go sess.close()
	}()

	if errMsg := r.URL.Query().Get("error"); errMsg != "" {
		writeAuthResultPage(w, false, errMsg)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		writeAuthResultPage(w, false, "missing authorization code")
		return
	}

	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	defer cancel()

	token, err := sess.cfg.Exchange(ctx, code, oauth2.VerifierOption(sess.verifier))
	if err != nil {
		log.Warnf("[GoogleCalendar] token exchange failed: %v", err)
		writeAuthResultPage(w, false, "failed to exchange authorization code")
		return
	}
	if token.RefreshToken == "" {
		writeAuthResultPage(w, false, "Google did not return a refresh token — remove any existing access for this app at myaccount.google.com/permissions and try again")
		return
	}

	email, err := fetchUserEmail(ctx, sess.cfg.Client(ctx, token))
	if err != nil {
		log.Warnf("[GoogleCalendar] failed to fetch account email: %v", err)
		writeAuthResultPage(w, false, "failed to determine account email")
		return
	}

	if err := m.addAccount(email, token.RefreshToken); err != nil {
		log.Warnf("[GoogleCalendar] failed to store account: %v", err)
		writeAuthResultPage(w, false, "failed to store credentials")
		return
	}

	writeAuthResultPage(w, true, "")
	m.Refresh("")
}

func (m *Manager) addAccount(email, refreshToken string) error {
	id := deriveAccountID(email)

	store, err := m.secrets()
	if err != nil {
		return err
	}
	defer store.close()
	if err := store.store(id, keyRefreshToken, "DMS Google Calendar: "+email, refreshToken); err != nil {
		return err
	}

	acct := Account{ID: id, Provider: "google", Email: email}

	m.mu.Lock()
	m.accounts[id] = &accountState{
		account:    acct,
		events:     make(map[string][]Event),
		syncTokens: make(map[string]string),
	}
	accounts := make([]Account, 0, len(m.accounts))
	for _, st := range m.accounts {
		accounts = append(accounts, st.account)
	}
	m.mu.Unlock()

	saveAccounts(accounts)
	m.markAvailable()
	m.broadcast()
	return nil
}

type cachedToken struct {
	accessToken string
	expiry      time.Time
}

// clientForAccount builds an authenticated *http.Client for acct, backed
// by its stored refresh token. The access token is cached in memory
// (accountState.cachedToken) across calls and only refreshed once expired;
// a rotated refresh token (rare for Google, but part of the OAuth2 spec)
// is persisted back to the Secret Service when it changes.
func (m *Manager) clientForAccount(ctx context.Context, acct Account) (*http.Client, error) {
	st, ok := m.accountState(acct.ID)
	if !ok {
		return nil, errAccountNotFound(acct.ID)
	}

	st.tokenSourceMu.Lock()
	defer st.tokenSourceMu.Unlock()

	if st.cachedToken != nil && time.Until(st.cachedToken.expiry) > 30*time.Second {
		return &http.Client{Transport: &bearerTransport{token: st.cachedToken.accessToken}}, nil
	}

	clientID, clientSecret, err := m.getOAuthClient()
	if err != nil {
		return nil, err
	}

	store, err := m.secrets()
	if err != nil {
		return nil, err
	}
	defer store.close()

	refreshToken := store.lookup(acct.ID, keyRefreshToken)
	if refreshToken == "" {
		return nil, fmt.Errorf("no stored refresh token for %s", acct.Email)
	}

	cfg := &oauth2.Config{ClientID: clientID, ClientSecret: clientSecret, Endpoint: google.Endpoint}
	token, err := cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: refreshToken}).Token()
	if err != nil {
		return nil, fmt.Errorf("token refresh failed: %w", err)
	}

	if token.RefreshToken != "" && token.RefreshToken != refreshToken {
		if err := store.store(acct.ID, keyRefreshToken, "DMS Google Calendar: "+acct.Email, token.RefreshToken); err != nil {
			log.Warnf("[GoogleCalendar] failed to persist rotated refresh token: %v", err)
		}
	}

	st.cachedToken = &cachedToken{accessToken: token.AccessToken, expiry: token.Expiry}
	return &http.Client{Transport: &bearerTransport{token: token.AccessToken}}, nil
}

type bearerTransport struct{ token string }

func (t *bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+t.token)
	return http.DefaultTransport.RoundTrip(req)
}

func fetchUserEmail(ctx context.Context, client *http.Client) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.googleapis.com/oauth2/v2/userinfo", nil)
	if err != nil {
		return "", err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("userinfo request failed: %d: %s", resp.StatusCode, string(data))
	}

	var info struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return "", err
	}
	if info.Email == "" {
		return "", fmt.Errorf("userinfo response had no email")
	}
	return info.Email, nil
}

func writeAuthResultPage(w http.ResponseWriter, success bool, errMsg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if success {
		fmt.Fprint(w, `<!doctype html><html><body style="font-family:sans-serif;text-align:center;padding:3rem">
<h2>Google Calendar connected</h2><p>You can close this tab and return to DMS.</p></body></html>`)
		return
	}
	fmt.Fprintf(w, `<!doctype html><html><body style="font-family:sans-serif;text-align:center;padding:3rem">
<h2>Google Calendar connection failed</h2><p>%s</p></body></html>`, htmlEscape(errMsg))
}

func htmlEscape(s string) string {
	var out []byte
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<':
			out = append(out, []byte("&lt;")...)
		case '>':
			out = append(out, []byte("&gt;")...)
		case '&':
			out = append(out, []byte("&amp;")...)
		default:
			out = append(out, s[i])
		}
	}
	return string(out)
}

func errAccountNotFound(id string) error {
	return fmt.Errorf("account not found: %s", id)
}
