package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	wutSigInvitePrefix = "📞 Połączenie audio WhatsUT • #WUT1:"
	wutSigRingPrefix   = "#WUT_RING:"
	wutSigOfferPrefix  = "#WUT_SDP_O:"
	wutSigAnswerPrefix = "#WUT_SDP_A:"
	wutSigRejectPrefix = "#WUT_REJECT:"
	wutSigBusyPrefix   = "#WUT_BUSY:"
	wutSigEndPrefix    = "#WUT_END:"
)

const (
	CallStateIdle       = "IDLE"
	CallStateCalling    = "CALLING"
	CallStateRingingOut = "RINGING_OUT"
	CallStateIncoming   = "INCOMING"
	CallStateConnecting = "CONNECTING"
	CallStateActive     = "ACTIVE"
	CallStateIncomingWA = "INCOMING_WA"
)

// CallStateSnapshot is broadcast to the QML UI whenever the call state changes.
type CallStateSnapshot struct {
	State       string `json:"state"`
	CallID      string `json:"call_id"`
	PeerJID     string `json:"peer_jid"`
	PeerName    string `json:"peer_name"`
	Muted       bool   `json:"muted"`
	ConnectedAt int64  `json:"connected_at"`
	StatusText  string `json:"status_text"`
	IsNativeWA  bool   `json:"is_native_wa"`
}

func isWhatsUTCallSignal(text string) bool {
	return strings.HasPrefix(text, wutSigInvitePrefix) ||
		strings.HasPrefix(text, wutSigRingPrefix) ||
		strings.HasPrefix(text, wutSigOfferPrefix) ||
		strings.HasPrefix(text, wutSigAnswerPrefix) ||
		strings.HasPrefix(text, wutSigRejectPrefix) ||
		strings.HasPrefix(text, wutSigBusyPrefix) ||
		strings.HasPrefix(text, wutSigEndPrefix)
}

func newShortCallID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func encodeSDP(desc webrtc.SessionDescription) (string, error) {
	raw, err := json.Marshal(desc)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return "", err
	}
	if _, err := gz.Write(raw); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf.Bytes()), nil
}

func decodeSDP(encoded string) (webrtc.SessionDescription, error) {
	var desc webrtc.SessionDescription
	compressed, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return desc, err
	}
	gz, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		return desc, err
	}
	defer gz.Close()
	raw, err := io.ReadAll(io.LimitReader(gz, 64*1024))
	if err != nil {
		return desc, err
	}
	err = json.Unmarshal(raw, &desc)
	return desc, err
}

// CallManager orchestrates WhatsUT-to-WhatsUT P2P WebRTC audio calls (signaled over WhatsApp E2EE)
// and displays incoming native WhatsApp call alerts with reject support.
type CallManager struct {
	mu           sync.Mutex
	wa           *WAClient
	onState      func(CallStateSnapshot)
	onNotifyCall func(title, body, chatJID string)

	state       string
	callID      string
	peerJID     string
	peerName    string
	muted       bool
	isNativeWA  bool
	isCaller    bool
	connectedAt time.Time
	statusText  string

	pc         *webrtc.PeerConnection
	localTrack *webrtc.TrackLocalStaticSample
	callCancel context.CancelFunc
	toneCancel context.CancelFunc
	timeoutTmr *time.Timer
}

func NewCallManager(wa *WAClient) *CallManager {
	return &CallManager{
		wa:    wa,
		state: CallStateIdle,
	}
}

func (cm *CallManager) SetCallbacks(onState func(CallStateSnapshot), onNotifyCall func(title, body, chatJID string)) {
	cm.mu.Lock()
	cm.onState = onState
	cm.onNotifyCall = onNotifyCall
	cm.mu.Unlock()
}

func (cm *CallManager) State() CallStateSnapshot {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return cm.snapshotLocked()
}

func (cm *CallManager) snapshotLocked() CallStateSnapshot {
	var connUnix int64
	if !cm.connectedAt.IsZero() {
		connUnix = cm.connectedAt.Unix()
	}
	return CallStateSnapshot{
		State:       cm.state,
		CallID:      cm.callID,
		PeerJID:     cm.peerJID,
		PeerName:    cm.peerName,
		Muted:       cm.muted,
		ConnectedAt: connUnix,
		StatusText:  cm.statusText,
		IsNativeWA:  cm.isNativeWA,
	}
}

func (cm *CallManager) emitStateLocked() {
	snap := cm.snapshotLocked()
	cb := cm.onState
	if cb != nil {
		go cb(snap)
	}
}

func (cm *CallManager) stopToneLocked() {
	if cm.toneCancel != nil {
		cm.toneCancel()
		cm.toneCancel = nil
	}
}

func (cm *CallManager) startToneLocked(incoming bool) {
	cm.stopToneLocked()
	tctx, cancel := context.WithCancel(context.Background())
	cm.toneCancel = cancel
	go PlayCallToneLoop(tctx, incoming)
}

func (cm *CallManager) stopTimeoutLocked() {
	if cm.timeoutTmr != nil {
		cm.timeoutTmr.Stop()
		cm.timeoutTmr = nil
	}
}

// StartOutgoingCall initiates a WhatsUT-to-WhatsUT audio call.
func (cm *CallManager) StartOutgoingCall(ctx context.Context, peerJID, peerName string) (CallStateSnapshot, error) {
	if peerJID == "" || strings.HasSuffix(peerJID, "@g.us") {
		return CallStateSnapshot{}, errors.New("połączenia audio są dostępne tylko w czatach 1-na-1")
	}

	cm.mu.Lock()
	if cm.state != CallStateIdle {
		cm.mu.Unlock()
		return CallStateSnapshot{}, errors.New("trwa już inne połączenie")
	}

	callID := newShortCallID()
	if peerName == "" {
		peerName = cm.wa.ResolveContactName(peerJID)
	}

	cm.state = CallStateCalling
	cm.callID = callID
	cm.peerJID = peerJID
	cm.peerName = peerName
	cm.muted = false
	cm.isNativeWA = false
	cm.isCaller = true
	cm.connectedAt = time.Time{}
	cm.statusText = "Wysyłanie zaproszenia WhatsUT..."
	cm.startToneLocked(false)

	cm.stopTimeoutLocked()
	cm.timeoutTmr = time.AfterFunc(35*time.Second, func() {
		cm.handleTimeout(callID)
	})

	snap := cm.snapshotLocked()
	cm.emitStateLocked()
	cm.mu.Unlock()

	if err := cm.wa.SendRawCallSignal(ctx, peerJID, wutSigInvitePrefix+callID); err != nil {
		cm.mu.Lock()
		cm.cleanupCallLocked("Nie udało się wysłać zaproszenia: " + err.Error())
		cm.mu.Unlock()
		return CallStateSnapshot{}, err
	}

	log.Printf("[call] outgoing WhatsUT call %s -> %s", callID, peerJID)
	return snap, nil
}

// AcceptIncomingCall answers an incoming WhatsUT call by creating a WebRTC Offer and sending it to the caller.
func (cm *CallManager) AcceptIncomingCall(ctx context.Context) (CallStateSnapshot, error) {
	cm.mu.Lock()
	if cm.state != CallStateIncoming {
		cm.mu.Unlock()
		return CallStateSnapshot{}, errors.New("brak połączenia przychodzącego do odebrania")
	}
	callID := cm.callID
	peerJID := cm.peerJID
	cm.state = CallStateConnecting
	cm.statusText = "Zestawianie szyfrowanego połączenia P2P..."
	cm.stopToneLocked()
	cm.stopTimeoutLocked()
	cm.timeoutTmr = time.AfterFunc(25*time.Second, func() {
		cm.handleTimeout(callID)
	})
	snap := cm.snapshotLocked()
	cm.emitStateLocked()
	cm.mu.Unlock()

	go cm.setupCalleeOffer(callID, peerJID)
	return snap, nil
}

// RejectIncomingCall declines an incoming WhatsUT or native WhatsApp call.
func (cm *CallManager) RejectIncomingCall(ctx context.Context) error {
	cm.mu.Lock()
	if cm.state == CallStateIncomingWA {
		callID := cm.callID
		peerJID := cm.peerJID
		cm.cleanupCallLocked("Połączenie odrzucone")
		cm.mu.Unlock()
		return cm.wa.RejectNativeCall(ctx, peerJID, callID)
	}
	if cm.state != CallStateIncoming {
		cm.mu.Unlock()
		return nil
	}
	callID := cm.callID
	peerJID := cm.peerJID
	cm.cleanupCallLocked("Połączenie odrzucone")
	cm.mu.Unlock()

	_ = cm.wa.SendRawCallSignal(ctx, peerJID, wutSigRejectPrefix+callID)
	cm.wa.LogLocalCallMessage(peerJID, "📞 Odrzucone połączenie audio WhatsUT", false)
	return nil
}

// EndCall hangs up the current call (or dismisses a native WA call banner).
func (cm *CallManager) EndCall(ctx context.Context) error {
	cm.mu.Lock()
	if cm.state == CallStateIdle {
		cm.mu.Unlock()
		return nil
	}
	if cm.state == CallStateIncomingWA {
		cm.cleanupCallLocked("")
		cm.mu.Unlock()
		return nil
	}
	callID := cm.callID
	peerJID := cm.peerJID
	wasActive := !cm.connectedAt.IsZero()
	dur := time.Since(cm.connectedAt)
	isCaller := cm.isCaller
	cm.cleanupCallLocked("Połączenie zakończone")
	cm.mu.Unlock()

	_ = cm.wa.SendRawCallSignal(ctx, peerJID, wutSigEndPrefix+callID)
	if wasActive {
		cm.wa.LogLocalCallMessage(peerJID, fmt.Sprintf("📞 Połączenie audio WhatsUT (%s)", formatCallDuration(dur)), isCaller)
	} else if isCaller {
		cm.wa.LogLocalCallMessage(peerJID, "📞 Anulowane połączenie audio WhatsUT", true)
	}
	return nil
}

// SetMuted mutes or unmutes the local microphone.
func (cm *CallManager) SetMuted(muted bool) CallStateSnapshot {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.muted = muted
	cm.emitStateLocked()
	return cm.snapshotLocked()
}

// HandleIncomingSignal processes E2EE WhatsApp text frames belonging to the WhatsUT call protocol.
func (cm *CallManager) HandleIncomingSignal(evt *events.Message, text string) {
	if evt == nil || evt.Info.IsFromMe {
		return
	}
	peerJID := evt.Info.Chat.ToNonAD().String()

	switch {
	case strings.HasPrefix(text, wutSigInvitePrefix):
		callID := strings.TrimSpace(strings.TrimPrefix(text, wutSigInvitePrefix))
		if callID == "" {
			return
		}
		if time.Since(evt.Info.Timestamp) > 45*time.Second {
			cm.wa.LogLocalCallMessage(peerJID, "📞 Nieodebrane połączenie audio WhatsUT", false)
			return
		}
		cm.handleIncomingInvite(peerJID, callID)

	case strings.HasPrefix(text, wutSigRingPrefix):
		callID := strings.TrimSpace(strings.TrimPrefix(text, wutSigRingPrefix))
		cm.mu.Lock()
		if cm.state == CallStateCalling && cm.callID == callID {
			cm.state = CallStateRingingOut
			cm.statusText = "Dzwoni (użytkownik WhatsUT dostępny)..."
			cm.emitStateLocked()
		}
		cm.mu.Unlock()

	case strings.HasPrefix(text, wutSigOfferPrefix):
		rest := strings.TrimPrefix(text, wutSigOfferPrefix)
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			return
		}
		callID, payload := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		cm.handleCallerReceivedOffer(peerJID, callID, payload)

	case strings.HasPrefix(text, wutSigAnswerPrefix):
		rest := strings.TrimPrefix(text, wutSigAnswerPrefix)
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) != 2 {
			return
		}
		callID, payload := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		cm.handleCalleeReceivedAnswer(callID, payload)

	case strings.HasPrefix(text, wutSigRejectPrefix):
		callID := strings.TrimSpace(strings.TrimPrefix(text, wutSigRejectPrefix))
		cm.mu.Lock()
		if cm.callID == callID && cm.state != CallStateIdle {
			peer := cm.peerJID
			cm.cleanupCallLocked("Odbiorca odrzucił połączenie")
			cm.mu.Unlock()
			cm.wa.LogLocalCallMessage(peer, "📞 Odrzucone połączenie audio WhatsUT", true)
			return
		}
		cm.mu.Unlock()

	case strings.HasPrefix(text, wutSigBusyPrefix):
		callID := strings.TrimSpace(strings.TrimPrefix(text, wutSigBusyPrefix))
		cm.mu.Lock()
		if cm.callID == callID && cm.state != CallStateIdle {
			peer := cm.peerJID
			cm.cleanupCallLocked("Użytkownik jest zajęty inną rozmową")
			cm.mu.Unlock()
			cm.wa.LogLocalCallMessage(peer, "📞 Linia zajęta (WhatsUT)", true)
			return
		}
		cm.mu.Unlock()

	case strings.HasPrefix(text, wutSigEndPrefix):
		callID := strings.TrimSpace(strings.TrimPrefix(text, wutSigEndPrefix))
		cm.mu.Lock()
		if cm.callID == callID && cm.state != CallStateIdle {
			peer := cm.peerJID
			wasActive := !cm.connectedAt.IsZero()
			dur := time.Since(cm.connectedAt)
			isCaller := cm.isCaller
			cm.cleanupCallLocked("Rozmówca zakończył połączenie")
			cm.mu.Unlock()
			if wasActive {
				cm.wa.LogLocalCallMessage(peer, fmt.Sprintf("📞 Połączenie audio WhatsUT (%s)", formatCallDuration(dur)), isCaller)
			} else if !isCaller {
				cm.wa.LogLocalCallMessage(peer, "📞 Nieodebrane połączenie audio WhatsUT", false)
			}
			return
		}
		cm.mu.Unlock()
	}
}

func (cm *CallManager) handleIncomingInvite(peerJID, callID string) {
	cm.mu.Lock()
	if cm.state != CallStateIdle {
		cm.mu.Unlock()
		go func() {
			_ = cm.wa.SendRawCallSignal(context.Background(), peerJID, wutSigBusyPrefix+callID)
		}()
		return
	}

	peerName := cm.wa.ResolveContactName(peerJID)
	cm.state = CallStateIncoming
	cm.callID = callID
	cm.peerJID = peerJID
	cm.peerName = peerName
	cm.muted = false
	cm.isNativeWA = false
	cm.isCaller = false
	cm.connectedAt = time.Time{}
	cm.statusText = "Połączenie przychodzące WhatsUT"
	cm.startToneLocked(true)

	cm.stopTimeoutLocked()
	cm.timeoutTmr = time.AfterFunc(35*time.Second, func() {
		cm.handleTimeout(callID)
	})

	notifyCb := cm.onNotifyCall
	cm.emitStateLocked()
	cm.mu.Unlock()

	go func() {
		_ = cm.wa.SendRawCallSignal(context.Background(), peerJID, wutSigRingPrefix+callID)
	}()
	if notifyCb != nil {
		go notifyCb(peerName, "📞 Przychodzące połączenie audio WhatsUT", peerJID)
	}
	log.Printf("[call] incoming WhatsUT call %s from %s (%s)", callID, peerName, peerJID)
}

// HandleNativeCallOffer surfaces incoming calls from official WhatsApp clients so the user is alerted and can reject them.
func (cm *CallManager) HandleNativeCallOffer(evt *events.CallOffer) {
	if evt == nil {
		return
	}
	fromJID := evt.CallCreator
	if fromJID.IsEmpty() {
		fromJID = evt.From
	}
	peerJID := fromJID.ToNonAD().String()
	peerName := cm.wa.ResolveContactName(peerJID)

	cm.mu.Lock()
	if cm.state != CallStateIdle {
		cm.mu.Unlock()
		return
	}
	cm.state = CallStateIncomingWA
	cm.callID = evt.CallID
	cm.peerJID = peerJID
	cm.peerName = peerName
	cm.isNativeWA = true
	cm.isCaller = false
	cm.statusText = "Połączenie z oficjalnego WhatsApp — odbierz na głównym urządzeniu"
	notifyCb := cm.onNotifyCall
	cm.emitStateLocked()
	cm.mu.Unlock()

	if notifyCb != nil {
		go notifyCb(peerName, "📞 Połączenie z oficjalnego WhatsApp (odbierz na głównym telefonie)", peerJID)
	}
}

func (cm *CallManager) HandleNativeCallTerminate(evt *events.CallTerminate) {
	if evt == nil {
		return
	}
	cm.mu.Lock()
	if cm.state == CallStateIncomingWA && cm.callID == evt.CallID {
		cm.cleanupCallLocked("")
	}
	cm.mu.Unlock()
}

func (cm *CallManager) handleTimeout(callID string) {
	cm.mu.Lock()
	if cm.callID != callID || cm.state == CallStateIdle || cm.state == CallStateActive {
		cm.mu.Unlock()
		return
	}
	peer := cm.peerJID
	wasCaller := cm.isCaller
	wasCalling := cm.state == CallStateCalling
	if wasCalling {
		cm.cleanupCallLocked("Brak odpowiedzi (odbiorca nie odebrał lub nie korzysta z WhatsUT)")
	} else {
		cm.cleanupCallLocked("Przekroczono czas oczekiwania na połączenie")
	}
	cm.mu.Unlock()

	if wasCaller {
		_ = cm.wa.SendRawCallSignal(context.Background(), peer, wutSigEndPrefix+callID)
		cm.wa.LogLocalCallMessage(peer, "📞 Brak odpowiedzi (połączenie WhatsUT)", true)
	} else {
		cm.wa.LogLocalCallMessage(peer, "📞 Nieodebrane połączenie audio WhatsUT", false)
	}
}

func (cm *CallManager) createPeerConnection(callID string) (*webrtc.PeerConnection, *webrtc.TrackLocalStaticSample, context.Context, error) {
	me := &webrtc.MediaEngine{}
	if err := me.RegisterCodec(webrtc.RTPCodecParameters{
		RTPCodecCapability: webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypePCMU,
			ClockRate: voiceSampleRate,
			Channels:  voiceChannels,
		},
		PayloadType: 0,
	}, webrtc.RTPCodecTypeAudio); err != nil {
		return nil, nil, nil, err
	}

	api := webrtc.NewAPI(webrtc.WithMediaEngine(me))
	pc, err := api.NewPeerConnection(webrtc.Configuration{
		ICEServers: []webrtc.ICEServer{
			{URLs: []string{
				"stun:stun.l.google.com:19302",
				"stun:stun1.l.google.com:19302",
				"stun:stun.cloudflare.com:3478",
			}},
		},
	})
	if err != nil {
		return nil, nil, nil, err
	}

	localTrack, err := webrtc.NewTrackLocalStaticSample(
		webrtc.RTPCodecCapability{
			MimeType:  webrtc.MimeTypePCMU,
			ClockRate: voiceSampleRate,
			Channels:  voiceChannels,
		},
		"audio",
		"whatsut-audio",
	)
	if err != nil {
		_ = pc.Close()
		return nil, nil, nil, err
	}

	if _, err := pc.AddTrack(localTrack); err != nil {
		_ = pc.Close()
		return nil, nil, nil, err
	}

	callCtx, callCancel := context.WithCancel(context.Background())

	cm.mu.Lock()
	if cm.callID != callID {
		cm.mu.Unlock()
		callCancel()
		_ = pc.Close()
		return nil, nil, nil, errors.New("połączenie zostało już zakończone")
	}
	cm.pc = pc
	cm.localTrack = localTrack
	cm.callCancel = callCancel
	cm.mu.Unlock()

	// Remote audio track -> PulseAudio speaker
	pc.OnTrack(func(remoteTrack *webrtc.TrackRemote, receiver *webrtc.RTPReceiver) {
		log.Printf("[call] remote audio track started: %s", remoteTrack.Codec().MimeType)
		go cm.runPlaybackLoop(callCtx, remoteTrack)
	})

	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) {
		log.Printf("[call] PeerConnection state (%s): %s", callID, s.String())
		switch s {
		case webrtc.PeerConnectionStateConnected:
			cm.mu.Lock()
			if cm.callID == callID && cm.state != CallStateIdle {
				cm.state = CallStateActive
				cm.connectedAt = time.Now()
				cm.statusText = "Połączono (szyfrowane P2P)"
				cm.stopToneLocked()
				cm.stopTimeoutLocked()
				cm.emitStateLocked()
				go cm.runCaptureLoop(callCtx, localTrack)
			}
			cm.mu.Unlock()

		case webrtc.PeerConnectionStateFailed, webrtc.PeerConnectionStateClosed:
			cm.mu.Lock()
			if cm.callID == callID && cm.state != CallStateIdle {
				peer := cm.peerJID
				wasActive := !cm.connectedAt.IsZero()
				dur := time.Since(cm.connectedAt)
				isCaller := cm.isCaller
				cm.cleanupCallLocked("Połączenie P2P przerwane")
				cm.mu.Unlock()
				if wasActive {
					cm.wa.LogLocalCallMessage(peer, fmt.Sprintf("📞 Połączenie audio WhatsUT (%s)", formatCallDuration(dur)), isCaller)
				}
				return
			}
			cm.mu.Unlock()
		}
	})

	return pc, localTrack, callCtx, nil
}

func (cm *CallManager) setupCalleeOffer(callID, peerJID string) {
	pc, _, _, err := cm.createPeerConnection(callID)
	if err != nil {
		cm.failCall(callID, "Błąd WebRTC: "+err.Error())
		return
	}

	offer, err := pc.CreateOffer(nil)
	if err != nil {
		cm.failCall(callID, "Błąd tworzenia oferty WebRTC: "+err.Error())
		return
	}

	gatherComplete := webrtc.GatheringCompletePromise(pc)
	if err := pc.SetLocalDescription(offer); err != nil {
		cm.failCall(callID, "Błąd opisu lokalnego WebRTC: "+err.Error())
		return
	}

	select {
	case <-gatherComplete:
	case <-time.After(4 * time.Second):
		log.Printf("[call] ICE gathering timed out at 4s (proceeding with gathered candidates)")
	}

	localDesc := pc.LocalDescription()
	if localDesc == nil {
		cm.failCall(callID, "Brak lokalnego SDP")
		return
	}
	encoded, err := encodeSDP(*localDesc)
	if err != nil {
		cm.failCall(callID, "Błąd kodowania SDP: "+err.Error())
		return
	}

	if err := cm.wa.SendRawCallSignal(context.Background(), peerJID, fmt.Sprintf("%s%s:%s", wutSigOfferPrefix, callID, encoded)); err != nil {
		cm.failCall(callID, "Błąd wysyłania oferty SDP: "+err.Error())
		return
	}
	log.Printf("[call] callee sent SDP offer (%d bytes) for %s", len(encoded), callID)
}

func (cm *CallManager) handleCallerReceivedOffer(peerJID, callID, payload string) {
	cm.mu.Lock()
	if (cm.state != CallStateCalling && cm.state != CallStateRingingOut) || cm.callID != callID {
		cm.mu.Unlock()
		return
	}
	cm.state = CallStateConnecting
	cm.statusText = "Odbiorca odebrał — łączenie audio P2P..."
	cm.stopToneLocked()
	cm.stopTimeoutLocked()
	cm.timeoutTmr = time.AfterFunc(25*time.Second, func() {
		cm.handleTimeout(callID)
	})
	cm.emitStateLocked()
	cm.mu.Unlock()

	go func() {
		offer, err := decodeSDP(payload)
		if err != nil {
			cm.failCall(callID, "Nieprawidłowa oferta SDP: "+err.Error())
			return
		}
		pc, _, _, err := cm.createPeerConnection(callID)
		if err != nil {
			cm.failCall(callID, "Błąd WebRTC: "+err.Error())
			return
		}
		if err := pc.SetRemoteDescription(offer); err != nil {
			cm.failCall(callID, "Błąd ustawiania zdalnej oferty: "+err.Error())
			return
		}
		answer, err := pc.CreateAnswer(nil)
		if err != nil {
			cm.failCall(callID, "Błąd tworzenia odpowiedzi WebRTC: "+err.Error())
			return
		}

		gatherComplete := webrtc.GatheringCompletePromise(pc)
		if err := pc.SetLocalDescription(answer); err != nil {
			cm.failCall(callID, "Błąd lokalnej odpowiedzi WebRTC: "+err.Error())
			return
		}

		select {
		case <-gatherComplete:
		case <-time.After(4 * time.Second):
			log.Printf("[call] caller ICE gathering timed out at 4s (proceeding)")
		}

		localDesc := pc.LocalDescription()
		if localDesc == nil {
			cm.failCall(callID, "Brak lokalnego SDP odpowiedzi")
			return
		}
		encoded, err := encodeSDP(*localDesc)
		if err != nil {
			cm.failCall(callID, "Błąd kodowania odpowiedzi SDP: "+err.Error())
			return
		}
		if err := cm.wa.SendRawCallSignal(context.Background(), peerJID, fmt.Sprintf("%s%s:%s", wutSigAnswerPrefix, callID, encoded)); err != nil {
			cm.failCall(callID, "Błąd wysyłania odpowiedzi SDP: "+err.Error())
			return
		}
		log.Printf("[call] caller sent SDP answer (%d bytes) for %s", len(encoded), callID)
	}()
}

func (cm *CallManager) handleCalleeReceivedAnswer(callID, payload string) {
	cm.mu.Lock()
	pc := cm.pc
	valid := cm.callID == callID && cm.state == CallStateConnecting && pc != nil
	cm.mu.Unlock()
	if !valid {
		return
	}

	answer, err := decodeSDP(payload)
	if err != nil {
		cm.failCall(callID, "Nieprawidłowa odpowiedź SDP: "+err.Error())
		return
	}
	if err := pc.SetRemoteDescription(answer); err != nil {
		cm.failCall(callID, "Błąd ustawiania odpowiedzi SDP: "+err.Error())
		return
	}
	log.Printf("[call] callee applied SDP answer for %s", callID)
}

func (cm *CallManager) runCaptureLoop(ctx context.Context, track *webrtc.TrackLocalStaticSample) {
	mic, err := OpenPulseCapture()
	if err != nil {
		log.Printf("[call] mic open error: %v", err)
		return
	}
	defer mic.Close()

	pcmBuf := make([]byte, voiceFramePCMBytes)
	ulawBuf := make([]byte, voiceFrameSamples)
	silenceUlaw := make([]byte, voiceFrameSamples)
	for i := range silenceUlaw {
		silenceUlaw[i] = 0xFF // G.711 mu-law digital silence
	}

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if err := mic.ReadBytes(pcmBuf); err != nil {
			log.Printf("[call] mic read stopped: %v", err)
			return
		}

		cm.mu.Lock()
		muted := cm.muted
		cm.mu.Unlock()

		var payload []byte
		if muted {
			payload = silenceUlaw
		} else {
			EncodePCM16LEToPCMU(pcmBuf, ulawBuf)
			payload = ulawBuf
		}

		if err := track.WriteSample(media.Sample{
			Data:     payload,
			Duration: 20 * time.Millisecond,
		}); err != nil {
			log.Printf("[call] WriteSample stopped: %v", err)
			return
		}
	}
}

func (cm *CallManager) runPlaybackLoop(ctx context.Context, remoteTrack *webrtc.TrackRemote) {
	spk, err := OpenPulsePlayback()
	if err != nil {
		log.Printf("[call] speaker open error: %v", err)
		return
	}
	defer spk.Close()

	pcmBuf := make([]byte, 4096)
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		pkt, _, err := remoteTrack.ReadRTP()
		if err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("[call] ReadRTP stopped: %v", err)
			}
			return
		}
		if len(pkt.Payload) == 0 {
			continue
		}
		if len(pkt.Payload)*2 > len(pcmBuf) {
			pcmBuf = make([]byte, len(pkt.Payload)*2)
		}
		n := DecodePCMUToPCM16LE(pkt.Payload, pcmBuf)
		if n > 0 {
			if err := spk.WriteBytes(pcmBuf[:n]); err != nil {
				log.Printf("[call] speaker write stopped: %v", err)
				return
			}
		}
	}
}

func (cm *CallManager) failCall(callID, reason string) {
	cm.mu.Lock()
	if cm.callID != callID {
		cm.mu.Unlock()
		return
	}
	peer := cm.peerJID
	cm.cleanupCallLocked(reason)
	cm.mu.Unlock()
	if peer != "" {
		_ = cm.wa.SendRawCallSignal(context.Background(), peer, wutSigEndPrefix+callID)
	}
}

func (cm *CallManager) cleanupCallLocked(reason string) {
	cm.stopToneLocked()
	cm.stopTimeoutLocked()
	if cm.callCancel != nil {
		cm.callCancel()
		cm.callCancel = nil
	}
	if cm.pc != nil {
		_ = cm.pc.Close()
		cm.pc = nil
	}
	cm.localTrack = nil

	cm.state = CallStateIdle
	cm.callID = ""
	cm.peerJID = ""
	cm.peerName = ""
	cm.muted = false
	cm.isNativeWA = false
	cm.isCaller = false
	cm.connectedAt = time.Time{}
	cm.statusText = reason
	cm.emitStateLocked()
}

func formatCallDuration(d time.Duration) string {
	total := int(d.Seconds())
	if total < 0 {
		total = 0
	}
	mins := total / 60
	secs := total % 60
	return fmt.Sprintf("%02d:%02d", mins, secs)
}
