package deadkeys

import (
	"bytes"

	wlclient "github.com/duxlabs-dev/dux-go/wayland/client"
	"github.com/duxlabs-dev/dux-shell/core/internal/log"
	"github.com/duxlabs-dev/dux-shell/core/internal/server/wlcontext"
	"golang.org/x/sys/unix"
)

// keymapWatcher follows the compositor's keymap through a wl_keyboard, which receives it on creation and
// again whenever the layout configuration changes, so any compositor's xkb setup is mirrored exactly.
type keymapWatcher struct {
	wl       wlcontext.WaylandContext
	onKeymap func(text string)
	registry *wlclient.Registry
	seat     *wlclient.Seat
	keyboard *wlclient.Keyboard
}

func (w *keymapWatcher) start() {
	w.wl.Post(func() {
		display := w.wl.Display()
		registry, err := display.GetRegistry()
		if err != nil {
			log.Warnf("deadkeys: registry unavailable: %v", err)
			return
		}
		w.registry = registry
		registry.SetGlobalHandler(func(e wlclient.RegistryGlobalEvent) {
			if e.Interface != "wl_seat" || w.seat != nil {
				return
			}
			seat := wlclient.NewSeat(display.Context())
			if err := registry.Bind(e.Name, e.Interface, min(e.Version, 7), seat); err != nil {
				log.Warnf("deadkeys: wl_seat bind failed: %v", err)
				return
			}
			w.seat = seat
			seat.SetCapabilitiesHandler(func(ev wlclient.SeatCapabilitiesEvent) {
				if ev.Capabilities&uint32(wlclient.SeatCapabilityKeyboard) == 0 || w.keyboard != nil {
					return
				}
				keyboard, err := seat.GetKeyboard()
				if err != nil {
					log.Warnf("deadkeys: wl_keyboard unavailable: %v", err)
					return
				}
				w.keyboard = keyboard
				keyboard.SetKeymapHandler(func(ev wlclient.KeyboardKeymapEvent) {
					if text, ok := readKeymap(ev); ok {
						w.onKeymap(text)
					}
				})
			})
		})
	})
}

func (w *keymapWatcher) stop() {
	w.wl.Post(func() {
		if w.keyboard != nil {
			w.keyboard.Release()
		}
		if w.seat != nil {
			w.seat.Release()
		}
		if w.registry != nil {
			w.registry.Destroy()
		}
		w.keyboard, w.seat, w.registry = nil, nil, nil
	})
}

func readKeymap(ev wlclient.KeyboardKeymapEvent) (string, bool) {
	defer unix.Close(ev.Fd)
	if ev.Size == 0 {
		return "", false
	}
	data, err := unix.Mmap(ev.Fd, 0, int(ev.Size), unix.PROT_READ, unix.MAP_PRIVATE)
	if err != nil {
		log.Warnf("deadkeys: reading the keymap failed: %v", err)
		return "", false
	}
	defer unix.Munmap(data)
	return string(bytes.TrimRight(data, "\x00")), true
}
