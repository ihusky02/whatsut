import QtQuick 2.12
import Lomiri.Components 1.3
import Lomiri.Components.Popups 1.3

Page {
    id: chatListPage
    objectName: "chatListPage"

    property int chatsReqId: -1
    property int startChatReqId: -1
    property string searchQuery: ""
    property bool showArchived: false
    property int archivedCount: 0
    property int archivedUnreadCount: 0
    property var actionTargetChat: null
    property string deleteTargetJid: ""
    property string deleteTargetName: ""

    ListModel {
        id: chatsModel
    }

    function refreshChats() {
        if (!WhatsutBridge.daemonConnected) return
        chatsReqId = WhatsutBridge.call("get_chats")
    }

    function singleLinePreview(text) {
        if (!text) return i18n.tr("Brak wiadomości")
        var flat = String(text).replace(/[\r\n]+/g, " ").trim()
        return flat.length > 0 ? flat : i18n.tr("Brak wiadomości")
    }

    function openChatActions(chatObj) {
        searchField.focus = false
        Qt.inputMethod.hide()
        actionTargetChat = chatObj
        PopupUtils.open(chatActionsDialogComponent)
    }

    function confirmDeleteChat(jid, name) {
        searchField.focus = false
        Qt.inputMethod.hide()
        deleteTargetJid = jid || ""
        deleteTargetName = name || jid || ""
        PopupUtils.open(deleteChatConfirmComponent)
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
                var archCnt = 0
                var archUnread = 0
                if (Array.isArray(result)) {
                    for (var i = 0; i < result.length; i++) {
                        var item = result[i]
                        var isArchived = !!item.archived
                        var isMuted = !!item.muted
                        var isPinned = !!item.pinned
                        var unread = item.unread_count || 0
                        if (isArchived) {
                            archCnt++
                            if (!isMuted && unread > 0) {
                                archUnread += unread
                            }
                        }
                        chatsModel.append({
                            "jid": item.jid || "",
                            "name": item.name || "",
                            "last_message": item.last_message || "",
                            "last_timestamp": item.last_timestamp || 0,
                            "unread_count": unread,
                            "archived": isArchived,
                            "muted": isMuted,
                            "pinned": isPinned
                        })
                    }
                }
                chatListPage.archivedCount = archCnt
                chatListPage.archivedUnreadCount = archUnread
                if (chatListPage.showArchived && archCnt === 0) {
                    chatListPage.showArchived = false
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

    Column {
        id: archiveTopCol
        anchors {
            top: searchField.bottom
            topMargin: units.gu(0.6)
            left: parent.left
            right: parent.right
        }

        // Entry row to open archived chats
        ListItem {
            visible: !chatListPage.showArchived && chatListPage.archivedCount > 0 && chatListPage.searchQuery.length === 0
            height: visible ? archiveEntryLayout.height + divider.height : 0
            onClicked: {
                searchField.focus = false
                Qt.inputMethod.hide()
                chatListPage.showArchived = true
            }

            ListItemLayout {
                id: archiveEntryLayout
                title.text: "📦 " + i18n.tr("Zarchiwizowane") + " (" + chatListPage.archivedCount + ")"
                title.font.bold: true

                Row {
                    SlotsLayout.position: SlotsLayout.Trailing
                    spacing: units.gu(1)
                    anchors.verticalCenter: parent.verticalCenter

                    Rectangle {
                        visible: chatListPage.archivedUnreadCount > 0
                        anchors.verticalCenter: parent.verticalCenter
                        width: Math.max(units.gu(2.4), archBadgeLbl.implicitWidth + units.gu(1))
                        height: units.gu(2.4)
                        radius: height / 2
                        color: "#90A4AE"

                        Label {
                            id: archBadgeLbl
                            anchors.centerIn: parent
                            text: chatListPage.archivedUnreadCount > 99 ? "99+" : String(chatListPage.archivedUnreadCount)
                            color: "#FFFFFF"
                            fontSize: "x-small"
                            font.bold: true
                        }
                    }

                    Icon {
                        anchors.verticalCenter: parent.verticalCenter
                        width: units.gu(2)
                        height: units.gu(2)
                        name: "next"
                        color: theme.palette.normal.backgroundSecondaryText
                    }
                }
            }
        }

        // Back bar while viewing archived chats
        ListItem {
            visible: chatListPage.showArchived
            height: visible ? archiveBackLayout.height + divider.height : 0
            color: Qt.rgba(0.03, 0.37, 0.33, 0.14)
            onClicked: chatListPage.showArchived = false

            ListItemLayout {
                id: archiveBackLayout
                title.text: "← " + i18n.tr("Zarchiwizowane") + " (" + chatListPage.archivedCount + ")"
                title.font.bold: true
                subtitle.text: i18n.tr("Dotknij, aby wrócić do głównej listy")
                subtitle.maximumLineCount: 1
                subtitle.elide: Text.ElideRight
            }
        }
    }

    ListView {
        id: chatsListView
        anchors {
            top: archiveTopCol.bottom
            topMargin: units.gu(0.4)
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
                if (chatListPage.searchQuery.length > 0) {
                    var nm = (model.name || "").toLowerCase()
                    var lm = (model.last_message || "").toLowerCase()
                    return nm.indexOf(chatListPage.searchQuery) !== -1 || lm.indexOf(chatListPage.searchQuery) !== -1
                }
                return (model.archived === true) === chatListPage.showArchived
            }
            height: visible ? layout.height + divider.height : 0
            color: model.pinned ? Qt.rgba(0.15, 0.83, 0.40, 0.09) : "transparent"

            leadingActions: ListItemActions {
                actions: [
                    Action {
                        iconName: "delete"
                        text: i18n.tr("Usuń")
                        onTriggered: chatListPage.confirmDeleteChat(model.jid, model.name)
                    }
                ]
            }

            trailingActions: ListItemActions {
                actions: [
                    Action {
                        iconName: model.pinned ? "non-starred" : "starred"
                        text: model.pinned ? i18n.tr("Odepnij") : i18n.tr("Przypnij")
                        onTriggered: WhatsutBridge.call("pin_chat", { "jid": model.jid, "pinned": !model.pinned })
                    },
                    Action {
                        iconName: model.muted ? "audio-volume-high" : "audio-volume-muted"
                        text: model.muted ? i18n.tr("Odcisz") : i18n.tr("Wycisz")
                        onTriggered: WhatsutBridge.call("mute_chat", { "jid": model.jid, "muted": !model.muted })
                    },
                    Action {
                        iconName: model.archived ? "undo" : "save"
                        text: model.archived ? i18n.tr("Przywróć") : i18n.tr("Archiwizuj")
                        onTriggered: WhatsutBridge.call("archive_chat", { "jid": model.jid, "archived": !model.archived })
                    },
                    Action {
                        visible: model.unread_count > 0
                        iconName: "tick"
                        text: i18n.tr("Przeczytane")
                        onTriggered: WhatsutBridge.call("mark_read", { "jid": model.jid })
                    }
                ]
            }

            onClicked: {
                searchField.focus = false
                Qt.inputMethod.hide()
                WhatsutBridge.call("mark_read", { "jid": model.jid })
                pageStack.push(Qt.resolvedUrl("ChatViewPage.qml"), {
                    "chatJid": model.jid,
                    "chatName": model.name
                })
            }

            onPressAndHold: {
                chatListPage.openChatActions({
                    "jid": model.jid,
                    "name": model.name,
                    "pinned": !!model.pinned,
                    "muted": !!model.muted,
                    "archived": !!model.archived,
                    "unread_count": model.unread_count || 0
                })
            }

            ListItemLayout {
                id: layout
                title.text: (model.pinned ? "📌 " : "") + (model.name || "") + (model.muted ? " 🔇" : "")
                title.font.bold: model.unread_count > 0
                title.maximumLineCount: 1
                title.elide: Text.ElideRight
                subtitle.text: chatListPage.singleLinePreview(model.last_message)
                subtitle.maximumLineCount: 1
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

                // Time + archive tag + unread badge
                Column {
                    SlotsLayout.position: SlotsLayout.Trailing
                    spacing: units.gu(0.5)
                    anchors.verticalCenter: parent.verticalCenter

                    Label {
                        anchors.right: parent.right
                        text: chatListPage.formatTime(model.last_timestamp)
                        fontSize: "x-small"
                        color: (model.unread_count > 0 && !model.muted) ? root.waPrimary : theme.palette.normal.backgroundSecondaryText
                    }

                    Row {
                        anchors.right: parent.right
                        spacing: units.gu(0.5)

                        Rectangle {
                            visible: chatListPage.searchQuery.length > 0 && model.archived === true
                            anchors.verticalCenter: parent.verticalCenter
                            width: archTagLbl.implicitWidth + units.gu(1)
                            height: units.gu(2.2)
                            radius: units.gu(0.5)
                            color: "#607D8B"

                            Label {
                                id: archTagLbl
                                anchors.centerIn: parent
                                text: i18n.tr("Archiwum")
                                color: "#FFFFFF"
                                fontSize: "xx-small"
                            }
                        }

                        Rectangle {
                            visible: model.unread_count > 0
                            anchors.verticalCenter: parent.verticalCenter
                            width: Math.max(units.gu(2.4), badgeLbl.implicitWidth + units.gu(1))
                            height: units.gu(2.4)
                            radius: height / 2
                            color: model.muted ? "#90A4AE" : root.waAccent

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
        id: chatActionsDialogComponent
        Dialog {
            id: chatActionsDialog
            title: chatListPage.actionTargetChat ? (chatListPage.actionTargetChat.name || chatListPage.actionTargetChat.jid) : ""

            Button {
                text: (chatListPage.actionTargetChat && chatListPage.actionTargetChat.pinned)
                    ? "📌 " + i18n.tr("Odepnij konwersację")
                    : "📌 " + i18n.tr("Przypnij na górze")
                onClicked: {
                    if (chatListPage.actionTargetChat) {
                        WhatsutBridge.call("pin_chat", {
                            "jid": chatListPage.actionTargetChat.jid,
                            "pinned": !chatListPage.actionTargetChat.pinned
                        })
                    }
                    PopupUtils.close(chatActionsDialog)
                }
            }

            Button {
                text: (chatListPage.actionTargetChat && chatListPage.actionTargetChat.muted)
                    ? "🔔 " + i18n.tr("Odcisz powiadomienia")
                    : "🔇 " + i18n.tr("Wycisz powiadomienia")
                onClicked: {
                    if (chatListPage.actionTargetChat) {
                        WhatsutBridge.call("mute_chat", {
                            "jid": chatListPage.actionTargetChat.jid,
                            "muted": !chatListPage.actionTargetChat.muted
                        })
                    }
                    PopupUtils.close(chatActionsDialog)
                }
            }

            Button {
                text: (chatListPage.actionTargetChat && chatListPage.actionTargetChat.archived)
                    ? "📤 " + i18n.tr("Przywróć z archiwum")
                    : "📦 " + i18n.tr("Archiwizuj")
                onClicked: {
                    if (chatListPage.actionTargetChat) {
                        WhatsutBridge.call("archive_chat", {
                            "jid": chatListPage.actionTargetChat.jid,
                            "archived": !chatListPage.actionTargetChat.archived
                        })
                    }
                    PopupUtils.close(chatActionsDialog)
                }
            }

            Button {
                visible: chatListPage.actionTargetChat && chatListPage.actionTargetChat.unread_count > 0
                text: "✓ " + i18n.tr("Oznacz jako przeczytane")
                onClicked: {
                    if (chatListPage.actionTargetChat) {
                        WhatsutBridge.call("mark_read", { "jid": chatListPage.actionTargetChat.jid })
                    }
                    PopupUtils.close(chatActionsDialog)
                }
            }

            Button {
                color: "#C62828"
                text: "🗑 " + i18n.tr("Usuń konwersację")
                onClicked: {
                    var target = chatListPage.actionTargetChat
                    PopupUtils.close(chatActionsDialog)
                    if (target) {
                        chatListPage.confirmDeleteChat(target.jid, target.name)
                    }
                }
            }

            Button {
                text: i18n.tr("Anuluj")
                onClicked: PopupUtils.close(chatActionsDialog)
            }
        }
    }

    Component {
        id: deleteChatConfirmComponent
        Dialog {
            id: deleteChatDialog
            title: i18n.tr("Usunąć konwersację?")
            text: i18n.tr("Usunąć lokalną historię rozmowy „%1” (wiadomości, reakcje i pobrane załączniki)?").arg(chatListPage.deleteTargetName)

            Button {
                color: "#C62828"
                text: i18n.tr("Usuń")
                onClicked: {
                    if (chatListPage.deleteTargetJid.length > 0) {
                        WhatsutBridge.call("delete_chat", { "jid": chatListPage.deleteTargetJid })
                    }
                    PopupUtils.close(deleteChatDialog)
                }
            }

            Button {
                text: i18n.tr("Anuluj")
                onClicked: PopupUtils.close(deleteChatDialog)
            }
        }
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
