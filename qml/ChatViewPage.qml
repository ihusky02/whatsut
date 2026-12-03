import QtQuick 2.12
import Lomiri.Components 1.3
import Lomiri.Components.Popups 1.3
import Lomiri.Content 1.3

Page {
    id: chatViewPage
    objectName: "chatViewPage"

    property string chatJid: ""
    property string chatName: ""
    property int loadReqId: -1
    property int olderReqId: -1
    property int presenceReqId: -1
    property int callReqId: -1
    property int messageLimit: 100
    property bool keepScrollOnReload: false
    property string historyHint: ""
    property string pendingMediaType: "image"
    property var activeTransfer: null
    property string reactionTargetMsgId: ""

    // Contact live presence state
    property bool contactOnline: false
    property double contactLastSeen: 0
    property string contactChatState: ""
    property bool contactPresenceKnown: false
    readonly property bool isGroupChat: chatJid.indexOf("@g.us") !== -1

    function requestPresence() {
        if (!chatJid || isGroupChat || !WhatsutBridge.daemonConnected) return
        presenceReqId = WhatsutBridge.call("subscribe_presence", { "jid": chatJid })
    }

    function applyPresence(p) {
        if (!p || (p.jid && p.jid !== chatViewPage.chatJid)) return
        contactOnline = !!p.online
        contactLastSeen = p.last_seen || 0
        contactChatState = p.chat_state || ""
        contactPresenceKnown = !!p.known || contactOnline || contactLastSeen > 0 || contactChatState.length > 0
    }

    function formatLastSeen(unixSec) {
        if (!unixSec || unixSec <= 0) return ""
        var d = new Date(unixSec * 1000)
        var now = new Date()
        var hh = ("0" + d.getHours()).slice(-2)
        var mm = ("0" + d.getMinutes()).slice(-2)
        if (d.toDateString() === now.toDateString()) {
            return root.tr("ostatnio aktywny dziś o %1").arg(hh + ":" + mm)
        }
        var yesterday = new Date(now.getTime() - 86400000)
        if (d.toDateString() === yesterday.toDateString()) {
            return root.tr("ostatnio aktywny wczoraj o %1").arg(hh + ":" + mm)
        }
        var dd = ("0" + d.getDate()).slice(-2)
        var mo = ("0" + (d.getMonth() + 1)).slice(-2)
        return root.tr("ostatnio aktywny %1 o %2").arg(dd + "." + mo).arg(hh + ":" + mm)
    }

    function presenceSubtitleText() {
        if (!WhatsutBridge.daemonConnected || !WhatsutBridge.waConnected) {
            return root.networkBadgeText()
        }
        if (!isGroupChat && contactPresenceKnown) {
            if (contactChatState === "composing") return root.tr("pisze...")
            if (contactChatState === "recording") return root.tr("nagrywa audio...")
            if (contactOnline) return root.tr("aktywny teraz")
            if (contactLastSeen > 0) return formatLastSeen(contactLastSeen)
        }
        return root.networkBadgeText()
    }

    function applyReceiptUpdate(receipt) {
        if (!receipt || receipt.chat_jid !== chatViewPage.chatJid) return
        var ids = receipt.message_ids
        var status = receipt.status || ""
        if (!Array.isArray(ids) || ids.length === 0 || status.length === 0) return
        var idSet = {}
        for (var k = 0; k < ids.length; k++) {
            idSet[ids[k]] = true
        }
        for (var i = 0; i < messagesModel.count; i++) {
            var cur = messagesModel.get(i)
            if (idSet[cur.id]) {
                messagesModel.setProperty(i, "receipt_status", status)
            }
        }
    }

    function applyReactionUpdate(reaction) {
        if (!reaction || (reaction.chat_jid && reaction.chat_jid !== chatViewPage.chatJid)) return
        var mid = reaction.message_id || ""
        if (mid.length === 0) return
        var rxText = reaction.reactions || ""
        for (var i = 0; i < messagesModel.count; i++) {
            var cur = messagesModel.get(i)
            if (cur.id === mid) {
                messagesModel.setProperty(i, "reactions", rxText)
                return
            }
        }
    }

    function openReactionPicker(msgId) {
        if (!msgId || msgId.indexOf("local-") === 0) return
        reactionTargetMsgId = msgId
        msgInput.focus = false
        Qt.inputMethod.hide()
        PopupUtils.open(reactionPickerComponent)
    }

    ListModel {
        id: messagesModel
    }

    function loadMessages(scrollToBottom) {
        if (!chatJid || !WhatsutBridge.daemonConnected) return
        keepScrollOnReload = (scrollToBottom === false)
        loadReqId = WhatsutBridge.call("get_messages", {
            "jid": chatJid,
            "limit": messageLimit,
            "offset": 0
        })
    }

    function requestOlderHistory() {
        if (!chatJid || !WhatsutBridge.daemonConnected) return
        messageLimit = Math.min(messageLimit + 100, 500)
        historyHint = root.tr("Pobieranie starszych wiadomości z telefonu głównego...")
        olderReqId = WhatsutBridge.call("request_older_history", {
            "jid": chatJid,
            "count": 50
        })
        loadMessages(false)
    }

    function upsertMessage(msg) {
        if (!msg || msg.chat_jid !== chatViewPage.chatJid) return

        // Update existing bubble in-place (by id or old_id) so ListView NEVER jumps to top
        var oldId = msg.old_id || ""
        for (var i = 0; i < messagesModel.count; i++) {
            var curId = messagesModel.get(i).id
            if (curId === msg.id || (oldId !== "" && curId === oldId)) {
                messagesModel.set(i, msg)
                return
            }
        }

        // Brand-new message: append and auto-scroll only if mine or user is near bottom
        var distFromBottom = msgListView.contentHeight - (msgListView.contentY + msgListView.height)
        var shouldScroll = (msg.from_me === true) || msgListView.atYEnd || distFromBottom < units.gu(15)
        messagesModel.append(msg)
        if (shouldScroll) {
            Qt.callLater(function() {
                msgListView.positionViewAtEnd()
            })
        }
    }

    function mergeMessages(result, scrollToBottom) {
        if (!Array.isArray(result)) return

        // First load on opening chat
        if (messagesModel.count === 0) {
            for (var i = 0; i < result.length; i++) {
                messagesModel.append(result[i])
            }
            Qt.callLater(function() {
                msgListView.positionViewAtEnd()
            })
            return
        }

        var savedY = msgListView.contentY
        var savedH = msgListView.contentHeight
        var wasAtEnd = msgListView.atYEnd

        // Map existing IDs -> indices
        var existing = {}
        for (var k = 0; k < messagesModel.count; k++) {
            existing[messagesModel.get(k).id] = k
        }
        var firstTs = messagesModel.get(0).timestamp
        var insertAt = 0

        for (var j = 0; j < result.length; j++) {
            var m = result[j]
            if (existing[m.id] !== undefined) {
                var idx = existing[m.id]
                var cur = messagesModel.get(idx)
                if (cur.media_status !== m.media_status || cur.local_path !== m.local_path || cur.text !== m.text || cur.receipt_status !== m.receipt_status || (cur.reactions || "") !== (m.reactions || "")) {
                    messagesModel.set(idx, m)
                }
            } else if (m.timestamp <= firstTs) {
                // Older message loaded at the top: insert chronologically and shift indices
                messagesModel.insert(insertAt, m)
                insertAt++
                // Rebuild map lazily only for remaining lookups
                existing = {}
                for (var r = 0; r < messagesModel.count; r++) {
                    existing[messagesModel.get(r).id] = r
                }
            } else {
                messagesModel.append(m)
                existing[m.id] = messagesModel.count - 1
            }
        }

        Qt.callLater(function() {
            if (scrollToBottom || wasAtEnd) {
                msgListView.positionViewAtEnd()
            } else {
                var deltaH = msgListView.contentHeight - savedH
                if (deltaH > 0) {
                    msgListView.contentY = savedY + deltaH
                }
            }
        })
    }

    function mediaTypeLabel(mt) {
        if (mt === "image") return root.tr("Zdjęcie")
        if (mt === "video") return root.tr("Wideo")
        if (mt === "audio") return root.tr("Audio")
        return root.tr("Dokument")
    }

    function formatClock(unixSec) {
        if (!unixSec || unixSec <= 0) return ""
        var d = new Date(unixSec * 1000)
        return ("0" + d.getHours()).slice(-2) + ":" + ("0" + d.getMinutes()).slice(-2)
    }

    function openContentPicker(mediaType, contentType) {
        pendingMediaType = mediaType
        pickerOverlay.selectedContentType = contentType
        pickerOverlay.visible = true
    }

    header: PageHeader {
        id: header
        title: chatViewPage.chatName || chatViewPage.chatJid
        subtitle: chatViewPage.presenceSubtitleText()
        trailingActionBar.actions: [
            Action {
                iconName: "call-start"
                text: root.tr("Połączenie audio WhatsUT")
                visible: !chatViewPage.isGroupChat
                enabled: WhatsutBridge.daemonConnected && WhatsutBridge.waConnected
                onTriggered: {
                    msgInput.focus = false
                    Qt.inputMethod.hide()
                    chatViewPage.callReqId = WhatsutBridge.call("start_audio_call", {
                        "jid": chatViewPage.chatJid,
                        "name": chatViewPage.chatName
                    })
                }
            },
            Action {
                iconName: "attachment"
                text: root.tr("Wyślij plik")
                onTriggered: {
                    Qt.inputMethod.hide()
                    PopupUtils.open(attachSheetComponent)
                }
            }
        ]
    }

    Connections {
        target: WhatsutBridge
        onRpcResult: {
            if (id === chatViewPage.loadReqId) {
                chatViewPage.loadReqId = -1
                chatViewPage.mergeMessages(result, !chatViewPage.keepScrollOnReload)
            } else if (id === chatViewPage.olderReqId) {
                chatViewPage.olderReqId = -1
                chatViewPage.historyHint = root.tr("Wysłano żądanie do głównego urządzenia — wiadomości pojawią się za chwilę")
            } else if (id === chatViewPage.presenceReqId) {
                chatViewPage.presenceReqId = -1
                chatViewPage.applyPresence(result)
            } else if (id === chatViewPage.callReqId) {
                chatViewPage.callReqId = -1
            }
        }
        onRpcError: {
            if (id === chatViewPage.olderReqId) {
                chatViewPage.olderReqId = -1
                chatViewPage.historyHint = message
            } else if (id === chatViewPage.callReqId) {
                chatViewPage.callReqId = -1
                root.showCallToast(message)
            }
        }
        onWaStatusChanged: {
            if (WhatsutBridge.waConnected) {
                chatViewPage.requestPresence()
            }
        }
        onNewMessage: chatViewPage.upsertMessage(message)
        onMediaUpdated: chatViewPage.upsertMessage(message)
        onPresenceUpdated: chatViewPage.applyPresence(presence)
        onReceiptUpdated: chatViewPage.applyReceiptUpdate(receipt)
        onReactionUpdated: chatViewPage.applyReactionUpdate(reaction)
        onHistorySynced: {
            if (!chatJids || chatJids.length === 0 || chatJids.indexOf(chatViewPage.chatJid) !== -1) {
                chatViewPage.historyHint = ""
                chatViewPage.loadMessages(false)
            }
        }
    }

    Component.onCompleted: {
        root.activeChatJid = chatViewPage.chatJid
        loadMessages(true)
        requestPresence()
    }

    Component.onDestruction: {
        msgInput.focus = false
        Qt.inputMethod.hide()
        if (root.activeChatJid === chatViewPage.chatJid) {
            root.activeChatJid = ""
        }
    }

    Rectangle {
        anchors {
            top: header.bottom
            left: parent.left
            right: parent.right
            bottom: inputBar.top
        }
        color: root.waChatBg

        ListView {
            id: msgListView
            anchors.fill: parent
            anchors.margins: units.gu(1)
            spacing: units.gu(1)
            clip: true
            model: messagesModel

            onDraggingChanged: {
                if (dragging && msgInput.activeFocus) {
                    msgInput.focus = false
                    Qt.inputMethod.hide()
                }
            }

            MouseArea {
                y: msgListView.originY
                width: msgListView.width
                height: Math.max(msgListView.height, msgListView.contentHeight)
                z: -1
                onClicked: {
                    msgInput.focus = false
                    Qt.inputMethod.hide()
                }
            }

            property real lastHeight: 0
            onHeightChanged: {
                if (lastHeight > 0 && height > 0 && messagesModel.count > 0) {
                    var maxContentY = originY + Math.max(0, contentHeight - height)
                    if (height < lastHeight) {
                        var distFromBottom = (originY + contentHeight) - (contentY + lastHeight)
                        if (distFromBottom < units.gu(12) && contentHeight > height) {
                            contentY = maxContentY
                        }
                    } else if (contentY > maxContentY) {
                        contentY = maxContentY
                    }
                }
                lastHeight = height
            }

            header: Item {
                width: msgListView.width
                height: olderCol.implicitHeight + units.gu(1.5)

                Column {
                    id: olderCol
                    anchors {
                        left: parent.left
                        right: parent.right
                        top: parent.top
                    }
                    spacing: units.gu(0.6)

                    Button {
                        anchors.horizontalCenter: parent.horizontalCenter
                        text: root.tr("Załaduj starsze wiadomości")
                        color: root.waPrimary
                        onClicked: chatViewPage.requestOlderHistory()
                    }

                    Label {
                        visible: chatViewPage.historyHint.length > 0
                        width: parent.width
                        horizontalAlignment: Text.AlignHCenter
                        wrapMode: Text.WordWrap
                        fontSize: "x-small"
                        color: "#555555"
                        text: chatViewPage.historyHint
                    }
                }
            }

            delegate: Item {
                width: msgListView.width
                height: bubble.height + (hasReactions ? units.gu(2.4) : units.gu(0.5))

                readonly property bool isMine: model.from_me === true
                readonly property bool hasMedia: (model.media_type || "") !== ""
                readonly property bool hasReactions: (model.reactions || "").length > 0

                Rectangle {
                    id: bubble
                    width: Math.min(parent.width * 0.80, Math.max(units.gu(18), contentCol.implicitWidth + units.gu(2.4)))
                    height: contentCol.implicitHeight + units.gu(1.8)
                    radius: units.gu(1.2)
                    color: isMine ? root.waBubbleOut : root.waBubbleIn
                    anchors.right: isMine ? parent.right : undefined
                    anchors.left: isMine ? undefined : parent.left

                    MouseArea {
                        anchors.fill: parent
                        z: -1
                        onClicked: {
                            msgInput.focus = false
                            Qt.inputMethod.hide()
                        }
                        onPressAndHold: chatViewPage.openReactionPicker(model.id)
                    }

                    Column {
                        id: contentCol
                        anchors {
                            left: parent.left
                            right: parent.right
                            top: parent.top
                            margins: units.gu(1.1)
                        }
                        spacing: units.gu(0.6)

                        // Media Attachment Box
                        Item {
                            visible: hasMedia
                            width: parent.width
                            height: hasMedia ? mediaBox.height : 0

                            Rectangle {
                                id: mediaBox
                                width: parent.width
                                height: {
                                    if (model.media_type === "image" && model.media_status === "DOWNLOADED" && model.local_path) {
                                        return units.gu(24)
                                    }
                                    if (model.media_type === "image" || model.media_type === "video") {
                                        return units.gu(18)
                                    }
                                    return units.gu(7.5)
                                }
                                radius: units.gu(0.8)
                                color: "#263238"
                                clip: true

                                // Downloaded local image
                                Image {
                                    anchors.fill: parent
                                    visible: model.media_type === "image" && (model.media_status === "DOWNLOADED" || model.media_status === "SENT") && (model.local_path || "") !== ""
                                    source: visible ? ("file://" + model.local_path) : ""
                                    fillMode: Image.PreserveAspectCrop
                                    asynchronous: true
                                }

                                // Low-res embedded JPEGThumbnail (blurred-look preview when PENDING_DOWNLOAD)
                                Image {
                                    anchors.fill: parent
                                    visible: (model.media_status === "PENDING_DOWNLOAD" || model.media_status === "DOWNLOADING") && (model.thumbnail_b64 || "") !== ""
                                    source: visible ? ("data:image/jpeg;base64," + model.thumbnail_b64) : ""
                                    fillMode: Image.PreserveAspectCrop
                                    smooth: true
                                    opacity: 0.45
                                }

                                // Frosted overlay for PENDING_DOWNLOAD / DOWNLOADING / WAITING_FOR_WIFI / non-image
                                Rectangle {
                                    anchors.fill: parent
                                    visible: !(model.media_type === "image" && (model.media_status === "DOWNLOADED" || model.media_status === "SENT") && (model.local_path || "") !== "")
                                    color: "#88000000"

                                    Column {
                                        anchors.centerIn: parent
                                        width: parent.width - units.gu(2)
                                        spacing: units.gu(0.5)

                                        Icon {
                                            anchors.horizontalCenter: parent.horizontalCenter
                                            width: units.gu(3.2)
                                            height: units.gu(3.2)
                                            color: "#FFFFFF"
                                            name: {
                                                if (model.media_status === "PENDING_DOWNLOAD") return "save"
                                                if (model.media_status === "WAITING_FOR_WIFI") return "network-cellular-signal-excellent"
                                                if (model.media_status === "DOWNLOADED" || model.media_status === "SENT") return "external-link"
                                                return "sync"
                                            }
                                        }

                                        Label {
                                            width: parent.width
                                            horizontalAlignment: Text.AlignHCenter
                                            wrapMode: Text.WordWrap
                                            color: "#FFFFFF"
                                            fontSize: "small"
                                            font.bold: true
                                            text: {
                                                var sz = WhatsutBridge.formatFileSize(model.file_size || 0)
                                                var kind = chatViewPage.mediaTypeLabel(model.media_type)
                                                if (model.media_status === "PENDING_DOWNLOAD") {
                                                    return kind + " • " + sz + "\n" + root.tr("Dotknij, aby pobrać")
                                                }
                                                if (model.media_status === "DOWNLOADING") {
                                                    return root.tr("Pobieranie...") + " (" + sz + ")"
                                                }
                                                if (model.media_status === "WAITING_FOR_WIFI") {
                                                    return root.tr("Oczekiwanie na Wi-Fi (dotknij, aby wysłać teraz)")
                                                }
                                                if (model.media_status === "UPLOADING") {
                                                    return root.tr("Wysyłanie...") + " (" + sz + ")"
                                                }
                                                if (model.media_status === "FAILED") {
                                                    return root.tr("Błąd wysyłania — dotknij, aby ponowić")
                                                }
                                                return (model.file_name || kind) + " • " + sz
                                            }
                                        }
                                    }
                                }

                                MouseArea {
                                    anchors.fill: parent
                                    onClicked: {
                                        if (model.media_status === "PENDING_DOWNLOAD") {
                                            WhatsutBridge.call("force_download_media", { "msg_id": model.id })
                                        } else if (model.media_status === "WAITING_FOR_WIFI" || model.media_status === "FAILED") {
                                            WhatsutBridge.call("force_send_media", { "msg_id": model.id })
                                        } else if (model.local_path) {
                                            WhatsutBridge.openLocalFile(model.local_path)
                                        }
                                    }
                                    onPressAndHold: chatViewPage.openReactionPicker(model.id)
                                }
                            }
                        }

                        // Message text / caption
                        Label {
                            visible: (model.text || "").length > 0
                            width: parent.width
                            text: model.text || ""
                            wrapMode: Text.Wrap
                            color: "#111111"
                        }

                        // Timestamp & delivery/read receipt dot footer
                        Row {
                            anchors.right: parent.right
                            spacing: units.gu(0.55)

                            Label {
                                anchors.verticalCenter: parent.verticalCenter
                                fontSize: "x-small"
                                color: "#666666"
                                text: {
                                    var t = chatViewPage.formatClock(model.timestamp)
                                    if (isMine && model.media_status === "WAITING_FOR_WIFI") {
                                        return t + " • ⏳ Wi-Fi"
                                    }
                                    if (isMine && model.media_status === "UPLOADING") {
                                        return t + " • ↑"
                                    }
                                    return t
                                }
                            }

                            // Outgoing receipt status dot:
                            // white = SENT, dark grey = DELIVERED, blue = READ
                            Rectangle {
                                visible: isMine
                                anchors.verticalCenter: parent.verticalCenter
                                width: units.gu(1.0)
                                height: units.gu(1.0)
                                radius: width / 2
                                color: {
                                    var rs = model.receipt_status || "SENT"
                                    if (rs === "READ") return "#1E88E5"
                                    if (rs === "DELIVERED") return "#555555"
                                    return "#FFFFFF"
                                }
                                border.width: (model.receipt_status || "SENT") === "SENT" ? units.dp(1) : 0
                                border.color: "#8E8E8E"
                            }
                        }
                    }

                    // Emoji reaction pill badge on bottom corner of the bubble
                    Rectangle {
                        visible: hasReactions
                        anchors {
                            top: parent.bottom
                            topMargin: -units.gu(1.1)
                            right: isMine ? parent.right : undefined
                            rightMargin: isMine ? units.gu(0.8) : 0
                            left: isMine ? undefined : parent.left
                            leftMargin: isMine ? 0 : units.gu(0.8)
                        }
                        width: Math.max(units.gu(3.4), reactionLbl.implicitWidth + units.gu(1.4))
                        height: units.gu(2.8)
                        radius: height / 2
                        color: "#FFFFFF"
                        border.width: units.dp(1)
                        border.color: "#D0D0D0"
                        z: 2

                        Label {
                            id: reactionLbl
                            anchors.centerIn: parent
                            fontSize: "small"
                            color: "#111111"
                            text: model.reactions || ""
                        }

                        MouseArea {
                            anchors.fill: parent
                            onClicked: chatViewPage.openReactionPicker(model.id)
                        }
                    }
                }
            }
        }
    }

    // Bottom message composer
    Rectangle {
        id: inputBar
        anchors {
            left: parent.left
            right: parent.right
            bottom: parent.bottom
        }
        height: units.gu(6.5)
        color: "#F7F7F7"

        Row {
            anchors {
                fill: parent
                margins: units.gu(0.8)
            }
            spacing: units.gu(0.8)

            Button {
                width: units.gu(5)
                height: parent.height
                iconName: "attachment"
                onClicked: {
                    Qt.inputMethod.hide()
                    PopupUtils.open(attachSheetComponent)
                }
            }

            TextField {
                id: msgInput
                width: parent.width - units.gu(12.6)
                height: parent.height
                placeholderText: root.tr("Napisz wiadomość...")
                onAccepted: sendBtn.clicked()
            }

            Button {
                id: sendBtn
                width: units.gu(6)
                height: parent.height
                color: root.waPrimary
                iconName: "send"
                enabled: msgInput.text.trim().length > 0
                onClicked: {
                    var txt = msgInput.text.trim()
                    if (txt.length === 0) return
                    msgInput.text = ""
                    WhatsutBridge.call("send_text", {
                        "jid": chatViewPage.chatJid,
                        "text": txt
                    })
                }
            }
        }
    }

    // Quick emoji reaction picker (opened via long-press on a bubble or tapping a reaction badge)
    Component {
        id: reactionPickerComponent
        Dialog {
            id: reactionDialog
            title: root.tr("Zareaguj na wiadomość")

            Row {
                anchors.horizontalCenter: parent.horizontalCenter
                spacing: units.gu(0.5)

                Repeater {
                    model: ["👍", "❤️", "😂", "😮", "😢", "🙏"]
                    Button {
                        width: units.gu(4.4)
                        height: units.gu(4.6)
                        color: "#F0F0F0"
                        text: modelData
                        onClicked: {
                            WhatsutBridge.call("send_reaction", {
                                "jid": chatViewPage.chatJid,
                                "message_id": chatViewPage.reactionTargetMsgId,
                                "emoji": modelData
                            })
                            PopupUtils.close(reactionDialog)
                        }
                    }
                }
            }

            Button {
                text: root.tr("Usuń moją reakcję")
                onClicked: {
                    WhatsutBridge.call("send_reaction", {
                        "jid": chatViewPage.chatJid,
                        "message_id": chatViewPage.reactionTargetMsgId,
                        "emoji": ""
                    })
                    PopupUtils.close(reactionDialog)
                }
            }

            Button {
                text: root.tr("Anuluj")
                onClicked: PopupUtils.close(reactionDialog)
            }
        }
    }

    // Attachment type chooser (triggers Ubuntu Touch ContentHub)
    Component {
        id: attachSheetComponent
        Dialog {
            id: attachDialog
            title: root.tr("Wyślij załącznik (ContentHub)")

            Button {
                text: root.tr("📷 Zdjęcie")
                onClicked: {
                    PopupUtils.close(attachDialog)
                    chatViewPage.openContentPicker("image", ContentType.Pictures)
                }
            }
            Button {
                text: root.tr("🎥 Wideo")
                onClicked: {
                    PopupUtils.close(attachDialog)
                    chatViewPage.openContentPicker("video", ContentType.Videos)
                }
            }
            Button {
                text: root.tr("🎵 Audio")
                onClicked: {
                    PopupUtils.close(attachDialog)
                    chatViewPage.openContentPicker("audio", ContentType.Music)
                }
            }
            Button {
                text: root.tr("📄 Dokument")
                onClicked: {
                    PopupUtils.close(attachDialog)
                    chatViewPage.openContentPicker("document", ContentType.Documents)
                }
            }
            Button {
                text: root.tr("Anuluj")
                onClicked: PopupUtils.close(attachDialog)
            }
        }
    }

    // Ubuntu Touch ContentHub Peer Picker Overlay
    Rectangle {
        id: pickerOverlay
        anchors.fill: parent
        visible: false
        color: theme.palette.normal.background
        z: 100

        property int selectedContentType: ContentType.Pictures

        ContentPeerPicker {
            anchors.fill: parent
            visible: pickerOverlay.visible
            contentType: pickerOverlay.selectedContentType
            handler: ContentHandler.Source

            onPeerSelected: {
                peer.selectionType = ContentTransfer.Single
                chatViewPage.activeTransfer = peer.request()
                pickerOverlay.visible = false
            }

            onCancelPressed: {
                pickerOverlay.visible = false
            }
        }
    }

    Connections {
        target: chatViewPage.activeTransfer
        onStateChanged: {
            if (chatViewPage.activeTransfer && chatViewPage.activeTransfer.state === ContentTransfer.Charged) {
                if (chatViewPage.activeTransfer.items.length > 0) {
                    var fileUrl = String(chatViewPage.activeTransfer.items[0].url)
                    WhatsutBridge.call("send_media", {
                        "jid": chatViewPage.chatJid,
                        "file_path": fileUrl,
                        "media_type": chatViewPage.pendingMediaType,
                        "caption": "",
                        "force": false
                    })
                }
                chatViewPage.activeTransfer.finalize()
                chatViewPage.activeTransfer = null
            }
        }
    }
}
