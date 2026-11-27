.pragma library

// Online ridge regression of battery draw (W) on [1, cpu, brightness], kept as
// decayed normal equations so the whole history fits in a dozen numbers.
// Only the brightness slope is identifiable: the panel's fixed draw at zero
// backlight is indistinguishable from the platform baseline.

const MIN_WEIGHT = 40;
const MIN_BRIGHTNESS_STD = 0.12;
const MAX_FULL_SCALE_WATTS = 30;
const MIN_FULL_SCALE_WATTS = 0.2;
const RIDGE = 1e-3;

function create() {
    return {
        a: [0, 0, 0, 0, 0, 0, 0, 0, 0],
        b: [0, 0, 0]
    };
}

function restore(raw) {
    const ok = raw && Array.isArray(raw.a) && raw.a.length === 9 && Array.isArray(raw.b) && raw.b.length === 3 && raw.a.concat(raw.b).every(v => typeof v === "number" && isFinite(v));
    return ok ? {
        a: raw.a.slice(),
        b: raw.b.slice()
    } : create();
}

function add(state, cpu, brightness, watts, decay) {
    if (![cpu, brightness, watts].every(v => typeof v === "number" && isFinite(v)))
        return false;
    if (cpu < 0 || cpu > 1 || brightness < 0 || brightness > 1 || watts <= 0)
        return false;
    const x = [1, cpu, brightness];
    for (let i = 0; i < 3; i++) {
        for (let j = 0; j < 3; j++)
            state.a[i * 3 + j] = state.a[i * 3 + j] * decay + x[i] * x[j];
        state.b[i] = state.b[i] * decay + x[i] * watts;
    }
    return true;
}

function weight(state) {
    return state.a[0];
}

function brightnessStd(state) {
    const w = state.a[0];
    if (w <= 0)
        return 0;
    const mean = state.a[2] / w;
    return Math.sqrt(Math.max(0, state.a[8] / w - mean * mean));
}

// Returns the fitted watts at full brightness, or null while the data cannot
// separate the panel from everything else.
function fullScaleWatts(state) {
    if (weight(state) < MIN_WEIGHT || brightnessStd(state) < MIN_BRIGHTNESS_STD)
        return null;

    const m = [];
    for (let i = 0; i < 3; i++) {
        const row = [state.a[i * 3], state.a[i * 3 + 1], state.a[i * 3 + 2], state.b[i]];
        if (i > 0)
            row[i] += RIDGE * state.a[0];
        m.push(row);
    }

    for (let col = 0; col < 3; col++) {
        let pivot = col;
        for (let r = col + 1; r < 3; r++) {
            if (Math.abs(m[r][col]) > Math.abs(m[pivot][col]))
                pivot = r;
        }
        if (Math.abs(m[pivot][col]) < 1e-9)
            return null;
        [m[col], m[pivot]] = [m[pivot], m[col]];
        for (let r = col + 1; r < 3; r++) {
            const f = m[r][col] / m[col][col];
            for (let c = col; c < 4; c++)
                m[r][c] -= f * m[col][c];
        }
    }

    const coef = [0, 0, 0];
    for (let i = 2; i >= 0; i--) {
        let sum = m[i][3];
        for (let j = i + 1; j < 3; j++)
            sum -= m[i][j] * coef[j];
        coef[i] = sum / m[i][i];
    }

    const slope = coef[2];
    if (!isFinite(slope) || slope < MIN_FULL_SCALE_WATTS || slope > MAX_FULL_SCALE_WATTS)
        return null;
    return slope;
}

function screenWatts(state, brightness) {
    const full = fullScaleWatts(state);
    return full === null ? null : full * Math.max(0, Math.min(1, brightness));
}
