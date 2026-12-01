import QtQuick 2.12
import Lomiri.Components 1.3

Item {
    id: callOverlay
    anchors.fill: parent
    z: 200

    property string callState: "IDLE"
    property string callId: ""
    property string peerJid: ""
    property string peerName: ""
    property bool muted: false
    property double connectedAt: 0
    property string statusText: ""
    property bool isNativeWa: false
    property int elapsedSeconds: 0

    // Brief end-of-call toast banner when returning to IDLE with a message
    property string toastText: ""

    readonly property bool isActiveCallUi: callState !== "IDLE" && callState !== ""

    function applyState(st) {
        if (!st) return
        var prevState = callState
        var nextState = st.state || "IDLE"
        var nextStatus = st.status_text || ""

        callState = nextState
        callId = st.call_id || ""
        peerJid = st.peer_jid || ""
        peerName = st.peer_name || ""
        muted = !!st.muted
        connectedAt = st.connected_at || 0
        statusText = nextStatus
        isNativeWa = !!st.is_native_wa

        if (nextState === "ACTIVE" && connectedAt > 0) {
            elapsedSeconds = Math.max(0, Math.floor(Date.now() / 1000 - connectedAt))
        } else {
            elapsedSeconds = 0
        }

        if (nextState !== "IDLE") {
            Qt.inputMethod.hide()
            toastTimer.stop()
            toastText = ""
        } else if (prevState !== "IDLE" && nextStatus.length > 0) {
            toastText = nextStatus
            toastTimer.restart()
        }
    }

    function showErrorToast(msg) {
        if (!msg || msg.length === 0) return
        toastText = msg
        toastTimer.restart()
    }

    function formatElapsed(sec) {
        var s = Math.max(0, Math.floor(sec))
        var m = Math.floor(s / 60)
        var r = s % 60
        return ("0" + m).slice(-2) + ":" + ("0" + r).slice(-2)
    }

    Timer {
        id: durationTimer
        interval: 1000
        repeat: true
        running: callOverlay.callState === "ACTIVE"
        onTriggered: {
            if (callOverlay.connectedAt > 0) {
                callOverlay.elapsedSeconds = Math.max(0, Math.floor(Date.now() / 1000 - callOverlay.connectedAt))
            } else {
                callOverlay.elapsedSeconds += 1
            }
        }
    }

    Timer {
        id: toastTimer
        interval: 4000
        repeat: false
        onTriggered: callOverlay.toastText = ""
    }

    // Full-screen active / incoming / outgoing call UI
    Rectangle {
        anchors.fill: parent
        visible: callOverlay.isActiveCallUi
        color: "#0B2E29"

        // Absorb all background touches while call screen is shown
        MouseArea {
            anchors.fill: parent
        }

        Column {
            anchors {
                top: parent.top
                topMargin: units.gu(6)
                left: parent.left
                right: parent.right
                margins: units.gu(3)
            }
            spacing: units.gu(2)

            Label {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                fontSize: "small"
                color: "#80CBC4"
                text: callOverlay.isNativeWa
                    ? i18n.tr("Połączenie z oficjalnego WhatsApp")
                    : i18n.tr("Połączenie audio WhatsUT • P2P E2EE")
            }

            Item {
                width: parent.width
                height: units.gu(1)
            }

            // Contact avatar circle
            Rectangle {
                anchors.horizontalCenter: parent.horizontalCenter
                width: units.gu(14)
                height: units.gu(14)
                radius: width / 2
                color: "#128C7E"
                border.width: units.dp(2)
                border.color: "#25D366"

                Label {
                    anchors.centerIn: parent
                    text: (callOverlay.peerName && callOverlay.peerName.length > 0)
                        ? callOverlay.peerName.charAt(0).toUpperCase()
                        : "?"
                    color: "#FFFFFF"
                    font.pixelSize: units.gu(6)
                    font.bold: true
                }
            }

            Label {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.WordWrap
                color: "#FFFFFF"
                textSize: Label.XLarge
                font.bold: true
                text: callOverlay.peerName || callOverlay.peerJid
            }

            Label {
                width: parent.width
                horizontalAlignment: Text.AlignHCenter
                wrapMode: Text.WordWrap
                color: callOverlay.callState === "ACTIVE" ? "#25D366" : "#E0F2F1"
                textSize: callOverlay.callState === "ACTIVE" ? Label.Large : Label.Medium
                font.bold: callOverlay.callState === "ACTIVE"
                text: {
                    if (callOverlay.callState === "ACTIVE") {
                        return callOverlay.formatElapsed(callOverlay.elapsedSeconds) + " • " + i18n.tr("Połączono")
                    }
                    return callOverlay.statusText || i18n.tr("Łączenie...")
                }
            }
        }

        // Bottom call controls
        Row {
            anchors {
                bottom: parent.bottom
                bottomMargin: units.gu(6)
                horizontalCenter: parent.horizontalCenter
            }
            spacing: units.gu(3)

            // Incoming WhatsUT call: Accept button
            Button {
                visible: callOverlay.callState === "INCOMING"
                width: units.gu(16)
                height: units.gu(6.5)
                color: "#25D366"
                iconName: "call-start"
                text: i18n.tr("Odbierz")
                onClicked: WhatsutBridge.call("accept_audio_call")
            }

            // Incoming WhatsUT or Native WA call: Reject button
            Button {
                visible: callOverlay.callState === "INCOMING" || callOverlay.callState === "INCOMING_WA"
                width: units.gu(16)
                height: units.gu(6.5)
                color: "#D32F2F"
                iconName: "call-end"
                text: i18n.tr("Odrzuć")
                onClicked: WhatsutBridge.call("reject_audio_call")
            }

            // Native WA call: Dismiss overlay without rejecting
            Button {
                visible: callOverlay.callState === "INCOMING_WA"
                width: units.gu(12)
                height: units.gu(6.5)
                color: "#455A64"
                text: i18n.tr("Ukryj")
                onClicked: WhatsutBridge.call("end_audio_call")
            }

            // Active / Outgoing WhatsUT call: Mute toggle
            Button {
                visible: callOverlay.callState === "CALLING"
                      || callOverlay.callState === "RINGING_OUT"
                      || callOverlay.callState === "CONNECTING"
                      || callOverlay.callState === "ACTIVE"
                width: units.gu(16)
                height: units.gu(6.5)
                color: callOverlay.muted ? "#EF6C00" : "#37474F"
                iconName: callOverlay.muted ? "audio-volume-muted" : "audio-volume-high"
                text: callOverlay.muted ? i18n.tr("Wyciszono") : i18n.tr("Wycisz")
                onClicked: WhatsutBridge.call("set_call_muted", { "muted": !callOverlay.muted })
            }

            // Active / Outgoing WhatsUT call: Hang up
            Button {
                visible: callOverlay.callState === "CALLING"
                      || callOverlay.callState === "RINGING_OUT"
                      || callOverlay.callState === "CONNECTING"
                      || callOverlay.callState === "ACTIVE"
                width: units.gu(16)
                height: units.gu(6.5)
                color: "#D32F2F"
                iconName: "call-end"
                text: i18n.tr("Zakończ")
                onClicked: WhatsutBridge.call("end_audio_call")
            }
        }
    }

    // Floating post-call status toast
    Rectangle {
        visible: !callOverlay.isActiveCallUi && callOverlay.toastText.length > 0
        anchors {
            bottom: parent.bottom
            bottomMargin: units.gu(8)
            horizontalCenter: parent.horizontalCenter
        }
        width: Math.min(parent.width - units.gu(4), toastLbl.implicitWidth + units.gu(3.5))
        height: toastLbl.implicitHeight + units.gu(2)
        radius: units.gu(1)
        color: "#E6263238"

        Label {
            id: toastLbl
            anchors.centerIn: parent
            width: Math.min(callOverlay.width - units.gu(7.5), implicitWidth)
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
            color: "#FFFFFF"
            fontSize: "small"
            text: callOverlay.toastText
        }
    }
}
