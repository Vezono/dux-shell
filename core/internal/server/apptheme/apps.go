package apptheme

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-shell/core/internal/utils"
)

// Apps lists the clients that are installed, so a missing one costs nothing.
func Apps() []App {
	var apps []App
	if app, ok := steam(); ok {
		apps = append(apps, app)
	}
	if app, ok := spotify(); ok {
		apps = append(apps, app)
	}
	return apps
}

func steam() (App, bool) {
	home, err := os.UserHomeDir()
	if err != nil {
		return App{}, false
	}
	steamHome := filepath.Join(home, ".steam")
	steamDir, err := filepath.EvalSymlinks(filepath.Join(steamHome, "steam"))
	if err != nil {
		return App{}, false
	}
	pidPath := filepath.Join(steamHome, "steam.pid")
	// Steam opens the debugging port on its next start while this file exists.
	flag := filepath.Join(steamDir, ".cef-enable-remote-debugging")
	return App{
		Name: "steam",
		Addr: "127.0.0.1:8080",
		// Blue-grey surfaces around the #1a9fff accent; buttons carry white text, so
		// accent backgrounds take the darker container.
		Profile: `{"accent":"#1a9fff","hueRange":22,"panel":"#23262e","neutrals":"hue","accentBackground":"container"}`,
		IsUI: func(url string) bool {
			// Its windows and menus are blank popups the UI fills in; store and
			// community web pages are left alone.
			return strings.HasPrefix(url, "https://steamloopback.host") || strings.HasPrefix(url, "about:blank?createflags=")
		},
		StartSignal: pidPath,
		Running: func() bool {
			data, err := os.ReadFile(pidPath)
			if err != nil {
				return false
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				return false
			}
			comm, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
			return err == nil && strings.Contains(string(comm), "steam")
		},
		SetDebugging: func(on bool) error {
			if !on {
				return removeIfExists(flag)
			}
			if _, err := os.Stat(flag); err == nil {
				return nil
			}
			return os.WriteFile(flag, nil, 0o644)
		},
	}, true
}

const (
	spotifyFlagComment = "# Added by DMS for the Spotify theme"
	spotifyFlag        = "--remote-debugging-port=9223"
)

func spotify() (App, bool) {
	if _, err := os.Stat("/opt/spotify/spotify"); err != nil {
		return App{}, false
	}
	config := utils.XDGConfigHome()
	// The Arch launcher passes each line of this file to Spotify.
	flags := filepath.Join(config, "spotify-flags.conf")
	return App{
		Name: "spotify",
		Addr: "127.0.0.1:9223",
		// Grey surfaces around the #1ed760 accent; the play button carries a black icon,
		// so accent backgrounds stay light.
		Profile: `{"accent":"#1ed760","hueRange":12,"panel":"#121212","neutrals":"gray","accentBackground":"primary"}`,
		IsUI: func(url string) bool {
			return strings.HasPrefix(url, "https://xpui.app.spotify.com")
		},
		StartSignal: filepath.Join(config, "spotify", "prefs"),
		Running:     func() bool { return processRunning("spotify") },
		SetDebugging: func(on bool) error {
			return setFlagLine(flags, on)
		},
	}, true
}

// setFlagLine adds or removes DMS's own lines in the user's flags file, keeping the rest.
func setFlagLine(path string, on bool) error {
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var kept []string
	present := false
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		switch line {
		case spotifyFlagComment:
			continue
		case spotifyFlag:
			present = true
			continue
		case "":
			if len(kept) == 0 {
				continue
			}
		}
		kept = append(kept, line)
	}
	if present == on {
		return nil
	}
	if on {
		kept = append(kept, spotifyFlagComment, spotifyFlag)
	}
	if len(kept) == 0 {
		return removeIfExists(path)
	}
	return os.WriteFile(path, []byte(strings.Join(kept, "\n")+"\n"), 0o644)
}

func removeIfExists(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
