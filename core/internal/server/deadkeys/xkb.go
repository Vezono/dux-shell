package deadkeys

import (
	"errors"
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

// libxkbcommon is loaded at runtime because the core builds without cgo.
type xkbLib struct {
	contextNew                func(flags int32) uintptr
	contextUnref              func(ctx uintptr)
	keymapNewFromString       func(ctx uintptr, text *byte, format, flags int32) uintptr
	keymapNewFromNames        func(ctx uintptr, names *ruleNames, flags int32) uintptr
	keymapUnref               func(keymap uintptr)
	keymapNumLayouts          func(keymap uintptr) uint32
	stateNew                  func(keymap uintptr) uintptr
	stateUnref                func(state uintptr)
	stateUpdateKey            func(state uintptr, key uint32, direction int32) uint32
	stateKeyGetOneSym         func(state uintptr, key uint32) uint32
	stateUpdateMask           func(state uintptr, depMods, latMods, lockMods, depLayout, latLayout, lockLayout uint32) uint32
	stateSerializeMods        func(state uintptr, component int32) uint32
	stateSerializeLayout      func(state uintptr, component int32) uint32
	keysymToUTF8              func(sym uint32, buf *byte, size uint64) int32
	keysymGetName             func(sym uint32, buf *byte, size uint64) int32
	composeTableNewFromLocale func(ctx uintptr, locale *byte, flags int32) uintptr
	composeTableUnref         func(table uintptr)
	composeStateNew           func(table uintptr, flags int32) uintptr
	composeStateUnref         func(state uintptr)
	composeStateFeed          func(state uintptr, sym uint32) int32
	composeStateReset         func(state uintptr)
	composeStateGetStatus     func(state uintptr) int32
	composeStateGetUTF8       func(state uintptr, buf *byte, size uint64) int32
	iteratorNew               func(table uintptr) uintptr
	iteratorNext              func(iter uintptr) uintptr
	iteratorFree              func(iter uintptr)
	entrySequence             func(entry uintptr, length *uint64) uintptr
	entryUTF8                 func(entry uintptr) uintptr
}

// ruleNames mirrors struct xkb_rule_names.
type ruleNames struct {
	rules, model, layout, variant, options *byte
}

const (
	keymapFormatTextV1 = 1

	stateModsDepressed   = 1 << 0
	stateModsLatched     = 1 << 1
	stateModsLocked      = 1 << 2
	stateLayoutEffective = 1 << 7

	keyUp   = 0
	keyDown = 1

	composeNothing   = 0
	composeComposing = 1
	composeComposed  = 2
	composeCancelled = 3
)

var (
	libOnce sync.Once
	lib     *xkbLib
	libErr  error
)

func loadLib() (*xkbLib, error) {
	libOnce.Do(func() {
		var handle uintptr
		for _, name := range []string{"libxkbcommon.so.0", "libxkbcommon.so"} {
			h, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err == nil {
				handle = h
				break
			}
			libErr = err
		}
		if handle == 0 {
			if libErr == nil {
				libErr = errors.New("libxkbcommon not found")
			}
			return
		}

		l := &xkbLib{}
		symbols := map[string]any{
			"xkb_context_new":                   &l.contextNew,
			"xkb_context_unref":                 &l.contextUnref,
			"xkb_keymap_new_from_string":        &l.keymapNewFromString,
			"xkb_keymap_new_from_names":         &l.keymapNewFromNames,
			"xkb_keymap_unref":                  &l.keymapUnref,
			"xkb_keymap_num_layouts":            &l.keymapNumLayouts,
			"xkb_state_new":                     &l.stateNew,
			"xkb_state_unref":                   &l.stateUnref,
			"xkb_state_update_key":              &l.stateUpdateKey,
			"xkb_state_key_get_one_sym":         &l.stateKeyGetOneSym,
			"xkb_state_update_mask":             &l.stateUpdateMask,
			"xkb_state_serialize_mods":          &l.stateSerializeMods,
			"xkb_state_serialize_layout":        &l.stateSerializeLayout,
			"xkb_keysym_to_utf8":                &l.keysymToUTF8,
			"xkb_keysym_get_name":               &l.keysymGetName,
			"xkb_compose_table_new_from_locale": &l.composeTableNewFromLocale,
			"xkb_compose_table_unref":           &l.composeTableUnref,
			"xkb_compose_state_new":             &l.composeStateNew,
			"xkb_compose_state_unref":           &l.composeStateUnref,
			"xkb_compose_state_feed":            &l.composeStateFeed,
			"xkb_compose_state_reset":           &l.composeStateReset,
			"xkb_compose_state_get_status":      &l.composeStateGetStatus,
			"xkb_compose_state_get_utf8":        &l.composeStateGetUTF8,
			"xkb_compose_table_iterator_new":    &l.iteratorNew,
			"xkb_compose_table_iterator_next":   &l.iteratorNext,
			"xkb_compose_table_iterator_free":   &l.iteratorFree,
			"xkb_compose_table_entry_sequence":  &l.entrySequence,
			"xkb_compose_table_entry_utf8":      &l.entryUTF8,
		}
		for name, fn := range symbols {
			if err := registerFunc(fn, handle, name); err != nil {
				libErr = err
				return
			}
		}
		lib = l
	})
	return lib, libErr
}

func registerFunc(fn any, handle uintptr, name string) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("libxkbcommon lacks %s: %v", name, r)
		}
	}()
	purego.RegisterLibFunc(fn, handle, name)
	return nil
}

func cString(s string) *byte {
	b := append([]byte(s), 0)
	return &b[0]
}

// goString reads a NUL-terminated C string owned by libxkbcommon.
func goString(p uintptr) string {
	if p == 0 {
		return ""
	}
	base := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	var n uintptr
	for *(*byte)(unsafe.Add(base, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(base), n))
}

func (l *xkbLib) utf8(sym uint32) string {
	var buf [8]byte
	n := l.keysymToUTF8(sym, &buf[0], uint64(len(buf)))
	if n <= 1 {
		return ""
	}
	return string(buf[:n-1])
}

func (l *xkbLib) name(sym uint32) string {
	var buf [64]byte
	n := l.keysymGetName(sym, &buf[0], uint64(len(buf)))
	if n <= 0 {
		return ""
	}
	return string(buf[:n])
}

func (l *xkbLib) composedUTF8(state uintptr) string {
	var buf [64]byte
	n := l.composeStateGetUTF8(state, &buf[0], uint64(len(buf)))
	if n <= 0 {
		return ""
	}
	return string(buf[:n])
}

func (l *xkbLib) sequence(entry uintptr) []uint32 {
	var n uint64
	p := l.entrySequence(entry, &n)
	if p == 0 || n == 0 {
		return nil
	}
	base := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	return append([]uint32(nil), unsafe.Slice((*uint32)(base), n)...)
}
