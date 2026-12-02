package media

import (
	"sort"
	"sync"
	"time"
)

// wifiMemoryTTL ist die Zeit, die ein gesehenes Netz in der Liste bleibt.
const wifiMemoryTTL = 5 * time.Minute

// WifiMemory sammelt die Netze mehrerer Abfragen. Windows haelt Scanergebnisse
// nur kurz, eine zweite Abfrage kann deshalb weniger Netze liefern. Der
// Nullwert ist benutzbar.
type WifiMemory struct {
	Now func() time.Time // nil = time.Now

	mu   sync.Mutex
	seen map[string]rememberedWifi
}

type rememberedWifi struct {
	net WifiNetwork
	at  time.Time
}

// Merge nimmt eine Abfrage auf und liefert alle noch gueltigen Netze, das
// staerkste zuerst. Ein einmal gesehenes Band bleibt dem Netz erhalten.
func (m *WifiMemory) Merge(nets []WifiNetwork) []WifiNetwork {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	if m.Now != nil {
		now = m.Now()
	}
	if m.seen == nil {
		m.seen = map[string]rememberedWifi{}
	}
	for ssid, r := range m.seen {
		if now.Sub(r.at) > wifiMemoryTTL {
			delete(m.seen, ssid)
		}
	}
	for _, n := range nets {
		if old, ok := m.seen[n.SSID]; ok {
			n.Band24 = n.Band24 || old.net.Band24
			n.Band5 = n.Band5 || old.net.Band5
		}
		m.seen[n.SSID] = rememberedWifi{net: n, at: now}
	}
	out := make([]WifiNetwork, 0, len(m.seen))
	for _, r := range m.seen {
		out = append(out, r.net)
	}
	sort.Slice(out, func(a, b int) bool {
		if out[a].Signal != out[b].Signal {
			return out[a].Signal > out[b].Signal
		}
		return out[a].SSID < out[b].SSID
	})
	if len(out) > maxWifiNetworks {
		out = out[:maxWifiNetworks]
	}
	return out
}
