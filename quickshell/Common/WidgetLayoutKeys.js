.pragma library

// Desktop widget positions saved for one wallpaper or its folder live next to the
// shared one, under "<position key>|<wallpaper path or folder with trailing slash>".

function scopeFor(scope, wallpaperPath) {
    return (wallpaperPath || "").startsWith("/") ? scope : "shared";
}

function folderOf(path) {
    return path.substring(0, path.lastIndexOf("/") + 1);
}

// Most specific first, so a wallpaper or folder without its own layout shows the shared one.
function lookupKeys(positionKey, scope, wallpaperPath) {
    if (scopeFor(scope, wallpaperPath) === "shared")
        return [positionKey];
    return [positionKey + "|" + wallpaperPath, positionKey + "|" + folderOf(wallpaperPath), positionKey];
}

function saveKey(positionKey, scope, wallpaperPath) {
    switch (scopeFor(scope, wallpaperPath)) {
    case "wallpaper":
        return positionKey + "|" + wallpaperPath;
    case "folder":
        return positionKey + "|" + folderOf(wallpaperPath);
    }
    return positionKey;
}

// Position and size each come whole from the most specific layout that has them, since an
// anchor left out means "start" and must not be filled in from a less specific layout.
function storedValue(positions, keys, key) {
    const field = key === "width" || key === "height" ? "width" : "x";
    const entry = keys.map(k => positions?.[k]).find(e => e?.[field] !== undefined);
    return entry?.[key];
}

function isWallpaperKey(key) {
    return key.includes("|");
}
