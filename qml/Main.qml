import QtQuick 2.12
import Lomiri.Components 1.3

MainView {
    id: root
    objectName: "mainView"
    applicationName: "whatsut.stanislawtlolka.whatsut"
    automaticOrientation: true

    width: units.gu(45)
    height: units.gu(75)

    // WhatsApp-inspired Lomiri palette
    readonly property color waPrimary: "#075E54"
    readonly property color waAccent: "#25D366"
    readonly property color waBubbleOut: "#DCF8C6"
    readonly property color waBubbleIn: "#FFFFFF"
    readonly property color waChatBg: "#ECE5DD"

    property bool initialRouteDone: false
    property string activeChatJid: ""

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
            return i18n.tr("Łączenie z demonem...")
        }
        if (WhatsutBridge.networkType === "wifi") {
            if (!WhatsutBridge.loggedIn) return i18n.tr("Wi-Fi • Gotowy do parowania")
            return WhatsutBridge.waConnected ? i18n.tr("Wi-Fi • Połączono") : i18n.tr("Wi-Fi • Łączenie...")
        }
        if (WhatsutBridge.networkType === "mobile") {
            if (!WhatsutBridge.loggedIn) return i18n.tr("Dane kom. • Gotowy do parowania")
            return WhatsutBridge.waConnected ? i18n.tr("Dane kom. • Połączono") : i18n.tr("Dane kom. • Łączenie...")
        }
        return i18n.tr("Offline • Brak sieci")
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
        anchors.fill: parent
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
    }

    Component.onCompleted: {
        // Show pairing page until daemon reports active logged-in session
        pageStack.push(Qt.resolvedUrl("PairingPage.qml"))
    }
}
