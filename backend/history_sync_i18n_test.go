package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSettingsWiFiHistorySyncAndLanguageDefaults(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := InitAppDB(filepath.Join(tmpDir, "app.db"))
	if err != nil {
		t.Fatalf("InitAppDB failed: %v", err)
	}
	defer db.Close()

	settingsPath := filepath.Join(tmpDir, "settings.json")
	mediaDir := filepath.Join(tmpDir, "media")
	netMon := NewNetworkMonitor()

	// Simulate an older settings.json without sync_history_on_wifi and language keys
	legacy := map[string]interface{}{
		"sync_history_on_mobile": false,
	}
	raw, _ := json.Marshal(legacy)
	if err := os.WriteFile(settingsPath, raw, 0o600); err != nil {
		t.Fatalf("write legacy settings failed: %v", err)
	}

	mm, err := NewMediaManager(settingsPath, mediaDir, db, netMon)
	if err != nil {
		t.Fatalf("NewMediaManager failed: %v", err)
	}

	st := mm.GetSettings()
	if !st.SyncHistoryOnWiFi {
		t.Fatalf("expected SyncHistoryOnWiFi=true by default for legacy settings.json")
	}
	if st.SyncHistoryOnMobile {
		t.Fatalf("expected SyncHistoryOnMobile=false")
	}
	if st.Language != "pl" {
		t.Fatalf("expected default language 'pl', got %q", st.Language)
	}

	// Verify ShouldSyncFullHistory across Wi-Fi / Mobile / None
	netMon.setType(NetworkTypeWiFi)
	if !mm.ShouldSyncFullHistory() {
		t.Fatalf("expected ShouldSyncFullHistory=true on Wi-Fi when SyncHistoryOnWiFi=true")
	}

	st.SyncHistoryOnWiFi = false
	st.Language = "de"
	if err := mm.UpdateSettings(st); err != nil {
		t.Fatalf("UpdateSettings failed: %v", err)
	}
	if mm.ShouldSyncFullHistory() {
		t.Fatalf("expected ShouldSyncFullHistory=false on Wi-Fi when SyncHistoryOnWiFi=false")
	}

	netMon.setType(NetworkTypeMobile)
	if mm.ShouldSyncFullHistory() {
		t.Fatalf("expected ShouldSyncFullHistory=false on Mobile when SyncHistoryOnMobile=false")
	}
	st.SyncHistoryOnMobile = true
	_ = mm.UpdateSettings(st)
	if !mm.ShouldSyncFullHistory() {
		t.Fatalf("expected ShouldSyncFullHistory=true on Mobile when SyncHistoryOnMobile=true")
	}

	netMon.setType(NetworkTypeNone)
	if mm.ShouldSyncFullHistory() {
		t.Fatalf("expected ShouldSyncFullHistory=false when offline")
	}
	if mm.CurrentLanguage() != "de" {
		t.Fatalf("expected CurrentLanguage()='de', got %q", mm.CurrentLanguage())
	}
}

func TestSyncHistoryOverWiFiGuards(t *testing.T) {
	tmpDir := t.TempDir()
	db, err := InitAppDB(filepath.Join(tmpDir, "app.db"))
	if err != nil {
		t.Fatalf("InitAppDB failed: %v", err)
	}
	defer db.Close()

	netMon := NewNetworkMonitor()
	netMon.setType(NetworkTypeMobile)
	mm, err := NewMediaManager(filepath.Join(tmpDir, "settings.json"), filepath.Join(tmpDir, "media"), db, netMon)
	if err != nil {
		t.Fatalf("NewMediaManager failed: %v", err)
	}

	wc := &WAClient{
		ctx:      context.Background(),
		appDB:    db,
		netMon:   netMon,
		mediaMgr: mm,
	}

	st, err := wc.SyncHistoryOverWiFi(context.Background(), 50)
	if err == nil || st.ErrorCode != "not_connected" {
		t.Fatalf("expected not_connected error when WA client is nil, got status=%+v err=%v", st, err)
	}
}

func TestBackendLanguagePacks(t *testing.T) {
	langs := []string{"en", "pl", "ru", "de", "da", "fr"}
	keys := []string{"media_image", "media_video", "media_audio", "media_document", "reaction_msg", "reaction_snippet", "test_notif_title", "test_notif_body"}
	for _, lang := range langs {
		if NormalizeLanguage(lang) != lang {
			t.Fatalf("NormalizeLanguage(%q) != %q", lang, lang)
		}
		for _, k := range keys {
			val := BackendText(lang, k)
			if val == "" || val == k {
				t.Fatalf("missing backend translation for lang=%s key=%s", lang, k)
			}
		}
	}
	if NormalizeLanguage("xx_UNKNOWN") != "pl" {
		t.Fatalf("expected unknown language fallback to 'pl'")
	}
}
