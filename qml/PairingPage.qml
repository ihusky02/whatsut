import QtQuick 2.12
import Lomiri.Components 1.3

Page {
    id: pairingPage
    objectName: "pairingPage"

    property string pairingCode: ""
    property string errorText: ""
    property bool busy: false
    property bool copied: false
    property int pendingReqId: -1

    header: PageHeader {
        id: header
        title: i18n.tr("WhatsUT — Parowanie")
        trailingActionBar.actions: [
            Action {
                iconName: "settings"
                text: i18n.tr("Ustawienia")
                onTriggered: pageStack.push(Qt.resolvedUrl("SettingsPage.qml"))
            }
        ]
    }

    Connections {
        target: WhatsutBridge
        onRpcResult: {
            if (id === pairingPage.pendingReqId) {
                pairingPage.busy = false
                pairingPage.pendingReqId = -1
                if (result && result.code) {
                    pairingPage.pairingCode = result.code
                    pairingPage.errorText = ""
                    pairingPage.copied = false
                }
            }
        }
        onRpcError: {
            if (id === pairingPage.pendingReqId) {
                pairingPage.busy = false
                pairingPage.pendingReqId = -1
                pairingPage.errorText = message
            }
        }
        onPairingError: {
            pairingPage.busy = false
            pairingPage.errorText = i18n.tr("Błąd parowania: ") + message
        }
    }

    Flickable {
        id: pairingFlickable
        anchors {
            top: header.bottom
            left: parent.left
            right: parent.right
            bottom: parent.bottom
        }
        contentHeight: contentCol.height + units.gu(6)
        clip: true

        function ensurePhoneInputVisible() {
            if (height <= 0) return
            var maxY = Math.max(0, contentHeight - height)
            if (contentY > maxY) {
                contentY = maxY
            }
            if (!phoneInput.activeFocus) return
            var targetBottom = contentCol.y + requestCodeBtn.y + requestCodeBtn.height + units.gu(2)
            var neededY = Math.min(maxY, Math.max(0, targetBottom - height))
            if (contentY < neededY) {
                contentY = neededY
            }
        }

        onHeightChanged: ensurePhoneInputVisible()
        onDraggingChanged: {
            if (dragging && phoneInput.activeFocus) {
                phoneInput.focus = false
                Qt.inputMethod.hide()
            }
        }

        Column {
            id: contentCol
            anchors {
                top: parent.top
                left: parent.left
                right: parent.right
                margins: units.gu(2.5)
            }
            spacing: units.gu(2)

            Rectangle {
                width: parent.width
                height: units.gu(4)
                radius: units.gu(0.8)
                color: root.networkBadgeColor()

                Label {
                    anchors.centerIn: parent
                    text: root.networkBadgeText()
                    color: "#FFFFFF"
                    fontSize: "small"
                    font.bold: true
                }
            }

            Image {
                anchors.horizontalCenter: parent.horizontalCenter
                source: "qrc:/assets/logo.svg"
                width: units.gu(10)
                height: units.gu(10)
                sourceSize.width: 256
                sourceSize.height: 256
            }

            Label {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                text: i18n.tr("Połącz jako urządzenie towarzyszące")
                textSize: Label.Large
                font.bold: true
                wrapMode: Text.WordWrap
            }

            Label {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                text: i18n.tr("Wpisz swój numer telefonu w formacie międzynarodowym bez znaku plus (np. 48500123456), aby wygenerować 8-znakowy kod parowania — bez skanowania kodu QR.")
                wrapMode: Text.WordWrap
                color: theme.palette.normal.backgroundSecondaryText
            }

            TextField {
                id: phoneInput
                width: parent.width
                placeholderText: i18n.tr("np. 48500123456")
                inputMethodHints: Qt.ImhDigitsOnly
                enabled: !pairingPage.busy && WhatsutBridge.daemonConnected
                onAccepted: requestCodeBtn.clicked()
                onActiveFocusChanged: {
                    if (activeFocus) pairingFlickable.ensurePhoneInputVisible()
                }
            }

            Button {
                id: requestCodeBtn
                width: parent.width
                color: root.waPrimary
                text: pairingPage.busy ? i18n.tr("Generowanie kodu...") : i18n.tr("Wygeneruj 8-znakowy kod")
                enabled: !pairingPage.busy && WhatsutBridge.daemonConnected && phoneInput.text.trim().length >= 7
                onClicked: {
                    pairingPage.busy = true
                    pairingPage.errorText = ""
                    pairingPage.pairingCode = ""
                    pairingPage.pendingReqId = WhatsutBridge.call("request_pairing_code", {
                        "phone": phoneInput.text.trim()
                    })
                }
            }

            ActivityIndicator {
                anchors.horizontalCenter: parent.horizontalCenter
                running: pairingPage.busy
                visible: pairingPage.busy
            }

            Label {
                width: parent.width
                visible: pairingPage.errorText.length > 0
                text: pairingPage.errorText
                color: "#C62828"
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignHCenter
            }

            Rectangle {
                width: parent.width
                visible: pairingPage.pairingCode.length > 0
                height: codeCol.height + units.gu(3)
                radius: units.gu(1.2)
                color: "#E8F5E9"
                border.color: root.waPrimary
                border.width: units.dp(1.5)

                Column {
                    id: codeCol
                    anchors {
                        left: parent.left
                        right: parent.right
                        verticalCenter: parent.verticalCenter
                        margins: units.gu(1.5)
                    }
                    spacing: units.gu(1.2)

                    Label {
                        width: parent.width
                        horizontalAlignment: Text.AlignHCenter
                        text: i18n.tr("Twój kod parowania:")
                        fontSize: "small"
                        color: root.waPrimary
                    }

                    Label {
                        width: parent.width
                        horizontalAlignment: Text.AlignHCenter
                        text: pairingPage.pairingCode
                        font.pixelSize: units.gu(3.6)
                        font.bold: true
                        font.letterSpacing: units.dp(3)
                        color: root.waPrimary
                    }

                    Button {
                        width: parent.width
                        color: root.waAccent
                        text: pairingPage.copied ? i18n.tr("Skopiowano do schowka ✓") : i18n.tr("Kopiuj do schowka")
                        onClicked: {
                            WhatsutBridge.copyToClipboard(pairingPage.pairingCode)
                            pairingPage.copied = true
                        }
                    }

                    Label {
                        width: parent.width
                        horizontalAlignment: Text.AlignHCenter
                        wrapMode: Text.WordWrap
                        fontSize: "small"
                        color: "#333333"
                        text: i18n.tr("W głównej aplikacji WhatsApp (na komputerze lub w Waydroid) otwórz: Połączone urządzenia → Połącz urządzenie → Połącz za pomocą numeru telefonu i wpisz powyższy kod.\n\nWażne (Waydroid na tym samym telefonie): po wpisaniu kodu od razu przełącz się z powrotem na WhatsUT (lub wcześniej włącz „Prevent app suspension” w UT Tweak Tool), aby system nie uśpił WhatsUT podczas wymiany kluczy!")
                    }
                }
            }

            Rectangle {
                width: parent.width
                height: hintLabel.height + units.gu(2.4)
                radius: units.gu(0.8)
                color: "#F5F5F5"

                Label {
                    id: hintLabel
                    anchors {
                        left: parent.left
                        right: parent.right
                        verticalCenter: parent.verticalCenter
                        margins: units.gu(1.2)
                    }
                    wrapMode: Text.WordWrap
                    fontSize: "small"
                    color: "#555555"
                    text: i18n.tr("Nowy numer SIM? Jednorazowo aktywuj konto przez oficjalny WhatsApp.apk w Waydroid, sparuj WhatsUT kodem powyżej, a następnie możesz wyłączyć Waydroid.")
                }
            }
        }
    }
}
