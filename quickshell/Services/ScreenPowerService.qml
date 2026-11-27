pragma Singleton
pragma ComponentBehavior: Bound

import QtCore
import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.Services
import "../Common/ScreenPowerModel.js" as Model

Singleton {
    id: root
    readonly property var log: Log.scoped("ScreenPowerService")

    readonly property int sampleIntervalMs: 20000
    readonly property int saveIntervalMs: 600000
    readonly property real sampleDecay: 0.9998

    readonly property var panel: BrightnessService.internalPanelActive() ? BrightnessService.devices.find(d => d.class === "backlight") : null
    readonly property real brightness: panel ? Math.max(0, Math.min(1, panel.percentage / 100)) : -1
    readonly property bool sampling: panel !== null && BatteryService.batteryAvailable && !BatteryService.isCharging && BatteryService.signedChangeRate < -0.5 && !IdleService.monitorsOff

    property var fit: Model.create()
    property int revision: 0
    property bool dirty: false

    // Watts the panel draws at its current brightness, or -1 until enough varied data has been seen.
    readonly property real watts: {
        revision;
        if (brightness < 0)
            return -1;
        const value = Model.screenWatts(fit, brightness);
        return value === null ? -1 : value;
    }

    property real _prevTotal: 0
    property real _prevIdle: 0
    property real _cpu: -1

    function readCpu(text) {
        const fields = text.split("\n", 1)[0].trim().split(/\s+/).slice(1).map(Number);
        if (fields.length < 5 || fields.some(isNaN))
            return;
        const idle = fields[3] + fields[4];
        const total = fields.slice(0, 8).reduce((sum, v) => sum + v, 0);
        const dTotal = total - _prevTotal;
        _cpu = _prevTotal > 0 && dTotal > 0 ? Math.max(0, Math.min(1, 1 - (idle - _prevIdle) / dTotal)) : -1;
        _prevTotal = total;
        _prevIdle = idle;
    }

    function record() {
        if (!sampling || _cpu < 0)
            return;
        // GPU draw is only known while something is polling it; subtract it so it doesn't leak into the panel slope.
        const gpu = GpuPowerService.available ? GpuPowerService.totalWatts : 0;
        const watts = -BatteryService.signedChangeRate - gpu;
        if (!Model.add(fit, _cpu, brightness, watts, sampleDecay))
            return;
        dirty = true;
        revision++;
    }

    function save() {
        if (!dirty)
            return;
        dirty = false;
        stateFile.setText(JSON.stringify(fit));
    }

    FileView {
        id: statFile
        path: "/proc/stat"
        blockLoading: true
        watchChanges: false
        onLoaded: {
            root.readCpu(text());
            root.record();
        }
    }

    FileView {
        id: stateFile
        path: StandardPaths.writableLocation(StandardPaths.GenericStateLocation) + "/dms/screen_power.json"
        blockLoading: true
        blockWrites: true
        atomicWrites: true
        watchChanges: false
        onLoaded: {
            try {
                root.fit = Model.restore(JSON.parse(text()));
                root.revision++;
            } catch (e) {
                log.warn("Ignoring unreadable screen power state:", e);
            }
        }
        onLoadFailed: error => {}
    }

    Timer {
        interval: root.sampleIntervalMs
        running: root.sampling
        repeat: true
        onRunningChanged: {
            if (!running)
                return;
            root._cpu = -1;
            root._prevTotal = 0;
        }
        onTriggered: statFile.reload()
    }

    Timer {
        interval: root.saveIntervalMs
        running: root.dirty
        repeat: true
        onTriggered: root.save()
    }

    Component.onDestruction: save()
}
