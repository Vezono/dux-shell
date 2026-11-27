// Recolors the app's own stylesheets in place instead of overriding its generated class
// names, which change with every client update. Originals are kept, so a new palette
// re-applies cleanly and a null palette restores the app's look.
((params, profile) => {
    const state = window.__dmsAppTheme ??= { styles: [], seen: new WeakSet(), observer: null, palette: null };

    const hexToRgb = hex => [1, 3, 5].map(i => parseInt(hex.substr(i, 2), 16));
    function toHsv(r, g, b) {
        const max = Math.max(r, g, b), min = Math.min(r, g, b), d = max - min;
        if (d === 0)
            return { h: -1, s: 0, v: max };
        let h = max === r ? (g - b) / d : max === g ? 2 + (b - r) / d : 4 + (r - g) / d;
        h = (h * 60 + 360) % 360;
        return { h, s: d / max * 255, v: max };
    }
    function toRgb({ h, s, v }) {
        s /= 255;
        const f = n => {
            const k = (n + h / 60) % 6;
            return Math.round(v - v * s * Math.max(0, Math.min(k, 4 - k, 1)));
        };
        return [f(5), f(3), f(1)].map(c => Math.max(0, Math.min(255, c)));
    }

    const hsvOf = hex => toHsv(...hexToRgb(hex));
    const ACCENT = hsvOf(profile.accent);
    const ACCENT_SATURATION = 0.6 * ACCENT.s;
    const PANEL_VALUE = hsvOf(profile.panel).v;
    // Grey neutrals keep a tint below this saturation; hue neutrals are the accent's own family.
    const GRAY_SATURATION = 26;

    function makePalette(p) {
        return { primary: hsvOf(p.primary), container: hsvOf(p.container), surface: hsvOf(p.surface), lowest: hsvOf(p.lowest) };
    }

    function recolor(rgb, background) {
        const c = toHsv(...rgb);
        const dh = c.h < 0 ? 180 : ((c.h - ACCENT.h + 540) % 360) - 180;
        const inHue = Math.abs(dh) <= profile.hueRange;
        const pal = state.palette;
        if (inHue && c.s >= ACCENT_SATURATION) {
            const target = background && profile.accentBackground === "container" ? pal.container : pal.primary;
            return toRgb({
                h: (target.h + dh + 360) % 360,
                s: Math.min(255, c.s * target.s / ACCENT.s),
                v: Math.min(255, c.v * target.v / ACCENT.v)
            });
        }
        const gray = profile.neutrals === "gray";
        if (gray ? c.s > GRAY_SATURATION : !inHue)
            return rgb;
        // The app's panel tone lands on the DMS surface, darker tones toward the lowest
        // container, and lighter ones (text) keep their brightness.
        const { surface, lowest } = pal;
        const v = c.v <= PANEL_VALUE
            ? lowest.v + c.v * (surface.v - lowest.v) / PANEL_VALUE
            : surface.v + (c.v - PANEL_VALUE) * (255 - surface.v) / (255 - PANEL_VALUE);
        if (gray) {
            const fade = c.v <= PANEL_VALUE ? 1 : (255 - c.v) / (255 - PANEL_VALUE);
            return toRgb({ h: Math.max(0, surface.h), s: surface.s * fade, v });
        }
        return toRgb({ h: (pal.primary.h + dh + 360) % 360, s: c.s * pal.primary.s / ACCENT.s, v });
    }

    const COLOR = /(?<![\w(-])#([0-9a-fA-F]{3,8})\b|rgba?\(([^)]*)\)/g;
    function recolorValue(value, background) {
        return value.replace(COLOR, (match, hex, args) => {
            let rgb, alpha = null;
            if (hex !== undefined) {
                if (![3, 4, 6, 8].includes(hex.length))
                    return match;
                const full = hex.length <= 4 ? [...hex].map(ch => ch + ch).join("") : hex;
                rgb = hexToRgb("#" + full);
                if (full.length === 8)
                    alpha = parseInt(full.substr(6, 2), 16) / 255;
            } else {
                const parts = args.split(/[\s,/]+/).filter(Boolean);
                if (parts.length < 3 || parts.slice(0, 3).some(x => x.endsWith("%") || isNaN(parseFloat(x))))
                    return match;
                rgb = parts.slice(0, 3).map(x => parseFloat(x));
                if (parts[3] !== undefined)
                    alpha = parts[3].endsWith("%") ? parseFloat(parts[3]) / 100 : parseFloat(parts[3]);
            }
            const [r, g, b] = recolor(rgb, background);
            return alpha === null ? `rgb(${r}, ${g}, ${b})` : `rgba(${r}, ${g}, ${b}, ${alpha})`;
        });
    }

    const isBackground = prop => /background|border|outline|shadow|-bg|bg-/i.test(prop);
    const HAS_COLOR = /(?<![\w(-])#[0-9a-fA-F]{3,8}\b|rgba?\(/;
    const hasColor = value => HAS_COLOR.test(value);

    function track(style) {
        if (state.seen.has(style))
            return;
        state.seen.add(style);
        const originals = [];
        for (let i = 0; i < style.length; i++) {
            const prop = style[i];
            const value = style.getPropertyValue(prop);
            if (hasColor(value))
                originals.push([prop, value, style.getPropertyPriority(prop)]);
        }
        if (originals.length) {
            state.styles.push({ style, originals });
            apply(state.styles[state.styles.length - 1]);
        }
    }

    function apply(entry) {
        for (const [prop, value, priority] of entry.originals)
            entry.style.setProperty(prop, state.palette ? recolorValue(value, isBackground(prop)) : value, priority);
    }

    function walk(rules) {
        for (const rule of rules) {
            if (rule.style)
                track(rule.style);
            if (rule.cssRules)
                walk(rule.cssRules);
        }
    }

    function scanSheet(sheet) {
        try {
            walk(sheet.cssRules);
        } catch (e) {
            // A sheet that is still loading or from another origin has no readable rules.
        }
    }

    function scanAll() {
        for (const link of document.querySelectorAll("link[rel=stylesheet]")) {
            if (!link.sheet)
                link.addEventListener("load", () => scanSheet(link.sheet), { once: true });
        }
        for (const sheet of document.styleSheets)
            scanSheet(sheet);
        for (const sheet of document.adoptedStyleSheets ?? [])
            scanSheet(sheet);
    }

    state.palette = params ? makePalette(params) : null;
    if (!state.observer && state.palette) {
        state.observer = new MutationObserver(mutations => {
            if (!state.palette)
                return;
            for (const m of mutations) {
                for (const node of m.addedNodes) {
                    if (node.nodeName === "STYLE" && node.sheet)
                        scanSheet(node.sheet);
                    else if (node.nodeName === "LINK" && node.rel === "stylesheet")
                        node.sheet ? scanSheet(node.sheet) : node.addEventListener("load", () => scanSheet(node.sheet), { once: true });
                }
            }
        });
        state.observer.observe(document.documentElement, { childList: true, subtree: true });
    }
    for (const entry of state.styles)
        apply(entry);
    if (state.palette)
        scanAll();
    return state.styles.length;
})(__DMS_PALETTE__, __DMS_PROFILE__)
