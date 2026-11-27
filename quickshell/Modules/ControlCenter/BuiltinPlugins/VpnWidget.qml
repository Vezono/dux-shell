import QtQuick
import qs.Common
import qs.Services
import qs.Modules.ControlCenter.Widgets
import qs.Modules.ControlCenter.Details
import qs.Modules.Plugins

PluginComponent {
    id: root

    readonly property bool vpnActivating: DMSNetworkService.vpnIsBusy || DMSNetworkService.activeState === "activating"
    readonly property bool vpnActivated: DMSNetworkService.connected && DMSNetworkService.activeState === "activated"

    readonly property var ovpnConnected: OvpnSecService.connectedNames
    readonly property bool ovpnConnecting: OvpnSecService.transitioning && ovpnConnected.length === 0
    readonly property var activeNames: (vpnActivated ? DMSNetworkService.activeNames || [] : []).concat(ovpnConnected)

    Component.onCompleted: OvpnSecService.refresh()

    ccWidgetIcon: "vpn_key"
    ccWidgetPrimaryText: I18n.tr("VPN", "virtual private network, widget and page title")
    ccWidgetSecondaryText: {
        if (vpnActivating || ovpnConnecting)
            return I18n.tr("Connecting...");
        if (activeNames.length === 0)
            return I18n.tr("Disconnected");
        const names = activeNames;
        if (names.length <= 1)
            return names[0] || I18n.tr("Connected");
        return names[0] + " +" + (names.length - 1);
    }
    ccWidgetIsActive: activeNames.length > 0

    onCcWidgetToggled: {
        if (ovpnConnected.length > 0)
            OvpnSecService.disconnectAll();
        if (ovpnConnected.length === 0 || vpnActivated)
            DMSNetworkService.toggleVpn();
    }

    ccDetailContent: Component {
        VpnDetailContent {}
    }
    ccExpandedContent: Component {
        CcTileActions {
            actions: DMSNetworkService.profiles.map(profile => ({
                        text: profile.name,
                        icon: "vpn_key",
                        toggle: true,
                        active: DMSNetworkService.vpnStateForUuid(profile.uuid) === "activated",
                        enabled: !DMSNetworkService.isVpnConnectingUuid(profile.uuid),
                        trigger: () => DMSNetworkService.toggle(profile.uuid)
                    })).concat(OvpnSecService.files.map(file => ({
                            text: file.name,
                            icon: "vpn_key",
                            toggle: true,
                            active: OvpnSecService.stateOf(file.name) === "connected",
                            enabled: OvpnSecService.stateOf(file.name) !== "connecting",
                            trigger: () => OvpnSecService.stateOf(file.name) === "idle" ? OvpnSecService.connect(file.name) : OvpnSecService.disconnect(file.name)
                        })))
        }
    }
}
