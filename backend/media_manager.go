package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// MediaTypeFlags controls per-media-type permissions.
type MediaTypeFlags struct {
	Images    bool `json:"images"`
	Audio     bool `json:"audio"`
	Video     bool `json:"video"`
	Documents bool `json:"documents"`
}

func (f MediaTypeFlags) Allowed(mediaType string) bool {
	switch mediaType {
	case "image", "images":
		return f.Images
	case "audio":
		return f.Audio
	case "video":
		return f.Video
	case "document", "documents":
		return f.Documents
	default:
		return false
	}
}

// Settings mirrors the specification's settings.json format.
type Settings struct {
	AutoDownloadWiFi    MediaTypeFlags `json:"auto_download_wifi"`
	AutoDownloadMobile  MediaTypeFlags `json:"auto_download_mobile"`
	AllowUploadMobile   MediaTypeFlags `json:"allow_upload_mobile"`
	SyncHistoryOnWiFi   bool           `json:"sync_history_on_wifi"`
	SyncHistoryOnMobile bool           `json:"sync_history_on_mobile"`
	Language            string         `json:"language"`
}

func DefaultSettings() Settings {
	return Settings{
		AutoDownloadWiFi: MediaTypeFlags{
			Images:    true,
			Audio:     true,
			Video:     true,
			Documents: true,
		},
		AutoDownloadMobile: MediaTypeFlags{
			Images:    false,
			Audio:     true,
			Video:     false,
			Documents: false,
		},
		AllowUploadMobile: MediaTypeFlags{
			Images:    true,
			Audio:     true,
			Video:     false,
			Documents: true,
		},
		SyncHistoryOnWiFi:   true,
		SyncHistoryOnMobile: false,
		Language:            "pl",
	}
}

const (
	MediaStatusNone            = "NONE"
	MediaStatusPendingDownload = "PENDING_DOWNLOAD"
	MediaStatusDownloading     = "DOWNLOADING"
	MediaStatusDownloaded      = "DOWNLOADED"
	MediaStatusWaitingForWiFi  = "WAITING_FOR_WIFI"
	MediaStatusUploading       = "UPLOADING"
	MediaStatusSent            = "SENT"
	MediaStatusFailed          = "FAILED"
)

// MediaMetadata holds WhatsApp encryption/download parameters for deferred downloads.
type MediaMetadata struct {
	MsgID         string
	MediaType     string
	MimeType      string
	FileName      string
	FileSize      uint64
	DirectPath    string
	MediaKey      []byte
	FileSHA256    []byte
	FileEncSHA256 []byte
	ThumbnailB64  string
	Status        string
	LocalPath     string
}

// MediaManager enforces Wi-Fi/mobile download, upload, and history sync policies.
type MediaManager struct {
	mu           sync.RWMutex
	settingsPath string
	mediaDir     string
	settings     Settings
	db           *sql.DB
	netMon       *NetworkMonitor
	waClient     *WAClient
	onUpdate     func(msg StoredMessage)
}

func NewMediaManager(settingsPath, mediaDir string, db *sql.DB, netMon *NetworkMonitor) (*MediaManager, error) {
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		return nil, err
	}

	mm := &MediaManager{
		settingsPath: settingsPath,
		mediaDir:     mediaDir,
		settings:     DefaultSettings(),
		db:           db,
		netMon:       netMon,
	}

	if err := mm.loadSettings(); err != nil {
		log.Printf("[media] using default settings (%v)", err)
		_ = mm.saveSettingsLocked()
	}
	return mm, nil
}

func (mm *MediaManager) SetWAClient(c *WAClient) {
	mm.mu.Lock()
	mm.waClient = c
	mm.mu.Unlock()
}

func (mm *MediaManager) SetUpdateCallback(fn func(msg StoredMessage)) {
	mm.mu.Lock()
	mm.onUpdate = fn
	mm.mu.Unlock()
}

func (mm *MediaManager) GetSettings() Settings {
	mm.mu.RLock()
	defer mm.mu.RUnlock()
	return mm.settings
}

func (mm *MediaManager) UpdateSettings(s Settings) error {
	s.Language = NormalizeLanguage(s.Language)
	mm.mu.Lock()
	mm.settings = s
	err := mm.saveSettingsLocked()
	mm.mu.Unlock()
	return err
}

func (mm *MediaManager) CurrentLanguage() string {
	return NormalizeLanguage(mm.GetSettings().Language)
}

func (mm *MediaManager) loadSettings() error {
	data, err := os.ReadFile(mm.settingsPath)
	if err != nil {
		return err
	}
	s := DefaultSettings()
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	s.Language = NormalizeLanguage(s.Language)
	mm.settings = s
	return nil
}

func (mm *MediaManager) saveSettingsLocked() error {
	data, err := json.MarshalIndent(mm.settings, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(mm.settingsPath, data, 0o600)
}

// ShouldAutoDownload returns true if incoming media of mediaType should be fetched automatically now.
func (mm *MediaManager) ShouldAutoDownload(mediaType string) bool {
	s := mm.GetSettings()
	switch mm.netMon.CurrentType() {
	case NetworkTypeWiFi:
		return s.AutoDownloadWiFi.Allowed(mediaType)
	case NetworkTypeMobile:
		return s.AutoDownloadMobile.Allowed(mediaType)
	default:
		return false
	}
}

// ShouldAllowUploadNow returns true if outgoing media of mediaType can be uploaded on the current network.
func (mm *MediaManager) ShouldAllowUploadNow(mediaType string) bool {
	s := mm.GetSettings()
	switch mm.netMon.CurrentType() {
	case NetworkTypeWiFi:
		return true
	case NetworkTypeMobile:
		return s.AllowUploadMobile.Allowed(mediaType)
	default:
		return false
	}
}

// ShouldSyncFullHistory returns true if full HistorySync batches should be processed right now.
func (mm *MediaManager) ShouldSyncFullHistory() bool {
	s := mm.GetSettings()
	if mm.netMon.IsWiFi() {
		return s.SyncHistoryOnWiFi
	}
	if mm.netMon.IsMobile() {
		return s.SyncHistoryOnMobile
	}
	return false
}

// ExtractIncomingMedia parses any media attachment from a waE2E.Message without downloading it.
func ExtractIncomingMedia(msgID string, msg *waE2E.Message) (*MediaMetadata, string) {
	if msg == nil {
		return nil, ""
	}
	if img := msg.GetImageMessage(); img != nil {
		return &MediaMetadata{
			MsgID:         msgID,
			MediaType:     "image",
			MimeType:      img.GetMimetype(),
			FileName:      "",
			FileSize:      img.GetFileLength(),
			DirectPath:    img.GetDirectPath(),
			MediaKey:      img.GetMediaKey(),
			FileSHA256:    img.GetFileSHA256(),
			FileEncSHA256: img.GetFileEncSHA256(),
			ThumbnailB64:  base64.StdEncoding.EncodeToString(img.GetJPEGThumbnail()),
			Status:        MediaStatusPendingDownload,
		}, img.GetCaption()
	}
	if vid := msg.GetVideoMessage(); vid != nil {
		return &MediaMetadata{
			MsgID:         msgID,
			MediaType:     "video",
			MimeType:      vid.GetMimetype(),
			FileName:      "",
			FileSize:      vid.GetFileLength(),
			DirectPath:    vid.GetDirectPath(),
			MediaKey:      vid.GetMediaKey(),
			FileSHA256:    vid.GetFileSHA256(),
			FileEncSHA256: vid.GetFileEncSHA256(),
			ThumbnailB64:  base64.StdEncoding.EncodeToString(vid.GetJPEGThumbnail()),
			Status:        MediaStatusPendingDownload,
		}, vid.GetCaption()
	}
	if aud := msg.GetAudioMessage(); aud != nil {
		return &MediaMetadata{
			MsgID:         msgID,
			MediaType:     "audio",
			MimeType:      aud.GetMimetype(),
			FileName:      "",
			FileSize:      aud.GetFileLength(),
			DirectPath:    aud.GetDirectPath(),
			MediaKey:      aud.GetMediaKey(),
			FileSHA256:    aud.GetFileSHA256(),
			FileEncSHA256: aud.GetFileEncSHA256(),
			ThumbnailB64:  "",
			Status:        MediaStatusPendingDownload,
		}, ""
	}
	if doc := msg.GetDocumentMessage(); doc != nil {
		return &MediaMetadata{
			MsgID:         msgID,
			MediaType:     "document",
			MimeType:      doc.GetMimetype(),
			FileName:      doc.GetFileName(),
			FileSize:      doc.GetFileLength(),
			DirectPath:    doc.GetDirectPath(),
			MediaKey:      doc.GetMediaKey(),
			FileSHA256:    doc.GetFileSHA256(),
			FileEncSHA256: doc.GetFileEncSHA256(),
			ThumbnailB64:  base64.StdEncoding.EncodeToString(doc.GetJPEGThumbnail()),
			Status:        MediaStatusPendingDownload,
		}, doc.GetCaption()
	}
	return nil, ""
}

// MaybeAutoDownload checks rules and triggers background download if permitted.
func (mm *MediaManager) MaybeAutoDownload(msgID, mediaType string) {
	if mm.ShouldAutoDownload(mediaType) {
		go func() {
			if _, err := mm.ForceDownloadMedia(context.Background(), msgID); err != nil {
				log.Printf("[media] auto-download failed for %s: %v", msgID, err)
			}
		}()
	}
}

// ForceDownloadMedia downloads an attachment on demand regardless of network policy.
func (mm *MediaManager) ForceDownloadMedia(ctx context.Context, msgID string) (StoredMessage, error) {
	mm.mu.RLock()
	wc := mm.waClient
	mm.mu.RUnlock()

	if wc == nil || wc.client == nil || !wc.client.IsConnected() {
		return StoredMessage{}, errors.New("not connected to WhatsApp")
	}

	meta, err := mm.loadMediaMeta(msgID)
	if err != nil {
		return StoredMessage{}, err
	}
	if meta.Status == MediaStatusDownloaded && meta.LocalPath != "" {
		if _, statErr := os.Stat(meta.LocalPath); statErr == nil {
			return wc.GetMessageByID(msgID)
		}
	}

	_ = mm.updateMediaStatus(msgID, MediaStatusDownloading, "")
	mm.notifyUpdate(wc, msgID)

	downloadable, err := buildDownloadable(meta)
	if err != nil {
		_ = mm.updateMediaStatus(msgID, MediaStatusPendingDownload, "")
		mm.notifyUpdate(wc, msgID)
		return StoredMessage{}, err
	}

	data, err := wc.client.Download(ctx, downloadable)
	if err != nil {
		_ = mm.updateMediaStatus(msgID, MediaStatusPendingDownload, "")
		mm.notifyUpdate(wc, msgID)
		return StoredMessage{}, fmt.Errorf("download failed: %w", err)
	}

	ext := extensionForMedia(meta.MimeType, meta.MediaType, meta.FileName)
	safeID := strings.NewReplacer("/", "_", "\\", "_", ":", "_").Replace(msgID)
	localPath := filepath.Join(mm.mediaDir, fmt.Sprintf("%s%s", safeID, ext))
	if err := os.WriteFile(localPath, data, 0o600); err != nil {
		_ = mm.updateMediaStatus(msgID, MediaStatusPendingDownload, "")
		mm.notifyUpdate(wc, msgID)
		return StoredMessage{}, err
	}

	if err := mm.updateMediaStatus(msgID, MediaStatusDownloaded, localPath); err != nil {
		return StoredMessage{}, err
	}
	mm.notifyUpdate(wc, msgID)
	return wc.GetMessageByID(msgID)
}

// SendOrQueueMedia either uploads/sends media immediately or queues it as WAITING_FOR_WIFI.
func (mm *MediaManager) SendOrQueueMedia(ctx context.Context, chatJIDStr, filePath, mediaType, caption string, forceNow bool) (StoredMessage, error) {
	mm.mu.RLock()
	wc := mm.waClient
	mm.mu.RUnlock()

	if wc == nil {
		return StoredMessage{}, errors.New("WhatsApp client not initialized")
	}

	cleanPath := strings.TrimPrefix(filePath, "file://")
	info, err := os.Stat(cleanPath)
	if err != nil {
		return StoredMessage{}, fmt.Errorf("cannot read file %s: %w", cleanPath, err)
	}

	mediaType = normalizeMediaType(mediaType, cleanPath)
	mimeType := detectMimeType(cleanPath, mediaType)
	localID := fmt.Sprintf("local-%d", time.Now().UnixNano())
	now := time.Now().Unix()

	stored := StoredMessage{
		ID:            localID,
		ChatJID:       chatJIDStr,
		Sender:        wc.OwnJIDString(),
		FromMe:        true,
		Timestamp:     now,
		Text:          caption,
		MediaType:     mediaType,
		MimeType:      mimeType,
		FileName:      filepath.Base(cleanPath),
		FileSize:      uint64(info.Size()),
		MediaStatus:   MediaStatusUploading,
		LocalPath:     cleanPath,
	}

	canSendNow := forceNow || mm.ShouldAllowUploadNow(mediaType)
	if !canSendNow {
		stored.MediaStatus = MediaStatusWaitingForWiFi
	}

	if err := wc.SaveMessage(stored, nil); err != nil {
		return StoredMessage{}, err
	}

	if !canSendNow {
		log.Printf("[media] queued %s (%s) as WAITING_FOR_WIFI", localID, mediaType)
		mm.notifyUpdate(wc, localID)
		return stored, nil
	}

	return mm.performUploadAndSend(ctx, wc, stored)
}

// ForceSendQueuedMedia immediately sends a WAITING_FOR_WIFI outgoing media message.
func (mm *MediaManager) ForceSendQueuedMedia(ctx context.Context, msgID string) (StoredMessage, error) {
	mm.mu.RLock()
	wc := mm.waClient
	mm.mu.RUnlock()

	if wc == nil {
		return StoredMessage{}, errors.New("WhatsApp client not initialized")
	}

	stored, err := wc.GetMessageByID(msgID)
	if err != nil {
		return StoredMessage{}, err
	}
	if stored.MediaStatus != MediaStatusWaitingForWiFi && stored.MediaStatus != MediaStatusFailed {
		return stored, nil
	}
	return mm.performUploadAndSend(ctx, wc, stored)
}

// FlushWiFiQueue uploads all WAITING_FOR_WIFI messages and downloads eligible pending media when Wi-Fi connects.
func (mm *MediaManager) FlushWiFiQueue(ctx context.Context) {
	if !mm.netMon.IsWiFi() {
		return
	}

	mm.mu.RLock()
	wc := mm.waClient
	mm.mu.RUnlock()
	if wc == nil || wc.client == nil || !wc.client.IsConnected() {
		return
	}

	rows, err := mm.db.Query(`SELECT id FROM messages WHERE media_status = ? ORDER BY timestamp ASC`, MediaStatusWaitingForWiFi)
	if err != nil {
		log.Printf("[media] failed to query WAITING_FOR_WIFI queue: %v", err)
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()

	for _, id := range ids {
		if !mm.netMon.IsWiFi() {
			log.Printf("[media] left Wi-Fi while flushing upload queue; pausing")
			break
		}
		log.Printf("[media] auto-flushing WAITING_FOR_WIFI message %s", id)
		if _, err := mm.ForceSendQueuedMedia(ctx, id); err != nil {
			log.Printf("[media] failed to flush %s: %v", id, err)
		}
	}
}

func (mm *MediaManager) performUploadAndSend(ctx context.Context, wc *WAClient, stored StoredMessage) (StoredMessage, error) {
	if wc.client == nil || !wc.client.IsConnected() {
		_ = mm.updateMediaStatus(stored.ID, MediaStatusWaitingForWiFi, stored.LocalPath)
		mm.notifyUpdate(wc, stored.ID)
		return wc.GetMessageByID(stored.ID)
	}

	_ = mm.updateMediaStatus(stored.ID, MediaStatusUploading, stored.LocalPath)
	mm.notifyUpdate(wc, stored.ID)

	data, err := os.ReadFile(stored.LocalPath)
	if err != nil {
		_ = mm.updateMediaStatus(stored.ID, MediaStatusFailed, stored.LocalPath)
		mm.notifyUpdate(wc, stored.ID)
		return StoredMessage{}, err
	}

	targetJID, err := types.ParseJID(stored.ChatJID)
	if err != nil {
		_ = mm.updateMediaStatus(stored.ID, MediaStatusFailed, stored.LocalPath)
		return StoredMessage{}, err
	}

	waMediaType := toWAMediaType(stored.MediaType)
	uploaded, err := wc.client.Upload(ctx, data, waMediaType)
	if err != nil {
		_ = mm.updateMediaStatus(stored.ID, MediaStatusFailed, stored.LocalPath)
		mm.notifyUpdate(wc, stored.ID)
		return StoredMessage{}, fmt.Errorf("upload failed: %w", err)
	}

	waMsg := buildOutgoingMediaMessage(stored, uploaded, uint64(len(data)))
	resp, err := wc.client.SendMessage(ctx, targetJID, waMsg)
	if err != nil {
		_ = mm.updateMediaStatus(stored.ID, MediaStatusFailed, stored.LocalPath)
		mm.notifyUpdate(wc, stored.ID)
		return StoredMessage{}, fmt.Errorf("send media failed: %w", err)
	}

	ts := resp.Timestamp.Unix()
	if now := time.Now().Unix(); ts < now {
		ts = now
	}

	// Update local record with server message ID and SENT status
	_, _ = mm.db.Exec(
		`UPDATE messages SET id = ?, media_status = ?, timestamp = ? WHERE id = ?`,
		resp.ID, MediaStatusSent, ts, stored.ID,
	)
	_ = wc.UpdateChatSummary(stored.ChatJID, "", mediaPreviewLabel(mm.CurrentLanguage(), stored.MediaType, stored.Text), ts, false)
	wc.emitChatsUpdated()

	updated, err := wc.GetMessageByID(resp.ID)
	if err == nil {
		updated.OldID = stored.ID
		mm.mu.RLock()
		cb := mm.onUpdate
		mm.mu.RUnlock()
		if cb != nil {
			cb(updated)
		}
		return updated, nil
	}
	stored.OldID = stored.ID
	stored.ID = resp.ID
	stored.MediaStatus = MediaStatusSent
	return stored, nil
}

func (mm *MediaManager) loadMediaMeta(msgID string) (*MediaMetadata, error) {
	row := mm.db.QueryRow(`
		SELECT id, media_type, mime_type, file_name, file_size,
		       direct_path, media_key, file_sha256, file_enc_sha256,
		       media_status, local_path
		FROM messages WHERE id = ?`, msgID)
	var m MediaMetadata
	if err := row.Scan(
		&m.MsgID, &m.MediaType, &m.MimeType, &m.FileName, &m.FileSize,
		&m.DirectPath, &m.MediaKey, &m.FileSHA256, &m.FileEncSHA256,
		&m.Status, &m.LocalPath,
	); err != nil {
		return nil, err
	}
	return &m, nil
}

func (mm *MediaManager) updateMediaStatus(msgID, status, localPath string) error {
	_, err := mm.db.Exec(`UPDATE messages SET media_status = ?, local_path = ? WHERE id = ?`, status, localPath, msgID)
	return err
}

func (mm *MediaManager) notifyUpdate(wc *WAClient, msgID string) {
	mm.mu.RLock()
	cb := mm.onUpdate
	mm.mu.RUnlock()
	if cb == nil {
		return
	}
	if msg, err := wc.GetMessageByID(msgID); err == nil {
		cb(msg)
	}
}

func buildDownloadable(m *MediaMetadata) (whatsmeow.DownloadableMessage, error) {
	if m.DirectPath == "" || len(m.MediaKey) == 0 {
		return nil, errors.New("missing WhatsApp media download keys")
	}
	switch m.MediaType {
	case "image":
		return &waE2E.ImageMessage{
			DirectPath:    proto.String(m.DirectPath),
			MediaKey:      m.MediaKey,
			FileSHA256:    m.FileSHA256,
			FileEncSHA256: m.FileEncSHA256,
			FileLength:    proto.Uint64(m.FileSize),
			Mimetype:      proto.String(m.MimeType),
		}, nil
	case "video":
		return &waE2E.VideoMessage{
			DirectPath:    proto.String(m.DirectPath),
			MediaKey:      m.MediaKey,
			FileSHA256:    m.FileSHA256,
			FileEncSHA256: m.FileEncSHA256,
			FileLength:    proto.Uint64(m.FileSize),
			Mimetype:      proto.String(m.MimeType),
		}, nil
	case "audio":
		return &waE2E.AudioMessage{
			DirectPath:    proto.String(m.DirectPath),
			MediaKey:      m.MediaKey,
			FileSHA256:    m.FileSHA256,
			FileEncSHA256: m.FileEncSHA256,
			FileLength:    proto.Uint64(m.FileSize),
			Mimetype:      proto.String(m.MimeType),
		}, nil
	case "document":
		return &waE2E.DocumentMessage{
			DirectPath:    proto.String(m.DirectPath),
			MediaKey:      m.MediaKey,
			FileSHA256:    m.FileSHA256,
			FileEncSHA256: m.FileEncSHA256,
			FileLength:    proto.Uint64(m.FileSize),
			Mimetype:      proto.String(m.MimeType),
			FileName:      proto.String(m.FileName),
		}, nil
	default:
		return nil, fmt.Errorf("unsupported media type: %s", m.MediaType)
	}
}

func toWAMediaType(mediaType string) whatsmeow.MediaType {
	switch mediaType {
	case "image":
		return whatsmeow.MediaImage
	case "video":
		return whatsmeow.MediaVideo
	case "audio":
		return whatsmeow.MediaAudio
	default:
		return whatsmeow.MediaDocument
	}
}

func buildOutgoingMediaMessage(stored StoredMessage, up whatsmeow.UploadResponse, size uint64) *waE2E.Message {
	switch stored.MediaType {
	case "image":
		return &waE2E.Message{
			ImageMessage: &waE2E.ImageMessage{
				Caption:       proto.String(stored.Text),
				Mimetype:      proto.String(stored.MimeType),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(size),
			},
		}
	case "video":
		return &waE2E.Message{
			VideoMessage: &waE2E.VideoMessage{
				Caption:       proto.String(stored.Text),
				Mimetype:      proto.String(stored.MimeType),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(size),
			},
		}
	case "audio":
		return &waE2E.Message{
			AudioMessage: &waE2E.AudioMessage{
				Mimetype:      proto.String(stored.MimeType),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(size),
			},
		}
	default:
		return &waE2E.Message{
			DocumentMessage: &waE2E.DocumentMessage{
				Caption:       proto.String(stored.Text),
				FileName:      proto.String(stored.FileName),
				Mimetype:      proto.String(stored.MimeType),
				URL:           proto.String(up.URL),
				DirectPath:    proto.String(up.DirectPath),
				MediaKey:      up.MediaKey,
				FileEncSHA256: up.FileEncSHA256,
				FileSHA256:    up.FileSHA256,
				FileLength:    proto.Uint64(size),
			},
		}
	}
}

func normalizeMediaType(mediaType, path string) string {
	mt := strings.ToLower(strings.TrimSpace(mediaType))
	switch mt {
	case "image", "images", "photo", "picture":
		return "image"
	case "video", "videos":
		return "video"
	case "audio", "voice", "music":
		return "audio"
	case "document", "documents", "file":
		return "document"
	}
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp", ".gif":
		return "image"
	case ".mp4", ".mkv", ".mov", ".webm", ".3gp":
		return "video"
	case ".ogg", ".opus", ".mp3", ".m4a", ".wav", ".aac":
		return "audio"
	default:
		return "document"
	}
}

func detectMimeType(path, mediaType string) string {
	if ext := filepath.Ext(path); ext != "" {
		if m := mime.TypeByExtension(ext); m != "" {
			return m
		}
	}
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		buf := make([]byte, 512)
		if n, _ := f.Read(buf); n > 0 {
			return http.DetectContentType(buf[:n])
		}
	}
	switch mediaType {
	case "image":
		return "image/jpeg"
	case "video":
		return "video/mp4"
	case "audio":
		return "audio/ogg"
	default:
		return "application/octet-stream"
	}
}

func extensionForMedia(mimeType, mediaType, fileName string) string {
	if ext := filepath.Ext(fileName); ext != "" {
		return ext
	}
	if mimeType != "" {
		clean := strings.Split(mimeType, ";")[0]
		if exts, err := mime.ExtensionsByType(clean); err == nil && len(exts) > 0 {
			return exts[0]
		}
	}
	switch mediaType {
	case "image":
		return ".jpg"
	case "video":
		return ".mp4"
	case "audio":
		return ".ogg"
	default:
		return ".bin"
	}
}

func mediaPreviewLabel(lang, mediaType, caption string) string {
	prefix := ""
	switch mediaType {
	case "image":
		prefix = BackendText(lang, "media_image")
	case "video":
		prefix = BackendText(lang, "media_video")
	case "audio":
		prefix = BackendText(lang, "media_audio")
	case "document":
		prefix = BackendText(lang, "media_document")
	}
	if caption != "" {
		if prefix != "" {
			return prefix + ": " + caption
		}
		return caption
	}
	return prefix
}
