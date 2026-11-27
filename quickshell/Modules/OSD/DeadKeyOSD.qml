pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

DOSD {
    id: root

    readonly property int holdInterval: 3600000
    readonly property int resultInterval: Theme.mediumDuration * 3
    readonly property real horizontalPadding: Theme.spacingL
    readonly property real cellWidth: Theme.fontSizeXLarge * 3
    readonly property real sequenceWidth: Math.max(Theme.osdHeight - horizontalPadding, DeadKeyService.sequence.length * Theme.fontSizeXLarge * 1.6)
    readonly property real availableWidth: screenWidth - Theme.spacingM * 2
    readonly property int visibleCandidates: Math.max(0, Math.min(DeadKeyService.candidates.length, Math.floor((availableWidth - horizontalPadding * 2 - sequenceWidth - Theme.spacingM) / (cellWidth + Theme.spacingXS))))
    readonly property bool showingResult: !DeadKeyService.active && DeadKeyService.result !== ""
    readonly property int revision: DeadKeyService.revision
    property bool armed: false

    osdKind: "deadKey"
    enableMouseInteraction: false
    osdHeight: Theme.osdHeight
    osdWidth: showingResult ? Theme.osdHeight : Math.max(Theme.osdHeight, horizontalPadding * 2 + sequenceWidth + (visibleCandidates > 0 ? Theme.spacingM + visibleCandidates * (cellWidth + Theme.spacingXS) : 0))

    // A stale state delivered while this is being created must not flash an OSD.
    Component.onCompleted: armed = true

    onRevisionChanged: {
        if (!armed)
            return;
        if (DeadKeyService.active) {
            autoHideInterval = holdInterval;
            show();
            resetHideTimer();
            return;
        }
        if (showingResult) {
            autoHideInterval = resultInterval;
            show();
            resetHideTimer();
            return;
        }
        hide();
    }

    content: Item {
        anchors.fill: parent

        RowLayout {
            visible: !root.showingResult
            anchors {
                fill: parent
                leftMargin: root.horizontalPadding
                rightMargin: root.horizontalPadding
            }
            spacing: Theme.spacingM

            Row {
                Layout.alignment: Qt.AlignVCenter
                spacing: Theme.spacingXS

                Repeater {
                    model: DeadKeyService.sequence

                    StyledText {
                        required property var modelData

                        text: modelData.glyph
                        font.pixelSize: Theme.fontSizeXLarge * 1.6
                        font.weight: Theme.fontWeightMedium
                        color: Theme.primary
                    }
                }
            }

            Row {
                Layout.alignment: Qt.AlignVCenter
                spacing: Theme.spacingXS

                Repeater {
                    model: DeadKeyService.candidates.slice(0, root.visibleCandidates)

                    Row {
                        id: chip

                        required property var modelData

                        width: root.cellWidth
                        spacing: Theme.spacingXS

                        StyledText {
                            anchors.baseline: result.baseline
                            text: chip.modelData.key
                            font.pixelSize: Theme.fontSizeSmall
                            color: Theme.surfaceVariantText
                        }

                        StyledText {
                            id: result

                            text: chip.modelData.result + (chip.modelData.upper ?? "")
                            font.pixelSize: Theme.fontSizeXLarge
                            font.weight: Theme.fontWeightMedium
                            color: Theme.surfaceText
                        }
                    }
                }
            }
        }

        StyledText {
            visible: root.showingResult
            anchors.centerIn: parent
            text: DeadKeyService.result
            font.pixelSize: Theme.fontSizeXLarge * 1.6
            font.weight: Theme.fontWeightMedium
            color: Theme.primary
        }
    }
}
