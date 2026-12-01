# WhatsUT

**WhatsUT** to nieoficjalny, lekki natywny klient sieci WhatsApp dla **Ubuntu Touch (Lomiri / ARM64)**, zbudowany z myślą o minimalnym zużyciu pamięci RAM, pełnej izolacji AppArmor oraz stabilnej pracy w tle.

> **Zastrzeżenie**: WhatsUT jest niezależnym projektem open-source i nie jest powiązany ani wspierany przez WhatsApp LLC / Meta Platforms, Inc.

## Architektura

```text
[ Warstwa UI: QML / Lomiri.Components 1.3 + cienki host Qt5 (QLocalSocket) ]
       |
       |  JSON-RPC 2.0 przez lokalne gniazdo UNIX:
       |  $XDG_RUNTIME_DIR/whatsut.stanislawtlolka.whatsut/whatsut.sock
       v
[ Warstwa Backend: Demon Go (whatsmeow + SQLite CGO) ]
       |
       +---> Systemowy D-Bus: org.freedesktop.NetworkManager
       +---> Sesyjny D-Bus: com.lomiri.connectivity1.NetworkingStatus (fallback w AppArmor)
       +---> Sesyjny D-Bus: org.freedesktop.Notifications (powiadomienia Lomiri)
       +---> Serwery WhatsApp (Multi-Device / Noise + Signal)
```

## Kluczowe funkcje

* **Logowanie bez kodu QR (Pairing Code)**: 8-znakowy kod alfanumeryczny (`PairPhone`) z przyciskiem **Kopiuj do schowka**.
* **Świadomość sieci (Wi-Fi vs Dane komórkowe)**:
  * Automatyczne wykrywanie typu sieci i reconnect WebSocket z algorytmem exponential backoff (`2s → 4s → 8s → max 30s`).
* **Silnik reguł multimediów (`settings.json`)**:
  * Niezależne przełączniki pobierania dla Wi-Fi i danych komórkowych (`images`, `audio`, `video`, `documents`).
  * Leniwe pobieranie załączników (`PENDING_DOWNLOAD`) z podglądem `JPEGThumbnail` i pobieraniem na żądanie.
  * Kolejka wysyłania `WAITING_FOR_WIFI` z automatycznym wysłaniem po powrocie do Wi-Fi.
  * Odkładanie pełnej synchronizacji historii na danych komórkowych + dociąganie starszej historii na żądanie (`Załaduj starsze wiadomości`).
* **Pełna synchronizacja nazw**: obsługa książki kontaktów (`ContactStore`), mapowań `@lid` ↔ numer telefonu oraz nazw grup (`GetJoinedGroups`).
* **Praca w tle i powiadomienia**: usługa `systemd --user` oraz natywne powiadomienia Lomiri, gdy okno QML jest zamknięte.

## Budowanie paczki ARM64 (`.click`)

Wymagane narzędzia: `clickable` (≥ 8.0) oraz `docker`.

```bash
clickable build --arch arm64
```

Wynikowa paczka `.click` powstaje w:
`build/aarch64-linux-gnu/app/whatsut.stanislawtlolka.whatsut_0.1.5_arm64.click`

## Instalacja na telefonie Ubuntu Touch (ARM64)

```bash
# Przez USB / ADB:
clickable install --arch arm64

# Lub lokalnie na telefonie:
gdbus call --system --dest com.lomiri.click --object-path /com/lomiri/click \
  --method com.lomiri.click.Install /home/phablet/Downloads/whatsut.stanislawtlolka.whatsut_0.1.5_arm64.click
```

### Aktywacja demona w tle (`systemd --user`)

```bash
mkdir -p ~/.config/systemd/user
cp systemd/whatsut-daemon.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now whatsut-daemon.service
```

## Licencja

Projekt jest udostępniany na licencji **GNU General Public License v3.0** — szczegóły w pliku [LICENSE](LICENSE).

Autor: **Stanisław Tlołka** (`stanislawtlolka@gmail.com`)  
Repozytorium: https://github.com/ihusky02/whatsut
