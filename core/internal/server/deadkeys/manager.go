package deadkeys

import (
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/duxlabs-dev/dux-shell/core/internal/log"
	"github.com/duxlabs-dev/dux-shell/core/internal/server/evdev"
	"github.com/duxlabs-dev/dux-shell/core/internal/server/pubsub"
	"github.com/duxlabs-dev/dux-shell/core/internal/server/wlcontext"
)

type State struct {
	Available  bool        `json:"available"`
	Enabled    bool        `json:"enabled"`
	Active     bool        `json:"active"`
	Sequence   []Key       `json:"sequence"`
	Candidates []Candidate `json:"candidates"`
	// Result is the text the last finished sequence produced, empty after a cancel.
	Result    string `json:"result"`
	Cancelled bool   `json:"cancelled"`
	// Revision changes on every update so a repeated identical result is still seen as an event.
	Revision uint64 `json:"revision"`
}

type keyTap interface {
	SetKeyHook(evdev.KeyHook)
}

// Manager decodes raw key events into dead-key and Compose state while enabled. Nothing is read, loaded or
// allocated while it is disabled, and only the compose sequence leaves this package, never typed text.
type Manager struct {
	mu          sync.Mutex
	keys        keyTap
	watcher     *keymapWatcher
	eng         *engine
	state       State
	subscribers pubsub.Broker[State]
}

func NewManager(keys keyTap, wl wlcontext.WaylandContext) (*Manager, error) {
	if _, err := loadLib(); err != nil {
		return nil, fmt.Errorf("libxkbcommon unavailable: %w", err)
	}
	m := &Manager{
		keys:        keys,
		subscribers: pubsub.Broker[State]{BufSize: 16},
		state:       State{Available: true},
	}
	m.watcher = &keymapWatcher{wl: wl, onKeymap: m.applyKeymap}
	return m, nil
}

func (m *Manager) GetState() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Manager) Subscribe(id string) chan State { return m.subscribers.Subscribe(id) }

func (m *Manager) Unsubscribe(id string, ch chan State) { m.subscribers.Unsubscribe(id, ch) }

func (m *Manager) SetEnabled(enabled bool, locale string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if enabled == m.state.Enabled {
		return nil
	}
	if !enabled {
		m.disable()
		m.publish(State{Available: true})
		return nil
	}

	eng, err := newEngine(composeLocale(locale))
	if err != nil {
		return err
	}
	// Until the compositor's own keymap arrives, fall back to the environment's xkb defaults.
	if err := eng.setKeymapNames("", "", "", "", ""); err != nil {
		log.Debugf("deadkeys: no fallback keymap: %v", err)
	}
	m.eng = eng
	m.keys.SetKeyHook(m.onKey)
	m.watcher.start()
	m.publish(State{Available: true, Enabled: true})
	return nil
}

// SetLayout tells the decoder which layout the compositor has active, for the moments the user switched
// layouts without the decoder seeing the shortcut, such as at startup.
func (m *Manager) SetLayout(index uint32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.eng != nil {
		m.eng.setGroup(index)
	}
}

func (m *Manager) disable() {
	m.keys.SetKeyHook(nil)
	m.watcher.stop()
	if m.eng != nil {
		m.eng.close()
		m.eng = nil
	}
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Enabled {
		m.disable()
	}
}

func (m *Manager) applyKeymap(text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.eng == nil {
		return
	}
	if err := m.eng.setKeymapText(text); err != nil {
		log.Warnf("deadkeys: %v", err)
		return
	}
	if m.state.Active {
		m.publish(State{Available: true, Enabled: true})
	}
}

func (m *Manager) onKey(code uint16, value int32) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.eng == nil {
		return
	}
	s := m.eng.key(code, value)
	if s == nil {
		return
	}
	m.publish(State{
		Available:  true,
		Enabled:    true,
		Active:     s.active,
		Sequence:   s.sequence,
		Candidates: s.candidates,
		Result:     s.result,
		Cancelled:  s.cancelled,
	})
}

// publish must be called with m.mu held.
func (m *Manager) publish(next State) {
	next.Revision = m.state.Revision + 1
	m.state = next
	m.subscribers.Publish(next)
}

func composeLocale(requested string) string {
	if requested != "" {
		return requested
	}
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v := os.Getenv(name); v != "" && !strings.HasPrefix(v, "C") {
			return v
		}
	}
	return "en_US.UTF-8"
}
