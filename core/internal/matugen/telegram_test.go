package matugen

import (
	"archive/zip"
	"bufio"
	"bytes"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/lucasb-eyer/go-colorful"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func paletteMap(t *testing.T, data []byte) map[string]string {
	t.Helper()
	out := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		if m := telegramPaletteLine.FindStringSubmatch(scanner.Text()); m != nil {
			out[m[1]] = m[2]
		}
	}
	return out
}

func TestRenderTelegramPalette(t *testing.T) {
	for _, base := range []telegramBase{telegramNight, telegramDay} {
		t.Run(base.file, func(t *testing.T) {
			// The theme's own accent must leave Telegram's palette as it ships.
			same, _, err := renderTelegramPalette(base, mustHex(base.accent), nil)
			require.NoError(t, err)
			raw, err := telegramPalettes.ReadFile(base.file)
			require.NoError(t, err)
			original := paletteMap(t, raw)
			rendered := paletteMap(t, same)
			assert.Len(t, rendered, len(original))
			for key, value := range original {
				if !strings.HasPrefix(value, "#") || base.keepContrast[key] != [2]string{} {
					continue
				}
				got, want := toHSV(mustHex(rendered[key][:7])), toHSV(mustHex(value[:7]))
				assert.InDelta(t, want.v, got.v, 2, key)
				assert.InDelta(t, want.s, got.s, 3, key)
			}

			green := mustHex("#b6d086")
			recolored, _, err := renderTelegramPalette(base, green, nil)
			require.NoError(t, err)
			colors := paletteMap(t, recolored)
			for key, value := range colors {
				assert.Regexp(t, `^#[0-9a-f]{6}([0-9a-f]{2})?$`, value, key)
			}
			assert.InDelta(t, toHSV(green).h, toHSV(mustHex(colors["windowBgActive"])).h, 2, "accent follows the DMS hue")
			assert.Equal(t, original["historyPeer1UserpicBg"], colors["historyPeer1UserpicBg"], "peer colors keep their meaning")
		})
	}
}

func TestTelegramKeepContrast(t *testing.T) {
	// A pale accent would leave white button text unreadable, so it swaps to the dark replacement.
	palette, _, err := renderTelegramPalette(telegramNight, mustHex("#f4fae8"), nil)
	require.NoError(t, err)
	colors := paletteMap(t, palette)
	fg, bg := toHSV(mustHex(colors["activeButtonFg"])), toHSV(mustHex(colors["activeButtonBg"]))
	assert.Less(t, fg.v, bg.v)
}

func TestBuildTelegramTheme(t *testing.T) {
	palette := []byte("windowBg: #ffffff;\n")
	bg := colorful.Color{R: 0x10 / 255.0, G: 0x20 / 255.0, B: 0x30 / 255.0}

	theme, err := buildTelegramTheme(palette, bg)
	require.NoError(t, err)
	again, err := buildTelegramTheme(palette, bg)
	require.NoError(t, err)
	assert.Equal(t, theme, again, "same colors must give the same bytes, or Telegram re-applies on every run")

	zr, err := zip.NewReader(bytes.NewReader(theme), int64(len(theme)))
	require.NoError(t, err)
	files := map[string][]byte{}
	for _, f := range zr.File {
		assert.Zero(t, f.Flags&0x8, "%s: no data descriptor", f.Name)
		rc, err := f.Open()
		require.NoError(t, err)
		files[f.Name], err = io.ReadAll(rc)
		require.NoError(t, err)
		rc.Close()
	}
	assert.Equal(t, palette, files["colors.tdesktop-theme"])

	img, err := png.Decode(bytes.NewReader(files["tiled.png"]))
	require.NoError(t, err)
	r, g, b, _ := img.At(3, 3).RGBA()
	assert.Equal(t, []uint32{0x10, 0x20, 0x30}, []uint32{r >> 8, g >> 8, b >> 8})
}

func TestTelegramSurfaceTone(t *testing.T) {
	// A pale Material primary must not wash out the tinted surfaces.
	surface := mustHex("#1e2019")
	palette, _, err := renderTelegramPalette(telegramNight, mustHex("#b6d086"), &surface)
	require.NoError(t, err)
	assert.InDelta(t, toHSV(surface).v, toHSV(mustHex(paletteMap(t, palette)["windowBg"])).v, 2)
}
