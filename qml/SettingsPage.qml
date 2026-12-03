import QtQuick 2.12
import Lomiri.Components 1.3
import Lomiri.Components.Popups 1.3

Page {
    id: settingsPage
    objectName: "settingsPage"

    property int loadReqId: -1
    property int historyStatusReqId: -1
    property int wifiSyncReqId: -1
    property bool loaded: false

    property bool languageExpanded: false

    property bool wifiImages: true
    property bool wifiAudio: true
    property bool wifiVideo: true
    property bool wifiDocuments: true

    property bool mobileImages: false
    property bool mobileAudio: true
    property bool mobileVideo: false
    property bool mobileDocuments: false

    property bool uploadMobileImages: true
    property bool uploadMobileAudio: true
    property bool uploadMobileVideo: false
    property bool uploadMobileDocuments: true

    property bool syncHistoryOnWiFi: true
    property bool syncHistoryOnMobile: false

    property bool historySyncRunning: false
    property string historySyncPhase: "idle"
    property int historyDeferredFlushed: 0
    property int historyChatsRequested: 0
    property int historyChatsTotal: 0
    property int historyPendingDeferred: 0
    property string historyErrorCode: ""

    function applyHistorySyncStatus(st) {
        if (!st) return
        historySyncRunning = !!st.running
        historySyncPhase = st.phase || "idle"
        historyDeferredFlushed = st.deferred_flushed || 0
        historyChatsRequested = st.chats_requested || 0
        historyChatsTotal = st.chats_total || 0
        historyPendingDeferred = st.pending_deferred || 0
        historyErrorCode = st.error_code || ""
    }

    function historySyncStatusText() {
        var _rev = WhatsutI18n.revision
        if (historySyncRunning) {
            if (historySyncPhase === "flushing") {
                return root.tr("Przetwarzanie odłożonej historii przez Wi-Fi...")
            }
            if (historyChatsTotal > 0) {
                return root.tr("Pobieranie historii rozmów przez Wi-Fi (%1/%2)...")
                    .arg(historyChatsRequested)
                    .arg(historyChatsTotal)
            }
            return root.tr("Synchronizowanie historii przez Wi-Fi...")
        }
        if (historySyncPhase === "error") {
            if (historyErrorCode === "wifi_required") {
                return root.tr("Synchronizacja historii wymaga połączenia z siecią Wi-Fi.")
            }
            return root.tr("Brak połączenia z serwerami WhatsApp.")
        }
        if (historySyncPhase === "done") {
            return root.tr("Zsynchronizowano historię przez Wi-Fi (pakiety: %1, czaty: %2).")
                .arg(historyDeferredFlushed)
                .arg(historyChatsRequested)
        }
        if (WhatsutBridge.networkType !== "wifi") {
            return root.tr("Podłącz się do sieci Wi-Fi, aby uruchomić pełną synchronizację historii.")
        }
        if (historyPendingDeferred > 0) {
            return root.tr("Oczekujące pakiety historii do pobrania: %1").arg(historyPendingDeferred)
        }
        return ""
    }

    function saveSettings() {
        if (!loaded) return
        WhatsutBridge.call("update_settings", {
            "auto_download_wifi": {
                "images": wifiImages,
                "audio": wifiAudio,
                "video": wifiVideo,
                "documents": wifiDocuments
            },
            "auto_download_mobile": {
                "images": mobileImages,
                "audio": mobileAudio,
                "video": mobileVideo,
                "documents": mobileDocuments
            },
            "allow_upload_mobile": {
                "images": uploadMobileImages,
                "audio": uploadMobileAudio,
                "video": uploadMobileVideo,
                "documents": uploadMobileDocuments
            },
            "sync_history_on_wifi": syncHistoryOnWiFi,
            "sync_history_on_mobile": syncHistoryOnMobile,
            "language": WhatsutI18n.language
        })
    }

    header: PageHeader {
        id: header
        title: root.tr("Ustawienia")
    }

    Connections {
        target: WhatsutBridge
        onRpcResult: {
            if (id === settingsPage.loadReqId && result) {
                settingsPage.loadReqId = -1
                if (result.auto_download_wifi) {
                    wifiImages = !!result.auto_download_wifi.images
                    wifiAudio = !!result.auto_download_wifi.audio
                    wifiVideo = !!result.auto_download_wifi.video
                    wifiDocuments = !!result.auto_download_wifi.documents
                }
                if (result.auto_download_mobile) {
                    mobileImages = !!result.auto_download_mobile.images
                    mobileAudio = !!result.auto_download_mobile.audio
                    mobileVideo = !!result.auto_download_mobile.video
                    mobileDocuments = !!result.auto_download_mobile.documents
                }
                if (result.allow_upload_mobile) {
                    uploadMobileImages = !!result.allow_upload_mobile.images
                    uploadMobileAudio = !!result.allow_upload_mobile.audio
                    uploadMobileVideo = !!result.allow_upload_mobile.video
                    uploadMobileDocuments = !!result.allow_upload_mobile.documents
                }
                syncHistoryOnWiFi = (result.sync_history_on_wifi === undefined) ? true : !!result.sync_history_on_wifi
                syncHistoryOnMobile = !!result.sync_history_on_mobile
                loaded = true
            } else if (id === settingsPage.historyStatusReqId && result) {
                settingsPage.historyStatusReqId = -1
                settingsPage.applyHistorySyncStatus(result)
            } else if (id === settingsPage.wifiSyncReqId && result) {
                settingsPage.wifiSyncReqId = -1
                settingsPage.applyHistorySyncStatus(result)
            }
        }
        onRpcError: {
            if (id === settingsPage.wifiSyncReqId) {
                settingsPage.wifiSyncReqId = -1
                settingsPage.historySyncRunning = false
                settingsPage.historySyncPhase = "error"
                if (message === "wifi_required") {
                    settingsPage.historyErrorCode = "wifi_required"
                } else {
                    settingsPage.historyErrorCode = "not_connected"
                }
            }
        }
        onHistorySyncStatusChanged: settingsPage.applyHistorySyncStatus(status)
    }

    Component.onCompleted: {
        loadReqId = WhatsutBridge.call("get_settings")
        historyStatusReqId = WhatsutBridge.call("get_history_sync_status")
    }

    Flickable {
        anchors {
            top: header.bottom
            left: parent.left
            right: parent.right
            bottom: parent.bottom
        }
        contentHeight: settingsCol.height + units.gu(6)
        clip: true

        Column {
            id: settingsCol
            width: parent.width

            // Active network banner
            ListItem {
                height: netLayout.height + divider.height
                ListItemLayout {
                    id: netLayout
                    title.text: root.tr("Aktualne połączenie")
                    subtitle.text: root.networkBadgeText()
                }
            }

            // Section: Interface & Language Packs
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: root.tr("Interfejs")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            // Collapsible / Expandable "Język interfejsu" selector
            ListItem {
                id: languageHeaderItem
                height: langHeaderLayout.height + divider.height
                onClicked: settingsPage.languageExpanded = !settingsPage.languageExpanded

                ListItemLayout {
                    id: langHeaderLayout
                    title.text: root.tr("Język interfejsu")
                    subtitle.text: {
                        var _rev = WhatsutI18n.revision
                        var nativeName = WhatsutI18n.currentNativeName
                        var locName = WhatsutI18n.currentLocalizedName
                        if (locName && locName !== nativeName) {
                            return locName + " (" + nativeName + ")"
                        }
                        return nativeName
                    }

                    Icon {
                        SlotsLayout.position: SlotsLayout.Trailing
                        width: units.gu(2.2)
                        height: units.gu(2.2)
                        name: settingsPage.languageExpanded ? "up" : "down"
                        color: root.waPrimary
                    }
                }
            }

            Column {
                id: languageDropdownCol
                width: parent.width
                visible: settingsPage.languageExpanded

                Repeater {
                    model: WhatsutI18n.availableLanguages

                    ListItem {
                        width: parent.width
                        height: langOptionLayout.height + divider.height
                        color: WhatsutI18n.language === modelData.code
                            ? Qt.rgba(0.03, 0.37, 0.33, 0.10)
                            : Qt.rgba(0, 0, 0, 0.02)

                        onClicked: {
                            WhatsutI18n.setLanguage(modelData.code)
                            settingsPage.languageExpanded = false
                            WhatsutBridge.call("update_settings", { "language": modelData.code })
                        }

                        ListItemLayout {
                            id: langOptionLayout
                            padding.leading: units.gu(3.5)
                            title.text: modelData.localizedName
                            title.font.bold: WhatsutI18n.language === modelData.code
                            subtitle.text: modelData.nativeName + " • " + modelData.code.toUpperCase()

                            Icon {
                                SlotsLayout.position: SlotsLayout.Trailing
                                visible: WhatsutI18n.language === modelData.code
                                width: units.gu(2.2)
                                height: units.gu(2.2)
                                name: "tick"
                                color: root.waPrimary
                            }
                        }
                    }
                }
            }

            // Section: Auto-download on Wi-Fi
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: root.tr("Automatyczne pobieranie (Wi-Fi)")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: root.tr("Zdjęcia")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.wifiImages
                        onCheckedChanged: { settingsPage.wifiImages = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Audio")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.wifiAudio
                        onCheckedChanged: { settingsPage.wifiAudio = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Wideo")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.wifiVideo
                        onCheckedChanged: { settingsPage.wifiVideo = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Dokumenty")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.wifiDocuments
                        onCheckedChanged: { settingsPage.wifiDocuments = checked; settingsPage.saveSettings() }
                    }
                }
            }

            // Section: Auto-download on Mobile Data
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: root.tr("Automatyczne pobieranie (Dane komórkowe)")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: root.tr("Zdjęcia")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.mobileImages
                        onCheckedChanged: { settingsPage.mobileImages = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Audio")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.mobileAudio
                        onCheckedChanged: { settingsPage.mobileAudio = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Wideo")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.mobileVideo
                        onCheckedChanged: { settingsPage.mobileVideo = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Dokumenty")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.mobileDocuments
                        onCheckedChanged: { settingsPage.mobileDocuments = checked; settingsPage.saveSettings() }
                    }
                }
            }

            // Section: Allow Upload on Mobile Data
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: root.tr("Wysyłanie przez dane komórkowe")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: root.tr("Zdjęcia")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.uploadMobileImages
                        onCheckedChanged: { settingsPage.uploadMobileImages = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Audio")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.uploadMobileAudio
                        onCheckedChanged: { settingsPage.uploadMobileAudio = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Wideo")
                    subtitle.text: root.tr("Gdy wyłączone, filmy czekają w kolejce na Wi-Fi")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.uploadMobileVideo
                        onCheckedChanged: { settingsPage.uploadMobileVideo = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: root.tr("Dokumenty")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.uploadMobileDocuments
                        onCheckedChanged: { settingsPage.uploadMobileDocuments = checked; settingsPage.saveSettings() }
                    }
                }
            }

            // Section: History Sync
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: root.tr("Synchronizacja historii")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: root.tr("Synchronizuj pełną historię przez Wi-Fi")
                    subtitle.text: root.tr("Automatycznie pobieraj pełną historię rozmów po połączeniu z Wi-Fi")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.syncHistoryOnWiFi
                        onCheckedChanged: { settingsPage.syncHistoryOnWiFi = checked; settingsPage.saveSettings() }
                    }
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: root.tr("Synchronizuj pełną historię na danych kom.")
                    subtitle.text: root.tr("Wyłączone: pobiera tylko tekst z ostatnich 24h")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.syncHistoryOnMobile
                        onCheckedChanged: { settingsPage.syncHistoryOnMobile = checked; settingsPage.saveSettings() }
                    }
                }
            }

            ListItem {
                height: wifiSyncCol.height + units.gu(2.4)
                Column {
                    id: wifiSyncCol
                    anchors {
                        left: parent.left
                        right: parent.right
                        verticalCenter: parent.verticalCenter
                        margins: units.gu(2)
                    }
                    spacing: units.gu(1.0)

                    Button {
                        width: parent.width
                        color: root.waPrimary
                        iconName: "reload"
                        text: settingsPage.historySyncRunning
                            ? root.tr("Synchronizowanie historii przez Wi-Fi...")
                            : root.tr("Synchronizuj historię przez Wi-Fi")
                        enabled: WhatsutBridge.daemonConnected
                            && WhatsutBridge.loggedIn
                            && WhatsutBridge.waConnected
                            && WhatsutBridge.networkType === "wifi"
                            && !settingsPage.historySyncRunning
                        onClicked: {
                            settingsPage.historyErrorCode = ""
                            settingsPage.wifiSyncReqId = WhatsutBridge.call("sync_history_wifi", { "count": 50 })
                        }
                    }

                    Row {
                        width: parent.width
                        spacing: units.gu(1)
                        visible: settingsPage.historySyncStatusText().length > 0

                        ActivityIndicator {
                            visible: settingsPage.historySyncRunning
                            running: settingsPage.historySyncRunning
                            width: units.gu(2.2)
                            height: units.gu(2.2)
                            anchors.verticalCenter: parent.verticalCenter
                        }

                        Label {
                            width: settingsPage.historySyncRunning ? (parent.width - units.gu(3.2)) : parent.width
                            wrapMode: Text.WordWrap
                            fontSize: "small"
                            color: settingsPage.historySyncPhase === "error"
                                ? "#C62828"
                                : (settingsPage.historySyncPhase === "done" ? "#2E7D32" : theme.palette.normal.backgroundSecondaryText)
                            text: settingsPage.historySyncStatusText()
                        }
                    }
                }
            }

            // Section: Background & Notifications
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: root.tr("Praca w tle i powiadomienia")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                height: bgInfoCol.height + units.gu(2.4)
                Column {
                    id: bgInfoCol
                    anchors {
                        left: parent.left
                        right: parent.right
                        verticalCenter: parent.verticalCenter
                        margins: units.gu(2)
                    }
                    spacing: units.gu(1.2)

                    Label {
                        width: parent.width
                        wrapMode: Text.WordWrap
                        fontSize: "small"
                        color: theme.palette.normal.backgroundSecondaryText
                        text: root.tr("Ubuntu Touch domyślnie usypia aplikacje w tle. Aby odbierać powiadomienia bez ręcznej konfiguracji terminala, włącz „Prevent app suspension” dla WhatsUT w aplikacji UT Tweak Tool (z OpenStore).")
                    }

                    Button {
                        width: parent.width
                        color: root.waPrimary
                        text: root.tr("Testuj powiadomienie (dźwięk + znacznik)")
                        onClicked: WhatsutBridge.call("test_notification")
                    }

                    Button {
                        id: copySystemdBtn
                        width: parent.width
                        property bool copiedCmd: false
                        text: copiedCmd ? root.tr("Skopiowano komendę usługi w tle ✓") : root.tr("Kopiuj komendę usługi w tle (opcjonalnie)")
                        onClicked: {
                            var cmd = "APP_DIR=$(readlink -f $(click info whatsut.stanislawtlolka.whatsut | sed -n 's/.*\"_directory\": \"\\([^\"]*\\)\".*/\\1/p')); mkdir -p ~/.config/systemd/user && printf '[Unit]\\nDescription=WhatsUT Background Daemon\\nAfter=network.target\\n\\n[Service]\\nExecStart=%s/bin/whatsut-daemon\\nRestart=always\\nRestartSec=3\\n\\n[Install]\\nWantedBy=default.target\\n' \"$(dirname \"$APP_DIR\")/current\" > ~/.config/systemd/user/whatsut-daemon.service && systemctl --user daemon-reload && systemctl --user enable --now whatsut-daemon.service"
                            WhatsutBridge.copyToClipboard(cmd)
                            copiedCmd = true
                        }
                    }
                }
            }

            // Section: Account
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: root.tr("Konto")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                visible: WhatsutBridge.loggedIn
                ListItemLayout {
                    title.text: root.tr("Zalogowane konto")
                    subtitle.text: WhatsutBridge.ownJid || "-"
                }
            }

            Item {
                width: parent.width
                height: units.gu(8)
                visible: WhatsutBridge.loggedIn

                Button {
                    anchors {
                        left: parent.left
                        right: parent.right
                        verticalCenter: parent.verticalCenter
                        margins: units.gu(2)
                    }
                    color: "#C62828"
                    text: root.tr("Wyloguj urządzenie")
                    onClicked: PopupUtils.open(logoutConfirmComponent)
                }
            }
        }
    }

    Component {
        id: logoutConfirmComponent
        Dialog {
            id: logoutDialog
            title: root.tr("Wylogować WhatsUT?")
            text: root.tr("Spowoduje to rozłączenie sesji urządzenia towarzyszącego. Aby ponownie korzystać z aplikacji, konieczne będzie sparowanie kodem.")

            Button {
                text: root.tr("Wyloguj")
                color: "#C62828"
                onClicked: {
                    WhatsutBridge.call("logout")
                    PopupUtils.close(logoutDialog)
                }
            }
            Button {
                text: root.tr("Anuluj")
                onClicked: PopupUtils.close(logoutDialog)
            }
        }
    }
}
