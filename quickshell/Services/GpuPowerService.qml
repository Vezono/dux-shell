pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services

Singleton {
    id: root
    readonly property var log: Log.scoped("GpuPowerService")

    property int refCount: 0
    readonly property bool gpuPowerAvailable: DMSService.isConnected && DMSService.capabilities.includes("gpupower")
    readonly property bool pollingActive: gpuPowerAvailable && refCount > 0
    property bool isUpdating: false

    property bool available: false
    property var gpus: []
    readonly property real totalWatts: gpus.reduce((sum, gpu) => sum + gpu.watts, 0)

    function addRef() {
        refCount++;
        if (refCount === 1)
            updateAllStats();
    }

    function removeRef() {
        refCount = Math.max(0, refCount - 1);
        if (refCount === 0) {
            available = false;
            gpus = [];
        }
    }

    function updateAllStats() {
        if (!pollingActive || isUpdating)
            return;

        isUpdating = true;
        DMSService.sendRequest("gpupower.nvidia", null, response => {
            isUpdating = false;
            if (!response.result) {
                log.warn("gpupower.nvidia failed:", response.error || "empty result");
                return;
            }
            if (!pollingActive)
                return;
            available = response.result.available || false;
            gpus = response.result.gpus || [];
        });
    }

    Timer {
        interval: 3000
        running: root.pollingActive
        repeat: true
        triggeredOnStart: true
        onTriggered: root.updateAllStats()
    }
}
