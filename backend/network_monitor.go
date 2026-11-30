package main

import (
	"context"
	"log"
	"sync"

	"github.com/godbus/dbus/v5"
)

// NetworkType represents the active network connection category.
type NetworkType string

const (
	NetworkTypeWiFi   NetworkType = "wifi"
	NetworkTypeMobile NetworkType = "mobile"
	NetworkTypeNone   NetworkType = "none"
)

const (
	nmDest           = "org.freedesktop.NetworkManager"
	nmPath           = dbus.ObjectPath("/org/freedesktop/NetworkManager")
	nmIface          = "org.freedesktop.NetworkManager"
	dbusPropsIface   = "org.freedesktop.DBus.Properties"
	nmStateConnected = uint32(50) // NM_STATE_CONNECTED_LOCAL (50), SITE (60), GLOBAL (70)
	nmStateDisconn   = uint32(20) // NM_STATE_DISCONNECTED

	lomiriConnDest  = "com.lomiri.connectivity1"
	lomiriConnPath  = dbus.ObjectPath("/com/lomiri/connectivity1/NetworkingStatus")
	lomiriConnIface = "com.lomiri.connectivity1.NetworkingStatus"
)

// NetworkMonitor tracks connectivity and distinguishes Wi-Fi vs mobile data.
// Uses org.freedesktop.NetworkManager on the system D-Bus (when running via systemd --user),
// and falls back to com.lomiri.connectivity1.NetworkingStatus on the session D-Bus
// (explicitly permitted inside Ubuntu Touch AppArmor confinement by the "connectivity" policy group).
type NetworkMonitor struct {
	mu        sync.RWMutex
	current   NetworkType
	sysConn   *dbus.Conn
	sessConn  *dbus.Conn
	listeners []func(prev, curr NetworkType)
}

func NewNetworkMonitor() *NetworkMonitor {
	return &NetworkMonitor{
		current: NetworkTypeNone,
	}
}

func (nm *NetworkMonitor) CurrentType() NetworkType {
	nm.mu.RLock()
	defer nm.mu.RUnlock()
	return nm.current
}

func (nm *NetworkMonitor) IsOnline() bool {
	t := nm.CurrentType()
	return t == NetworkTypeWiFi || t == NetworkTypeMobile
}

func (nm *NetworkMonitor) IsWiFi() bool {
	return nm.CurrentType() == NetworkTypeWiFi
}

func (nm *NetworkMonitor) IsMobile() bool {
	return nm.CurrentType() == NetworkTypeMobile
}

func (nm *NetworkMonitor) OnChange(fn func(prev, curr NetworkType)) {
	nm.mu.Lock()
	defer nm.mu.Unlock()
	nm.listeners = append(nm.listeners, fn)
}

func (nm *NetworkMonitor) Start(ctx context.Context) error {
	if nm.startNetworkManager(ctx) {
		return nil
	}
	if nm.startLomiriConnectivity(ctx) {
		return nil
	}
	log.Printf("[network] no D-Bus network monitor accessible; falling back to wifi/online mode")
	nm.setType(NetworkTypeWiFi)
	return nil
}

func (nm *NetworkMonitor) startNetworkManager(ctx context.Context) bool {
	conn, err := dbus.SystemBus()
	if err != nil {
		log.Printf("[network] system D-Bus unavailable (%v)", err)
		return false
	}
	nm.sysConn = conn

	if !nm.refreshNetworkManagerState() {
		return false
	}

	if err := conn.AddMatchSignal(
		dbus.WithMatchObjectPath(nmPath),
		dbus.WithMatchInterface(dbusPropsIface),
		dbus.WithMatchMember("PropertiesChanged"),
	); err != nil {
		log.Printf("[network] failed to subscribe to NetworkManager PropertiesChanged: %v", err)
		return true
	}

	sigCh := make(chan *dbus.Signal, 16)
	conn.Signal(sigCh)

	go func() {
		defer conn.RemoveSignal(sigCh)
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-sigCh:
				if !ok {
					return
				}
				if sig.Path != nmPath {
					continue
				}
				if len(sig.Body) >= 2 {
					if iface, ok := sig.Body[0].(string); ok && iface == nmIface {
						if changed, ok := sig.Body[1].(map[string]dbus.Variant); ok {
							_, hasType := changed["PrimaryConnectionType"]
							_, hasState := changed["State"]
							if hasType || hasState {
								nm.refreshNetworkManagerState()
							}
						}
					}
				}
			}
		}
	}()

	log.Printf("[network] monitoring via org.freedesktop.NetworkManager (system D-Bus)")
	return true
}

func (nm *NetworkMonitor) refreshNetworkManagerState() bool {
	if nm.sysConn == nil {
		return false
	}
	obj := nm.sysConn.Object(nmDest, nmPath)

	stateVar, err := obj.GetProperty(nmIface + ".State")
	if err != nil {
		log.Printf("[network] NetworkManager.State inaccessible (%v); trying Lomiri connectivity", err)
		return false
	}
	if st, ok := stateVar.Value().(uint32); ok {
		if st == nmStateDisconn || st < nmStateConnected {
			nm.setType(NetworkTypeNone)
			return true
		}
	}

	typeVar, err := obj.GetProperty(nmIface + ".PrimaryConnectionType")
	if err != nil {
		log.Printf("[network] PrimaryConnectionType inaccessible (%v)", err)
		return false
	}

	connType, _ := typeVar.Value().(string)
	nm.setType(mapNMConnectionType(connType))
	return true
}

func (nm *NetworkMonitor) startLomiriConnectivity(ctx context.Context) bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		log.Printf("[network] session D-Bus unavailable (%v)", err)
		return false
	}
	nm.sessConn = conn

	if !nm.refreshLomiriState() {
		return false
	}

	if err := conn.AddMatchSignal(
		dbus.WithMatchObjectPath(lomiriConnPath),
		dbus.WithMatchInterface(dbusPropsIface),
		dbus.WithMatchMember("PropertiesChanged"),
	); err != nil {
		log.Printf("[network] failed to subscribe to Lomiri connectivity PropertiesChanged: %v", err)
		return true
	}

	sigCh := make(chan *dbus.Signal, 16)
	conn.Signal(sigCh)

	go func() {
		defer conn.RemoveSignal(sigCh)
		for {
			select {
			case <-ctx.Done():
				return
			case sig, ok := <-sigCh:
				if !ok {
					return
				}
				if sig.Path == lomiriConnPath {
					nm.refreshLomiriState()
				}
			}
		}
	}()

	log.Printf("[network] monitoring via com.lomiri.connectivity1.NetworkingStatus (session D-Bus)")
	return true
}

func (nm *NetworkMonitor) refreshLomiriState() bool {
	if nm.sessConn == nil {
		return false
	}
	obj := nm.sessConn.Object(lomiriConnDest, lomiriConnPath)

	onlineVar, err := obj.GetProperty(lomiriConnIface + ".Online")
	if err != nil {
		log.Printf("[network] Lomiri Online property unavailable (%v)", err)
		return false
	}
	online, _ := onlineVar.Value().(bool)
	if !online {
		nm.setType(NetworkTypeNone)
		return true
	}

	limitedVar, err := obj.GetProperty(lomiriConnIface + ".LimitedBandwidth")
	if err == nil {
		if limited, ok := limitedVar.Value().(bool); ok && limited {
			nm.setType(NetworkTypeMobile)
			return true
		}
	}
	nm.setType(NetworkTypeWiFi)
	return true
}

func mapNMConnectionType(connType string) NetworkType {
	switch connType {
	case "802-11-wireless", "802-3-ethernet", "bridge", "bond":
		return NetworkTypeWiFi
	case "gsm", "cdma", "bluetooth":
		return NetworkTypeMobile
	case "":
		return NetworkTypeNone
	default:
		return NetworkTypeMobile
	}
}

func (nm *NetworkMonitor) setType(next NetworkType) {
	nm.mu.Lock()
	prev := nm.current
	if prev == next {
		nm.mu.Unlock()
		return
	}
	nm.current = next
	listeners := append([]func(prev, curr NetworkType){}, nm.listeners...)
	nm.mu.Unlock()

	log.Printf("[network] connection type changed: %s -> %s", prev, next)
	for _, fn := range listeners {
		go fn(prev, next)
	}
}
