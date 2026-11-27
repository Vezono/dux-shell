package deadkeys

import "testing"

const (
	keyEsc        = 1
	keyA          = 30
	keyLeftShift  = 42
	keyLeftAlt    = 56
	keyApostrophe = 40
	keyRightAlt   = 100
)

func testEngine(t *testing.T) *engine {
	t.Helper()
	e, err := newEngine("en_US.UTF-8")
	if err != nil {
		t.Skipf("libxkbcommon unavailable: %v", err)
	}
	t.Cleanup(e.close)
	if err := e.setKeymapNames("evdev", "pc105", "eu", "", ""); err != nil {
		t.Skipf("eu layout unavailable: %v", err)
	}
	return e
}

func tap(e *engine, code uint16) *step {
	s := e.key(code, 1)
	e.key(code, 0)
	return s
}

func altgrTap(e *engine, code uint16) *step {
	e.key(keyRightAlt, 1)
	s := tap(e, code)
	e.key(keyRightAlt, 0)
	return s
}

func TestDeadKeyIsHeldUntilTheNextKeyCompletesIt(t *testing.T) {
	e := testEngine(t)

	s := altgrTap(e, keyApostrophe)
	if s == nil || !s.active || len(s.sequence) != 1 || s.sequence[0].Name != "dead_acute" || s.sequence[0].Glyph != "´" {
		t.Fatalf("dead acute not reported as pending: %+v", s)
	}
	var found bool
	for _, c := range s.candidates {
		found = found || c.Key == "a" && c.Result == "á" && c.Upper == "Á"
	}
	if !found {
		t.Fatalf("a → á/Á missing from candidates: %+v", s.candidates)
	}

	if s := e.key(keyLeftShift, 1); s != nil {
		t.Fatalf("a modifier must not change the pending sequence: %+v", s)
	}
	e.key(keyLeftShift, 0)

	s = tap(e, keyA)
	if s == nil || s.active || s.result != "á" {
		t.Fatalf("dead acute + a should compose á: %+v", s)
	}
}

func TestDeadKeyCancelledByAKeyThatCannotFollowIt(t *testing.T) {
	e := testEngine(t)
	altgrTap(e, keyApostrophe)

	s := tap(e, keyEsc)
	if s == nil || s.active || !s.cancelled || s.result != "" {
		t.Fatalf("escape should cancel the pending dead key: %+v", s)
	}
	if s := tap(e, keyA); s != nil {
		t.Fatalf("typing after a cancel starts clean: %+v", s)
	}
}

func TestPlainTypingReportsNothing(t *testing.T) {
	e := testEngine(t)
	if s := tap(e, keyA); s != nil {
		t.Fatalf("a plain letter is not a compose event: %+v", s)
	}
}

func TestSetGroupFollowsTheCompositorAndTheToggleShortcut(t *testing.T) {
	e, err := newEngine("en_US.UTF-8")
	if err != nil {
		t.Skipf("libxkbcommon unavailable: %v", err)
	}
	defer e.close()
	if err := e.setKeymapNames("evdev", "pc105", "eu,ua", "", "grp:lalt_lshift_toggle"); err != nil {
		t.Skipf("eu,ua layouts unavailable: %v", err)
	}

	e.setGroup(1)
	if e.group() != 1 {
		t.Fatalf("group should follow the compositor, got %d", e.group())
	}
	e.key(keyLeftAlt, 1)
	e.key(keyLeftShift, 1)
	e.key(keyLeftShift, 0)
	e.key(keyLeftAlt, 0)
	if e.group() != 0 {
		t.Fatalf("the toggle shortcut should switch the shadow group back, got %d", e.group())
	}
	if s := altgrTap(e, keyApostrophe); s == nil || !s.active {
		t.Fatalf("dead key must work again on the eu group: %+v", s)
	}
}
