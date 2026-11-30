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
    property int messageLimit: 100
    property bool keepScrollOnReload: false
    property string historyHint: ""
    property string pendingMediaType: "image"
    property var activeTransfer: null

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
        historyHint = i18n.tr("Pobieranie starszych wiadomości z telefonu głównego...")
        olderReqId = WhatsutBridge.call("request_older_history", {
            "jid": chatJid,
            "count": 50
        })
        loadMessages(false)
    }

    function upsertMessage(msg) {
        if (!msg || msg.chat_jid !== chatViewPage.chatJid) return
        for (var i = 0; i < messagesModel.count; i++) {
            if (messagesModel.get(i).id === msg.id) {
                messagesModel.set(i, msg)
                return
            }
        }
        messagesModel.append(msg)
        msgListView.positionViewAtEnd()
    }

    function mediaTypeLabel(mt) {
        if (mt === "image") return i18n.tr("Zdjęcie")
        if (mt === "video") return i18n.tr("Wideo")
        if (mt === "audio") return i18n.tr("Audio")
        return i18n.tr("Dokument")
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
        subtitle: root.networkBadgeText()
        trailingActionBar.actions: [
            Action {
                iconName: "attachment"
                text: i18n.tr("Wyślij plik")
                onTriggered: PopupUtils.open(attachSheetComponent)
            }
        ]
    }

    Connections {
        target: WhatsutBridge
        onRpcResult: {
            if (id === chatViewPage.loadReqId) {
                chatViewPage.loadReqId = -1
                var prevCount = messagesModel.count
                messagesModel.clear()
                if (Array.isArray(result)) {
                    for (var i = 0; i < result.length; i++) {
                        messagesModel.append(result[i])
                    }
                    if (!chatViewPage.keepScrollOnReload || prevCount === 0) {
                        msgListView.positionViewAtEnd()
                    }
                }
            } else if (id === chatViewPage.olderReqId) {
                chatViewPage.olderReqId = -1
                chatViewPage.historyHint = i18n.tr("Wysłano żądanie do głównego urządzenia — wiadomości pojawią się za chwilę")
            }
        }
        onRpcError: {
            if (id === chatViewPage.olderReqId) {
                chatViewPage.olderReqId = -1
                chatViewPage.historyHint = message
            }
        }
        onNewMessage: chatViewPage.upsertMessage(message)
        onChatsUpdated: {
            // Auto-refresh when ON_DEMAND HistorySync arrives from the primary phone
            chatViewPage.historyHint = ""
            chatViewPage.loadMessages(false)
        }
        onMediaUpdated: {
            if (message && message.chat_jid === chatViewPage.chatJid) {
                chatViewPage.loadMessages(false)
            }
        }
    }

    Component.onCompleted: loadMessages(true)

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
                        text: i18n.tr("Załaduj starsze wiadomości")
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
                height: bubble.height + units.gu(0.5)

                readonly property bool isMine: model.from_me === true
                readonly property bool hasMedia: (model.media_type || "") !== ""

                Rectangle {
                    id: bubble
                    width: Math.min(parent.width * 0.80, Math.max(units.gu(18), contentCol.implicitWidth + units.gu(2.4)))
                    height: contentCol.implicitHeight + units.gu(1.8)
                    radius: units.gu(1.2)
                    color: isMine ? root.waBubbleOut : root.waBubbleIn
                    anchors.right: isMine ? parent.right : undefined
                    anchors.left: isMine ? undefined : parent.left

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
                                                    return kind + " • " + sz + "\n" + i18n.tr("Dotknij, aby pobrać")
                                                }
                                                if (model.media_status === "DOWNLOADING") {
                                                    return i18n.tr("Pobieranie...") + " (" + sz + ")"
                                                }
                                                if (model.media_status === "WAITING_FOR_WIFI") {
                                                    return i18n.tr("Oczekiwanie na Wi-Fi (dotknij, aby wysłać teraz)")
                                                }
                                                if (model.media_status === "UPLOADING") {
                                                    return i18n.tr("Wysyłanie...") + " (" + sz + ")"
                                                }
                                                if (model.media_status === "FAILED") {
                                                    return i18n.tr("Błąd wysyłania — dotknij, aby ponowić")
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

                        // Timestamp & status footer
                        Label {
                            anchors.right: parent.right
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
                onClicked: PopupUtils.open(attachSheetComponent)
            }

            TextField {
                id: msgInput
                width: parent.width - units.gu(12.6)
                height: parent.height
                placeholderText: i18n.tr("Napisz wiadomość...")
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

    // Attachment type chooser (triggers Ubuntu Touch ContentHub)
    Component {
        id: attachSheetComponent
        Dialog {
            id: attachDialog
            title: i18n.tr("Wyślij załącznik (ContentHub)")

            Button {
                text: i18n.tr("📷 Zdjęcie")
                onClicked: {
                    PopupUtils.close(attachDialog)
                    chatViewPage.openContentPicker("image", ContentType.Pictures)
                }
            }
            Button {
                text: i18n.tr("🎥 Wideo")
                onClicked: {
                    PopupUtils.close(attachDialog)
                    chatViewPage.openContentPicker("video", ContentType.Videos)
                }
            }
            Button {
                text: i18n.tr("🎵 Audio")
                onClicked: {
                    PopupUtils.close(attachDialog)
                    chatViewPage.openContentPicker("audio", ContentType.Music)
                }
            }
            Button {
                text: i18n.tr("📄 Dokument")
                onClicked: {
                    PopupUtils.close(attachDialog)
                    chatViewPage.openContentPicker("document", ContentType.Documents)
                }
            }
            Button {
                text: i18n.tr("Anuluj")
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
