package matugen

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"

	"github.com/duxlabs-dev/dux-shell/core/internal/log"
	"github.com/duxlabs-dev/dux-shell/core/internal/server/apptheme"
)

// syncAppThemes hands each live-themed app its palette; the apptheme manager in the running
// server injects it, and a removed file turns that app's theme off.
func syncAppThemes(opts *Options) {
	for _, app := range []struct {
		id       string
		commands []string
	}{
		{"steam", []string{"steam"}},
		{"spotify", []string{"spotify"}},
	} {
		syncAppTheme(opts, app.id, app.commands)
	}
}

func syncAppTheme(opts *Options, id string, commands []string) {
	path := apptheme.PalettePath(id)
	if opts.ShouldSkipTemplate(id) || !appExists(opts.AppChecker, commands, nil) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warnf("%s theme: %v", id, err)
		}
		return
	}
	// Neither app has a light UI, so both take the dark scheme.
	colors := dmsColors(opts, "dark")
	palette := apptheme.Palette{
		Primary:   colors["primary"],
		Container: colors["primary_container"],
		Surface:   colors["surface_container"],
		Lowest:    colors["surface_container_lowest"],
	}
	if palette.Primary == "" || palette.Container == "" || palette.Surface == "" || palette.Lowest == "" {
		return
	}
	data, err := json.Marshal(palette)
	if err != nil {
		return
	}
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return
	}
	if err := writeFileAtomic(path, data); err != nil {
		log.Warnf("%s theme: %v", id, err)
	}
}
