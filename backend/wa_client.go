package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "github.com/mattn/go-sqlite3"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

// ChatSummary is returned to the QML ChatListPage.
type ChatSummary struct {
	JID           string `json:"jid"`
	Name          string `json:"name"`
	LastMessage   string `json:"last_message"`
	LastTimestamp int64  `json:"last_timestamp"`
	UnreadCount   int    `json:"unread_count"`
	Archived      bool   `json:"archived"`
	Muted         bool   `json:"muted"`
	Pinned        bool   `json:"pinned"`
}

const (
	ReceiptStatusSent      = "SENT"
	ReceiptStatusDelivered = "DELIVERED"
	ReceiptStatusRead      = "READ"
)

// StoredMessage represents a single chat message with optional media metadata.
type StoredMessage struct {
	ID            string `json:"id"`
	OldID         string `json:"old_id,omitempty"`
	ChatJID       string `json:"chat_jid"`
	Sender        string `json:"sender"`
	SenderName    string `json:"sender_name"`
	FromMe        bool   `json:"from_me"`
	Timestamp     int64  `json:"timestamp"`
	Text          string `json:"text"`
	MediaType     string `json:"media_type"`
	MimeType      string `json:"mime_type"`
	FileName      string `json:"file_name"`
	FileSize      uint64 `json:"file_size"`
	ThumbnailB64  string `json:"thumbnail_b64"`
	MediaStatus   string `json:"media_status"`
	LocalPath     string `json:"local_path"`
	ReceiptStatus string `json:"receipt_status"`
	Reactions     string `json:"reactions"`
}

// ReactionUpdate notifies the QML UI that reactions on a message changed.
type ReactionUpdate struct {
	ChatJID   string `json:"chat_jid"`
	MessageID string `json:"message_id"`
	Reactions string `json:"reactions"`
}

// ContactPresence represents live online/last-seen/typing state for a 1-on-1 contact.
type ContactPresence struct {
	JID       string `json:"jid"`
	Online    bool   `json:"online"`
	LastSeen  int64  `json:"last_seen"`
	ChatState string `json:"chat_state"` // "", "composing", "recording"
	Known     bool   `json:"known"`
}

// ReceiptUpdate notifies the QML UI that outgoing messages reached DELIVERED or READ.
type ReceiptUpdate struct {
	ChatJID    string   `json:"chat_jid"`
	MessageIDs []string `json:"message_ids"`
	Status     string   `json:"status"`
}

// DaemonStatus is sent to the QML UI on startup and whenever connection/network changes.
type DaemonStatus struct {
	Connected   bool        `json:"connected"`
	LoggedIn    bool        `json:"logged_in"`
	JID         string      `json:"jid"`
	NetworkType NetworkType `json:"network_type"`
}

// HistorySyncStatus reports the state and progress of Wi-Fi history synchronization.
type HistorySyncStatus struct {
	Running         bool   `json:"running"`
	Phase           string `json:"phase"`
	DeferredFlushed int    `json:"deferred_flushed"`
	ChatsRequested  int    `json:"chats_requested"`
	ChatsTotal      int    `json:"chats_total"`
	PendingDeferred int    `json:"pending_deferred"`
	ErrorCode       string `json:"error_code,omitempty"`
}

type WAClient struct {
	mu           sync.RWMutex
	ctx          context.Context
	cancel       context.CancelFunc
	client       *whatsmeow.Client
	container    *sqlstore.Container
	appDB        *sql.DB
	netMon       *NetworkMonitor
	mediaMgr     *MediaManager
	callMgr      *CallManager
	reconnecting bool
	loggedOut    bool
	qrReadyCh    chan struct{}

	presenceMu  sync.RWMutex
	presenceMap map[string]ContactPresence

	historySyncMu       sync.Mutex
	historySyncStatus   HistorySyncStatus
	onHistorySyncStatus func(HistorySyncStatus)

	onStatusChange   func(DaemonStatus)
	onNewMessage     func(StoredMessage)
	onChatsUpdated   func()
	onHistorySynced  func(chatJIDs []string)
	onPairSuccess    func(jid string)
	onPairError      func(msg string)
	onNotifyLomiri   func(title, body, chatJID string, unreadTotal int)
	onMarkRead       func(chatJID string, unreadTotal int)
	onPresenceUpdate func(ContactPresence)
	onReceiptUpdate  func(ReceiptUpdate)
	onReactionUpdate func(ReactionUpdate)
	onChatDeleted    func(chatJID string)
	isViewingChat    func(chatJID string) bool
}

func InitAppDB(dbPath string) (*sql.DB, error) {
	db, err := sql.Open("sqlite3", fmt.Sprintf("file:%s?_journal_mode=WAL&_busy_timeout=5000&_foreign_keys=on", dbPath))
	if err != nil {
		return nil, err
	}
	schema := `
	CREATE TABLE IF NOT EXISTS chats (
		jid TEXT PRIMARY KEY,
		name TEXT NOT NULL DEFAULT '',
		last_message TEXT NOT NULL DEFAULT '',
		last_timestamp INTEGER NOT NULL DEFAULT 0,
		unread_count INTEGER NOT NULL DEFAULT 0,
		archived INTEGER NOT NULL DEFAULT 0,
		muted INTEGER NOT NULL DEFAULT 0,
		pinned INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE IF NOT EXISTS messages (
		id TEXT PRIMARY KEY,
		chat_jid TEXT NOT NULL,
		sender TEXT NOT NULL DEFAULT '',
		sender_name TEXT NOT NULL DEFAULT '',
		from_me INTEGER NOT NULL DEFAULT 0,
		timestamp INTEGER NOT NULL DEFAULT 0,
		text TEXT NOT NULL DEFAULT '',
		media_type TEXT NOT NULL DEFAULT '',
		mime_type TEXT NOT NULL DEFAULT '',
		file_name TEXT NOT NULL DEFAULT '',
		file_size INTEGER NOT NULL DEFAULT 0,
		direct_path TEXT NOT NULL DEFAULT '',
		media_key BLOB,
		file_sha256 BLOB,
		file_enc_sha256 BLOB,
		thumbnail_b64 TEXT NOT NULL DEFAULT '',
		media_status TEXT NOT NULL DEFAULT 'NONE',
		local_path TEXT NOT NULL DEFAULT '',
		receipt_status TEXT NOT NULL DEFAULT 'SENT'
	);
	CREATE INDEX IF NOT EXISTS idx_messages_chat_ts ON messages(chat_jid, timestamp DESC);
	CREATE INDEX IF NOT EXISTS idx_messages_media_status ON messages(media_status);
	CREATE TABLE IF NOT EXISTS deferred_history_sync (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		payload BLOB NOT NULL,
		created_at INTEGER NOT NULL
	);
	CREATE TABLE IF NOT EXISTS message_reactions (
		message_id TEXT NOT NULL,
		chat_jid TEXT NOT NULL,
		sender_jid TEXT NOT NULL,
		emoji TEXT NOT NULL DEFAULT '',
		timestamp INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (message_id, sender_jid)
	);
	CREATE INDEX IF NOT EXISTS idx_reactions_msg ON message_reactions(message_id);
	`
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	// Migrate existing databases to add newer columns safely
	_, _ = db.Exec(`ALTER TABLE messages ADD COLUMN receipt_status TEXT NOT NULL DEFAULT 'SENT'`)
	_, _ = db.Exec(`ALTER TABLE chats ADD COLUMN archived INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE chats ADD COLUMN muted INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE chats ADD COLUMN pinned INTEGER NOT NULL DEFAULT 0`)
	return db, nil
}

func NewWAClient(ctx context.Context, sessionDBPath string, appDB *sql.DB, netMon *NetworkMonitor, mediaMgr *MediaManager) (*WAClient, error) {
	cctx, cancel := context.WithCancel(ctx)
	dbLog := waLog.Stdout("WA-DB", "WARN", true)
	container, err := sqlstore.New(cctx, "sqlite3", fmt.Sprintf("file:%s?_foreign_keys=on&_busy_timeout=5000", sessionDBPath), dbLog)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to open whatsmeow sqlstore: %w", err)
	}

	deviceStore, err := container.GetFirstDevice(cctx)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("failed to load device store: %w", err)
	}

	clientLog := waLog.Stdout("WA", "INFO", true)
	client := whatsmeow.NewClient(deviceStore, clientLog)

	wc := &WAClient{
		ctx:         cctx,
		cancel:      cancel,
		client:      client,
		container:   container,
		appDB:       appDB,
		netMon:      netMon,
		mediaMgr:    mediaMgr,
		presenceMap: make(map[string]ContactPresence),
	}

	client.AddEventHandler(wc.handleEvent)
	mediaMgr.SetWAClient(wc)
	return wc, nil
}

func (wc *WAClient) SetCallManager(cm *CallManager) {
	wc.mu.Lock()
	wc.callMgr = cm
	wc.mu.Unlock()
}

func (wc *WAClient) SetRealtimeCallbacks(
	onPresence func(ContactPresence),
	onReceipt func(ReceiptUpdate),
	onReaction func(ReactionUpdate),
) {
	wc.mu.Lock()
	wc.onPresenceUpdate = onPresence
	wc.onReceiptUpdate = onReceipt
	wc.onReactionUpdate = onReaction
	wc.mu.Unlock()
}

func (wc *WAClient) SetChatDeletedCallback(onDeleted func(chatJID string)) {
	wc.mu.Lock()
	wc.onChatDeleted = onDeleted
	wc.mu.Unlock()
}

func (wc *WAClient) SetHistorySyncStatusCallback(onStatus func(HistorySyncStatus)) {
	wc.mu.Lock()
	wc.onHistorySyncStatus = onStatus
	wc.mu.Unlock()
}

func (wc *WAClient) SetCallbacks(
	onStatus func(DaemonStatus),
	onNewMsg func(StoredMessage),
	onChats func(),
	onHistory func([]string),
	onPair func(string),
	onPairErr func(string),
	onNotify func(title, body, chatJID string, unreadTotal int),
	onMarkRead func(chatJID string, unreadTotal int),
	isViewing func(chatJID string) bool,
) {
	wc.mu.Lock()
	wc.onStatusChange = onStatus
	wc.onNewMessage = onNewMsg
	wc.onChatsUpdated = onChats
	wc.onHistorySynced = onHistory
	wc.onPairSuccess = onPair
	wc.onPairError = onPairErr
	wc.onNotifyLomiri = onNotify
	wc.onMarkRead = onMarkRead
	wc.isViewingChat = isViewing
	wc.mu.Unlock()
}

func (wc *WAClient) Start() {
	if wc.client.Store.ID != nil {
		log.Printf("[wa] existing session found (%s); connecting...", wc.client.Store.ID.String())
		if wc.netMon.IsOnline() {
			go wc.reconnectWithBackoff()
		}
	} else {
		log.Printf("[wa] no paired session yet; waiting for pairing code request from UI")
	}
}

func (wc *WAClient) Close() {
	wc.cancel()
	if wc.client != nil {
		wc.client.Disconnect()
	}
}

func (wc *WAClient) OwnJIDString() string {
	if wc.client != nil && wc.client.Store != nil && wc.client.Store.ID != nil {
		return wc.client.Store.ID.ToNonAD().String()
	}
	return ""
}

func (wc *WAClient) Status() DaemonStatus {
	loggedIn := wc.client != nil && wc.client.Store != nil && wc.client.Store.ID != nil
	connected := wc.client != nil && wc.client.IsConnected()
	return DaemonStatus{
		Connected:   connected,
		LoggedIn:    loggedIn,
		JID:         wc.OwnJIDString(),
		NetworkType: wc.netMon.CurrentType(),
	}
}

// RequestPairingCode implements phone-number alphanumeric 8-char pairing (no QR required).
func (wc *WAClient) RequestPairingCode(ctx context.Context, rawPhone string) (string, error) {
	cleanPhone := sanitizePhoneNumber(rawPhone)
	if len(cleanPhone) < 7 {
		return "", errors.New("podaj poprawny numer telefonu w formacie międzynarodowym bez znaku plus (np. 48500123456)")
	}

	if wc.client.Store.ID != nil {
		return "", errors.New("urządzenie jest już sparowane; najpierw wyloguj się w Ustawieniach")
	}

	// Always start a fresh websocket session before PairPhone so we get the full 160-second pairing window
	if wc.client.IsConnected() {
		wc.client.Disconnect()
		time.Sleep(300 * time.Millisecond)
	}

	qrCh := make(chan struct{}, 1)
	wc.mu.Lock()
	wc.qrReadyCh = qrCh
	wc.mu.Unlock()

	if err := wc.client.Connect(); err != nil {
		return "", fmt.Errorf("nie udało się połączyć z serwerami WhatsApp: %w", err)
	}

	// Per whatsmeow docs: wait for the first *events.QR event before calling PairPhone
	select {
	case <-qrCh:
		log.Printf("[wa] QR handshake ready; requesting pairing code for %s", cleanPhone)
	case <-time.After(6 * time.Second):
		log.Printf("[wa] QR event wait timed out; proceeding with PairPhone")
	case <-ctx.Done():
		return "", ctx.Err()
	}

	code, err := wc.client.PairPhone(
		ctx,
		cleanPhone,
		true,
		whatsmeow.PairClientChrome,
		"Chrome (Linux)",
	)
	if err != nil {
		return "", fmt.Errorf("błąd generowania kodu parowania: %w", err)
	}

	formatted := strings.ToUpper(strings.TrimSpace(code))
	if len(formatted) == 8 && !strings.Contains(formatted, "-") {
		formatted = formatted[:4] + "-" + formatted[4:]
	}
	return formatted, nil
}

// OnNetworkChanged handles Wi-Fi <-> Mobile <-> Offline transitions.
func (wc *WAClient) OnNetworkChanged(prev, curr NetworkType) {
	wc.emitStatus()

	if curr == NetworkTypeNone {
		log.Printf("[wa] network offline; waiting for connectivity")
		return
	}

	if wc.client.Store.ID != nil {
		if !wc.client.IsConnected() || (prev != NetworkTypeNone && prev != curr) {
			log.Printf("[wa] interface changed (%s -> %s); resetting websocket with exponential backoff", prev, curr)
			wc.client.Disconnect()
			go wc.reconnectWithBackoff()
		}
	}

	if curr == NetworkTypeWiFi {
		go func() {
			time.Sleep(2 * time.Second)
			wc.mediaMgr.FlushWiFiQueue(wc.ctx)
			wc.FlushDeferredHistorySync()
		}()
	}
}

// reconnectWithBackoff implements exponential backoff: 2s, 4s, 8s, 16s, max 30s.
func (wc *WAClient) reconnectWithBackoff() {
	wc.mu.Lock()
	if wc.reconnecting || wc.loggedOut {
		wc.mu.Unlock()
		return
	}
	wc.reconnecting = true
	wc.mu.Unlock()

	defer func() {
		wc.mu.Lock()
		wc.reconnecting = false
		wc.mu.Unlock()
	}()

	backoff := 2 * time.Second
	const maxBackoff = 30 * time.Second

	for {
		select {
		case <-wc.ctx.Done():
			return
		default:
		}

		if wc.client.Store.ID == nil || wc.client.IsConnected() {
			return
		}
		if !wc.netMon.IsOnline() {
			log.Printf("[wa] reconnect paused (offline)")
			return
		}

		log.Printf("[wa] attempting reconnect...")
		if err := wc.client.Connect(); err != nil {
			log.Printf("[wa] reconnect failed: %v; retrying in %s", err, backoff)
			select {
			case <-wc.ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			continue
		}
		log.Printf("[wa] reconnected successfully")
		wc.emitStatus()
		if wc.netMon.IsWiFi() {
			go wc.mediaMgr.FlushWiFiQueue(wc.ctx)
			go wc.FlushDeferredHistorySync()
		}
		return
	}
}

func (wc *WAClient) handleEvent(rawEvt interface{}) {
	switch evt := rawEvt.(type) {
	case *events.QR:
		wc.mu.RLock()
		ch := wc.qrReadyCh
		wc.mu.RUnlock()
		if ch != nil {
			select {
			case ch <- struct{}{}:
			default:
			}
		}

	case *events.Connected:
		log.Printf("[wa] connected to WhatsApp")
		wc.emitStatus()
		go wc.SetOwnPresence(wc.ctx, true)
		go wc.SyncAllNames(wc.ctx)
		if wc.netMon.IsWiFi() {
			go wc.mediaMgr.FlushWiFiQueue(wc.ctx)
			go wc.FlushDeferredHistorySync()
		}

	case *events.Disconnected:
		log.Printf("[wa] disconnected from WhatsApp")
		wc.emitStatus()
		if wc.netMon.IsOnline() && wc.client.Store.ID != nil {
			// Give whatsmeow's built-in 515 post-pairing auto-reconnect a moment before starting our own backoff loop
			go func() {
				time.Sleep(3 * time.Second)
				if !wc.client.IsConnected() && wc.netMon.IsOnline() && wc.client.Store.ID != nil {
					wc.reconnectWithBackoff()
				}
			}()
		}

	case *events.LoggedOut:
		log.Printf("[wa] logged out: %v", evt.Reason)
		wc.mu.Lock()
		wc.loggedOut = true
		wc.mu.Unlock()
		wc.emitStatus()

	case *events.PairSuccess:
		log.Printf("[wa] pairing succeeded! JID=%s", evt.ID.String())
		wc.mu.Lock()
		wc.loggedOut = false
		cb := wc.onPairSuccess
		wc.mu.Unlock()
		wc.emitStatus()
		if cb != nil {
			cb(evt.ID.String())
		}

	case *events.PairError:
		log.Printf("[wa] pairing error: %v", evt.Error)
		wc.mu.RLock()
		cb := wc.onPairError
		wc.mu.RUnlock()
		if cb != nil && evt.Error != nil {
			cb(evt.Error.Error())
		}

	case *events.Contact:
		if evt.Action != nil {
			name := evt.Action.GetFullName()
			if name == "" {
				name = evt.Action.GetFirstName()
			}
			if name != "" {
				wc.applyResolvedName(wc.ctx, evt.JID, name, true)
				wc.emitChatsUpdated()
			}
		}

	case *events.PushName:
		if evt.NewPushName != "" {
			wc.applyResolvedName(wc.ctx, evt.JID, evt.NewPushName, false)
			if !evt.JIDAlt.IsEmpty() {
				wc.applyResolvedName(wc.ctx, evt.JIDAlt, evt.NewPushName, false)
			}
			wc.emitChatsUpdated()
		}

	case *events.BusinessName:
		if evt.NewBusinessName != "" {
			wc.applyResolvedName(wc.ctx, evt.JID, evt.NewBusinessName, false)
			wc.emitChatsUpdated()
		}

	case *events.AppStateSyncComplete:
		log.Printf("[wa] AppStateSyncComplete (%s); refreshing contact & group names", evt.Name)
		go wc.SyncAllNames(wc.ctx)

	case *events.Message:
		wc.processIncomingMessage(evt, false, "")

	case *events.HistorySync:
		wc.handleHistorySync(evt)

	case *events.Presence:
		wc.handlePresenceEvent(evt)

	case *events.ChatPresence:
		wc.handleChatPresenceEvent(evt)

	case *events.Receipt:
		wc.handleReceiptEvent(evt)

	case *events.CallOffer:
		wc.mu.RLock()
		cm := wc.callMgr
		wc.mu.RUnlock()
		if cm != nil {
			cm.HandleNativeCallOffer(evt)
		}

	case *events.CallTerminate:
		wc.mu.RLock()
		cm := wc.callMgr
		wc.mu.RUnlock()
		if cm != nil {
			cm.HandleNativeCallTerminate(evt)
		}
	}
}

// SyncAllNames populates missing/numeric chat names using whatsmeow's ContactStore, LID mappings, and joined groups.
func (wc *WAClient) SyncAllNames(ctx context.Context) error {
	if wc.client == nil || wc.client.Store == nil {
		return nil
	}

	updated := 0

	// 1. Load all synced contacts from whatsmeow SQLite store (FullName > FirstName > BusinessName > PushName)
	contacts, err := wc.client.Store.Contacts.GetAllContacts(ctx)
	if err == nil {
		for jid, info := range contacts {
			name := bestContactName(info)
			if name == "" {
				continue
			}
			isAuthoritative := info.FullName != "" || info.FirstName != ""
			if wc.applyResolvedName(ctx, jid, name, isAuthoritative) {
				updated++
			}
		}
	}

	// 2. Resolve any remaining chats in SQLite (including @lid chats mapped to PN or group JIDs)
	chats, err := wc.GetChats()
	if err == nil {
		for _, c := range chats {
			if !isFallbackName(c.Name, c.JID) {
				continue
			}
			parsed, perr := types.ParseJID(c.JID)
			if perr != nil {
				continue
			}
			if name := wc.lookupBestNameForJID(ctx, parsed); name != "" {
				if wc.updateChatNameOnly(c.JID, name, true) {
					updated++
				}
			}
		}
	}

	// 3. Fetch joined group subjects/names when connected
	if wc.client.IsConnected() {
		if groups, gerr := wc.client.GetJoinedGroups(ctx); gerr == nil {
			for _, g := range groups {
				if g != nil && g.Name != "" {
					if wc.updateChatNameOnly(g.JID.ToNonAD().String(), g.Name, true) {
						updated++
					}
				}
			}
		}
	}

	log.Printf("[wa] SyncAllNames completed (updated=%d)", updated)
	wc.emitChatsUpdated()
	return nil
}

func (wc *WAClient) applyResolvedName(ctx context.Context, jid types.JID, name string, forceOverwrite bool) bool {
	if name == "" || jid.IsEmpty() {
		return false
	}
	changed := wc.updateChatNameOnly(jid.ToNonAD().String(), name, forceOverwrite)

	// Also propagate across PN <-> LID mappings so chats indexed by LID get real contact names
	if wc.client != nil && wc.client.Store != nil && wc.client.Store.LIDs != nil {
		if jid.Server == types.DefaultUserServer {
			if lid, err := wc.client.Store.LIDs.GetLIDForPN(ctx, jid); err == nil && !lid.IsEmpty() {
				if wc.updateChatNameOnly(lid.ToNonAD().String(), name, forceOverwrite) {
					changed = true
				}
			}
		} else if jid.Server == types.HiddenUserServer {
			if pn, err := wc.client.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
				if wc.updateChatNameOnly(pn.ToNonAD().String(), name, forceOverwrite) {
					changed = true
				}
			}
		}
	}
	return changed
}

func (wc *WAClient) lookupBestNameForJID(ctx context.Context, jid types.JID) string {
	if wc.client == nil || wc.client.Store == nil {
		return ""
	}
	if info, err := wc.client.Store.Contacts.GetContact(ctx, jid.ToNonAD()); err == nil && info.Found {
		if n := bestContactName(info); n != "" {
			return n
		}
	}
	if wc.client.Store.LIDs != nil {
		if jid.Server == types.HiddenUserServer {
			if pn, err := wc.client.Store.LIDs.GetPNForLID(ctx, jid); err == nil && !pn.IsEmpty() {
				if info, err := wc.client.Store.Contacts.GetContact(ctx, pn.ToNonAD()); err == nil && info.Found {
					if n := bestContactName(info); n != "" {
						return n
					}
				}
				return "+" + pn.User
			}
		} else if jid.Server == types.DefaultUserServer {
			if lid, err := wc.client.Store.LIDs.GetLIDForPN(ctx, jid); err == nil && !lid.IsEmpty() {
				if info, err := wc.client.Store.Contacts.GetContact(ctx, lid.ToNonAD()); err == nil && info.Found {
					if n := bestContactName(info); n != "" {
						return n
					}
				}
			}
		}
	}
	return ""
}

func (wc *WAClient) updateChatNameOnly(jid, newName string, forceOverwrite bool) bool {
	if newName == "" || isFallbackName(newName, jid) {
		return false
	}
	var current string
	err := wc.appDB.QueryRow(`SELECT name FROM chats WHERE jid = ?`, jid).Scan(&current)
	if err != nil {
		return false
	}
	if current == newName {
		return false
	}
	if !forceOverwrite && !isFallbackName(current, jid) {
		return false
	}
	res, err := wc.appDB.Exec(`UPDATE chats SET name = ? WHERE jid = ?`, newName, jid)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (wc *WAClient) processIncomingMessage(evt *events.Message, isHistory bool, initialReceiptStatus string) {
	if evt == nil || evt.Message == nil {
		return
	}
	innerMsg := unwrapMessage(evt.Message)
	if innerMsg == nil {
		return
	}

	chatJID := evt.Info.Chat.ToNonAD().String()
	senderJID := evt.Info.Sender.ToNonAD().String()
	senderName := evt.Info.PushName
	if senderName == "" {
		if looked := wc.lookupBestNameForJID(wc.ctx, evt.Info.Sender); looked != "" {
			senderName = looked
		} else {
			senderName = evt.Info.Sender.User
		}
	}

	text := extractTextFromMessage(innerMsg)

	// Handle incoming emoji reactions (both standard ReactionMessage and encrypted community reactions)
	if react := innerMsg.GetReactionMessage(); react != nil {
		wc.handleReactionMessage(evt, react, isHistory)
		return
	}
	if innerMsg.GetEncReactionMessage() != nil && wc.client != nil {
		if react, derr := wc.client.DecryptReaction(wc.ctx, evt); derr == nil && react != nil {
			wc.handleReactionMessage(evt, react, isHistory)
			return
		}
	}

	// Intercept WhatsUT P2P audio call signaling frames so they never clutter the chat UI
	if text != "" && isWhatsUTCallSignal(text) {
		if !isHistory {
			wc.mu.RLock()
			cm := wc.callMgr
			wc.mu.RUnlock()
			if cm != nil {
				cm.HandleIncomingSignal(evt, text)
			}
		}
		return
	}

	mediaMeta, caption := ExtractIncomingMedia(evt.Info.ID, innerMsg)
	if text == "" && caption != "" {
		text = caption
	}
	if text == "" && mediaMeta == nil {
		return
	}

	ts := evt.Info.Timestamp.Unix()
	if ts <= 0 {
		ts = time.Now().Unix()
	}

	receiptStatus := initialReceiptStatus
	if receiptStatus == "" {
		receiptStatus = ReceiptStatusSent
	}

	stored := StoredMessage{
		ID:            evt.Info.ID,
		ChatJID:       chatJID,
		Sender:        senderJID,
		SenderName:    senderName,
		FromMe:        evt.Info.IsFromMe,
		Timestamp:     ts,
		Text:          text,
		MediaStatus:   MediaStatusNone,
		ReceiptStatus: receiptStatus,
	}
	if mediaMeta != nil {
		stored.MediaType = mediaMeta.MediaType
		stored.MimeType = mediaMeta.MimeType
		stored.FileName = mediaMeta.FileName
		stored.FileSize = mediaMeta.FileSize
		stored.ThumbnailB64 = mediaMeta.ThumbnailB64
		stored.MediaStatus = MediaStatusPendingDownload
	}

	if err := wc.SaveMessage(stored, mediaMeta); err != nil {
		log.Printf("[wa] failed to save message %s: %v", stored.ID, err)
		return
	}

	preview := text
	if mediaMeta != nil {
		preview = mediaPreviewLabel(wc.mediaMgr.CurrentLanguage(), mediaMeta.MediaType, text)
	}

	wc.mu.RLock()
	viewingFn := wc.isViewingChat
	wc.mu.RUnlock()
	isViewing := !isHistory && viewingFn != nil && viewingFn(chatJID)

	chatName := ""
	if !evt.Info.IsGroup {
		chatName = wc.lookupBestNameForJID(wc.ctx, evt.Info.Chat)
		if chatName == "" && !evt.Info.IsFromMe && evt.Info.PushName != "" {
			chatName = evt.Info.PushName
		}
	}
	shouldIncUnread := !isHistory && !evt.Info.IsFromMe && !isViewing
	_ = wc.UpdateChatSummary(chatJID, chatName, preview, ts, shouldIncUnread)

	if !isHistory {
		if mediaMeta != nil {
			wc.mediaMgr.MaybeAutoDownload(stored.ID, mediaMeta.MediaType)
		}

		wc.mu.RLock()
		onMsg := wc.onNewMessage
		onNotify := wc.onNotifyLomiri
		wc.mu.RUnlock()

		if onMsg != nil {
			onMsg(stored)
		}
		if !evt.Info.IsFromMe && !isViewing && onNotify != nil && !wc.IsChatMuted(chatJID) {
			title := chatName
			if title == "" {
				title = senderName
			}
			if title == "" {
				title = evt.Info.Chat.User
			}
			onNotify(title, preview, chatJID, wc.TotalUnreadCount())
		}
	}
}

func (wc *WAClient) handleHistorySync(evt *events.HistorySync) {
	if evt == nil || evt.Data == nil {
		return
	}

	syncType := evt.Data.GetSyncType().String()
	fullAllowed := wc.mediaMgr.ShouldSyncFullHistory()
	var affected []string
	if !fullAllowed && syncType != "ON_DEMAND" {
		log.Printf("[wa] HistorySync (%s) on %s with full history sync disabled: importing last 24h text only, deferring full batch", syncType, wc.netMon.CurrentType())
		if raw, err := proto.Marshal(evt.Data); err == nil {
			_, _ = wc.appDB.Exec(
				`INSERT INTO deferred_history_sync (payload, created_at) VALUES (?, ?)`,
				raw, time.Now().Unix(),
			)
		}
		affected = wc.importHistoryData(evt.Data, true)
		wc.emitHistorySyncStatus(wc.GetHistorySyncStatus())
	} else {
		log.Printf("[wa] importing HistorySync (%s, %d conversations, %d pushnames)", syncType, len(evt.Data.GetConversations()), len(evt.Data.GetPushnames()))
		affected = wc.importHistoryData(evt.Data, false)
	}

	go wc.SyncAllNames(wc.ctx)
	wc.emitChatsUpdated()
	wc.emitHistorySynced(affected)
}

func (wc *WAClient) PendingDeferredHistoryCount() int {
	var count int
	_ = wc.appDB.QueryRow(`SELECT COUNT(*) FROM deferred_history_sync`).Scan(&count)
	return count
}

func (wc *WAClient) GetHistorySyncStatus() HistorySyncStatus {
	wc.historySyncMu.Lock()
	st := wc.historySyncStatus
	wc.historySyncMu.Unlock()
	if st.Phase == "" {
		st.Phase = "idle"
	}
	st.PendingDeferred = wc.PendingDeferredHistoryCount()
	return st
}

func (wc *WAClient) emitHistorySyncStatus(st HistorySyncStatus) {
	wc.mu.RLock()
	cb := wc.onHistorySyncStatus
	wc.mu.RUnlock()
	if cb != nil {
		cb(st)
	}
}

func (wc *WAClient) setHistorySyncStatus(st HistorySyncStatus) {
	st.PendingDeferred = wc.PendingDeferredHistoryCount()
	wc.historySyncMu.Lock()
	wc.historySyncStatus = st
	wc.historySyncMu.Unlock()
	wc.emitHistorySyncStatus(st)
}

func (wc *WAClient) FlushDeferredHistorySync() int {
	return wc.flushDeferredHistorySync(false)
}

func (wc *WAClient) flushDeferredHistorySync(forceWiFi bool) int {
	if forceWiFi {
		if !wc.netMon.IsWiFi() {
			return 0
		}
	} else if !wc.mediaMgr.ShouldSyncFullHistory() {
		return 0
	}
	rows, err := wc.appDB.Query(`SELECT id, payload FROM deferred_history_sync ORDER BY id ASC`)
	if err != nil {
		return 0
	}
	type item struct {
		id      int64
		payload []byte
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.id, &it.payload); err == nil {
			items = append(items, it)
		}
	}
	rows.Close()

	if len(items) == 0 {
		return 0
	}

	log.Printf("[wa] flushing %d deferred HistorySync batches", len(items))
	var affected []string
	for _, it := range items {
		var data waHistorySync.HistorySync
		if err := proto.Unmarshal(it.payload, &data); err == nil {
			affected = append(affected, wc.importHistoryData(&data, false)...)
		}
		_, _ = wc.appDB.Exec(`DELETE FROM deferred_history_sync WHERE id = ?`, it.id)
	}

	go wc.SyncAllNames(wc.ctx)
	wc.emitChatsUpdated()
	wc.emitHistorySynced(affected)
	wc.emitHistorySyncStatus(wc.GetHistorySyncStatus())
	return len(items)
}

// SyncHistoryOverWiFi flushes deferred history batches and requests older chat history
// from the primary device strictly over Wi-Fi.
func (wc *WAClient) SyncHistoryOverWiFi(ctx context.Context, countPerChat int) (HistorySyncStatus, error) {
	if wc.client == nil || !wc.client.IsConnected() {
		st := HistorySyncStatus{
			Running:         false,
			Phase:           "error",
			PendingDeferred: wc.PendingDeferredHistoryCount(),
			ErrorCode:       "not_connected",
		}
		wc.setHistorySyncStatus(st)
		return st, errors.New("not_connected")
	}
	if !wc.netMon.IsWiFi() {
		st := HistorySyncStatus{
			Running:         false,
			Phase:           "error",
			PendingDeferred: wc.PendingDeferredHistoryCount(),
			ErrorCode:       "wifi_required",
		}
		wc.setHistorySyncStatus(st)
		return st, errors.New("wifi_required")
	}
	if countPerChat <= 0 || countPerChat > 100 {
		countPerChat = 50
	}

	wc.historySyncMu.Lock()
	if wc.historySyncStatus.Running {
		st := wc.historySyncStatus
		st.PendingDeferred = wc.PendingDeferredHistoryCount()
		wc.historySyncMu.Unlock()
		return st, nil
	}
	initial := HistorySyncStatus{
		Running:         true,
		Phase:           "flushing",
		PendingDeferred: wc.PendingDeferredHistoryCount(),
	}
	wc.historySyncStatus = initial
	wc.historySyncMu.Unlock()
	wc.emitHistorySyncStatus(initial)

	go func() {
		flushed := wc.flushDeferredHistorySync(true)

		// Collect up to 25 most recent chats that have at least one synced base message
		rows, err := wc.appDB.Query(`
			SELECT c.jid
			FROM chats c
			WHERE EXISTS (
				SELECT 1 FROM messages m
				WHERE m.chat_jid = c.jid AND m.id NOT LIKE 'local-%'
			)
			ORDER BY c.pinned DESC, c.last_timestamp DESC
			LIMIT 25`)
		var chatJIDs []string
		if err == nil {
			for rows.Next() {
				var jid string
				if rows.Scan(&jid) == nil && jid != "" {
					chatJIDs = append(chatJIDs, jid)
				}
			}
			rows.Close()
		}

		wc.setHistorySyncStatus(HistorySyncStatus{
			Running:         true,
			Phase:           "requesting",
			DeferredFlushed: flushed,
			ChatsRequested:  0,
			ChatsTotal:      len(chatJIDs),
		})

		requested := 0
		for _, jid := range chatJIDs {
			select {
			case <-wc.ctx.Done():
				wc.setHistorySyncStatus(HistorySyncStatus{
					Running:         false,
					Phase:           "done",
					DeferredFlushed: flushed,
					ChatsRequested:  requested,
					ChatsTotal:      len(chatJIDs),
				})
				return
			default:
			}

			if !wc.netMon.IsWiFi() {
				wc.setHistorySyncStatus(HistorySyncStatus{
					Running:         false,
					Phase:           "error",
					DeferredFlushed: flushed,
					ChatsRequested:  requested,
					ChatsTotal:      len(chatJIDs),
					ErrorCode:       "wifi_required",
				})
				return
			}
			if wc.client == nil || !wc.client.IsConnected() {
				wc.setHistorySyncStatus(HistorySyncStatus{
					Running:         false,
					Phase:           "error",
					DeferredFlushed: flushed,
					ChatsRequested:  requested,
					ChatsTotal:      len(chatJIDs),
					ErrorCode:       "not_connected",
				})
				return
			}

			reqCtx, cancel := context.WithTimeout(wc.ctx, 10*time.Second)
			err := wc.RequestOlderHistory(reqCtx, jid, countPerChat)
			cancel()
			if err != nil {
				log.Printf("[wa] Wi-Fi history sync skip %s: %v", jid, err)
			} else {
				requested++
			}

			wc.setHistorySyncStatus(HistorySyncStatus{
				Running:         true,
				Phase:           "requesting",
				DeferredFlushed: flushed,
				ChatsRequested:  requested,
				ChatsTotal:      len(chatJIDs),
			})

			select {
			case <-wc.ctx.Done():
				return
			case <-time.After(350 * time.Millisecond):
			}
		}

		_ = wc.SyncAllNames(wc.ctx)
		wc.emitChatsUpdated()
		wc.setHistorySyncStatus(HistorySyncStatus{
			Running:         false,
			Phase:           "done",
			DeferredFlushed: flushed,
			ChatsRequested:  requested,
			ChatsTotal:      len(chatJIDs),
		})
		log.Printf("[wa] Wi-Fi history sync completed (flushed=%d, requested=%d/%d)", flushed, requested, len(chatJIDs))
	}()

	return initial, nil
}

func (wc *WAClient) importHistoryData(data *waHistorySync.HistorySync, mobileRecentTextOnly bool) []string {
	cutoff := time.Now().Add(-24 * time.Hour).Unix()
	affectedSet := make(map[string]struct{})

	// Build a quick lookup map of pushnames included in this HistorySync chunk
	pushnames := make(map[string]string, len(data.GetPushnames()))
	for _, pn := range data.GetPushnames() {
		if id := pn.GetID(); id != "" && pn.GetPushname() != "" {
			if j, err := types.ParseJID(id); err == nil {
				pushnames[j.ToNonAD().String()] = pn.GetPushname()
			} else {
				pushnames[id] = pn.GetPushname()
			}
		}
	}

	for _, conv := range data.GetConversations() {
		chatJID, err := types.ParseJID(conv.GetID())
		if err != nil {
			continue
		}
		chatJIDStr := chatJID.ToNonAD().String()

		// Resolve best available name: ContactStore > conv.Name > conv.DisplayName > HistorySync pushnames > PN JID
		chatName := wc.lookupBestNameForJID(wc.ctx, chatJID)
		if chatName == "" && conv.GetPnJID() != "" {
			if pnJID, perr := types.ParseJID(conv.GetPnJID()); perr == nil {
				chatName = wc.lookupBestNameForJID(wc.ctx, pnJID)
				if chatName == "" {
					chatName = pushnames[pnJID.ToNonAD().String()]
				}
			}
		}
		if chatName == "" {
			chatName = conv.GetName()
		}
		if chatName == "" {
			chatName = conv.GetDisplayName()
		}
		if chatName == "" {
			chatName = pushnames[chatJIDStr]
		}
		if chatName == "" && conv.GetPnJID() != "" {
			if pnJID, perr := types.ParseJID(conv.GetPnJID()); perr == nil && pnJID.User != "" {
				chatName = "+" + pnJID.User
			}
		}

		convTS := int64(conv.GetConversationTimestamp())
		_ = wc.UpdateChatSummary(chatJIDStr, chatName, "", convTS, false)
		affectedSet[chatJIDStr] = struct{}{}

		for _, hmsg := range conv.GetMessages() {
			webMsg := hmsg.GetMessage()
			if webMsg == nil {
				continue
			}
			parsed, err := wc.client.ParseWebMessage(chatJID, webMsg)
			if err != nil || parsed == nil {
				continue
			}
			if mobileRecentTextOnly {
				if parsed.Info.Timestamp.Unix() < cutoff {
					continue
				}
				if extractTextFromMessage(unwrapMessage(parsed.Message)) == "" {
					continue
				}
			}
			wc.processIncomingMessage(parsed, true, webMsgStatusToReceipt(webMsg.GetStatus()))
			for _, r := range webMsg.GetReactions() {
				emoji := strings.TrimSpace(r.GetText())
				if emoji == "" {
					continue
				}
				sender := chatJIDStr
				if r.GetKey().GetFromMe() {
					sender = wc.OwnJIDString()
				} else if part := r.GetKey().GetParticipant(); part != "" {
					if pj, perr := types.ParseJID(part); perr == nil {
						sender = pj.ToNonAD().String()
					} else {
						sender = part
					}
				}
				rts := r.GetSenderTimestampMS() / 1000
				if rts <= 0 {
					rts = parsed.Info.Timestamp.Unix()
				}
				wc.upsertReactionDB(parsed.Info.ID, chatJIDStr, sender, emoji, rts)
			}
		}
	}

	// Apply any remaining pushnames to existing chats that only have fallback names
	for jidStr, pname := range pushnames {
		wc.updateChatNameOnly(jidStr, pname, false)
	}

	affected := make([]string, 0, len(affectedSet))
	for jidStr := range affectedSet {
		affected = append(affected, jidStr)
	}
	return affected
}

// RequestOlderHistory asks the primary WhatsApp phone for older messages in chatJID (ON_DEMAND HistorySync).
func (wc *WAClient) RequestOlderHistory(ctx context.Context, chatJIDStr string, count int) error {
	if wc.client == nil || !wc.client.IsConnected() {
		return errors.New("brak połączenia z serwerami WhatsApp")
	}
	if count <= 0 || count > 100 {
		count = 50
	}

	chatJID, err := types.ParseJID(chatJIDStr)
	if err != nil {
		return err
	}

	// Find the oldest known message in this chat to use as cursor
	var oldestID string
	var fromMeInt int
	var oldestTS int64
	err = wc.appDB.QueryRow(`
		SELECT id, from_me, timestamp
		FROM messages
		WHERE chat_jid = ? AND id NOT LIKE 'local-%'
		ORDER BY timestamp ASC
		LIMIT 1`, chatJIDStr).Scan(&oldestID, &fromMeInt, &oldestTS)
	if err != nil {
		return errors.New("brak wiadomości bazowej w tym czacie do pobrania starszej historii")
	}

	info := &types.MessageInfo{
		MessageSource: types.MessageSource{
			Chat:     chatJID,
			IsFromMe: fromMeInt == 1,
		},
		ID:        oldestID,
		Timestamp: time.Unix(oldestTS, 0),
	}

	reqMsg := wc.client.BuildHistorySyncRequest(info, count)
	if _, err := wc.client.SendPeerMessage(ctx, reqMsg); err != nil {
		return fmt.Errorf("nie udało się wysłać żądania starszej historii: %w", err)
	}
	log.Printf("[wa] requested %d older messages for %s (before %s / %d)", count, chatJIDStr, oldestID, oldestTS)
	return nil
}

func (wc *WAClient) SendText(ctx context.Context, chatJIDStr, text string) (StoredMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return StoredMessage{}, errors.New("wiadomość nie może być pusta")
	}
	if wc.client == nil || !wc.client.IsConnected() {
		return StoredMessage{}, errors.New("brak połączenia z serwerami WhatsApp")
	}

	targetJID, err := types.ParseJID(chatJIDStr)
	if err != nil {
		return StoredMessage{}, fmt.Errorf("nieprawidłowy JID: %w", err)
	}

	resp, err := wc.client.SendMessage(ctx, targetJID, &waE2E.Message{
		Conversation: proto.String(text),
	})
	if err != nil {
		return StoredMessage{}, fmt.Errorf("błąd wysyłania wiadomości: %w", err)
	}

	ts := resp.Timestamp.Unix()
	if now := time.Now().Unix(); ts < now {
		ts = now
	}

	stored := StoredMessage{
		ID:            resp.ID,
		ChatJID:       targetJID.ToNonAD().String(),
		Sender:        wc.OwnJIDString(),
		FromMe:        true,
		Timestamp:     ts,
		Text:          text,
		MediaStatus:   MediaStatusNone,
		ReceiptStatus: ReceiptStatusSent,
	}
	if err := wc.SaveMessage(stored, nil); err != nil {
		return StoredMessage{}, err
	}
	_ = wc.UpdateChatSummary(stored.ChatJID, "", text, stored.Timestamp, false)
	wc.emitChatsUpdated()

	wc.mu.RLock()
	onMsg := wc.onNewMessage
	wc.mu.RUnlock()
	if onMsg != nil {
		onMsg(stored)
	}
	return stored, nil
}

func (wc *WAClient) StartChat(rawPhone, displayName string) (ChatSummary, error) {
	digits := sanitizePhoneNumber(rawPhone)
	if len(digits) < 7 {
		return ChatSummary{}, errors.New("podaj poprawny numer telefonu (same cyfry, np. 48500123456)")
	}
	jid := digits + "@s.whatsapp.net"
	if displayName == "" {
		if parsed, err := types.ParseJID(jid); err == nil {
			displayName = wc.lookupBestNameForJID(wc.ctx, parsed)
		}
	}
	if displayName == "" {
		displayName = "+" + digits
	}
	now := time.Now().Unix()
	_ = wc.UpdateChatSummary(jid, displayName, "", now, false)
	wc.emitChatsUpdated()

	return ChatSummary{
		JID:           jid,
		Name:          displayName,
		LastTimestamp: now,
	}, nil
}

func (wc *WAClient) MarkRead(ctx context.Context, chatJIDStr string) error {
	// Fetch recent incoming message IDs in this chat to send WhatsApp read receipts
	var unreadIDs []types.MessageID
	var senderJIDStr string
	if wc.client != nil && wc.client.IsConnected() {
		var unreadCount int
		_ = wc.appDB.QueryRow(`SELECT unread_count FROM chats WHERE jid = ?`, chatJIDStr).Scan(&unreadCount)
		limit := unreadCount
		if limit <= 0 {
			limit = 5
		}
		if limit > 30 {
			limit = 30
		}
		rows, qerr := wc.appDB.Query(`
			SELECT id, sender FROM messages
			WHERE chat_jid = ? AND from_me = 0 AND id NOT LIKE 'local-%'
			ORDER BY timestamp DESC LIMIT ?`, chatJIDStr, limit)
		if qerr == nil {
			for rows.Next() {
				var id, s string
				if err := rows.Scan(&id, &s); err == nil && id != "" {
					unreadIDs = append(unreadIDs, types.MessageID(id))
					if senderJIDStr == "" {
						senderJIDStr = s
					}
				}
			}
			rows.Close()
		}
	}

	_, err := wc.appDB.Exec(`UPDATE chats SET unread_count = 0 WHERE jid = ?`, chatJIDStr)
	if err != nil {
		return err
	}
	wc.emitChatsUpdated()
	wc.mu.RLock()
	cb := wc.onMarkRead
	wc.mu.RUnlock()
	if cb != nil {
		cb(chatJIDStr, wc.TotalUnreadCount())
	}

	if len(unreadIDs) > 0 && wc.client != nil && wc.client.IsConnected() {
		if chatJID, perr := types.ParseJID(chatJIDStr); perr == nil {
			senderJID := chatJID
			if senderJIDStr != "" {
				if parsedSender, serr := types.ParseJID(senderJIDStr); serr == nil {
					senderJID = parsedSender
				}
			}
			go func() {
				rctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				if err := wc.client.MarkRead(rctx, unreadIDs, time.Now(), chatJID, senderJID); err != nil {
					log.Printf("[wa] MarkRead receipt error for %s: %v", chatJIDStr, err)
				}
			}()
		}
	}
	return nil
}

func (wc *WAClient) TotalUnreadCount() int {
	var total int
	_ = wc.appDB.QueryRow(`SELECT COALESCE(SUM(unread_count), 0) FROM chats WHERE muted = 0 AND archived = 0`).Scan(&total)
	return total
}

func (wc *WAClient) Logout(ctx context.Context) error {
	wc.mu.Lock()
	wc.loggedOut = true
	wc.mu.Unlock()
	if wc.client != nil && wc.client.Store.ID != nil {
		if err := wc.client.Logout(ctx); err != nil {
			_ = wc.client.Store.Delete(ctx)
		}
		wc.client.Disconnect()
	}
	wc.emitStatus()
	return nil
}

func (wc *WAClient) SaveMessage(m StoredMessage, media *MediaMetadata) error {
	var directPath string
	var mediaKey, fileSHA, fileEncSHA []byte
	if media != nil {
		directPath = media.DirectPath
		mediaKey = media.MediaKey
		fileSHA = media.FileSHA256
		fileEncSHA = media.FileEncSHA256
	}
	fromMeInt := 0
	if m.FromMe {
		fromMeInt = 1
	}
	receiptStatus := m.ReceiptStatus
	if receiptStatus == "" {
		receiptStatus = ReceiptStatusSent
	}
	_, err := wc.appDB.Exec(`
		INSERT OR IGNORE INTO messages (
			id, chat_jid, sender, sender_name, from_me, timestamp, text,
			media_type, mime_type, file_name, file_size,
			direct_path, media_key, file_sha256, file_enc_sha256,
			thumbnail_b64, media_status, local_path, receipt_status
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ChatJID, m.Sender, m.SenderName, fromMeInt, m.Timestamp, m.Text,
		m.MediaType, m.MimeType, m.FileName, m.FileSize,
		directPath, mediaKey, fileSHA, fileEncSHA,
		m.ThumbnailB64, m.MediaStatus, m.LocalPath, receiptStatus,
	)
	return err
}

func (wc *WAClient) UpdateChatSummary(jid, name, lastMsg string, ts int64, incrementUnread bool) error {
	fallbackName := name
	if fallbackName == "" {
		if idx := strings.Index(jid, "@"); idx > 0 {
			fallbackName = "+" + jid[:idx]
		} else {
			fallbackName = jid
		}
	}

	// Only upgrade existing name if new name is meaningful (not empty / not a raw fallback)
	upgradeName := ""
	if name != "" && !isFallbackName(name, jid) {
		upgradeName = name
	}

	_, err := wc.appDB.Exec(`
		INSERT INTO chats (jid, name, last_message, last_timestamp, unread_count)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(jid) DO UPDATE SET
			name = CASE WHEN ? != '' THEN ? ELSE chats.name END,
			last_message = CASE WHEN ? >= chats.last_timestamp AND ? != '' THEN ? ELSE chats.last_message END,
			last_timestamp = CASE WHEN ? > chats.last_timestamp THEN ? ELSE chats.last_timestamp END,
			unread_count = CASE WHEN ? = 1 THEN chats.unread_count + 1 ELSE chats.unread_count END`,
		jid, fallbackName, lastMsg, ts, boolToInt(incrementUnread),
		upgradeName, upgradeName,
		ts, lastMsg, lastMsg,
		ts, ts,
		boolToInt(incrementUnread),
	)
	return err
}

func (wc *WAClient) GetChats() ([]ChatSummary, error) {
	rows, err := wc.appDB.Query(`
		SELECT jid, name, last_message, last_timestamp, unread_count, archived, muted, pinned
		FROM chats
		ORDER BY pinned DESC, last_timestamp DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	chats := make([]ChatSummary, 0)
	for rows.Next() {
		var c ChatSummary
		var archInt, mutedInt, pinnedInt int
		if err := rows.Scan(&c.JID, &c.Name, &c.LastMessage, &c.LastTimestamp, &c.UnreadCount, &archInt, &mutedInt, &pinnedInt); err == nil {
			c.Archived = archInt != 0
			c.Muted = mutedInt != 0
			c.Pinned = pinnedInt != 0
			chats = append(chats, c)
		}
	}
	return chats, nil
}

// GetMessages returns the latest `limit` messages (with pagination via `offset`) in ascending chronological order.
func (wc *WAClient) GetMessages(chatJID string, limit, offset int) ([]StoredMessage, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := wc.appDB.Query(`
		SELECT id, chat_jid, sender, sender_name, from_me, timestamp, text,
		       media_type, mime_type, file_name, file_size,
		       thumbnail_b64, media_status, local_path, receipt_status
		FROM (
			SELECT id, chat_jid, sender, sender_name, from_me, timestamp, text,
			       media_type, mime_type, file_name, file_size,
			       thumbnail_b64, media_status, local_path, receipt_status
			FROM messages
			WHERE chat_jid = ?
			ORDER BY timestamp DESC
			LIMIT ? OFFSET ?
		) sub
		ORDER BY timestamp ASC`, chatJID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	msgs := make([]StoredMessage, 0)
	for rows.Next() {
		var m StoredMessage
		var fromMeInt int
		if err := rows.Scan(
			&m.ID, &m.ChatJID, &m.Sender, &m.SenderName, &fromMeInt, &m.Timestamp, &m.Text,
			&m.MediaType, &m.MimeType, &m.FileName, &m.FileSize,
			&m.ThumbnailB64, &m.MediaStatus, &m.LocalPath, &m.ReceiptStatus,
		); err == nil {
			m.FromMe = fromMeInt == 1
			if m.ReceiptStatus == "" {
				m.ReceiptStatus = ReceiptStatusSent
			}
			m.Reactions = wc.GetMessageReactionsSummary(m.ID)
			msgs = append(msgs, m)
		}
	}
	return msgs, nil
}

func (wc *WAClient) GetMessageByID(msgID string) (StoredMessage, error) {
	row := wc.appDB.QueryRow(`
		SELECT id, chat_jid, sender, sender_name, from_me, timestamp, text,
		       media_type, mime_type, file_name, file_size,
		       thumbnail_b64, media_status, local_path, receipt_status
		FROM messages WHERE id = ?`, msgID)
	var m StoredMessage
	var fromMeInt int
	err := row.Scan(
		&m.ID, &m.ChatJID, &m.Sender, &m.SenderName, &fromMeInt, &m.Timestamp, &m.Text,
		&m.MediaType, &m.MimeType, &m.FileName, &m.FileSize,
		&m.ThumbnailB64, &m.MediaStatus, &m.LocalPath, &m.ReceiptStatus,
	)
	m.FromMe = fromMeInt == 1
	if m.ReceiptStatus == "" {
		m.ReceiptStatus = ReceiptStatusSent
	}
	if err == nil {
		m.Reactions = wc.GetMessageReactionsSummary(m.ID)
	}
	return m, err
}

// EnsureConnected triggers a fast reconnect when returning from Ubuntu Touch app suspension.
func (wc *WAClient) EnsureConnected() {
	if wc.client == nil || wc.client.Store.ID == nil {
		return
	}
	if !wc.client.IsConnected() && wc.netMon.IsOnline() {
		go wc.reconnectWithBackoff()
	}
}

// SendTestNotification emits a test Lomiri Postal notification (sound + drawer + icon badge).
func (wc *WAClient) SendTestNotification() {
	wc.mu.RLock()
	onNotify := wc.onNotifyLomiri
	wc.mu.RUnlock()
	if onNotify != nil {
		count := wc.TotalUnreadCount()
		if count < 1 {
			count = 1
		}
		lang := wc.mediaMgr.CurrentLanguage()
		onNotify(BackendText(lang, "test_notif_title"), BackendText(lang, "test_notif_body"), "whatsut-test", count)
	}
}

func (wc *WAClient) emitStatus() {
	wc.mu.RLock()
	cb := wc.onStatusChange
	wc.mu.RUnlock()
	if cb != nil {
		cb(wc.Status())
	}
}

func (wc *WAClient) emitChatsUpdated() {
	wc.mu.RLock()
	cb := wc.onChatsUpdated
	wc.mu.RUnlock()
	if cb != nil {
		cb()
	}
}

func (wc *WAClient) emitHistorySynced(chatJIDs []string) {
	if len(chatJIDs) == 0 {
		return
	}
	wc.mu.RLock()
	cb := wc.onHistorySynced
	wc.mu.RUnlock()
	if cb != nil {
		cb(chatJIDs)
	}
}

func bestContactName(info types.ContactInfo) string {
	if s := strings.TrimSpace(info.FullName); s != "" {
		return s
	}
	if s := strings.TrimSpace(info.FirstName); s != "" {
		return s
	}
	if s := strings.TrimSpace(info.BusinessName); s != "" {
		return s
	}
	if s := strings.TrimSpace(info.PushName); s != "" {
		return s
	}
	return ""
}

func isFallbackName(name, jid string) bool {
	n := strings.TrimSpace(name)
	if n == "" || n == jid {
		return true
	}
	trimmed := strings.TrimPrefix(n, "+")
	if len(trimmed) == 0 {
		return true
	}
	allDigits := true
	for _, r := range trimmed {
		if !unicode.IsDigit(r) && r != '-' && r != ' ' {
			allDigits = false
			break
		}
	}
	return allDigits
}

// unwrapMessage extracts inner content from disappearing, view-once, edited, or device-sent wrappers.
func unwrapMessage(msg *waE2E.Message) *waE2E.Message {
	for i := 0; i < 4 && msg != nil; i++ {
		switch {
		case msg.GetEphemeralMessage().GetMessage() != nil:
			msg = msg.GetEphemeralMessage().GetMessage()
		case msg.GetViewOnceMessage().GetMessage() != nil:
			msg = msg.GetViewOnceMessage().GetMessage()
		case msg.GetViewOnceMessageV2().GetMessage() != nil:
			msg = msg.GetViewOnceMessageV2().GetMessage()
		case msg.GetViewOnceMessageV2Extension().GetMessage() != nil:
			msg = msg.GetViewOnceMessageV2Extension().GetMessage()
		case msg.GetDocumentWithCaptionMessage().GetMessage() != nil:
			msg = msg.GetDocumentWithCaptionMessage().GetMessage()
		case msg.GetDeviceSentMessage().GetMessage() != nil:
			msg = msg.GetDeviceSentMessage().GetMessage()
		case msg.GetEditedMessage().GetMessage().GetProtocolMessage().GetEditedMessage() != nil:
			msg = msg.GetEditedMessage().GetMessage().GetProtocolMessage().GetEditedMessage()
		default:
			return msg
		}
	}
	return msg
}

func extractTextFromMessage(msg *waE2E.Message) string {
	if msg == nil {
		return ""
	}
	if s := msg.GetConversation(); s != "" {
		return s
	}
	if ext := msg.GetExtendedTextMessage(); ext != nil {
		return ext.GetText()
	}
	return ""
}

func sanitizePhoneNumber(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func webMsgStatusToReceipt(st waWeb.WebMessageInfo_Status) string {
	switch st {
	case waWeb.WebMessageInfo_READ, waWeb.WebMessageInfo_PLAYED:
		return ReceiptStatusRead
	case waWeb.WebMessageInfo_DELIVERY_ACK:
		return ReceiptStatusDelivered
	default:
		return ReceiptStatusSent
	}
}

func receiptRank(status string) int {
	switch status {
	case ReceiptStatusRead:
		return 3
	case ReceiptStatusDelivered:
		return 2
	default:
		return 1
	}
}

// resolveJIDAliases returns chatJIDStr plus any mapped PN/LID counterpart.
func (wc *WAClient) resolveJIDAliases(jid types.JID) []string {
	primary := jid.ToNonAD().String()
	aliases := []string{primary}
	if wc.client == nil || wc.client.Store == nil || wc.client.Store.LIDs == nil {
		return aliases
	}
	if jid.Server == types.DefaultUserServer {
		if lid, err := wc.client.Store.LIDs.GetLIDForPN(wc.ctx, jid.ToNonAD()); err == nil && !lid.IsEmpty() {
			s := lid.ToNonAD().String()
			if s != primary {
				aliases = append(aliases, s)
			}
		}
	} else if jid.Server == types.HiddenUserServer {
		if pn, err := wc.client.Store.LIDs.GetPNForLID(wc.ctx, jid.ToNonAD()); err == nil && !pn.IsEmpty() {
			s := pn.ToNonAD().String()
			if s != primary {
				aliases = append(aliases, s)
			}
		}
	}
	return aliases
}

// SetOwnPresence announces available/unavailable presence to WhatsApp servers.
func (wc *WAClient) SetOwnPresence(ctx context.Context, available bool) {
	if wc.client == nil || !wc.client.IsConnected() {
		return
	}
	if wc.client.Store != nil && len(wc.client.Store.PushName) == 0 {
		return
	}
	state := types.PresenceUnavailable
	if available {
		state = types.PresenceAvailable
	}
	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := wc.client.SendPresence(pctx, state); err != nil {
		log.Printf("[wa] SendPresence(%s) failed: %v", state, err)
	}
}

// SubscribePresence asks WhatsApp servers for online / last-seen updates for a 1-on-1 contact.
func (wc *WAClient) SubscribePresence(ctx context.Context, chatJIDStr string) error {
	if wc.client == nil || !wc.client.IsConnected() || chatJIDStr == "" {
		return nil
	}
	jid, err := types.ParseJID(chatJIDStr)
	if err != nil {
		return err
	}
	if jid.Server == types.GroupServer || jid.Server == types.BroadcastServer || jid.Server == types.NewsletterServer {
		return nil
	}

	wc.SetOwnPresence(ctx, true)

	// Subscribe to the target JID and, if it's a @lid, also try its @s.whatsapp.net PN JID
	targets := []types.JID{jid.ToNonAD()}
	if wc.client.Store != nil && wc.client.Store.LIDs != nil {
		if jid.Server == types.HiddenUserServer {
			if pn, perr := wc.client.Store.LIDs.GetPNForLID(ctx, jid.ToNonAD()); perr == nil && !pn.IsEmpty() {
				targets = append(targets, pn.ToNonAD())
			}
		}
	}
	for _, t := range targets {
		sctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if serr := wc.client.SubscribePresence(sctx, t); serr != nil {
			log.Printf("[wa] SubscribePresence(%s) error: %v", t.String(), serr)
		}
		cancel()
	}
	return nil
}

// GetPresence returns the latest known online / last-seen / typing state for chatJIDStr.
func (wc *WAClient) GetPresence(chatJIDStr string) ContactPresence {
	if chatJIDStr == "" {
		return ContactPresence{}
	}
	wc.presenceMu.RLock()
	if p, ok := wc.presenceMap[chatJIDStr]; ok {
		wc.presenceMu.RUnlock()
		p.JID = chatJIDStr
		return p
	}
	wc.presenceMu.RUnlock()

	if parsed, err := types.ParseJID(chatJIDStr); err == nil {
		for _, alias := range wc.resolveJIDAliases(parsed) {
			wc.presenceMu.RLock()
			p, ok := wc.presenceMap[alias]
			wc.presenceMu.RUnlock()
			if ok {
				p.JID = chatJIDStr
				return p
			}
		}
	}
	return ContactPresence{JID: chatJIDStr}
}

func (wc *WAClient) handlePresenceEvent(evt *events.Presence) {
	if evt == nil || evt.From.IsEmpty() {
		return
	}
	aliases := wc.resolveJIDAliases(evt.From)

	wc.presenceMu.Lock()
	var prev ContactPresence
	for _, a := range aliases {
		if p, ok := wc.presenceMap[a]; ok {
			prev = p
			break
		}
	}

	online := !evt.Unavailable
	lastSeen := prev.LastSeen
	if !evt.LastSeen.IsZero() && evt.LastSeen.Unix() > 0 {
		lastSeen = evt.LastSeen.Unix()
	} else if !online && prev.Online {
		// Contact just transitioned from online -> offline without an explicit last= attribute
		lastSeen = time.Now().Unix()
	}

	chatState := prev.ChatState
	if !online {
		chatState = ""
	}

	updated := ContactPresence{
		JID:       aliases[0],
		Online:    online,
		LastSeen:  lastSeen,
		ChatState: chatState,
		Known:     online || lastSeen > 0,
	}
	for _, a := range aliases {
		cp := updated
		cp.JID = a
		wc.presenceMap[a] = cp
	}
	wc.presenceMu.Unlock()

	wc.mu.RLock()
	cb := wc.onPresenceUpdate
	wc.mu.RUnlock()
	if cb != nil {
		for _, a := range aliases {
			cp := updated
			cp.JID = a
			cb(cp)
		}
	}
}

func (wc *WAClient) handleChatPresenceEvent(evt *events.ChatPresence) {
	if evt == nil || evt.Chat.IsEmpty() || evt.IsGroup {
		return
	}
	aliases := wc.resolveJIDAliases(evt.Chat)

	stateStr := ""
	if evt.State == types.ChatPresenceComposing {
		if evt.Media == types.ChatPresenceMediaAudio {
			stateStr = "recording"
		} else {
			stateStr = "composing"
		}
	}

	wc.presenceMu.Lock()
	var prev ContactPresence
	for _, a := range aliases {
		if p, ok := wc.presenceMap[a]; ok {
			prev = p
			break
		}
	}
	updated := prev
	updated.JID = aliases[0]
	updated.ChatState = stateStr
	if stateStr != "" {
		updated.Online = true
		updated.Known = true
	}
	for _, a := range aliases {
		cp := updated
		cp.JID = a
		wc.presenceMap[a] = cp
	}
	wc.presenceMu.Unlock()

	wc.mu.RLock()
	cb := wc.onPresenceUpdate
	wc.mu.RUnlock()
	if cb != nil {
		for _, a := range aliases {
			cp := updated
			cp.JID = a
			cb(cp)
		}
	}
}

func (wc *WAClient) handleReceiptEvent(evt *events.Receipt) {
	if evt == nil {
		return
	}

	// Our own other device read incoming messages -> clear local unread counter
	if evt.Type == types.ReceiptTypeReadSelf || evt.Type == types.ReceiptTypePlayedSelf {
		for _, alias := range wc.resolveJIDAliases(evt.Chat) {
			_, _ = wc.appDB.Exec(`UPDATE chats SET unread_count = 0 WHERE jid = ?`, alias)
		}
		wc.emitChatsUpdated()
		return
	}

	var newStatus string
	switch evt.Type {
	case types.ReceiptTypeDelivered:
		newStatus = ReceiptStatusDelivered
	case types.ReceiptTypeRead, types.ReceiptTypePlayed:
		newStatus = ReceiptStatusRead
	default:
		return
	}

	newRank := receiptRank(newStatus)
	updatedIDs := make([]string, 0, len(evt.MessageIDs))
	var maxTS int64

	for _, mid := range evt.MessageIDs {
		idStr := string(mid)
		if idStr == "" {
			continue
		}
		var curStatus string
		var ts int64
		err := wc.appDB.QueryRow(`SELECT receipt_status, timestamp FROM messages WHERE id = ?`, idStr).Scan(&curStatus, &ts)
		if err != nil {
			continue
		}
		if ts > maxTS {
			maxTS = ts
		}
		if receiptRank(curStatus) < newRank {
			if _, uerr := wc.appDB.Exec(`UPDATE messages SET receipt_status = ? WHERE id = ?`, newStatus, idStr); uerr == nil {
				updatedIDs = append(updatedIDs, idStr)
			}
		}
	}

	// In 1-on-1 chats, reading a message implies all earlier outgoing messages were also read
	aliases := wc.resolveJIDAliases(evt.Chat)
	if !evt.IsGroup && newStatus == ReceiptStatusRead && maxTS > 0 {
		for _, alias := range aliases {
			rows, qerr := wc.appDB.Query(`
				SELECT id FROM messages
				WHERE chat_jid = ? AND from_me = 1 AND timestamp <= ? AND receipt_status != 'READ'`,
				alias, maxTS)
			if qerr == nil {
				var olderIDs []string
				for rows.Next() {
					var oid string
					if rows.Scan(&oid) == nil {
						olderIDs = append(olderIDs, oid)
					}
				}
				rows.Close()
				for _, oid := range olderIDs {
					if _, uerr := wc.appDB.Exec(`UPDATE messages SET receipt_status = 'READ' WHERE id = ?`, oid); uerr == nil {
						updatedIDs = append(updatedIDs, oid)
					}
				}
			}
		}
	}

	if len(updatedIDs) == 0 {
		return
	}

	wc.mu.RLock()
	cb := wc.onReceiptUpdate
	wc.mu.RUnlock()
	if cb != nil {
		for _, alias := range aliases {
			cb(ReceiptUpdate{
				ChatJID:    alias,
				MessageIDs: updatedIDs,
				Status:     newStatus,
			})
		}
	}
}

// SendRawCallSignal sends an E2EE WhatsApp signaling text frame used by WhatsUT-to-WhatsUT calls.
func (wc *WAClient) SendRawCallSignal(ctx context.Context, chatJIDStr, payload string) error {
	if wc.client == nil || !wc.client.IsConnected() {
		return errors.New("brak połączenia z serwerami WhatsApp")
	}
	targetJID, err := types.ParseJID(chatJIDStr)
	if err != nil {
		return err
	}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err = wc.client.SendMessage(sctx, targetJID, &waE2E.Message{
		Conversation: proto.String(payload),
	})
	return err
}

// RejectNativeCall rejects an incoming call from official WhatsApp.
func (wc *WAClient) RejectNativeCall(ctx context.Context, callFromStr, callID string) error {
	if wc.client == nil || !wc.client.IsConnected() {
		return errors.New("brak połączenia z serwerami WhatsApp")
	}
	fromJID, err := types.ParseJID(callFromStr)
	if err != nil {
		return err
	}
	rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return wc.client.RejectCall(rctx, fromJID, callID)
}

// ResolveContactName returns the best human-readable name for a chat JID.
func (wc *WAClient) ResolveContactName(chatJIDStr string) string {
	var name string
	if err := wc.appDB.QueryRow(`SELECT name FROM chats WHERE jid = ?`, chatJIDStr).Scan(&name); err == nil && name != "" && !isFallbackName(name, chatJIDStr) {
		return name
	}
	if parsed, err := types.ParseJID(chatJIDStr); err == nil {
		if n := wc.lookupBestNameForJID(wc.ctx, parsed); n != "" {
			return n
		}
		if parsed.User != "" {
			return "+" + parsed.User
		}
	}
	return chatJIDStr
}

// LogLocalCallMessage inserts a clean human-readable call history entry into local SQLite & emits it to UI.
func (wc *WAClient) LogLocalCallMessage(chatJIDStr, text string, fromMe bool) {
	if chatJIDStr == "" || text == "" {
		return
	}
	now := time.Now().Unix()
	sender := chatJIDStr
	if fromMe {
		sender = wc.OwnJIDString()
	}
	stored := StoredMessage{
		ID:            fmt.Sprintf("local-call-%d", time.Now().UnixNano()),
		ChatJID:       chatJIDStr,
		Sender:        sender,
		SenderName:    wc.ResolveContactName(chatJIDStr),
		FromMe:        fromMe,
		Timestamp:     now,
		Text:          text,
		MediaStatus:   MediaStatusNone,
		ReceiptStatus: ReceiptStatusRead,
	}
	if err := wc.SaveMessage(stored, nil); err != nil {
		log.Printf("[wa] failed to save local call log: %v", err)
		return
	}
	_ = wc.UpdateChatSummary(chatJIDStr, "", text, now, false)

	wc.mu.RLock()
	onMsg := wc.onNewMessage
	wc.mu.RUnlock()
	if onMsg != nil {
		onMsg(stored)
	}
}

func (wc *WAClient) upsertReactionDB(msgID, chatJID, senderJID, emoji string, ts int64) {
	if msgID == "" || senderJID == "" {
		return
	}
	if emoji == "" {
		_, _ = wc.appDB.Exec(`DELETE FROM message_reactions WHERE message_id = ? AND sender_jid = ?`, msgID, senderJID)
		return
	}
	_, _ = wc.appDB.Exec(`
		INSERT INTO message_reactions (message_id, chat_jid, sender_jid, emoji, timestamp)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(message_id, sender_jid) DO UPDATE SET
			emoji = excluded.emoji,
			timestamp = excluded.timestamp`,
		msgID, chatJID, senderJID, emoji, ts,
	)
}

// GetMessageReactionsSummary returns a compact emoji summary (e.g. "👍" or "👍 2 ❤️") for a message.
func (wc *WAClient) GetMessageReactionsSummary(msgID string) string {
	if msgID == "" {
		return ""
	}
	rows, err := wc.appDB.Query(`
		SELECT emoji FROM message_reactions
		WHERE message_id = ? AND emoji != ''
		ORDER BY timestamp ASC`, msgID)
	if err != nil {
		return ""
	}
	defer rows.Close()

	order := make([]string, 0)
	counts := make(map[string]int)
	for rows.Next() {
		var e string
		if rows.Scan(&e) == nil && e != "" {
			if counts[e] == 0 {
				order = append(order, e)
			}
			counts[e]++
		}
	}
	if len(order) == 0 {
		return ""
	}
	parts := make([]string, 0, len(order))
	for _, e := range order {
		if counts[e] > 1 {
			parts = append(parts, fmt.Sprintf("%s %d", e, counts[e]))
		} else {
			parts = append(parts, e)
		}
	}
	return strings.Join(parts, " ")
}

func reactionTargetSnippet(lang string, m StoredMessage) string {
	icon := ""
	switch m.MediaType {
	case "image":
		icon = "📷 "
	case "video":
		icon = "🎥 "
	case "audio":
		icon = "🎵 "
	case "document":
		icon = "📄 "
	}
	txt := strings.TrimSpace(m.Text)
	if txt != "" {
		runes := []rune(txt)
		if len(runes) > 40 {
			txt = string(runes[:40]) + "…"
		}
		if icon != "" {
			return icon + txt
		}
		return "„" + txt + "”"
	}
	if icon != "" {
		switch m.MediaType {
		case "image":
			return BackendText(lang, "media_image")
		case "video":
			return BackendText(lang, "media_video")
		case "audio":
			return BackendText(lang, "media_audio")
		default:
			return BackendText(lang, "media_document")
		}
	}
	return ""
}

func (wc *WAClient) handleReactionMessage(evt *events.Message, react *waE2E.ReactionMessage, isHistory bool) {
	if evt == nil || react == nil {
		return
	}
	targetID := react.GetKey().GetID()
	if targetID == "" {
		return
	}

	emoji := strings.TrimSpace(react.GetText())
	chatJID := evt.Info.Chat.ToNonAD().String()
	senderJID := evt.Info.Sender.ToNonAD().String()
	if evt.Info.IsFromMe {
		senderJID = wc.OwnJIDString()
	}
	ts := react.GetSenderTimestampMS() / 1000
	if ts <= 0 {
		ts = evt.Info.Timestamp.Unix()
	}
	if ts <= 0 {
		ts = time.Now().Unix()
	}

	lang := wc.mediaMgr.CurrentLanguage()
	resolvedChatJID := chatJID
	var targetSnippet string
	if targetMsg, err := wc.GetMessageByID(targetID); err == nil {
		if targetMsg.ChatJID != "" {
			resolvedChatJID = targetMsg.ChatJID
		}
		targetSnippet = reactionTargetSnippet(lang, targetMsg)
	}

	wc.upsertReactionDB(targetID, resolvedChatJID, senderJID, emoji, ts)
	summary := wc.GetMessageReactionsSummary(targetID)

	if isHistory {
		return
	}

	// Emit live reaction update to QML (covering both resolved JID and PN/LID aliases)
	wc.mu.RLock()
	onReaction := wc.onReactionUpdate
	onNotify := wc.onNotifyLomiri
	viewingFn := wc.isViewingChat
	wc.mu.RUnlock()

	aliases := wc.resolveJIDAliases(evt.Info.Chat)
	emitted := make(map[string]struct{})
	if onReaction != nil {
		for _, a := range append([]string{resolvedChatJID}, aliases...) {
			if _, ok := emitted[a]; ok || a == "" {
				continue
			}
			emitted[a] = struct{}{}
			onReaction(ReactionUpdate{
				ChatJID:   a,
				MessageID: targetID,
				Reactions: summary,
			})
		}
	}

	if emoji == "" {
		return
	}

	preview := fmt.Sprintf(BackendText(lang, "reaction_msg"), emoji)
	if targetSnippet != "" {
		preview = fmt.Sprintf(BackendText(lang, "reaction_snippet"), emoji, targetSnippet)
	}

	isViewing := viewingFn != nil && (viewingFn(resolvedChatJID) || viewingFn(chatJID))
	chatName := ""
	if !evt.Info.IsGroup {
		chatName = wc.lookupBestNameForJID(wc.ctx, evt.Info.Chat)
		if chatName == "" && !evt.Info.IsFromMe && evt.Info.PushName != "" {
			chatName = evt.Info.PushName
		}
	}

	shouldIncUnread := !evt.Info.IsFromMe && !isViewing
	_ = wc.UpdateChatSummary(resolvedChatJID, chatName, preview, ts, shouldIncUnread)
	wc.emitChatsUpdated()

	if !evt.Info.IsFromMe && !isViewing && onNotify != nil && !wc.IsChatMuted(resolvedChatJID) && !wc.IsChatMuted(chatJID) {
		title := chatName
		if title == "" {
			title = wc.ResolveContactName(resolvedChatJID)
		}
		if title == "" {
			title = evt.Info.PushName
		}
		if title == "" {
			title = evt.Info.Chat.User
		}
		onNotify(title, preview, resolvedChatJID, wc.TotalUnreadCount())
	}
}

// SendReaction sends (or toggles off / removes when emoji == "") a WhatsApp emoji reaction to targetMsgID.
func (wc *WAClient) SendReaction(ctx context.Context, chatJIDStr, targetMsgID, emoji string) (ReactionUpdate, error) {
	if wc.client == nil || !wc.client.IsConnected() {
		return ReactionUpdate{}, errors.New("brak połączenia z serwerami WhatsApp")
	}
	if chatJIDStr == "" || targetMsgID == "" {
		return ReactionUpdate{}, errors.New("nieprawidłowe parametry reakcji")
	}

	chatJID, err := types.ParseJID(chatJIDStr)
	if err != nil {
		return ReactionUpdate{}, err
	}

	senderJID := types.EmptyJID
	if targetMsg, merr := wc.GetMessageByID(targetMsgID); merr == nil && !targetMsg.FromMe {
		if targetMsg.Sender != "" {
			if parsed, perr := types.ParseJID(targetMsg.Sender); perr == nil {
				senderJID = parsed
			}
		}
		if senderJID.IsEmpty() {
			senderJID = chatJID
		}
	}

	emoji = strings.TrimSpace(emoji)
	// Toggle off if the user already reacted with this exact emoji
	if emoji != "" {
		var existing string
		if qerr := wc.appDB.QueryRow(
			`SELECT emoji FROM message_reactions WHERE message_id = ? AND sender_jid = ?`,
			targetMsgID, wc.OwnJIDString(),
		).Scan(&existing); qerr == nil && existing == emoji {
			emoji = ""
		}
	}

	msg := wc.client.BuildReaction(chatJID, senderJID, types.MessageID(targetMsgID), emoji)
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := wc.client.SendMessage(sctx, chatJID, msg); err != nil {
		return ReactionUpdate{}, fmt.Errorf("nie udało się wysłać reakcji: %w", err)
	}

	wc.upsertReactionDB(targetMsgID, chatJIDStr, wc.OwnJIDString(), emoji, time.Now().Unix())
	summary := wc.GetMessageReactionsSummary(targetMsgID)
	upd := ReactionUpdate{
		ChatJID:   chatJIDStr,
		MessageID: targetMsgID,
		Reactions: summary,
	}

	wc.mu.RLock()
	onReaction := wc.onReactionUpdate
	wc.mu.RUnlock()
	if onReaction != nil {
		onReaction(upd)
	}
	return upd, nil
}

// jidAndAliases returns chatJIDStr together with any PN <-> LID counterpart so chat flags stay consistent.
func (wc *WAClient) jidAndAliases(chatJIDStr string) []string {
	if chatJIDStr == "" {
		return nil
	}
	out := []string{chatJIDStr}
	seen := map[string]struct{}{chatJIDStr: {}}
	if parsed, err := types.ParseJID(chatJIDStr); err == nil {
		for _, a := range wc.resolveJIDAliases(parsed) {
			if a != "" {
				if _, ok := seen[a]; !ok {
					seen[a] = struct{}{}
					out = append(out, a)
				}
			}
		}
	}
	return out
}

func (wc *WAClient) IsChatMuted(chatJIDStr string) bool {
	for _, jid := range wc.jidAndAliases(chatJIDStr) {
		var mutedInt int
		if err := wc.appDB.QueryRow(`SELECT muted FROM chats WHERE jid = ?`, jid).Scan(&mutedInt); err == nil && mutedInt != 0 {
			return true
		}
	}
	return false
}

func (wc *WAClient) SetChatMuted(chatJIDStr string, muted bool) error {
	if chatJIDStr == "" {
		return errors.New("nieprawidłowy JID")
	}
	val := boolToInt(muted)
	for _, jid := range wc.jidAndAliases(chatJIDStr) {
		if _, err := wc.appDB.Exec(`UPDATE chats SET muted = ? WHERE jid = ?`, val, jid); err != nil {
			return err
		}
	}
	if muted {
		wc.mu.RLock()
		cb := wc.onMarkRead
		wc.mu.RUnlock()
		if cb != nil {
			cb(chatJIDStr, wc.TotalUnreadCount())
		}
	}
	wc.emitChatsUpdated()
	return nil
}

func (wc *WAClient) SetChatArchived(chatJIDStr string, archived bool) error {
	if chatJIDStr == "" {
		return errors.New("nieprawidłowy JID")
	}
	val := boolToInt(archived)
	for _, jid := range wc.jidAndAliases(chatJIDStr) {
		if _, err := wc.appDB.Exec(`UPDATE chats SET archived = ? WHERE jid = ?`, val, jid); err != nil {
			return err
		}
	}
	if archived {
		wc.mu.RLock()
		cb := wc.onMarkRead
		wc.mu.RUnlock()
		if cb != nil {
			cb(chatJIDStr, wc.TotalUnreadCount())
		}
	}
	wc.emitChatsUpdated()
	return nil
}

func (wc *WAClient) SetChatPinned(chatJIDStr string, pinned bool) error {
	if chatJIDStr == "" {
		return errors.New("nieprawidłowy JID")
	}
	val := boolToInt(pinned)
	for _, jid := range wc.jidAndAliases(chatJIDStr) {
		if _, err := wc.appDB.Exec(`UPDATE chats SET pinned = ? WHERE jid = ?`, val, jid); err != nil {
			return err
		}
	}
	wc.emitChatsUpdated()
	return nil
}

func (wc *WAClient) DeleteChat(chatJIDStr string) error {
	if chatJIDStr == "" {
		return errors.New("nieprawidłowy JID")
	}
	targets := wc.jidAndAliases(chatJIDStr)

	var cleanMediaPrefix string
	if wc.mediaMgr != nil && wc.mediaMgr.mediaDir != "" {
		cleanMediaPrefix = filepath.Clean(wc.mediaMgr.mediaDir) + string(os.PathSeparator)
	}

	for _, jid := range targets {
		// Safely remove cached media files strictly inside mediaDir
		if cleanMediaPrefix != "" {
			rows, err := wc.appDB.Query(`SELECT local_path FROM messages WHERE chat_jid = ? AND local_path != ''`, jid)
			if err == nil {
				var paths []string
				for rows.Next() {
					var lp string
					if rows.Scan(&lp) == nil && lp != "" {
						paths = append(paths, lp)
					}
				}
				rows.Close()
				for _, lp := range paths {
					cleanLP := filepath.Clean(lp)
					if strings.HasPrefix(cleanLP, cleanMediaPrefix) {
						_ = os.Remove(cleanLP)
					}
				}
			}
		}

		_, _ = wc.appDB.Exec(`DELETE FROM message_reactions WHERE chat_jid = ? OR message_id IN (SELECT id FROM messages WHERE chat_jid = ?)`, jid, jid)
		_, _ = wc.appDB.Exec(`DELETE FROM messages WHERE chat_jid = ?`, jid)
		_, _ = wc.appDB.Exec(`DELETE FROM chats WHERE jid = ?`, jid)
	}

	wc.mu.RLock()
	onRead := wc.onMarkRead
	onDel := wc.onChatDeleted
	wc.mu.RUnlock()
	if onRead != nil {
		onRead(chatJIDStr, wc.TotalUnreadCount())
	}
	if onDel != nil {
		for _, jid := range targets {
			onDel(jid)
		}
	}
	wc.emitChatsUpdated()
	return nil
}
