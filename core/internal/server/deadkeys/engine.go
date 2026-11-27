package deadkeys

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	evdevKeycodeOffset = 8
	maxCandidates      = 48
	multiKeySym        = 0xff20
	spaceSym           = 0x20
)

type Key struct {
	Name  string `json:"name"`
	Glyph string `json:"glyph"`
	Dead  bool   `json:"dead"`
}

type Candidate struct {
	Key    string `json:"key"`
	Result string `json:"result"`
	// Upper is the result with Shift held, folded in so a letter shows as one entry.
	Upper string `json:"upper,omitempty"`
}

// step is what a key press changed in the compose state.
type step struct {
	active     bool
	sequence   []Key
	candidates []Candidate
	result     string
	cancelled  bool
}

// engine shadows the compositor's xkb state from raw key events, because clients compose dead keys
// themselves and the compositor never reports a pending one.
type engine struct {
	l      *xkbLib
	ctx    uintptr
	keymap uintptr
	state  uintptr
	table  uintptr
	cstate uintptr
	seq    []uint32
}

func newEngine(locale string) (*engine, error) {
	l, err := loadLib()
	if err != nil {
		return nil, err
	}
	ctx := l.contextNew(0)
	if ctx == 0 {
		return nil, errors.New("xkb context unavailable")
	}
	e := &engine{l: l, ctx: ctx}
	for _, name := range []string{locale, "en_US.UTF-8"} {
		if name == "" {
			continue
		}
		if e.table = l.composeTableNewFromLocale(ctx, cString(name), 0); e.table != 0 {
			break
		}
	}
	if e.table == 0 {
		e.close()
		return nil, errors.New("no compose table for the locale")
	}
	e.cstate = l.composeStateNew(e.table, 0)
	if e.cstate == 0 {
		e.close()
		return nil, errors.New("compose state unavailable")
	}
	return e, nil
}

func (e *engine) hasKeymap() bool { return e.state != 0 }

func (e *engine) setKeymapText(text string) error {
	keymap := e.l.keymapNewFromString(e.ctx, cString(text), keymapFormatTextV1, 0)
	if keymap == 0 {
		return errors.New("compositor keymap rejected")
	}
	return e.adoptKeymap(keymap)
}

func (e *engine) setKeymapNames(rules, model, layout, variant, options string) error {
	names := ruleNames{cString(rules), cString(model), cString(layout), cString(variant), cString(options)}
	keymap := e.l.keymapNewFromNames(e.ctx, &names, 0)
	if keymap == 0 {
		return fmt.Errorf("no keymap for layout %q", layout)
	}
	return e.adoptKeymap(keymap)
}

func (e *engine) adoptKeymap(keymap uintptr) error {
	state := e.l.stateNew(keymap)
	if state == 0 {
		e.l.keymapUnref(keymap)
		return errors.New("xkb state unavailable")
	}
	if e.state != 0 {
		e.l.stateUnref(e.state)
		e.l.keymapUnref(e.keymap)
	}
	e.keymap, e.state = keymap, state
	e.resetCompose()
	return nil
}

// setGroup moves the shadow state to the compositor's active layout, keeping any held modifiers.
func (e *engine) setGroup(index uint32) {
	if !e.hasKeymap() || index >= e.l.keymapNumLayouts(e.keymap) || e.group() == index {
		return
	}
	e.l.stateUpdateMask(e.state,
		e.l.stateSerializeMods(e.state, stateModsDepressed),
		e.l.stateSerializeMods(e.state, stateModsLatched),
		e.l.stateSerializeMods(e.state, stateModsLocked),
		0, 0, index)
	e.resetCompose()
}

func (e *engine) group() uint32 {
	return e.l.stateSerializeLayout(e.state, stateLayoutEffective)
}

func (e *engine) resetCompose() {
	e.l.composeStateReset(e.cstate)
	e.seq = nil
}

func (e *engine) close() {
	if e.cstate != 0 {
		e.l.composeStateUnref(e.cstate)
	}
	if e.table != 0 {
		e.l.composeTableUnref(e.table)
	}
	if e.state != 0 {
		e.l.stateUnref(e.state)
		e.l.keymapUnref(e.keymap)
	}
	if e.ctx != 0 {
		e.l.contextUnref(e.ctx)
	}
	*e = engine{}
}

// key feeds one evdev key event and reports a change of the compose sequence, or nil.
func (e *engine) key(code uint16, value int32) *step {
	if !e.hasKeymap() {
		return nil
	}
	keycode := uint32(code) + evdevKeycodeOffset
	if value == 0 {
		e.l.stateUpdateKey(e.state, keycode, keyUp)
		return nil
	}
	if value != 1 {
		return nil
	}

	sym := e.l.stateKeyGetOneSym(e.state, keycode)
	e.l.stateUpdateKey(e.state, keycode, keyDown)
	if sym == 0 || e.l.composeStateFeed(e.cstate, sym) == 0 {
		return nil
	}

	switch e.l.composeStateGetStatus(e.cstate) {
	case composeComposing:
		e.seq = append(e.seq, sym)
		return &step{active: true, sequence: e.keys(e.seq), candidates: e.candidates()}
	case composeComposed:
		result := e.l.composedUTF8(e.cstate)
		e.resetCompose()
		return &step{result: result}
	case composeCancelled:
		e.resetCompose()
		return &step{cancelled: true}
	}
	e.seq = nil
	return nil
}

func (e *engine) keys(syms []uint32) []Key {
	out := make([]Key, len(syms))
	for i, sym := range syms {
		out[i] = e.describe(sym)
	}
	return out
}

func (e *engine) describe(sym uint32) Key {
	name := e.l.name(sym)
	key := Key{Name: name, Dead: strings.HasPrefix(name, "dead_")}
	switch {
	case sym == multiKeySym:
		key.Glyph = "⎄"
	case key.Dead:
		key.Glyph = deadGlyph(name)
	case sym == spaceSym:
		key.Glyph = "␣"
	default:
		key.Glyph = e.l.utf8(sym)
	}
	if key.Glyph == "" {
		key.Glyph = name
	}
	return key
}

// candidates lists what the next key can complete the pending sequence into.
func (e *engine) candidates() []Candidate {
	iter := e.l.iteratorNew(e.table)
	if iter == 0 {
		return nil
	}
	defer e.l.iteratorFree(iter)

	var out []Candidate
	for entry := e.l.iteratorNext(iter); entry != 0; entry = e.l.iteratorNext(iter) {
		seq := e.l.sequence(entry)
		if len(seq) != len(e.seq)+1 || !slices.Equal(seq[:len(e.seq)], e.seq) {
			continue
		}
		result := goString(e.l.entryUTF8(entry))
		if result == "" {
			continue
		}
		out = append(out, Candidate{Key: e.describe(seq[len(e.seq)]).Glyph, Result: result})
	}

	out = foldCase(out)
	if len(out) > maxCandidates {
		out = out[:maxCandidates]
	}
	return out
}

// foldCase merges "a → á" and "A → Á" into one entry and orders the list by key.
func foldCase(in []Candidate) []Candidate {
	lower := map[string]int{}
	for i, c := range in {
		if strings.ToLower(c.Key) == c.Key {
			lower[c.Key] = i
		}
	}
	folded := make([]bool, len(in))
	for i, c := range in {
		if j, ok := lower[strings.ToLower(c.Key)]; ok && j != i {
			in[j].Upper = c.Result
			folded[i] = true
		}
	}
	var out []Candidate
	for i, c := range in {
		if !folded[i] {
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b Candidate) int {
		return strings.Compare(strings.ToLower(a.Key), strings.ToLower(b.Key))
	})
	return slices.Compact(out)
}

// deadGlyph is the spacing mark a dead key stands for, since keysym_to_utf8 only knows the combining form.
func deadGlyph(name string) string {
	if g, ok := deadGlyphs[name]; ok {
		return g
	}
	return strings.TrimPrefix(name, "dead_")
}

var deadGlyphs = map[string]string{
	"dead_grave":              "`",
	"dead_acute":              "´",
	"dead_circumflex":         "^",
	"dead_tilde":              "~",
	"dead_macron":             "¯",
	"dead_breve":              "˘",
	"dead_abovedot":           "˙",
	"dead_diaeresis":          "¨",
	"dead_abovering":          "˚",
	"dead_doubleacute":        "˝",
	"dead_caron":              "ˇ",
	"dead_cedilla":            "¸",
	"dead_ogonek":             "˛",
	"dead_stroke":             "/",
	"dead_currency":           "¤",
	"dead_greek":              "µ",
	"dead_hook":               "◌̉",
	"dead_horn":               "◌̛",
	"dead_belowdot":           "◌̣",
	"dead_doublegrave":        "◌̏",
	"dead_invertedbreve":      "◌̑",
	"dead_belowring":          "◌̥",
	"dead_belowcomma":         "◌̦",
	"dead_belowmacron":        "◌̱",
	"dead_belowtilde":         "◌̰",
	"dead_belowbreve":         "◌̮",
	"dead_belowdiaeresis":     "◌̤",
	"dead_belowcircumflex":    "◌̭",
	"dead_abovecomma":         "◌̓",
	"dead_abovereversedcomma": "◌̔",
}
