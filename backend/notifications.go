package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	postalBusName = "com.lomiri.Postal"
	postalIface   = "com.lomiri.Postal"
	pushBusName   = "com.lomiri.PushNotifications"
	pushIface     = "com.lomiri.PushNotifications"
	appHookName   = "whatsut"
)

// LomiriNotifier sends native Ubuntu Touch notifications (popup banner, notification drawer card,
// sound, vibration, and launcher icon unread badge counter) via com.lomiri.Postal.
type LomiriNotifier struct {
	pkgName        string
	shortAppID     string
	objectPath     dbus.ObjectPath
	pushObjectPath dbus.ObjectPath
	actionURI      string
}

func NewLomiriNotifier(pkgName string) *LomiriNotifier {
	escaped := escapeForDBusPath(pkgName)
	return &LomiriNotifier{
		pkgName:        pkgName,
		shortAppID:     fmt.Sprintf("%s_%s", pkgName, appHookName),
		objectPath:     dbus.ObjectPath("/com/lomiri/Postal/" + escaped),
		pushObjectPath: dbus.ObjectPath("/com/lomiri/PushNotifications/" + escaped),
		actionURI:      fmt.Sprintf("appid://%s/%s/current-user-version", pkgName, appHookName),
	}
}

// Register registers WhatsUT with lomiri-push-service so it appears in System Settings -> Notifications.
func (n *LomiriNotifier) Register() {
	conn, err := dbus.SessionBus()
	if err != nil {
		log.Printf("[notify] cannot register PushNotifications (no session bus): %v", err)
		return
	}
	obj := conn.Object(pushBusName, n.pushObjectPath)
	var token string
	err = obj.Call(pushIface+".Register", 0, n.shortAppID).Store(&token)
	if err != nil {
		log.Printf("[notify] com.lomiri.PushNotifications.Register (%s) returned: %v", n.pushObjectPath, err)
		return
	}
	log.Printf("[notify] registered with com.lomiri.PushNotifications (app=%s, token_len=%d)", n.shortAppID, len(token))
}

// escapeForDBusPath matches Ubuntu Touch's @{APP_PKGNAME_DBUS} escaping (. -> _2e, - -> _2d, _ -> _5f).
func escapeForDBusPath(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "_%02x", c)
		}
	}
	return b.String()
}

// NotifyMessage posts a persistent + popup notification with sound, vibration, and updated app icon badge.
func (n *LomiriNotifier) NotifyMessage(title, body, chatJID string, unreadTotal int) {
	conn, err := dbus.SessionBus()
	if err != nil {
		log.Printf("[notify] session D-Bus unavailable: %v", err)
		return
	}

	if unreadTotal < 1 {
		unreadTotal = 1
	}

	payload := map[string]interface{}{
		"message": map[string]string{
			"chat_jid": chatJID,
		},
		"notification": map[string]interface{}{
			"tag": chatJID,
			"card": map[string]interface{}{
				"icon":      "assets/logo.svg",
				"summary":   title,
				"body":      body,
				"popup":     true,
				"persist":   true,
				"timestamp": time.Now().Unix(),
				"actions":   []string{n.actionURI},
			},
			"sound":   true,
			"vibrate": true,
			"emblem-counter": map[string]interface{}{
				"count":   unreadTotal,
				"visible": true,
			},
		},
	}

	raw, err := json.Marshal(payload)
	if err != nil {
		log.Printf("[notify] marshal payload failed: %v", err)
		return
	}

	obj := conn.Object(postalBusName, n.objectPath)
	call := obj.Call(postalIface+".Post", 0, n.shortAppID, string(raw))
	if call.Err != nil {
		log.Printf("[notify] com.lomiri.Postal.Post (%s, app=%s) failed: %v — trying freedesktop fallback", n.objectPath, n.shortAppID, call.Err)
		n.fallbackFreedesktopNotify(conn, title, body)
		return
	}
	log.Printf("[notify] com.lomiri.Postal.Post OK (app=%s, tag=%s, unread=%d)", n.shortAppID, chatJID, unreadTotal)

	// Ensure launcher emblem counter reflects total unread count
	n.UpdateBadge(unreadTotal)
}

// UpdateBadge sets or hides the unread counter emblem on the WhatsUT app icon in Lomiri.
func (n *LomiriNotifier) UpdateBadge(unreadTotal int) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return
	}
	if unreadTotal < 0 {
		unreadTotal = 0
	}
	obj := conn.Object(postalBusName, n.objectPath)
	call := obj.Call(postalIface+".SetCounter", 0, n.shortAppID, int32(unreadTotal), unreadTotal > 0)
	if call.Err != nil {
		log.Printf("[notify] com.lomiri.Postal.SetCounter failed: %v", call.Err)
	}
}

// ClearChatNotification removes persistent drawer notification for chatJID and refreshes the launcher badge.
func (n *LomiriNotifier) ClearChatNotification(chatJID string, unreadTotal int) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return
	}
	obj := conn.Object(postalBusName, n.objectPath)
	if chatJID != "" {
		// Use modern ClearPersistentList first, falling back to ClearPersistent on older systems
		if call := obj.Call(postalIface+".ClearPersistentList", 0, n.shortAppID, []string{chatJID}); call.Err != nil {
			_ = obj.Call(postalIface+".ClearPersistent", 0, n.shortAppID, chatJID).Err
		}
	}
	n.UpdateBadge(unreadTotal)
}

func (n *LomiriNotifier) fallbackFreedesktopNotify(conn *dbus.Conn, title, body string) {
	obj := conn.Object("org.freedesktop.Notifications", dbus.ObjectPath("/org/freedesktop/Notifications"))
	hints := map[string]dbus.Variant{
		"desktop-entry": dbus.MakeVariant("whatsut"),
		"category":      dbus.MakeVariant("im.received"),
	}
	call := obj.Call(
		"org.freedesktop.Notifications.Notify",
		0,
		"whatsut",
		uint32(0),
		"whatsut",
		title,
		body,
		[]string{},
		hints,
		int32(5000),
	)
	if call.Err != nil {
		log.Printf("[notify] freedesktop Notify fallback failed: %v", call.Err)
	}
}
