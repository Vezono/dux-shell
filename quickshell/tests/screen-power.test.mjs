import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import test from "node:test";

const model = vm.createContext({});
vm.runInContext(readFileSync(new URL("../Common/ScreenPowerModel.js", import.meta.url), "utf8").replace(/^\.pragma.*$/m, ""), model);

// Deterministic pseudo-noise so the test is stable.
let seed = 7;
const noise = amp => ((seed = (seed * 1103515245 + 12345) % 2147483648) / 2147483648 - 0.5) * amp;

function feed(state, count, brightnessAt) {
    for (let i = 0; i < count; i++) {
        const cpu = (i * 37 % 100) / 100;
        const brightness = brightnessAt(i);
        model.add(state, cpu, brightness, 6 + 14 * cpu + 5 * brightness + noise(0.6), 0.9998);
    }
}

test("recovers the panel's full-scale draw from varied brightness", () => {
    const state = model.create();
    feed(state, 400, i => (i * 13 % 100) / 100);
    const full = model.fullScaleWatts(state);
    assert.ok(Math.abs(full - 5) < 0.5, `full-scale ${full}`);
    assert.ok(Math.abs(model.screenWatts(state, 0.4) - 2) < 0.3);
});

test("a constant brightness cannot separate the panel from the baseline", () => {
    const state = model.create();
    feed(state, 400, () => 0.6);
    assert.equal(model.fullScaleWatts(state), null);
});

test("too few samples give no estimate", () => {
    const state = model.create();
    feed(state, 10, i => (i * 13 % 100) / 100);
    assert.equal(model.fullScaleWatts(state), null);
});

test("invalid samples and corrupt persisted state are rejected", () => {
    const state = model.create();
    assert.equal(model.add(state, 0.5, 0.5, NaN, 1), false);
    assert.equal(model.add(state, 1.5, 0.5, 5, 1), false);
    assert.equal(model.add(state, 0.5, 0.5, 0, 1), false);
    assert.equal(model.weight(state), 0);
    assert.equal(model.weight(model.restore({ a: [1, 2], b: [] })), 0);
});
