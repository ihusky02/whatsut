import QtQuick 2.12
import Lomiri.Components 1.3
import Lomiri.Components.Popups 1.3

Page {
    id: chatListPage
    objectName: "chatListPage"

    property int chatsReqId: -1
    property int startChatReqId: -1
    property string searchQuery: ""

    ListModel {
        id: chatsModel
    }

    function refreshChats() {
        if (!WhatsutBridge.daemonConnected) return
        chatsReqId = WhatsutBridge.call("get_chats")
    }

    function formatTime(unixSec) {
        if (!unixSec || unixSec <= 0) return ""
        var d = new Date(unixSec * 1000)
        var now = new Date()
        var hh = ("0" + d.getHours()).slice(-2)
        var mm = ("0" + d.getMinutes()).slice(-2)
        if (d.toDateString() === now.toDateString()) {
            return hh + ":" + mm
        }
        var dd = ("0" + d.getDate()).slice(-2)
        var mo = ("0" + (d.getMonth() + 1)).slice(-2)
        return dd + "." + mo
    }

    header: PageHeader {
        id: header
        title: "WhatsUT"
        trailingActionBar.actions: [
            Action {
                iconName: "settings"
                text: i18n.tr("Ustawienia")
                onTriggered: pageStack.push(Qt.resolvedUrl("SettingsPage.qml"))
            },
            Action {
                iconName: "add"
                text: i18n.tr("Nowy czat")
                onTriggered: PopupUtils.open(newChatDialogComponent)
            },
            Action {
                iconName: "reload"
                text: i18n.tr("Synchronizuj kontakty i czaty")
                onTriggered: {
                    WhatsutBridge.call("sync_contacts")
                    chatListPage.refreshChats()
                }
            }
        ]
    }

    Connections {
        target: WhatsutBridge
        onRpcResult: {
            if (id === chatListPage.chatsReqId) {
                chatListPage.chatsReqId = -1
                chatsModel.clear()
                if (Array.isArray(result)) {
                    for (var i = 0; i < result.length; i++) {
                        chatsModel.append(result[i])
                    }
                }
            } else if (id === chatListPage.startChatReqId) {
                chatListPage.startChatReqId = -1
                if (result && result.jid) {
                    pageStack.push(Qt.resolvedUrl("ChatViewPage.qml"), {
                        "chatJid": result.jid,
                        "chatName": result.name || result.jid
                    })
                }
            }
        }
        onChatsUpdated: chatListPage.refreshChats()
        onNewMessage: chatListPage.refreshChats()
        onDaemonConnectedChanged: {
            if (WhatsutBridge.daemonConnected) {
                chatListPage.refreshChats()
            }
        }
    }

    Component.onCompleted: refreshChats()

    // Top network status bar (Wi-Fi / Mobile / Offline)
    Rectangle {
        id: statusStrip
        anchors {
            top: header.bottom
            left: parent.left
            right: parent.right
        }
        height: units.gu(3.2)
        color: root.networkBadgeColor()

        Label {
            anchors.centerIn: parent
            text: root.networkBadgeText()
            color: "#FFFFFF"
            fontSize: "x-small"
            font.bold: true
        }
    }

    TextField {
        id: searchField
        anchors {
            top: statusStrip.bottom
            left: parent.left
            right: parent.right
            margins: units.gu(1)
        }
        placeholderText: i18n.tr("Szukaj konwersacji...")
        onTextChanged: chatListPage.searchQuery = text.trim().toLowerCase()
        onAccepted: {
            searchField.focus = false
            Qt.inputMethod.hide()
        }
    }

    ListView {
        id: chatsListView
        anchors {
            top: searchField.bottom
            topMargin: units.gu(1)
            left: parent.left
            right: parent.right
            bottom: parent.bottom
        }
        clip: true
        model: chatsModel

        onDraggingChanged: {
            if (dragging && searchField.activeFocus) {
                searchField.focus = false
                Qt.inputMethod.hide()
            }
        }

        MouseArea {
            y: chatsListView.originY
            width: chatsListView.width
            height: Math.max(chatsListView.height, chatsListView.contentHeight)
            z: -1
            onClicked: {
                searchField.focus = false
                Qt.inputMethod.hide()
            }
        }

        delegate: ListItem {
            visible: {
                if (chatListPage.searchQuery.length === 0) return true
                var nm = (model.name || "").toLowerCase()
                var lm = (model.last_message || "").toLowerCase()
                return nm.indexOf(chatListPage.searchQuery) !== -1 || lm.indexOf(chatListPage.searchQuery) !== -1
            }
            height: visible ? layout.height + divider.height : 0

            onClicked: {
                searchField.focus = false
                Qt.inputMethod.hide()
                WhatsutBridge.call("mark_read", { "jid": model.jid })
                pageStack.push(Qt.resolvedUrl("ChatViewPage.qml"), {
                    "chatJid": model.jid,
                    "chatName": model.name
                })
            }

            ListItemLayout {
                id: layout
                title.text: model.name
                title.font.bold: model.unread_count > 0
                subtitle.text: model.last_message || i18n.tr("Brak wiadomości")
                subtitle.elide: Text.ElideRight

                // Avatar circle
                Rectangle {
                    SlotsLayout.position: SlotsLayout.Leading
                    width: units.gu(5.5)
                    height: units.gu(5.5)
                    radius: width / 2
                    color: root.waPrimary

                    Label {
                        anchors.centerIn: parent
                        text: (model.name && model.name.length > 0) ? model.name.charAt(0).toUpperCase() : "?"
                        color: "#FFFFFF"
                        font.bold: true
                        textSize: Label.Large
                    }
                }

                // Time + unread badge
                Column {
                    SlotsLayout.position: SlotsLayout.Trailing
                    spacing: units.gu(0.5)
                    anchors.verticalCenter: parent.verticalCenter

                    Label {
                        anchors.right: parent.right
                        text: chatListPage.formatTime(model.last_timestamp)
                        fontSize: "x-small"
                        color: model.unread_count > 0 ? root.waPrimary : theme.palette.normal.backgroundSecondaryText
                    }

                    Rectangle {
                        anchors.right: parent.right
                        visible: model.unread_count > 0
                        width: Math.max(units.gu(2.4), badgeLbl.implicitWidth + units.gu(1))
                        height: units.gu(2.4)
                        radius: height / 2
                        color: root.waAccent

                        Label {
                            id: badgeLbl
                            anchors.centerIn: parent
                            text: model.unread_count > 99 ? "99+" : String(model.unread_count)
                            color: "#FFFFFF"
                            fontSize: "x-small"
                            font.bold: true
                        }
                    }
                }
            }
        }
    }

    Label {
        anchors.centerIn: chatsListView
        visible: chatsModel.count === 0
        width: parent.width - units.gu(6)
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.WordWrap
        color: theme.palette.normal.backgroundSecondaryText
        text: i18n.tr("Brak konwersacji.\nDotknij '+' w prawym górnym rogu, aby rozpocząć nowy czat lub poczekaj na synchronizację wiadomości.")
    }

    Component {
        id: newChatDialogComponent
        Dialog {
            id: newChatDialog
            title: i18n.tr("Nowa konwersacja")
            text: i18n.tr("Podaj numer telefonu w formacie międzynarodowym bez znaku plus:")

            TextField {
                id: dlgPhone
                placeholderText: i18n.tr("np. 48500123456")
                inputMethodHints: Qt.ImhDigitsOnly
            }

            TextField {
                id: dlgName
                placeholderText: i18n.tr("Nazwa kontaktu (opcjonalnie)")
            }

            Button {
                text: i18n.tr("Otwórz czat")
                color: root.waPrimary
                enabled: dlgPhone.text.trim().length >= 7
                onClicked: {
                    chatListPage.startChatReqId = WhatsutBridge.call("start_chat", {
                        "phone": dlgPhone.text.trim(),
                        "name": dlgName.text.trim()
                    })
                    PopupUtils.close(newChatDialog)
                }
            }

            Button {
                text: i18n.tr("Anuluj")
                onClicked: PopupUtils.close(newChatDialog)
            }
        }
    }
}
