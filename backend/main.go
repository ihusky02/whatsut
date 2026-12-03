package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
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

	configDir = filepath.Join(xdgConfig, appPackageName)
	dataDir = filepath.Join(xdgData, appPackageName)
	mediaDir = filepath.Join(xdgCache, appPackageName, "media")
	return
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

	callMgr := NewCallManager(waClient)
	waClient.SetCallManager(callMgr)

	ipcServer := NewIPCServer(socketPath, waClient, mediaMgr, callMgr)
	notifier := NewLomiriNotifier(appPackageName)

	// Wire notifications & cross-component callbacks
	mediaMgr.SetUpdateCallback(func(msg StoredMessage) {
		ipcServer.Broadcast("media_updated", msg)
	})

	waClient.SetRealtimeCallbacks(
		func(p ContactPresence) {
			ipcServer.Broadcast("presence_updated", p)
		},
		func(r ReceiptUpdate) {
			ipcServer.Broadcast("receipt_updated", r)
		},
		func(rx ReactionUpdate) {
			ipcServer.Broadcast("reaction_updated", rx)
		},
	)

	waClient.SetChatDeletedCallback(func(chatJID string) {
		ipcServer.Broadcast("chat_deleted", map[string]string{"jid": chatJID})
	})

	waClient.SetHistorySyncStatusCallback(func(st HistorySyncStatus) {
		ipcServer.Broadcast("history_sync_status", st)
	})

	callMgr.SetCallbacks(
		func(st CallStateSnapshot) {
			ipcServer.Broadcast("call_state_changed", st)
		},
		func(title, body, chatJID string) {
			notifier.NotifyMessage(title, body, chatJID, waClient.TotalUnreadCount())
		},
	)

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
		func(chatJIDs []string) {
			ipcServer.Broadcast("history_synced", map[string]interface{}{"chat_jids": chatJIDs})
		},
		func(jid string) {
			ipcServer.Broadcast("pairing_success", map[string]string{"jid": jid})
		},
		func(errMsg string) {
			ipcServer.Broadcast("pairing_error", map[string]string{"message": errMsg})
		},
		func(title, body, chatJID string, unreadTotal int) {
			notifier.NotifyMessage(title, body, chatJID, unreadTotal)
		},
		func(chatJID string, unreadTotal int) {
			notifier.ClearChatNotification(chatJID, unreadTotal)
		},
		func(chatJID string) bool {
			return ipcServer.IsViewingChat(chatJID)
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

	// Register with Lomiri PushNotifications (adds app to System Settings -> Notifications) and sync badge
	go notifier.Register()
	notifier.UpdateBadge(waClient.TotalUnreadCount())

	waClient.Start()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	sig := <-sigCh
	log.Printf("[whatsut-daemon] received signal %v, shutting down cleanly...", sig)
	cancel()
}
