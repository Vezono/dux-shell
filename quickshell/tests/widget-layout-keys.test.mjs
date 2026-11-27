import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";
import test from "node:test";

const keys = vm.createContext({});
vm.runInContext(readFileSync(new URL("../Common/WidgetLayoutKeys.js", import.meta.url), "utf8").replace(/^\.pragma.*$/m, ""), keys);

const wall = "/w/right/sea.jpg";
const positions = {
    "_synced": { x: 0.1, y: 0.2, width: 400, height: 800, anchorX: "end" },
    "_synced|/w/right/": { x: 0.5, y: 0.5 },
    "_synced|/w/right/sea.jpg": { x: 0.05, y: 0.3 }
};

test("lookup falls back from wallpaper to folder to shared, per field group", () => {
    const at = (scope, path) => key => keys.storedValue(positions, keys.lookupKeys("_synced", scope, path), key);
    assert.equal(at("wallpaper", wall)("x"), 0.05);
    assert.equal(at("wallpaper", wall)("anchorX"), undefined, "a start anchor is not inherited from the shared layout");
    assert.equal(at("wallpaper", wall)("width"), 400, "size falls back on its own");
    assert.equal(at("wallpaper", "/w/right/other.jpg")("x"), 0.5);
    assert.equal(at("wallpaper", "/w/left/a.jpg")("x"), 0.1);
    assert.equal(at("shared", wall)("x"), 0.1, "shared ignores saved wallpaper layouts");
    assert.equal(at("wallpaper", "#1e1e2e")("x"), 0.1, "a color wallpaper has no layout of its own");
});

test("saves go to the chosen scope", () => {
    const cases = [["shared", wall, "eDP-1"], ["folder", wall, "eDP-1|/w/right/"], ["wallpaper", wall, "eDP-1|/w/right/sea.jpg"], ["wallpaper", "", "eDP-1"]];
    for (const [scope, path, want] of cases)
        assert.equal(keys.saveKey("eDP-1", scope, path), want, `${scope} ${path}`);
});
