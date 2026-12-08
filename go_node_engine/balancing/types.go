package balancing

import "time"

// HALOProviderSnapshot is an opt-in application's atomic cumulative snapshot.
// It contains actual request events. Packet, byte and connection counts are not
// interchangeable with these counters. The application changes Epoch on reset.
type HALOProviderSnapshot struct {
	Schema           int                  `json:"schema"`
	Epoch            string               `json:"epoch"`
	ObservedAt       float64              `json:"observed_at"`
	Ready            bool                 `json:"ready"`
	Processed        uint64               `json:"processed"`
	Arrivals         uint64               `json:"arrivals"`
	ServiceStarts    *uint64              `json:"service_starts"`
	QueueWaitSeconds *float64             `json:"queue_wait_seconds"`
	Sources          []HALOSourceCounters `json:"sources"`
}

type HALOOutcome struct {
	InstanceIP  string `json:"instance_ip"`
	NamespaceIP string `json:"namespace_ip,omitempty"`
	Succeeded   uint64 `json:"succeeded"`
	Failed      uint64 `json:"failed"`
}

type HALOSourceCounters struct {
	PathOutcomesSupported bool          `json:"path_outcomes_supported,omitempty"`
	UnattributedCompleted uint64        `json:"unattributed_completed"`
	Service               string        `json:"service"`
	ServiceIP             string        `json:"service_ip"`
	SourceIP              string        `json:"source_ip"`
	AttemptsStarted       uint64        `json:"attempts_started"`
	Succeeded             uint64        `json:"succeeded"`
	Failed                uint64        `json:"failed"`
	Open                  uint64        `json:"open"`
	DurationSeconds       float64       `json:"duration_seconds"`
	PathCoverageComplete  bool          `json:"path_coverage_complete"`
	Outcomes              []HALOOutcome `json:"outcomes"`
}

// HALOResourceSnapshot is cumulative. Only HaloTelemetry differences CPU and
// request counters. Revision includes container identity and verified CPU limits.
type HALOResourceSnapshot struct {
	Service         string
	Instance        int
	Revision        string
	CPUSeconds      float64
	AllocatedCores  float64
	AllocationValid bool
	CapturedAt      time.Time
	Provider        HALOProviderSnapshot
}

// HALOResourceReader is optional: existing VM/unikernel runtime contracts stay
// unchanged. Unsupported runtimes cannot provide substitute host percentages.
type HALOResourceReader interface {
	ReadHALOSnapshot() ([]HALOResourceSnapshot, error)
}

type HALODestinationMetrics struct {
	Service          string   `json:"service"`
	Instance         int      `json:"instance_number"`
	AllocationID     string   `json:"allocation_id"`
	AllocatedCores   float64  `json:"allocated_cores"`
	AllocationValid  bool     `json:"allocation_valid"`
	CPUSeconds       float64  `json:"cpu_seconds"`
	Processed        uint64   `json:"processed"`
	Arrivals         uint64   `json:"arrivals"`
	Ready            bool     `json:"ready"`
	WindowSeconds    float64  `json:"window_seconds"`
	ServiceStarts    *uint64  `json:"service_starts"`
	QueueWaitSeconds *float64 `json:"queue_wait_seconds"`
}

type HALOSourceMetrics struct {
	Service              string        `json:"service"`
	ServiceIP            string        `json:"service_ip"`
	SourceIP             string        `json:"source_ip"`
	AttemptsStarted      uint64        `json:"attempts_started"`
	Succeeded            uint64        `json:"succeeded"`
	Failed               uint64        `json:"failed"`
	OpenStart            uint64        `json:"open_start"`
	OpenEnd              uint64        `json:"open_end"`
	DurationSeconds      float64       `json:"duration_seconds"`
	WindowSeconds        float64       `json:"window_seconds"`
	PathCoverageComplete bool          `json:"path_coverage_complete"`
	Outcomes             []HALOOutcome `json:"outcomes"`
}

// HALOTelemetryWindow uses the existing nodes/<id>/net/balancing/report path.
// A missing instance/window is unavailable, not a fabricated zero measurement.
type HALOTelemetryWindow struct {
	Schema    int                      `json:"schema"`
	Kind      string                   `json:"kind"`
	Epoch     string                   `json:"epoch"`
	Sequence  uint64                   `json:"sequence"`
	Start     float64                  `json:"start"`
	End       float64                  `json:"end"`
	Instances []HALODestinationMetrics `json:"instances"`
	Sources   []HALOSourceMetrics      `json:"sources"`
	Paths     []PathPing               `json:"paths"`
}

// PathPing is a cached host RTT measurement. Failed probes do not become zero RTTs.
type PathPing struct {
	HostIP     string  `json:"host_ip"`
	RTTSeconds float64 `json:"rtt_seconds"`
	Samples    int     `json:"samples"`
	MeasuredAt float64 `json:"measured_at"`
	ValidUntil float64 `json:"valid_until"`
}

type ProbeTarget struct {
	HostIP string `json:"host_ip"`
}

// ProbeUpdate reads only the target list from the cluster's existing complete
// balancing/update message. NetManager independently consumes its weight rows.
type ProbeUpdate struct {
	Schema      int           `json:"schema"`
	Epoch       string        `json:"epoch"`
	Sequence    uint64        `json:"sequence"`
	GeneratedAt float64       `json:"generated_at"`
	ValidUntil  float64       `json:"valid_until"`
	Probes      []ProbeTarget `json:"probes"`
}
