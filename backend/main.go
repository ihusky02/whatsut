package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/godbus/dbus/v5"
)

const appPackageName = "whatsut.stanislawtlolka.whatsut"

func resolvePaths() (socketPath, configDir, dataDir, mediaDir string) {
	runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
	if runtimeDir == "" {
		runtimeDir = fmt.Sprintf("/tmp/whatsut-%d", os.Getuid())
	}
	// AppArmor on Ubuntu Touch allows mrwkl inside $XDG_RUNTIME_DIR/<app_pkgname>/
	socketPath = filepath.Join(runtimeDir, appPackageName, "whatsut.sock")

	home, _ := os.UserHomeDir()
	xdgConfig := os.Getenv("XDG_CONFIG_HOME")
	if xdgConfig == "" {
		xdgConfig = filepath.Join(home, ".config")
	}
	xdgData := os.Getenv("XDG_DATA_HOME")
	if xdgData == "" {
		xdgData = filepath.Join(home, ".local", "share")
	}
	xdgCache := os.Getenv("XDG_CACHE_HOME")
	if xdgCache == "" {
		xdgCache = filepath.Join(home, ".cache")
	}

	// Use AppArmor-compatible click package namespace (whatsut.developer)
	// so both confined click launches and unconfined systemd --user share state.
	configDir = filepath.Join(xdgConfig, appPackageName)
	dataDir = filepath.Join(xdgData, appPackageName)
	mediaDir = filepath.Join(xdgCache, appPackageName, "media")
	return
}

// sendLomiriNotification emits a system notification via org.freedesktop.Notifications
// when the QML UI is inactive (0 connected clients on the UNIX socket).
func sendLomiriNotification(title, body string) {
	conn, err := dbus.SessionBus()
	if err != nil {
		log.Printf("[notify] session D-Bus unavailable: %v", err)
		return
	}
	obj := conn.Object("org.freedesktop.Notifications", dbus.ObjectPath("/org/freedesktop/Notifications"))
	hints := map[string]dbus.Variant{
		"desktop-entry": dbus.MakeVariant("whatsut"),
		"category":      dbus.MakeVariant("im.received"),
	}
	call := obj.Call(
		"org.freedesktop.Notifications.Notify",
		0,
		"whatsut",      // app_name
		uint32(0),      // replaces_id
		"whatsut",      // app_icon
		title,          // summary
		body,           // body
		[]string{},     // actions
		hints,          // hints
		int32(5000),    // expire_timeout (ms)
	)
	if call.Err != nil {
		log.Printf("[notify] org.freedesktop.Notifications.Notify failed: %v", call.Err)
	}
}

func main() {
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)
	log.Printf("[whatsut-daemon] starting...")

	socketPath, configDir, dataDir, mediaDir := resolvePaths()
	for _, dir := range []string{configDir, dataDir, mediaDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			log.Fatalf("[whatsut-daemon] failed to create directory %s: %v", dir, err)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	appDB, err := InitAppDB(filepath.Join(dataDir, "whatsut_app.db"))
	if err != nil {
		log.Fatalf("[whatsut-daemon] failed to initialize app DB: %v", err)
	}
	defer appDB.Close()

	netMon := NewNetworkMonitor()
	_ = netMon.Start(ctx)

	settingsPath := filepath.Join(configDir, "settings.json")
	mediaMgr, err := NewMediaManager(settingsPath, mediaDir, appDB, netMon)
	if err != nil {
		log.Fatalf("[whatsut-daemon] failed to initialize media manager: %v", err)
	}

	sessionDBPath := filepath.Join(dataDir, "whatsapp_session.db")
	waClient, err := NewWAClient(ctx, sessionDBPath, appDB, netMon, mediaMgr)
	if err != nil {
		log.Fatalf("[whatsut-daemon] failed to initialize WhatsApp client: %v", err)
	}
	defer waClient.Close()

	ipcServer := NewIPCServer(socketPath, waClient, mediaMgr)

	// Wire notifications & cross-component callbacks
	mediaMgr.SetUpdateCallback(func(msg StoredMessage) {
		ipcServer.Broadcast("media_updated", msg)
	})

	waClient.SetCallbacks(
		func(st DaemonStatus) {
			ipcServer.Broadcast("status_changed", st)
		},
		func(msg StoredMessage) {
			ipcServer.Broadcast("new_message", msg)
			ipcServer.Broadcast("chats_updated", map[string]string{"jid": msg.ChatJID})
		},
		func() {
			ipcServer.Broadcast("chats_updated", map[string]bool{"refresh": true})
		},
		func(jid string) {
			ipcServer.Broadcast("pairing_success", map[string]string{"jid": jid})
		},
		func(title, body, chatJID string) {
			if ipcServer.ActiveClientCount() == 0 {
				sendLomiriNotification(title, body)
			}
		},
	)

	netMon.OnChange(func(prev, curr NetworkType) {
		ipcServer.Broadcast("network_changed", map[string]string{
			"previous": string(prev),
			"current":  string(curr),
		})
		waClient.OnNetworkChanged(prev, curr)
	})

	if err := ipcServer.Start(ctx); err != nil {
		log.Fatalf("[whatsut-daemon] failed to start IPC server: %v", err)
	}

	waClient.Start()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("[whatsut-daemon] received signal %v, shutting down cleanly...", sig)
	cancel()
}
