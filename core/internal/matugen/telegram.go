package matugen

import (
	"archive/zip"
	"bufio"
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/duxlabs-dev/dux-shell/core/internal/log"
	"github.com/duxlabs-dev/dux-shell/core/internal/utils"
	"github.com/lucasb-eyer/go-colorful"
)

// The theme is Telegram's own Tinted (night) or Day palette recolored with Telegram's
// accent colorizer, so it keeps the client's tuned contrast and only takes the DMS hue.
// The palettes are Telegram's colors.palette with each theme's overrides merged in.

//go:embed telegram/night.palette telegram/day.palette
var telegramPalettes embed.FS

const (
	TelegramThemeName = "dms.tdesktop-theme"
	// The patched client applies the theme once when it finds this next to it.
	telegramApplyRequest = TelegramThemeName + ".apply"
)

type telegramBase struct {
	file       string
	accent     string
	background string
	// windowBg is set where the base is tinted with the accent hue, so the
	// accent's value can be chosen to land it on the DMS surface tone.
	windowBg     string
	lightnessMin int
	lightnessMax int
	keepContrast map[string][2]string
}

// Mirrors ColorizerFrom in Telegram's window_themes_embedded.cpp.
var (
	telegramNight = telegramBase{
		file:         "telegram/night.palette",
		accent:       "#5288c1",
		background:   "#0e1621",
		windowBg:     "#17212b",
		lightnessMin: 64,
		lightnessMax: 255,
		keepContrast: map[string][2]string{
			"activeButtonFg":                 {"#2f6ea5", "#17212b"},
			"profileVerifiedCheckFg":         {"#5288c1", "#17212b"},
			"overviewCheckFgActive":          {"#5288c1", "#17212b"},
			"historyFileInIconFg":            {"#3f96d0", "#182533"},
			"historyFileInIconFgSelected":    {"#6ab4f4", "#2e70a5"},
			"historyFileInRadialFg":          {"#3f96d0", "#182533"},
			"historyFileInRadialFgSelected":  {"#6ab4f4", "#2e70a5"},
			"historyFileOutIconFg":           {"#4c9ce2", "#2b5278"},
			"historyFileOutIconFgSelected":   {"#58abf3", "#2e70a5"},
			"historyFileOutRadialFg":         {"#4c9ce2", "#2b5278"},
			"historyFileOutRadialFgSelected": {"#58abf3", "#2e70a5"},
		},
	}
	telegramDay = telegramBase{
		file:         "telegram/day.palette",
		accent:       "#40a7e3",
		background:   "#74b4e0",
		lightnessMin: 0,
		lightnessMax: 160,
	}
)

// Colors with their own meaning (names, file types, settings icons) keep Telegram's.
var telegramIgnoredKeys = func() map[string]bool {
	keys := []string{"boxTextFgGood", "boxTextFgError", "callIconFg",
		"mediaviewFileRedCornerFg", "mediaviewFileYellowCornerFg", "mediaviewFileGreenCornerFg", "mediaviewFileBlueCornerFg",
		"settingsIconBgArchive", "premiumButtonBg1", "premiumButtonBg2", "premiumButtonBg3", "premiumIconBg1", "premiumIconBg2"}
	for i := 1; i <= 8; i++ {
		keys = append(keys,
			fmt.Sprintf("historyPeer%dNameFg", i), fmt.Sprintf("historyPeer%dNameFgSelected", i),
			fmt.Sprintf("historyPeer%dUserpicBg", i), fmt.Sprintf("historyPeer%dUserpicBg2", i),
			fmt.Sprintf("settingsIconBg%d", i))
	}
	for i := 1; i <= 4; i++ {
		for _, s := range []string{"Bg", "BgDark", "BgOver", "BgSelected"} {
			keys = append(keys, fmt.Sprintf("msgFile%d%s", i, s))
		}
	}
	set := make(map[string]bool, len(keys))
	for _, k := range keys {
		set[k] = true
	}
	return set
}()

// hsv uses Qt's integer ranges: hue 0–359 or -1 when achromatic, saturation and value 0–255.
type hsv struct{ h, s, v int }

func toHSV(c colorful.Color) hsv {
	r, g, b := c.Clamped().RGB255()
	maxC := max(r, g, b)
	minC := min(r, g, b)
	out := hsv{h: -1, v: int(maxC)}
	if maxC == 0 || maxC == minC {
		return out
	}
	out.s = int(math.Round(float64(maxC-minC) * 255 / float64(maxC)))
	h, _, _ := c.Hsv()
	out.h = int(h) % 360
	return out
}

func (c hsv) color() colorful.Color {
	if c.h < 0 {
		g := float64(c.v) / 255
		return colorful.Color{R: g, G: g, B: g}
	}
	return colorful.Hsv(float64(c.h), float64(c.s)/255, float64(c.v)/255).Clamped()
}

type telegramColorizer struct {
	was, now     hsv
	keepContrast map[string][2]hsv
}

func newTelegramColorizer(base telegramBase, accent colorful.Color, surface *colorful.Color) telegramColorizer {
	cz := telegramColorizer{was: toHSV(mustHex(base.accent)), keepContrast: map[string][2]hsv{}}
	for key, pair := range base.keepContrast {
		cz.keepContrast[key] = [2]hsv{toHSV(mustHex(pair[0])), toHSV(mustHex(pair[1]))}
	}
	// ApplyColorizerAccent: the accent's HSL lightness is clamped to the theme's range.
	h, s, l := accent.Hsl()
	limited := math.Max(float64(base.lightnessMin)/255, math.Min(float64(base.lightnessMax)/255, l))
	if limited != l {
		accent = colorful.Hsl(h, s, limited)
	}
	cz.now = toHSV(accent)
	// Telegram scales its tinted surfaces by the accent's value, and a pale Material
	// primary would wash them out.
	if surface != nil && base.windowBg != "" {
		cz.now.v = min(255, cz.was.v*toHSV(*surface).v/toHSV(mustHex(base.windowBg)).v)
	}
	return cz
}

// colorize is Telegram's style::colorize: it moves colors within 15° of the theme's
// accent hue to the new accent, scaling saturation and value around the old one.
func (cz telegramColorizer) colorize(c hsv) (hsv, bool) {
	was, now := cz.was, cz.now
	if absInt(c.h-was.h) >= 15 {
		return c, false
	}
	var s int
	switch {
	case c.s > was.s && now.s > was.s:
		s = (now.s*(255-was.s) + (c.s-was.s)*(255-now.s)) / (255 - was.s)
	case c.s != was.s && was.s != 0:
		s = c.s * now.s / was.s
	default:
		s = now.s
	}
	var v int
	switch {
	case c.v > was.v:
		v = (now.v*(255-was.v) + (c.v-was.v)*(255-now.v)) / (255 - was.v)
	case c.v < was.v:
		v = c.v * now.v / was.v
	default:
		v = now.v
	}
	return hsv{h: (c.h + now.h - was.h + 360) % 360, s: s, v: v}, true
}

func (cz telegramColorizer) colorizeOrKeep(c hsv) hsv {
	out, _ := cz.colorize(c)
	return out
}

func (cz telegramColorizer) colorizeKey(key string, c hsv) hsv {
	if telegramIgnoredKeys[key] {
		return c
	}
	pair, ok := cz.keepContrast[key]
	if !ok {
		return cz.colorizeOrKeep(c)
	}
	// A foreground that ends up too close to its background takes the replacement color.
	lightness := func(c hsv) int { return c.v - c.v*c.s/511 }
	changed := cz.colorizeOrKeep(c)
	if absInt(lightness(changed)-lightness(cz.colorizeOrKeep(pair[0]))) >= 64 {
		return changed
	}
	return cz.colorizeOrKeep(pair[1])
}

var telegramPaletteLine = regexp.MustCompile(`^([A-Za-z0-9_]+): ([^;]+);$`)

// renderTelegramPalette resolves the base palette's references and recolors every entry.
func renderTelegramPalette(base telegramBase, accent colorful.Color, surface *colorful.Color) ([]byte, colorful.Color, error) {
	data, err := telegramPalettes.ReadFile(base.file)
	if err != nil {
		return nil, colorful.Color{}, err
	}
	type entry struct{ key, value string }
	var entries []entry
	values := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		m := telegramPaletteLine.FindStringSubmatch(scanner.Text())
		if m == nil {
			continue
		}
		value := m[2]
		if !strings.HasPrefix(value, "#") {
			resolved, ok := values[value]
			if !ok {
				return nil, colorful.Color{}, fmt.Errorf("%s refers to unknown %s", m[1], value)
			}
			value = resolved
		}
		values[m[1]] = value
		entries = append(entries, entry{m[1], value})
	}

	cz := newTelegramColorizer(base, accent, surface)
	var out bytes.Buffer
	out.WriteString("// Generated by DMS from Telegram's palette. Overwritten on every theme change.\n")
	for _, e := range entries {
		rgb, alpha, err := splitAlpha(e.value)
		if err != nil {
			return nil, colorful.Color{}, fmt.Errorf("%s: %w", e.key, err)
		}
		fmt.Fprintf(&out, "%s: %s%s;\n", e.key, cz.colorizeKey(e.key, toHSV(rgb)).color().Hex(), alpha)
	}
	return out.Bytes(), cz.colorizeOrKeep(toHSV(mustHex(base.background))).color(), nil
}

func splitAlpha(value string) (colorful.Color, string, error) {
	alpha := ""
	if len(value) == 9 {
		if _, err := strconv.ParseUint(value[7:], 16, 8); err != nil {
			return colorful.Color{}, "", err
		}
		value, alpha = value[:7], value[7:]
	}
	c, err := colorful.Hex(value)
	return c, alpha, err
}

func mustHex(s string) colorful.Color {
	c, err := colorful.Hex(s)
	if err != nil {
		panic(err)
	}
	return c
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// TelegramThemePaths lists where the theme goes, one per installed Telegram that has run.
func TelegramThemePaths() []string {
	dirs := []string{filepath.Join(utils.XDGDataHome(), "TelegramDesktop")}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".var", "app", "org.telegram.desktop", "data", "TelegramDesktop"))
	}
	var paths []string
	for _, dir := range dirs {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			paths = append(paths, filepath.Join(dir, TelegramThemeName))
		}
	}
	return paths
}

func syncTelegramTheme(opts *Options, primaryDark, primaryLight string) {
	paths := TelegramThemePaths()
	if opts.ShouldSkipTemplate("telegram") {
		for _, path := range paths {
			for _, p := range []string{path, filepath.Join(filepath.Dir(path), telegramApplyRequest)} {
				if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
					log.Warnf("Telegram theme: %v", err)
				}
			}
		}
		return
	}
	if len(paths) == 0 || !appExists(opts.AppChecker, []string{"Telegram", "telegram-desktop"}, []string{"org.telegram.desktop"}) {
		return
	}

	base, primary := telegramNight, primaryDark
	if opts.Mode == ColorModeLight {
		base, primary = telegramDay, primaryLight
	}
	accent, err := colorful.Hex(primary)
	if err != nil {
		log.Warnf("Telegram theme: %v", err)
		return
	}
	palette, background, err := renderTelegramPalette(base, accent, dmsSurface(opts, opts.Mode == ColorModeLight))
	if err != nil {
		log.Warnf("Telegram theme: %v", err)
		return
	}
	theme, err := buildTelegramTheme(palette, background)
	if err != nil {
		log.Warnf("Telegram theme: %v", err)
		return
	}
	for _, path := range paths {
		old, err := os.ReadFile(path)
		if err == nil && bytes.Equal(old, theme) {
			continue
		}
		created := errors.Is(err, os.ErrNotExist)
		// Unchanged bytes are skipped above because every write makes Telegram re-apply the theme.
		if err := writeFileAtomic(path, theme); err != nil {
			log.Warnf("Telegram theme: %v", err)
			continue
		}
		if !created {
			continue
		}
		request := filepath.Join(filepath.Dir(path), telegramApplyRequest)
		if err := os.WriteFile(request, nil, 0o644); err != nil {
			log.Warnf("Telegram theme: %v", err)
		}
	}
}

// dmsColors is the generated scheme for one mode, keyed by Material role.
func dmsColors(opts *Options, mode string) map[string]string {
	data, err := os.ReadFile(opts.ColorsOutput())
	if err != nil {
		return nil
	}
	var parsed struct {
		Colors map[string]map[string]string `json:"colors"`
	}
	if json.Unmarshal(data, &parsed) != nil {
		return nil
	}
	return parsed.Colors[mode]
}

// dmsSurface is the generated surface_container_low the Telegram window background should match.
func dmsSurface(opts *Options, light bool) *colorful.Color {
	mode := "dark"
	if light {
		mode = "light"
	}
	c, err := colorful.Hex(dmsColors(opts, mode)["surface_container_low"])
	if err != nil {
		return nil
	}
	return &c
}

func buildTelegramTheme(palette []byte, background colorful.Color) ([]byte, error) {
	// Telegram tiles small backgrounds, so a few pixels cover the whole chat.
	tile := image.NewRGBA(image.Rect(0, 0, 8, 8))
	r, g, b := background.RGB255()
	for i := 0; i < len(tile.Pix); i += 4 {
		copy(tile.Pix[i:], []uint8{r, g, b, 0xff})
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, tile); err != nil {
		return nil, err
	}

	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	for _, f := range []struct {
		name string
		data []byte
	}{{"colors.tdesktop-theme", palette}, {"tiled.png", pngBuf.Bytes()}} {
		// Stored with sizes up front: no data descriptor for minizip to trip on, and no
		// timestamp, so the same colors give the same bytes.
		w, err := zw.CreateRaw(&zip.FileHeader{
			Name:               f.name,
			Method:             zip.Store,
			CRC32:              crc32.ChecksumIEEE(f.data),
			CompressedSize64:   uint64(len(f.data)),
			UncompressedSize64: uint64(len(f.data)),
		})
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(f.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".dms-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
