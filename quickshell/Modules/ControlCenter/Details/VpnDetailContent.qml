pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Modals
import qs.Modals.Common
import qs.Modules.ControlCenter
import qs.Modules.ControlCenter.Widgets
import qs.Modules.Network
import qs.Services
import qs.DCommon.Widgets

Item {
    id: root

    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    property var parentPopout: null
    property string expandedUuid: ""
    property int listHeight: -1

    readonly property string title: I18n.tr("VPN", "virtual private network, widget and page title")
    readonly property bool fillsParent: listHeight <= 0
    readonly property var ovpnEntries: OvpnSecService.scriptAvailable ? OvpnSecService.files.map(f => ({
                uuid: "ovpn:" + f.name,
                ovpn: true,
                file: f
            })) : []
    readonly property var entries: DMSNetworkService.profiles.concat(ovpnEntries)
    readonly property bool hasProfiles: entries.length > 0
    readonly property var activeNames: (DMSNetworkService.connected ? DMSNetworkService.activeNames || [] : []).concat(OvpnSecService.connectedNames)
    readonly property bool anyActive: activeNames.length > 0

    Component.onCompleted: OvpnSecService.refresh()

    readonly property Item headerActions: Row {
        spacing: Theme.spacingS

        DButton {
            anchors.verticalCenter: parent.verticalCenter
            buttonHeight: Theme.buttonHeightXS
            iconName: VPNService.importing ? "sync" : "add"
            iconSize: Theme.iconSizeSmall
            text: I18n.tr("Import", "verb, button that imports a vpn profile file")
            variant: "tonal"
            enabled: !VPNService.importing
            onClicked: importBrowser.open()
        }

        CcSettingsButton {
            anchors.verticalCenter: parent.verticalCenter
            settingsTab: "network_vpn"
            parentPopout: root.parentPopout
        }
    }

    implicitHeight: fillsParent ? 0 : statusGroup.height + column.spacing + listHeight

    function closeHost() {
        if (parentPopout)
            parentPopout.close();
        else
            PopoutService.closeControlCenter();
    }

    function askCredentials(name, connectAfterSave) {
        credentialsLoader.active = true;
        credentialsLoader.item?.showFor(name, connectAfterSave);
    }

    function confirmDelete(profile) {
        deleteConfirmLoader.active = true;
        const confirm = deleteConfirmLoader.item;
        if (!confirm)
            return;
        confirm.showWithOptions({
            "title": I18n.tr("Delete VPN"),
            "message": I18n.tr("Delete \"%1\"?").arg(profile.name),
            "confirmText": I18n.tr("Delete"),
            "danger": true,
            "onConfirm": () => VPNService.deleteVpn(profile.uuid)
        });
    }

    VpnImportBrowser {
        id: importBrowser
        surface: true
        parentPopout: root.parentPopout
    }

    Loader {
        id: credentialsLoader
        active: false
        sourceComponent: OvpnCredentialsModal {}
    }

    Connections {
        target: OvpnSecService
        function onCredentialsRequested(name) {
            root.askCredentials(name, true);
        }
    }

    Loader {
        id: deleteConfirmLoader
        active: false
        sourceComponent: ConfirmModal {}
    }

    Column {
        id: column
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        spacing: CcMetrics.detailContentGap

        CcGroup {
            id: statusGroup

            CcListRow {
                iconName: "vpn_key"
                iconColor: root.anyActive ? Theme.primary : Theme.surfaceText
                title: {
                    if (!root.anyActive)
                        return I18n.tr("Active: None");
                    const names = root.activeNames;
                    if (names.length <= 1)
                        return I18n.tr("Active: %1", "vpn status line, %1 is the active connection name").arg(names[0] || "VPN");
                    return I18n.tr("Active: %1 +%2", "vpn status, %1 is a connection name, %2 counts the others").arg(names[0]).arg(names.length - 1);
                }

                DButton {
                    anchors.verticalCenter: parent.verticalCenter
                    visible: root.anyActive
                    buttonHeight: Theme.buttonHeightXS
                    iconName: "link_off"
                    iconSize: Theme.iconSizeSmall
                    text: I18n.tr("Disconnect", "verb, button or menu action for network, vpn or bluetooth")
                    backgroundColor: Theme.errorHover
                    textColor: Theme.error
                    enabled: !DMSNetworkService.isBusy
                    onClicked: {
                        if (DMSNetworkService.connected)
                            DMSNetworkService.disconnectAllActive();
                        OvpnSecService.disconnectAll();
                    }
                }
            }
        }

        Item {
            width: parent.width
            height: root.fillsParent ? Math.max(0, root.height - statusGroup.height - column.spacing) : root.listHeight

            CcEmptyState {
                anchors.centerIn: parent
                visible: !root.hasProfiles
                iconName: "vpn_key_off"
                title: I18n.tr("No VPN profiles")
                subtitle: DMSNetworkService.vpnAvailable ? I18n.tr("Add a profile in Settings", "VPN empty state hint, the button below opens Settings") : ""

                DButton {
                    visible: DMSNetworkService.vpnAvailable
                    anchors.horizontalCenter: parent.horizontalCenter
                    buttonHeight: Theme.buttonHeightXS
                    iconName: "settings"
                    iconSize: Theme.iconSizeSmall
                    text: I18n.tr("Settings")
                    variant: "tonal"
                    onClicked: {
                        root.closeHost();
                        PopoutService.openSettingsWithTab("network_vpn");
                    }
                }
            }

            DListView {
                id: vpnListView
                anchors.fill: parent
                visible: root.hasProfiles
                spacing: Theme.groupedListGap
                clip: true

                model: ScriptModel {
                    values: root.entries
                    objectProp: "uuid"
                }

                delegate: Loader {
                    id: entryLoader

                    required property var modelData
                    required property int index

                    readonly property real topRadius: index === 0 ? Theme.groupedListOuterRadius : Theme.groupedListInnerRadius
                    readonly property real bottomRadius: index === vpnListView.count - 1 ? Theme.groupedListOuterRadius : Theme.groupedListInnerRadius

                    width: vpnListView.width
                    height: item ? item.height : 0
                    sourceComponent: modelData.ovpn ? ovpnDelegate : profileDelegate

                    Component {
                        id: profileDelegate

                        VpnProfileDelegate {
                            width: entryLoader.width
                            profile: entryLoader.modelData
                            showsEditButton: NetworkService.connectionEditorSupported
                            onEditRequested: {
                                root.closeHost();
                                PopoutService.openConnectionEditor(entryLoader.modelData.uuid, entryLoader.modelData.name);
                            }
                            isExpanded: root.expandedUuid === entryLoader.modelData.uuid
                            topRadius: entryLoader.topRadius
                            bottomRadius: entryLoader.bottomRadius
                            onToggleExpand: {
                                if (root.expandedUuid === entryLoader.modelData.uuid) {
                                    root.expandedUuid = "";
                                    return;
                                }
                                root.expandedUuid = entryLoader.modelData.uuid;
                                VPNService.getConfig(entryLoader.modelData.uuid);
                            }
                            onDeleteRequested: root.confirmDelete(entryLoader.modelData)
                        }
                    }

                    Component {
                        id: ovpnDelegate

                        OvpnFileDelegate {
                            width: entryLoader.width
                            file: entryLoader.modelData.file
                            topRadius: entryLoader.topRadius
                            bottomRadius: entryLoader.bottomRadius
                            onCredentialsRequested: root.askCredentials(entryLoader.modelData.file.name, false)
                        }
                    }
                }
            }
        }
    }
}
