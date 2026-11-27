package apptheme

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSteamWindows(t *testing.T) {
	app, ok := steam()
	if !ok {
		t.Skip("steam not installed")
	}
	cases := map[string]bool{
		"https://steamloopback.host/index.html?LOCAL_HOSTNAME=x":         true,
		"about:blank?createflags=18&minwidth=1010&minheight=600&pid=0":   true,
		"about:blank?createflags=4538378&pid=0&browser=-1&screenavail=0": true,
		"https://store.steampowered.com/":                                false,
		"about:blank":                                                    false,
	}
	for url, want := range cases {
		assert.Equal(t, want, app.IsUI(url), url)
	}
}

func TestScriptCarriesPaletteAndProfile(t *testing.T) {
	st := &appState{App: App{Profile: `{"accent":"#1ed760"}`}, palette: &Palette{Primary: "#feb0d2", Container: "#6d3350", Surface: "#251d20", Lowest: "#120d0f"}}
	assert.Contains(t, st.script(), `({"primary":"#feb0d2","container":"#6d3350","surface":"#251d20","lowest":"#120d0f"}, {"accent":"#1ed760"})`)

	st.palette = nil
	assert.True(t, strings.HasSuffix(strings.TrimSpace(st.script()), `(null, {"accent":"#1ed760"})`), "no palette restores the app's own colors")
}

func TestSpotifyFlagLine(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spotify-flags.conf")
	require.NoError(t, os.WriteFile(path, []byte("--enable-features=UseOzonePlatform\n"), 0o644))

	require.NoError(t, setFlagLine(path, true))
	require.NoError(t, setFlagLine(path, true))
	data, _ := os.ReadFile(path)
	assert.Equal(t, "--enable-features=UseOzonePlatform\n"+spotifyFlagComment+"\n"+spotifyFlag+"\n", string(data), "added once, user flags kept")

	require.NoError(t, setFlagLine(path, false))
	data, _ = os.ReadFile(path)
	assert.Equal(t, "--enable-features=UseOzonePlatform\n", string(data))

	require.NoError(t, os.WriteFile(path, nil, 0o644))
	require.NoError(t, setFlagLine(path, true))
	require.NoError(t, setFlagLine(path, false))
	assert.NoFileExists(t, path, "a file DMS created alone is removed again")
}
