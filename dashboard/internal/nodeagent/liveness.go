package nodeagent

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/Developer-Simon/energy-node-dashboard/internal/appconfig"
)

const livenessSlackSeconds = 60

type serviceState struct {
	online     bool
	lastUpdate int64 // unix seconds aus settings/status
	received   bool  // mindestens ein settings/status gesehen
	receivedAt time.Time
	status     statusPayload
}

// statusPayload ist der Teil von settings/status, den die
// Konfigurationsseite nach dem Speichern auswertet.
type statusPayload struct {
	LastUpdate      *int64   `json:"last_update"`
	RuntimeStatus   string   `json:"runtime_status"`
	Error           string   `json:"error"`
	ErrorCode       string   `json:"error_code"`
	ConfigRevision  string   `json:"config_revision"`
	AppliedRevision string   `json:"applied_revision"`
	PollRoundS      *float64 `json:"poll_round_s"`
}

// ServiceRuntimeStatus ist das Ergebnis des letzten Ladeversuchs eines
// Dienstes, wie er es retained auf settings/status meldet.
type ServiceRuntimeStatus struct {
	ServiceID       string    `json:"service_id"`
	Received        bool      `json:"received"`
	Online          bool      `json:"online"`
	RuntimeStatus   string    `json:"runtime_status"`
	Error           string    `json:"error"`
	ErrorCode       string    `json:"error_code"`
	ConfigRevision  string    `json:"config_revision"`
	AppliedRevision string    `json:"applied_revision"`
	PollRoundS      *float64  `json:"poll_round_s,omitempty"`
	ReceivedAt      time.Time `json:"received_at"`
}

type liveness struct {
	mu    sync.RWMutex
	ids   []string
	poll  map[string]appconfig.ServicePoll
	state map[string]*serviceState
}

type ServiceLiveness struct {
	ID    string `json:"id"`
	State string `json:"state"` // "active" | "configured"
}

func (a *Agent) SetServiceCatalog(ids []string, poll map[string]appconfig.ServicePoll) {
	a.live.mu.Lock()
	defer a.live.mu.Unlock()
	a.live.ids = append([]string(nil), ids...)
	a.live.poll = poll
	if a.live.state == nil {
		a.live.state = map[string]*serviceState{}
	}
	for _, id := range ids {
		if _, ok := a.live.state[id]; !ok {
			a.live.state[id] = &serviceState{}
		}
	}
}

// SetServicePolls ersetzt nur die Poll-Perioden. Der gemerkte Zustand
// (Online, letzter Status) bleibt erhalten.
func (a *Agent) SetServicePolls(poll map[string]appconfig.ServicePoll) {
	a.live.mu.Lock()
	defer a.live.mu.Unlock()
	a.live.poll = poll
}

// ServicePolls liefert die zuletzt gesetzten Poll-Perioden. Der Aufrufer
// liest nur, die Karte gehoert dem Agenten.
func (a *Agent) ServicePolls() map[string]appconfig.ServicePoll {
	a.live.mu.RLock()
	defer a.live.mu.RUnlock()
	return a.live.poll
}

// WatchTopicsFor liefert die Topics, die cmd/dashboard an
// mqttclient.WatchTopics uebergibt.
func (a *Agent) WatchTopicsFor() []string {
	a.live.mu.RLock()
	defer a.live.mu.RUnlock()
	topics := make([]string, 0, len(a.live.ids)*2)
	for _, id := range a.live.ids {
		topics = append(topics, "outstation/"+id+"/status/online", "outstation/"+id+"/settings/status")
	}
	return topics
}

func (a *Agent) ObserveLiveness(topic string, payload []byte) {
	parts := strings.Split(topic, "/")
	if len(parts) < 3 || parts[0] != "outstation" {
		return
	}
	id := parts[1]
	a.live.mu.Lock()
	defer a.live.mu.Unlock()
	st := a.live.state[id]
	if st == nil {
		st = &serviceState{}
		a.live.state[id] = st
	}
	switch {
	case strings.HasSuffix(topic, "/status/online"):
		st.online = strings.TrimSpace(string(payload)) == "1"
	case strings.HasSuffix(topic, "/settings/status"):
		var s statusPayload
		if json.Unmarshal(payload, &s) != nil {
			return
		}
		st.received = true
		st.receivedAt = time.Now()
		st.status = s
		if s.LastUpdate != nil {
			st.lastUpdate = *s.LastUpdate
		}
	}
}

func (a *Agent) ServiceLiveness(now time.Time) []ServiceLiveness {
	a.live.mu.RLock()
	defer a.live.mu.RUnlock()
	out := make([]ServiceLiveness, 0, len(a.live.ids))
	for _, id := range a.live.ids {
		st := a.live.state[id]
		state := "configured"
		if st != nil && st.online && a.fresh(id, st, now) {
			state = "active"
		}
		out = append(out, ServiceLiveness{ID: id, State: state})
	}
	return out
}

// ServiceWindow is how long a service's last settings/status stays fresh:
// its diagnostic poll interval plus a slack. Without poll settings the poll
// interval counts as 60 s.
func (a *Agent) ServiceWindow(id string) time.Duration {
	a.live.mu.RLock()
	defer a.live.mu.RUnlock()
	return a.serviceWindow(id)
}

func (a *Agent) serviceWindow(id string) time.Duration {
	// HA ports publish settings/status every 30 s whatever their rate is.
	window := 60.0
	if !strings.HasPrefix(id, "ha_") {
		p := a.live.poll[id]
		window = p.PollIntervalS * p.DiagnosticPollMultiplier
		if window <= 0 {
			window = 60
		}
	}
	window += livenessSlackSeconds
	return time.Duration(window * float64(time.Second))
}

func (a *Agent) fresh(id string, st *serviceState, now time.Time) bool {
	if st.lastUpdate == 0 {
		return false
	}
	return now.Unix()-st.lastUpdate <= int64(a.serviceWindow(id)/time.Second)
}

// ServiceStatus returns the last settings/status a service published.
// Received stays false until one arrived.
func (a *Agent) ServiceStatus(id string) ServiceRuntimeStatus {
	a.live.mu.RLock()
	defer a.live.mu.RUnlock()
	out := ServiceRuntimeStatus{ServiceID: id}
	st := a.live.state[id]
	if st == nil {
		return out
	}
	out.Online = st.online
	out.Received = st.received
	out.RuntimeStatus = st.status.RuntimeStatus
	out.Error = st.status.Error
	out.ErrorCode = st.status.ErrorCode
	out.ConfigRevision = st.status.ConfigRevision
	out.AppliedRevision = st.status.AppliedRevision
	out.PollRoundS = st.status.PollRoundS
	out.ReceivedAt = st.receivedAt
	return out
}

// ServiceRoundS returns the median poll round duration a service reported
// in seconds. The bool is false until the service sent poll_round_s.
func (a *Agent) ServiceRoundS(id string) (float64, bool) {
	a.live.mu.RLock()
	defer a.live.mu.RUnlock()
	st := a.live.state[id]
	if st == nil || st.status.PollRoundS == nil {
		return 0, false
	}
	return *st.status.PollRoundS, true
}
