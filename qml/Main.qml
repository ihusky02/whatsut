import QtQuick 2.12
import QtQuick.Window 2.12
import Lomiri.Components 1.3

MainView {
    id: root
    objectName: "mainView"
    applicationName: "whatsut.stanislawtlolka.whatsut"
    automaticOrientation: true
    anchorToKeyboard: false

    width: units.gu(45)
    height: units.gu(75)

    // DPI-safe, clamped OSK height: Maliit on Ubuntu Touch may report physical pixels
    // even when the Qt window is scaled, so normalize using keyboardRectangle.width / root.width.
    readonly property real keyboardHeight: {
        if (!Qt.inputMethod.visible) return 0
        var kbRect = Qt.inputMethod.keyboardRectangle
        var rawH = kbRect.height
        if (rawH <= 0) return 0
        var scale = 1.0
        if (kbRect.width > 0 && root.width > 0 && kbRect.width > root.width * 1.15) {
            scale = kbRect.width / root.width
        } else if (Screen.devicePixelRatio > 1.0 && rawH > root.height * 0.55) {
            scale = Screen.devicePixelRatio
        }
        var h = rawH / scale
        return Math.min(h, Math.max(0, root.height - units.gu(14)))
    }

    // WhatsApp-inspired Lomiri palette
    readonly property color waPrimary: "#075E54"
    readonly property color waAccent: "#25D366"
    readonly property color waBubbleOut: "#DCF8C6"
    readonly property color waBubbleIn: "#FFFFFF"
    readonly property color waChatBg: "#ECE5DD"

    property bool initialRouteDone: false
    property string activeChatJid: ""

    function tr(key) {
        // Touch revision so every QML binding re-evaluates live when the interface language changes
        var _rev = WhatsutI18n.revision
        return WhatsutI18n.tr(key)
    }

    function pushAppStateToDaemon() {
        if (!WhatsutBridge.daemonConnected) return
        var isActive = (Qt.application.state === Qt.ApplicationActive)
        WhatsutBridge.call("set_app_state", {
            "active": isActive,
            "active_chat_jid": isActive ? root.activeChatJid : ""
        })
    }

    onActiveChatJidChanged: pushAppStateToDaemon()

    function routeByAuthState() {
        if (WhatsutBridge.loggedIn) {
            if (pageStack.depth === 0 || pageStack.currentPage.objectName === "pairingPage") {
                pageStack.clear()
                pageStack.push(Qt.resolvedUrl("ChatListPage.qml"))
            }
        } else {
            if (pageStack.depth === 0 || pageStack.currentPage.objectName !== "pairingPage") {
                pageStack.clear()
                pageStack.push(Qt.resolvedUrl("PairingPage.qml"))
            }
        }
        initialRouteDone = true
    }

    function networkBadgeText() {
        if (!WhatsutBridge.daemonConnected) {
            return root.tr("Łączenie z demonem...")
        }
        if (WhatsutBridge.networkType === "wifi") {
            if (!WhatsutBridge.loggedIn) return root.tr("Wi-Fi • Gotowy do parowania")
            return WhatsutBridge.waConnected ? root.tr("Wi-Fi • Połączono") : root.tr("Wi-Fi • Łączenie...")
        }
        if (WhatsutBridge.networkType === "mobile") {
            if (!WhatsutBridge.loggedIn) return root.tr("Dane kom. • Gotowy do parowania")
            return WhatsutBridge.waConnected ? root.tr("Dane kom. • Połączono") : root.tr("Dane kom. • Łączenie...")
        }
        return root.tr("Offline • Brak sieci")
    }

    function networkBadgeColor() {
        if (!WhatsutBridge.daemonConnected || WhatsutBridge.networkType === "none") {
            return "#C62828"
        }
        if (WhatsutBridge.networkType === "wifi") {
            return "#2E7D32"
        }
        return "#EF6C00"
    }

    PageStack {
        id: pageStack
        anchors {
            fill: parent
            bottomMargin: root.keyboardHeight
        }
    }

    CallOverlay {
        id: callOverlay
    }

    function showCallToast(msg) {
        callOverlay.showErrorToast(msg)
    }

    Connections {
        target: Qt.application
        onStateChanged: root.pushAppStateToDaemon()
    }

    Connections {
        target: WhatsutBridge
        onDaemonConnectedChanged: {
            if (WhatsutBridge.daemonConnected) {
                root.pushAppStateToDaemon()
                WhatsutBridge.call("update_settings", { "language": WhatsutI18n.language })
                if (!initialRouteDone) {
                    routeByAuthState()
                }
            }
        }
        onWaStatusChanged: {
            routeByAuthState()
        }
        onPairingSuccess: {
            routeByAuthState()
        }
        onCallStateChanged: {
            callOverlay.applyState(callState)
        }
        onChatDeleted: {
            if (jid && root.activeChatJid === jid) {
                root.activeChatJid = ""
                if (pageStack.depth > 1) {
                    pageStack.pop()
                }
            }
        }
    }

    Component.onCompleted: {
        // Show pairing page until daemon reports active logged-in session
        pageStack.push(Qt.resolvedUrl("PairingPage.qml"))
    }
}
