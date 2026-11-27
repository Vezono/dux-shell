import QtQuick
import qs.Common
import qs.Modules.ControlCenter
import qs.Modules.ControlCenter.Widgets
import qs.Services
import qs.DCommon.Widgets

CcListRow {
    id: root

    required property var file
    readonly property string vpnState: OvpnSecService.stateOf(file.name)
    readonly property bool isActive: vpnState === "connected"
    readonly property bool isConnecting: vpnState === "connecting"

    signal credentialsRequested

    iconName: isConnecting ? "" : (isActive ? "vpn_lock" : "vpn_key_off")
    active: isActive
    title: file.name
    subtitle: isConnecting ? I18n.tr("Connecting...") : (isActive ? I18n.tr("Connected") : "OpenVPN")
    subtitleColor: isConnecting ? Theme.warning : Theme.surfaceVariantText
    clickable: true
    onClicked: vpnState === "idle" ? OvpnSecService.connect(file.name) : OvpnSecService.disconnect(file.name)

    leading: DSpinner {
        size: Theme.iconSizeMedium
        strokeWidth: CcMetrics.spinnerStroke
        color: Theme.warning
        visible: root.isConnecting
        running: visible
    }

    DActionButton {
        anchors.verticalCenter: parent.verticalCenter
        visible: root.vpnState === "idle"
        buttonSize: Theme.buttonHeightXS
        iconSize: Theme.iconSizeMedium
        iconName: "key"
        Accessible.name: I18n.tr("Credentials")
        iconColor: Theme.surfaceText
        onClicked: root.credentialsRequested()
    }

    DActionButton {
        anchors.verticalCenter: parent.verticalCenter
        visible: root.vpnState !== "idle"
        buttonSize: Theme.buttonHeightXS
        iconSize: Theme.iconSizeMedium
        iconName: "link_off"
        Accessible.name: I18n.tr("Disconnect")
        iconColor: root.contentColor
        onClicked: OvpnSecService.disconnect(root.file.name)
    }
}
