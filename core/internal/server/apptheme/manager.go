// Package apptheme recolors running Chromium-based apps (Steam, Spotify) with the DMS
// palette over their remote debugging port. Each app stays idle on inotify until both its
// palette (written by the theme run while its template is on) and the app are there.
package apptheme

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-shell/core/internal/log"
	"github.com/duxlabs-dev/dux-shell/core/internal/utils"
	"github.com/fsnotify/fsnotify"
)

//go:embed inject.js
var injectJS string

// The debugging port opens a few seconds after the app starts.
const connectTimeout = 90 * time.Second

// Palette holds the DMS dark scheme roles the injected script maps the app's colors onto.
type Palette struct {
	Primary   string `json:"primary"`
	Container string `json:"container"`
	Surface   string `json:"surface"`
	Lowest    string `json:"lowest"`
}

func PalettePath(app string) string {
	return filepath.Join(utils.XDGCacheHome(), "dms", app+"-theme.json")
}

// App describes one themed client.
type App struct {
	Name string
	Addr string
	// Profile tells the script which of the app's colors are its accent and its surfaces.
	Profile string
	IsUI    func(url string) bool
	// StartSignal is a file the app writes when it starts.
	StartSignal string
	Running     func() bool
	// SetDebugging turns the app's debugging port on or off for its next start.
	SetDebugging func(on bool) error
}

type Manager struct {
	apps    []*appState
	watcher *fsnotify.Watcher
	closed  chan struct{}
}

type appState struct {
	App
	palettePath string

	mu         sync.Mutex
	palette    *Palette
	session    *session
	connecting bool
	closed     <-chan struct{}
}

func NewManager(apps ...App) (*Manager, error) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	m := &Manager{watcher: watcher, closed: make(chan struct{})}
	watched := map[string]bool{}
	watch := func(dir string) {
		if watched[dir] {
			return
		}
		if err := watcher.Add(dir); err != nil {
			log.Debugf("apptheme: watch %s: %v", dir, err)
			return
		}
		watched[dir] = true
	}
	for _, app := range apps {
		st := &appState{App: app, palettePath: PalettePath(app.Name), closed: m.closed}
		if err := os.MkdirAll(filepath.Dir(st.palettePath), 0o755); err != nil {
			watcher.Close()
			return nil, err
		}
		watch(filepath.Dir(st.palettePath))
		watch(filepath.Dir(app.StartSignal))
		m.apps = append(m.apps, st)
		st.reload()
	}
	go m.watch()
	return m, nil
}

func (m *Manager) Close() {
	select {
	case <-m.closed:
		return
	default:
	}
	close(m.closed)
	m.watcher.Close()
	for _, st := range m.apps {
		st.mu.Lock()
		if st.session != nil {
			st.session.close()
		}
		st.mu.Unlock()
	}
}

func (m *Manager) watch() {
	for {
		select {
		case <-m.closed:
			return
		case err, ok := <-m.watcher.Errors:
			if !ok {
				return
			}
			log.Debugf("apptheme: watcher: %v", err)
		case ev, ok := <-m.watcher.Events:
			if !ok {
				return
			}
			for _, st := range m.apps {
				switch ev.Name {
				case st.palettePath:
					st.reload()
				case st.StartSignal:
					if ev.Has(fsnotify.Write) || ev.Has(fsnotify.Create) {
						st.connectSoon()
					}
				}
			}
		}
	}
}

func (st *appState) reload() {
	palette := readPalette(st.palettePath)

	st.mu.Lock()
	st.palette = palette
	sess := st.session
	st.mu.Unlock()

	if err := st.SetDebugging(palette != nil); err != nil {
		log.Warnf("apptheme: %s: %v", st.Name, err)
	}
	if sess != nil {
		sess.applyAll()
		if palette == nil {
			sess.close()
		}
		return
	}
	if palette != nil && st.Running() {
		st.connectSoon()
	}
}

func readPalette(path string) *Palette {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var p Palette
	if json.Unmarshal(data, &p) != nil || p.Primary == "" || p.Container == "" || p.Surface == "" || p.Lowest == "" {
		return nil
	}
	return &p
}

func (st *appState) connectSoon() {
	st.mu.Lock()
	if st.connecting || st.session != nil || st.palette == nil {
		st.mu.Unlock()
		return
	}
	st.connecting = true
	st.mu.Unlock()

	go func() {
		defer func() {
			st.mu.Lock()
			st.connecting = false
			st.mu.Unlock()
		}()
		deadline := time.Now().Add(connectTimeout)
		for time.Now().Before(deadline) {
			select {
			case <-st.closed:
				return
			case <-time.After(time.Second):
			}
			url, err := browserURL(st.Addr)
			if err != nil {
				continue
			}
			sess, err := dial(st, url)
			if err != nil {
				log.Debugf("apptheme: %s: %v", st.Name, err)
				continue
			}
			st.mu.Lock()
			st.session = sess
			st.mu.Unlock()
			log.Infof("apptheme: connected to %s", st.Name)
			go sess.run()
			return
		}
		log.Debugf("apptheme: %s has no debugging port; it needs a restart after the theme is turned on", st.Name)
	}()
}

func browserURL(addr string) (string, error) {
	client := http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr + "/json/version")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var info struct {
		URL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return "", err
	}
	if info.URL == "" {
		return "", errors.New("no browser endpoint")
	}
	return info.URL, nil
}

func (st *appState) sessionEnded(s *session) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.session == s {
		st.session = nil
	}
}

// script is the injection with the current palette, or with null to restore the app's colors.
func (st *appState) script() string {
	st.mu.Lock()
	palette := st.palette
	st.mu.Unlock()
	arg := "null"
	if palette != nil {
		data, _ := json.Marshal(palette)
		arg = string(data)
	}
	return strings.NewReplacer("__DMS_PALETTE__", arg, "__DMS_PROFILE__", st.Profile).Replace(injectJS)
}

func processRunning(comm string) bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if e.Name()[0] < '0' || e.Name()[0] > '9' {
			continue
		}
		data, err := os.ReadFile(fmt.Sprintf("/proc/%s/comm", e.Name()))
		if err == nil && strings.TrimSpace(string(data)) == comm {
			return true
		}
	}
	return false
}
