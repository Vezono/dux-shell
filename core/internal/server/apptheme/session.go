package apptheme

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/duxlabs-dev/dux-shell/core/internal/log"
	"github.com/gorilla/websocket"
)

type message struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
}

type targetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	URL      string `json:"url"`
}

// session is one DevTools connection to an app's browser, attached to every window of its UI.
type session struct {
	app  *appState
	conn *websocket.Conn

	writeMu sync.Mutex
	nextID  int64

	mu       sync.Mutex
	pending  map[int64]string // attach request id -> target id
	sessions map[string]string
	closing  sync.Once
}

func dial(app *appState, url string) (*session, error) {
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
	conn, _, err := dialer.Dial(url, nil)
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(64 << 20)
	return &session{
		app:      app,
		conn:     conn,
		pending:  map[int64]string{},
		sessions: map[string]string{},
	}, nil
}

func (s *session) send(sessionID, method string, params any) int64 {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.nextID++
	raw, _ := json.Marshal(params)
	msg := message{ID: s.nextID, Method: method, Params: raw, SessionID: sessionID}
	if err := s.conn.WriteJSON(msg); err != nil {
		log.Debugf("apptheme: %s: %v", method, err)
	}
	return msg.ID
}

func (s *session) close() {
	s.closing.Do(func() { s.conn.Close() })
}

func (s *session) run() {
	defer func() {
		s.close()
		s.app.sessionEnded(s)
		log.Infof("apptheme: disconnected from %s", s.app.Name)
	}()
	s.send("", "Target.setDiscoverTargets", map[string]any{"discover": true})
	for {
		var msg message
		if err := s.conn.ReadJSON(&msg); err != nil {
			return
		}
		s.handle(msg)
	}
}

func (s *session) handle(msg message) {
	if msg.ID != 0 {
		s.mu.Lock()
		targetID, ok := s.pending[msg.ID]
		delete(s.pending, msg.ID)
		s.mu.Unlock()
		if !ok {
			return
		}
		var res struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(msg.Result, &res) != nil || res.SessionID == "" {
			return
		}
		s.mu.Lock()
		s.sessions[targetID] = res.SessionID
		s.mu.Unlock()
		s.send(res.SessionID, "Page.enable", map[string]any{})
		s.inject(res.SessionID)
		return
	}

	switch msg.Method {
	case "Target.targetCreated", "Target.targetInfoChanged":
		var p struct {
			TargetInfo targetInfo `json:"targetInfo"`
		}
		if json.Unmarshal(msg.Params, &p) == nil {
			s.attach(p.TargetInfo)
		}
	case "Target.targetDestroyed", "Target.detachedFromTarget":
		var p struct {
			TargetID string `json:"targetId"`
		}
		if json.Unmarshal(msg.Params, &p) == nil && p.TargetID != "" {
			s.mu.Lock()
			delete(s.sessions, p.TargetID)
			s.mu.Unlock()
		}
	case "Page.domContentEventFired":
		// A reload drops the page's script state, so the window is themed again.
		if msg.SessionID != "" {
			s.inject(msg.SessionID)
		}
	}
}

func (s *session) attach(info targetInfo) {
	if info.Type != "page" || !s.app.IsUI(info.URL) {
		return
	}
	s.mu.Lock()
	_, attached := s.sessions[info.TargetID]
	for _, t := range s.pending {
		attached = attached || t == info.TargetID
	}
	s.mu.Unlock()
	if attached {
		return
	}
	id := s.send("", "Target.attachToTarget", map[string]any{"targetId": info.TargetID, "flatten": true})
	s.mu.Lock()
	s.pending[id] = info.TargetID
	s.mu.Unlock()
}

func (s *session) inject(sessionID string) {
	s.send(sessionID, "Runtime.evaluate", map[string]any{"expression": s.app.script()})
}

func (s *session) applyAll() {
	s.mu.Lock()
	ids := make([]string, 0, len(s.sessions))
	for _, id := range s.sessions {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	for _, id := range ids {
		s.inject(id)
	}
}
