package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
)

// JSON-RPC 2.0 request/response/notification structures.
type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcNotification struct {
	JSONRPC string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
}

type ipcClient struct {
	conn net.Conn
	mu   sync.Mutex
}

func (c *ipcClient) sendJSON(v interface{}) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.conn.Write(data)
	return err
}

// IPCServer serves JSON-RPC 2.0 over a local UNIX socket ($XDG_RUNTIME_DIR/whatsut.sock).
type IPCServer struct {
	socketPath string
	listener   net.Listener
	wa         *WAClient
	media      *MediaManager
	calls      *CallManager

	mu            sync.RWMutex
	clients       map[*ipcClient]struct{}
	appActive     bool
	activeChatJID string
}

func NewIPCServer(socketPath string, wa *WAClient, media *MediaManager, calls *CallManager) *IPCServer {
	return &IPCServer{
		socketPath: socketPath,
		wa:         wa,
		media:      media,
		calls:      calls,
		clients:    make(map[*ipcClient]struct{}),
	}
}

// ActiveClientCount returns how many QML UI windows are currently connected.
func (s *IPCServer) ActiveClientCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.clients)
}

// IsViewingChat returns true only if the UI is actively in the foreground AND viewing chatJID.
func (s *IPCServer) IsViewingChat(chatJID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.clients) > 0 && s.appActive && s.activeChatJID != "" && s.activeChatJID == chatJID
}

func (s *IPCServer) Start(ctx context.Context) error {
	if err := os.MkdirAll(filepath.Dir(s.socketPath), 0o700); err != nil {
		return err
	}
	_ = os.Remove(s.socketPath)

	ln, err := net.Listen("unix", s.socketPath)
	if err != nil {
		return err
	}
	_ = os.Chmod(s.socketPath, 0o600)
	s.listener = ln
	log.Printf("[ipc] listening on unix://%s", s.socketPath)

	go func() {
		<-ctx.Done()
		_ = ln.Close()
		_ = os.Remove(s.socketPath)
	}()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
					return
				}
				log.Printf("[ipc] accept error: %v", err)
				continue
			}
			go s.handleConn(ctx, conn)
		}
	}()

	return nil
}

// Broadcast sends a JSON-RPC 2.0 notification to all connected QML UI clients.
func (s *IPCServer) Broadcast(method string, params interface{}) {
	note := rpcNotification{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	}
	s.mu.RLock()
	targets := make([]*ipcClient, 0, len(s.clients))
	for c := range s.clients {
		targets = append(targets, c)
	}
	s.mu.RUnlock()

	for _, c := range targets {
		if err := c.sendJSON(note); err != nil {
			_ = c.conn.Close()
		}
	}
}

func (s *IPCServer) handleConn(ctx context.Context, conn net.Conn) {
	client := &ipcClient{conn: conn}
	s.mu.Lock()
	s.clients[client] = struct{}{}
	count := len(s.clients)
	s.mu.Unlock()
	log.Printf("[ipc] UI client connected (active=%d)", count)

	defer func() {
		_ = conn.Close()
		s.mu.Lock()
		delete(s.clients, client)
		remaining := len(s.clients)
		if remaining == 0 {
			s.appActive = false
			s.activeChatJID = ""
		}
		s.mu.Unlock()
		log.Printf("[ipc] UI client disconnected (active=%d)", remaining)
	}()

	// Immediately push current status and any active/incoming call state to newly attached UI
	_ = client.sendJSON(rpcNotification{
		JSONRPC: "2.0",
		Method:  "status_changed",
		Params:  s.wa.Status(),
	})
	if s.calls != nil {
		if st := s.calls.State(); st.State != CallStateIdle {
			_ = client.sendJSON(rpcNotification{
				JSONRPC: "2.0",
				Method:  "call_state_changed",
				Params:  st,
			})
		}
	}
	if hst := s.wa.GetHistorySyncStatus(); hst.Running || hst.PendingDeferred > 0 {
		_ = client.sendJSON(rpcNotification{
			JSONRPC: "2.0",
			Method:  "history_sync_status",
			Params:  hst,
		})
	}

	scanner := bufio.NewScanner(conn)
	// Allow larger JSON payloads (e.g. thumbnails / chat lists)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal(line, &req); err != nil {
			_ = client.sendJSON(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "invalid JSON"},
			})
			continue
		}
		go s.dispatch(ctx, client, req)
	}
}

func (s *IPCServer) dispatch(ctx context.Context, client *ipcClient, req rpcRequest) {
	result, err := s.handleMethod(ctx, req.Method, req.Params)
	if len(req.ID) == 0 {
		return
	}
	resp := rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
	}
	if err != nil {
		resp.Error = &rpcError{Code: -32000, Message: err.Error()}
	} else {
		resp.Result = result
	}
	_ = client.sendJSON(resp)
}

func (s *IPCServer) handleMethod(ctx context.Context, method string, rawParams json.RawMessage) (interface{}, error) {
	switch method {
	case "get_status":
		return s.wa.Status(), nil

	case "request_pairing_code":
		var p struct {
			Phone string `json:"phone"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		code, err := s.wa.RequestPairingCode(ctx, p.Phone)
		if err != nil {
			return nil, err
		}
		return map[string]string{"code": code}, nil

	case "logout":
		if err := s.wa.Logout(ctx); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "get_chats":
		return s.wa.GetChats()

	case "get_messages":
		var p struct {
			JID    string `json:"jid"`
			Limit  int    `json:"limit"`
			Offset int    `json:"offset"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.wa.GetMessages(p.JID, p.Limit, p.Offset)

	case "send_text":
		var p struct {
			JID  string `json:"jid"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.wa.SendText(ctx, p.JID, p.Text)

	case "send_reaction":
		var p struct {
			JID       string `json:"jid"`
			MessageID string `json:"message_id"`
			Emoji     string `json:"emoji"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.wa.SendReaction(ctx, p.JID, p.MessageID, p.Emoji)

	case "send_media":
		var p struct {
			JID       string `json:"jid"`
			FilePath  string `json:"file_path"`
			MediaType string `json:"media_type"`
			Caption   string `json:"caption"`
			Force     bool   `json:"force"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.media.SendOrQueueMedia(ctx, p.JID, p.FilePath, p.MediaType, p.Caption, p.Force)

	case "force_download_media":
		var p struct {
			MsgID string `json:"msg_id"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.media.ForceDownloadMedia(ctx, p.MsgID)

	case "force_send_media":
		var p struct {
			MsgID string `json:"msg_id"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.media.ForceSendQueuedMedia(ctx, p.MsgID)

	case "mark_read":
		var p struct {
			JID string `json:"jid"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		if err := s.wa.MarkRead(ctx, p.JID); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "pin_chat":
		var p struct {
			JID    string `json:"jid"`
			Pinned bool   `json:"pinned"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		if err := s.wa.SetChatPinned(p.JID, p.Pinned); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "mute_chat":
		var p struct {
			JID   string `json:"jid"`
			Muted bool   `json:"muted"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		if err := s.wa.SetChatMuted(p.JID, p.Muted); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "archive_chat":
		var p struct {
			JID      string `json:"jid"`
			Archived bool   `json:"archived"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		if err := s.wa.SetChatArchived(p.JID, p.Archived); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "delete_chat":
		var p struct {
			JID string `json:"jid"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		if err := s.wa.DeleteChat(p.JID); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "start_chat":
		var p struct {
			Phone string `json:"phone"`
			Name  string `json:"name"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.wa.StartChat(p.Phone, p.Name)

	case "get_settings":
		return s.media.GetSettings(), nil

	case "update_settings":
		st := s.media.GetSettings()
		if err := json.Unmarshal(rawParams, &st); err != nil {
			return nil, err
		}
		if err := s.media.UpdateSettings(st); err != nil {
			return nil, err
		}
		if s.media.ShouldSyncFullHistory() {
			go s.wa.FlushDeferredHistorySync()
		}
		return s.media.GetSettings(), nil

	case "sync_history_wifi":
		var p struct {
			Count int `json:"count"`
		}
		if len(rawParams) > 0 {
			_ = json.Unmarshal(rawParams, &p)
		}
		return s.wa.SyncHistoryOverWiFi(ctx, p.Count)

	case "get_history_sync_status":
		return s.wa.GetHistorySyncStatus(), nil

	case "sync_contacts":
		if err := s.wa.SyncAllNames(ctx); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "request_older_history":
		var p struct {
			JID   string `json:"jid"`
			Count int    `json:"count"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		if err := s.wa.RequestOlderHistory(ctx, p.JID, p.Count); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "set_app_state":
		var p struct {
			Active        bool   `json:"active"`
			ActiveChatJID string `json:"active_chat_jid"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.appActive = p.Active
		s.activeChatJID = p.ActiveChatJID
		s.mu.Unlock()
		if p.Active {
			s.wa.EnsureConnected()
			go s.wa.SetOwnPresence(context.Background(), true)
			if p.ActiveChatJID != "" {
				_ = s.wa.MarkRead(ctx, p.ActiveChatJID)
				go func(jid string) {
					_ = s.wa.SubscribePresence(context.Background(), jid)
				}(p.ActiveChatJID)
			}
		} else {
			go s.wa.SetOwnPresence(context.Background(), false)
		}
		return map[string]bool{"ok": true}, nil

	case "subscribe_presence":
		var p struct {
			JID string `json:"jid"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		go func(jid string) {
			_ = s.wa.SubscribePresence(context.Background(), jid)
		}(p.JID)
		return s.wa.GetPresence(p.JID), nil

	case "get_presence":
		var p struct {
			JID string `json:"jid"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.wa.GetPresence(p.JID), nil

	case "get_call_state":
		if s.calls == nil {
			return CallStateSnapshot{State: CallStateIdle}, nil
		}
		return s.calls.State(), nil

	case "start_audio_call":
		var p struct {
			JID  string `json:"jid"`
			Name string `json:"name"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.calls.StartOutgoingCall(ctx, p.JID, p.Name)

	case "accept_audio_call":
		return s.calls.AcceptIncomingCall(ctx)

	case "reject_audio_call":
		if err := s.calls.RejectIncomingCall(ctx); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "end_audio_call":
		if err := s.calls.EndCall(ctx); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil

	case "set_call_muted":
		var p struct {
			Muted bool `json:"muted"`
		}
		if err := json.Unmarshal(rawParams, &p); err != nil {
			return nil, err
		}
		return s.calls.SetMuted(p.Muted), nil

	case "test_notification":
		s.wa.SendTestNotification()
		return map[string]bool{"ok": true}, nil

	default:
		return nil, errors.New("unknown method: " + method)
	}
}
