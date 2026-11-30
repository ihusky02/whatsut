import QtQuick 2.12
import Lomiri.Components 1.3
import Lomiri.Components.Popups 1.3

Page {
    id: settingsPage
    objectName: "settingsPage"

    property int loadReqId: -1
    property bool loaded: false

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

    property bool syncHistoryOnMobile: false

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
            "sync_history_on_mobile": syncHistoryOnMobile
        })
    }

    header: PageHeader {
        id: header
        title: i18n.tr("Ustawienia sieci i multimediów")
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
                syncHistoryOnMobile = !!result.sync_history_on_mobile
                loaded = true
            }
        }
    }

    Component.onCompleted: {
        loadReqId = WhatsutBridge.call("get_settings")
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
                    title.text: i18n.tr("Aktualne połączenie")
                    subtitle.text: root.networkBadgeText()
                }
            }

            // Section: Auto-download on Wi-Fi
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: i18n.tr("Automatyczne pobieranie (Wi-Fi)")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Zdjęcia")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.wifiImages
                        onCheckedChanged: { settingsPage.wifiImages = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Audio")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.wifiAudio
                        onCheckedChanged: { settingsPage.wifiAudio = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Wideo")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.wifiVideo
                        onCheckedChanged: { settingsPage.wifiVideo = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Dokumenty")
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
                    text: i18n.tr("Automatyczne pobieranie (Dane komórkowe)")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Zdjęcia")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.mobileImages
                        onCheckedChanged: { settingsPage.mobileImages = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Audio")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.mobileAudio
                        onCheckedChanged: { settingsPage.mobileAudio = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Wideo")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.mobileVideo
                        onCheckedChanged: { settingsPage.mobileVideo = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Dokumenty")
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
                    text: i18n.tr("Wysyłanie przez dane komórkowe")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Zdjęcia")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.uploadMobileImages
                        onCheckedChanged: { settingsPage.uploadMobileImages = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Audio")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.uploadMobileAudio
                        onCheckedChanged: { settingsPage.uploadMobileAudio = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Wideo")
                    subtitle.text: i18n.tr("Gdy wyłączone, filmy czekają w kolejce na Wi-Fi")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.uploadMobileVideo
                        onCheckedChanged: { settingsPage.uploadMobileVideo = checked; settingsPage.saveSettings() }
                    }
                }
            }
            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Dokumenty")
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
                    text: i18n.tr("Synchronizacja historii")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                ListItemLayout {
                    title.text: i18n.tr("Synchronizuj pełną historię na danych kom.")
                    subtitle.text: i18n.tr("Wyłączone: pobiera tylko tekst z ostatnich 24h")
                    Switch {
                        SlotsLayout.position: SlotsLayout.Trailing
                        checked: settingsPage.syncHistoryOnMobile
                        onCheckedChanged: { settingsPage.syncHistoryOnMobile = checked; settingsPage.saveSettings() }
                    }
                }
            }

            // Section: Background & Notifications
            ListItem {
                height: units.gu(4.5)
                color: "#EEEEEE"
                Label {
                    anchors { left: parent.left; leftMargin: units.gu(2); verticalCenter: parent.verticalCenter }
                    text: i18n.tr("Praca w tle i powiadomienia")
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
                        text: i18n.tr("Ubuntu Touch domyślnie usypia aplikacje w tle. Aby odbierać powiadomienia bez ręcznej konfiguracji terminala, włącz „Prevent app suspension” dla WhatsUT w aplikacji UT Tweak Tool (z OpenStore).")
                    }

                    Button {
                        width: parent.width
                        color: root.waPrimary
                        text: i18n.tr("Testuj powiadomienie (dźwięk + znacznik)")
                        onClicked: WhatsutBridge.call("test_notification")
                    }

                    Button {
                        id: copySystemdBtn
                        width: parent.width
                        property bool copiedCmd: false
                        text: copiedCmd ? i18n.tr("Skopiowano komendę usługi w tle ✓") : i18n.tr("Kopiuj komendę usługi w tle (opcjonalnie)")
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
                    text: i18n.tr("Konto")
                    font.bold: true
                    color: root.waPrimary
                }
            }

            ListItem {
                visible: WhatsutBridge.loggedIn
                ListItemLayout {
                    title.text: i18n.tr("Zalogowane konto")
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
                    text: i18n.tr("Wyloguj urządzenie")
                    onClicked: PopupUtils.open(logoutConfirmComponent)
                }
            }
        }
    }

    Component {
        id: logoutConfirmComponent
        Dialog {
            id: logoutDialog
            title: i18n.tr("Wylogować WhatsUT?")
            text: i18n.tr("Spowoduje to rozłączenie sesji urządzenia towarzyszącego. Aby ponownie korzystać z aplikacji, konieczne będzie sparowanie kodem.")

            Button {
                text: i18n.tr("Wyloguj")
                color: "#C62828"
                onClicked: {
                    WhatsutBridge.call("logout")
                    PopupUtils.close(logoutDialog)
                }
            }
            Button {
                text: i18n.tr("Anuluj")
                onClicked: PopupUtils.close(logoutDialog)
            }
        }
    }
}
