package eventbus

import (
	"cmp"
	"time"
)

// EventType identifies the kind of event flowing through the bus.
type EventType string

const (
	// Outbound health (observatory-driven)
	EventOutboundDown EventType = "outbound.down"
	EventOutboundUp   EventType = "outbound.up"

	// Xray core (local)
	EventXrayCrash EventType = "xray.crash"

	// Node health (heartbeat-driven)
	EventNodeDown EventType = "node.down"
	EventNodeUp   EventType = "node.up"
	// EventNodeSilent is a node not heard from for the configured minutes, and its return;
	// raised once per outage, resolved once. Data is *HealthAlertData.
	EventNodeSilent EventType = "node.silent"
	// EventNodeTraffic is a node's traffic quota crossing its warning or limit level, or
	// dropping back under it (still-ui). Data is *HealthAlertData with a Level param.
	EventNodeTraffic EventType = "node.traffic"

	// System health
	EventCPUHigh    EventType = "cpu.high"
	EventMemoryHigh EventType = "memory.high"

	// Security
	EventLoginAttempt EventType = "login.attempt"

	// Server health alerts (still-ui): raised once when a condition goes bad, reminded while it
	// stays bad, resolved once when it is fixed. Data is *HealthAlertData.
	EventXrayDown      EventType = "xray.down"
	EventXrayFlapping  EventType = "xray.flapping"
	EventProcessMemory EventType = "process.memory"
	EventDiskHigh      EventType = "disk.high"
	EventCertExpiring  EventType = "cert.expiring"
	EventBackupFailed  EventType = "backup.failed"

	// EventSubLeak is one subscription fetched from more client networks than its threshold in
	// a window (still-ui). Raised once, quiet for a week unless the count doubles; *HealthAlertData.
	EventSubLeak EventType = "sub.leak"

	// External reachability probes (reports from an agent inside a censored network)
	EventProbeDown  EventType = "probe.down"
	EventProbeUp    EventType = "probe.up"
	EventProbeStale EventType = "probe.stale"

	// Client usage
	EventClientTrafficHigh EventType = "client.traffic.high"

	// Subscription leak detection
	EventSubLeakDetected EventType = "sub.leak.detected"
)

// Event is the unit of information flowing through the bus.
type Event struct {
	Type      EventType
	Source    string    // outbound tag, node name, client email, IP, etc.
	Sources   []string  // everything a joint event is about; Source is then the text that names it
	Data      any       // event-specific payload, may be nil
	Timestamp time.Time // when the event was detected
}

// OutboundHealthData carries observatory details for outbound events.
type OutboundHealthData struct {
	Delay int64  // last measured delay in ms, 0 if unknown
	Error string // last error if probe failed, empty if up
}

// NodeHealthData carries heartbeat details for node events.
type NodeHealthData struct {
	NodeId    int
	LatencyMs int
	CpuPct    float64
	MemPct    float64
	XrayState string // "running", "stopped", etc.
	XrayError string
	// ProbeError is why the panel could not read the node; its core may be fine.
	ProbeError string
}

// DownReason is the error an alert shows for a node that went down.
func (d *NodeHealthData) DownReason() string {
	return cmp.Or(d.XrayError, d.ProbeError)
}

// LoginEventData carries login attempt details.
type LoginEventData struct {
	Username string
	IP       string
	Time     string
	Status   string // "success" or "fail"
	Reason   string
}

// SystemMetricData carries raw system metric values for threshold-based events.
type SystemMetricData struct {
	Percent   float64 // current usage percentage
	Threshold int     // configured threshold
}

// HealthAlertData carries one server health alert. Phase is "raised", "reminder" or
// "resolved"; Params fill the alert's message (names depend on the event).
type HealthAlertData struct {
	Phase  string
	Since  time.Time
	Params map[string]string
}

// ProbeHealthData carries one probe target's verdict. Target is empty when the
// event is about the probe agent itself (stale, or reporting again).
type ProbeHealthData struct {
	Probe     string
	Target    string
	Error     string
	LatencyMs int
	SilentFor int // minutes without a report, for probe.stale
}

// ClientTrafficData lists the clients one check found over the traffic limit,
// heaviest first; More counts those left off the list.
type ClientTrafficData struct {
	Clients []ClientTrafficUsage
	More    int
	LimitMB int
	Minutes int
}

// ClientTrafficUsage is the traffic one client used inside the window.
type ClientTrafficUsage struct {
	Email string
	Bytes int64
}

// SubLeakData reports subscriptions one check found fetched from more than LimitIPs distinct
// addresses within WindowHours. What does not fit one alert follows in the next.
type SubLeakData struct {
	Subscriptions []SubLeak
	LimitIPs      int
	WindowHours   int
}

// SubLeak is one such subscription. Label stands for it without being its bearer id.
type SubLeak struct {
	Label                 string
	Emails                []string
	MoreEmails            int
	MoreEmailsApprox      bool
	DistinctIPs           int
	DistinctIPsLowerBound bool
	SampleIPs             []string
}
