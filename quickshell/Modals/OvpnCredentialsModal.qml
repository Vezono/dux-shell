import QtQuick
import qs.Common
import qs.Modals.Common
import qs.Services
import qs.DCommon.Widgets

DModal {
    id: root

    layerNamespace: "dms:ovpn-credentials-modal"
    keepPopoutsOpen: true

    property string fileName: ""
    property bool connectAfterSave: true

    function showFor(name, connect) {
        fileName = name;
        connectAfterSave = connect;
        userField.text = "";
        passField.text = "";
        open();
    }

    function save() {
        if (userField.text === "" || passField.text === "")
            return;
        OvpnSecService.storeCredentials(fileName, userField.text, passField.text, connectAfterSave);
        passField.text = "";
        close();
    }

    shouldBeVisible: false
    allowStacking: true
    modalWidth: Math.min(Theme.dialogMaxWidth, screenWidth - Theme.spacingXL * 2)
    modalHeight: contentLoader.item ? Math.min(contentLoader.item.implicitHeight, screenHeight - Theme.spacingXL * 2) : 200
    enableShadow: true
    shouldHaveFocus: true
    onBackgroundClicked: close()
    onOpened: Qt.callLater(() => userField.forceActiveFocus())

    content: DDialog {
        id: dialog

        title: I18n.tr("Credentials")
        supportingText: root.fileName
        onAccepted: root.save()
        onRejected: root.close()

        Column {
            width: parent.width
            spacing: Theme.spacingM

            DTextField {
                id: userField
                width: parent.width
                outlined: true
                controlHeight: Theme.fieldHeightLarge
                labelText: I18n.tr("Username")
                leftIconName: "person"
                onAccepted: passField.forceActiveFocus()
            }

            DTextField {
                id: passField
                width: parent.width
                outlined: true
                controlHeight: Theme.fieldHeightLarge
                labelText: I18n.tr("Password")
                leftIconName: "lock"
                echoMode: TextInput.Password
                showPasswordToggle: true
                onAccepted: root.save()
            }
        }

        actions: [
            DButton {
                maximumWidth: dialog.actionWidth
                wrapText: true
                text: I18n.tr("Cancel")
                backgroundColor: "transparent"
                textColor: Theme.primary
                onClicked: root.close()
            },
            DButton {
                maximumWidth: dialog.actionWidth
                wrapText: true
                text: I18n.tr("Save")
                backgroundColor: Theme.primary
                enabled: userField.text !== "" && passField.text !== ""
                onClicked: root.save()
            }
        ]
    }
}
