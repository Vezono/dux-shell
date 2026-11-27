pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services

Singleton {
    id: root
    readonly property var log: Log.scoped("DeadKeyService")

    readonly property bool available: DMSService.isConnected && DMSService.capabilities.includes("deadkeys")
    readonly property bool wanted: available && SettingsData.osdDeadKeyEnabled

    readonly property var state: DMSService.deadKeyState
    readonly property bool active: state.active === true
    readonly property int revision: state.revision ?? 0
    readonly property string result: state.result ?? ""
    readonly property var sequence: state.sequence ?? []
    readonly property var candidates: state.candidates ?? []

    readonly property int layoutIndex: KeyboardLayoutService.layoutNames.indexOf(KeyboardLayoutService.currentLayout)

    // The core only decodes keys while this is on, so a shell that goes away or reconnects re-asserts it.
    onWantedChanged: sync()
    onLayoutIndexChanged: syncLayout()
    Component.onCompleted: sync()

    function sync() {
        if (!available)
            return;
        DMSService.sendRequest("deadkeys.setEnabled", {
            "enabled": wanted,
            "locale": Qt.locale().name + ".UTF-8"
        }, response => {
            if (response.error) {
                log.warn("deadkeys.setEnabled failed:", response.error);
                return;
            }
            syncLayout();
        });
    }

    // The core follows layout shortcuts itself and only needs the compositor's answer for the starting layout.
    function syncLayout() {
        if (!wanted || layoutIndex < 0)
            return;
        DMSService.sendRequest("deadkeys.setLayout", {
            "index": layoutIndex
        }, response => {
            if (response.error)
                log.warn("deadkeys.setLayout failed:", response.error);
        });
    }
}
