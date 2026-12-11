package balancing

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"go_node_engine/logger"
	"maps"
	"math"
	"net"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/net/ipv6"
)

// HaloTelemetry owns HALO sampling, request deltas, host pings and one unified
// report. Runtime drivers supply cumulative observations; MQTT only transports
// completed windows. The existing Oakestra status monitor is unchanged.
type HaloTelemetry struct {
	Reader       HALOResourceReader
	Interval     time.Duration // Zero selects five-second report windows.
	PingInterval time.Duration // Zero selects thirty-second host probes.
	// Only Run/Collect access counter baselines. Network sends use copied windows.
	previous     map[string]HALOResourceSnapshot
	epoch        string
	sequence     uint64
	start        time.Time
	mu           sync.Mutex // Protects state shared with MQTT and the probe workers.
	probes       map[string]struct{}
	pings        map[string]PathPing
	probeWake    chan struct{}
	updateEpoch  string
	updateSeq    uint64
	generatedAt  float64
	validUntil   float64
	retired      map[string]float64
	sending      atomic.Bool
	running      atomic.Bool
	probing      atomic.Bool
	pingSequence atomic.Uint32
}

// Telemetry is shared by NodeEngine startup and its MQTT target receiver.
var Telemetry = &HaloTelemetry{}

func unixSeconds(now time.Time) float64 { return float64(now.UnixNano()) / 1e9 }
func finiteHALO(value float64) bool     { return !math.IsNaN(value) && !math.IsInf(value, 0) }

// initializeLocked makes a zero-value collector usable. Callers hold mu.
func (collector *HaloTelemetry) initializeLocked() {
	if collector.pings == nil {
		collector.pings = make(map[string]PathPing)
		collector.retired = make(map[string]float64)
		collector.probeWake = make(chan struct{}, 1)
	}
}

// -----------------------------------------------------------------------------
// Independent report and ping schedules
// -----------------------------------------------------------------------------

// Run has one sampling loop. A blocked publisher or ICMP timeout cannot stop it.
// Configure Reader and intervals before starting the loop.
func (collector *HaloTelemetry) Run(ctx context.Context, publish func(HALOTelemetryWindow) error) error {
	interval, pingInterval := collector.Interval, collector.PingInterval
	if interval == 0 {
		interval = 5 * time.Second
	}
	if pingInterval == 0 {
		pingInterval = 30 * time.Second
	}
	if interval < 0 || pingInterval < 0 || collector.Reader == nil || publish == nil {
		return errors.New("invalid HALO telemetry configuration")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !collector.running.CompareAndSwap(false, true) {
		return errors.New("HALO telemetry already running")
	}
	defer collector.running.Store(false)
	var epoch [16]byte
	if _, err := rand.Read(epoch[:]); err != nil {
		return err
	}
	collector.epoch = hex.EncodeToString(epoch[:])
	collector.sequence = 0
	collector.previous = make(map[string]HALOResourceSnapshot)
	collector.mu.Lock()
	collector.initializeLocked()
	wake := collector.probeWake
	collector.mu.Unlock()
	collector.start = time.Now()
	collector.Collect(collector.start) // Establish real cumulative baselines first.
	reports, pings := time.NewTicker(interval), time.NewTicker(pingInterval)
	defer reports.Stop()
	defer pings.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-reports.C:
			collector.SendToCluster(collector.Collect(time.Now()), publish)
		case <-pings.C:
			collector.probeTargets(ctx, pingInterval)
		case <-wake:
			collector.probeTargets(ctx, pingInterval)
		}
	}
}

// -----------------------------------------------------------------------------
// Unified windows and upward publication
// -----------------------------------------------------------------------------

// Collect runs only on the sampling loop. Missing/reset snapshots are omitted,
// never replaced with guessed zero counters. Ping timestamps keep their own age.
func (collector *HaloTelemetry) Collect(now time.Time) HALOTelemetryWindow {
	collector.sequence++
	window := HALOTelemetryWindow{
		Schema: 1, Kind: "telemetry", Epoch: collector.epoch, Sequence: collector.sequence,
		Start: unixSeconds(collector.start), End: unixSeconds(now),
		Instances: make([]HALODestinationMetrics, 0),
		Sources:   make([]HALOSourceMetrics, 0),
		Paths:     collector.pathMeasurements(now),
	}
	snapshots, err := collector.readSnapshots()
	if err != nil {
		logger.WarnLogger().Printf("HALO resource snapshot incomplete: %v", err)
	}
	next := make(map[string]HALOResourceSnapshot)
	for _, current := range snapshots {
		key := fmt.Sprintf("%s/%d", current.Service, current.Instance)
		if _, duplicate := next[key]; duplicate {
			continue
		}
		next[key] = current
		previous, exists := collector.previous[key]
		// A new container, CPU allocation or provider epoch needs a baseline;
		// subtracting counters from its predecessor would invent request/CPU usage.
		if !exists || previous.Revision != current.Revision || previous.Provider.Epoch != current.Provider.Epoch {
			continue
		}
		destination, sources, deltaErr := collector.windowDelta(previous, current)
		if deltaErr != nil {
			logger.WarnLogger().Printf("HALO invalidated mixed/reset window for %s: %v", key, deltaErr)
			continue
		}
		window.Instances = append(window.Instances, destination)
		window.Sources = append(window.Sources, sources...)
	}
	collector.previous = next
	collector.start = now
	return window
}

// SendToCluster permits one asynchronous sender. Each window owns its slices;
// later sampling cannot mutate a window already being published.
func (collector *HaloTelemetry) SendToCluster(window HALOTelemetryWindow, publish func(HALOTelemetryWindow) error) {
	if publish == nil || !collector.sending.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer collector.sending.Store(false)
		defer func() {
			if value := recover(); value != nil {
				logger.ErrorLogger().Printf("HALO publisher panic: %v", value)
			}
		}()
		if err := publish(window); err != nil {
			logger.WarnLogger().Printf("HALO telemetry not delivered: %v", err)
		}
	}()
}

func (collector *HaloTelemetry) readSnapshots() (snapshots []HALOResourceSnapshot, err error) {
	defer func() {
		if value := recover(); value != nil {
			snapshots = nil
			err = fmt.Errorf("HALO resource reader panicked: %v", value)
		}
	}()
	return collector.Reader.ReadHALOSnapshot()
}

// pathMeasurements copies fresh cached pings; their age is independent of the
// report window. A probe finishing after this window belongs to a later report.
func (collector *HaloTelemetry) pathMeasurements(now time.Time) []PathPing {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	collector.initializeLocked()
	timestamp := unixSeconds(now)
	result := make([]PathPing, 0, len(collector.pings))
	for host, ping := range collector.pings {
		if ping.ValidUntil <= timestamp {
			delete(collector.pings, host)
			continue
		}
		if ping.MeasuredAt <= timestamp {
			result = append(result, ping)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].HostIP < result[j].HostIP })
	return result
}

// -----------------------------------------------------------------------------
// Probe targets received on the existing cluster policy topic
// -----------------------------------------------------------------------------

// ApplyTargets validates only the telemetry part of an update. Weight rows are
// installed by NetManager; NodeEngine never selects network destinations.
func (collector *HaloTelemetry) ApplyTargets(update ProbeUpdate) error {
	if update.Epoch == "" || strings.HasPrefix(update.Epoch, "l3:") {
		return nil // Empty upgrade payload or an L3 weight-only update.
	}
	now := unixSeconds(time.Now())
	if update.Schema != 1 || len(update.Epoch) > 128 || update.Sequence == 0 ||
		!finiteHALO(update.GeneratedAt) || !finiteHALO(update.ValidUntil) || update.GeneratedAt <= 0 ||
		update.GeneratedAt > now+1 || update.ValidUntil <= now || update.ValidUntil <= update.GeneratedAt ||
		update.ValidUntil-update.GeneratedAt > 15.1 || len(update.Probes) > 4096 {
		return errors.New("invalid, expired or unsupported probe update")
	}
	probes := make(map[string]struct{}, len(update.Probes))
	for _, target := range update.Probes {
		address, err := netip.ParseAddr(target.HostIP)
		address = address.Unmap()
		if err != nil || address.IsUnspecified() || address.IsMulticast() {
			return errors.New("invalid probe target")
		}
		probes[address.String()] = struct{}{}
	}
	collector.mu.Lock()
	defer collector.mu.Unlock()
	collector.initializeLocked()
	for epoch, expiry := range collector.retired {
		if expiry <= now {
			delete(collector.retired, epoch)
		}
	}
	if collector.retired[update.Epoch] > now || (collector.updateEpoch == update.Epoch && update.Sequence <= collector.updateSeq) || update.GeneratedAt < collector.generatedAt {
		return errors.New("duplicate or older probe update")
	}
	if collector.updateEpoch != "" && collector.updateEpoch != update.Epoch {
		if len(collector.retired) >= 128 {
			return errors.New("too many manager restarts; inspect producer")
		}
		collector.retired[collector.updateEpoch] = collector.validUntil
	}
	wake := !maps.Equal(collector.probes, probes) || collector.validUntil <= now
	collector.probes = probes
	collector.updateEpoch, collector.updateSeq = update.Epoch, update.Sequence
	collector.generatedAt, collector.validUntil = update.GeneratedAt, update.ValidUntil
	for host := range collector.pings {
		if _, stillTargeted := probes[host]; !stillTargeted {
			delete(collector.pings, host)
		}
	}
	if wake && len(probes) > 0 {
		collector.wakeProbeLocked()
	}
	return nil
}

// wakeProbeLocked coalesces changes while the sampling loop is busy.
func (collector *HaloTelemetry) wakeProbeLocked() {
	select {
	case collector.probeWake <- struct{}{}:
	default:
	}
}

// -----------------------------------------------------------------------------
// Request, CPU and queue deltas
// -----------------------------------------------------------------------------

// windowDelta differences cumulative counters once and verifies accounting.
func (collector *HaloTelemetry) windowDelta(previous, current HALOResourceSnapshot) (HALODestinationMetrics, []HALOSourceMetrics, error) {
	var destination HALODestinationMetrics
	duration := current.CapturedAt.Sub(previous.CapturedAt).Seconds()
	before, after := previous.Provider, current.Provider
	if current.Revision != previous.Revision || before.Epoch != after.Epoch ||
		duration <= 0 || duration > 3600 || !finiteHALO(duration) ||
		!finiteHALO(current.CPUSeconds) || !finiteHALO(previous.CPUSeconds) || current.CPUSeconds < previous.CPUSeconds ||
		after.Processed < before.Processed || after.Arrivals < before.Arrivals || after.ObservedAt <= before.ObservedAt {
		return destination, nil, errors.New("counter reset, changed allocation or invalid duration")
	}
	destination = HALODestinationMetrics{
		Service:         current.Service,
		Instance:        current.Instance,
		AllocationID:    current.Revision,
		AllocatedCores:  current.AllocatedCores,
		AllocationValid: current.AllocationValid && previous.AllocationValid,
		CPUSeconds:      current.CPUSeconds - previous.CPUSeconds,
		Processed:       after.Processed - before.Processed,
		Arrivals:        after.Arrivals - before.Arrivals,
		Ready:           after.Ready,
		WindowSeconds:   duration,
	}
	if before.ServiceStarts != nil && after.ServiceStarts != nil &&
		before.QueueWaitSeconds != nil && after.QueueWaitSeconds != nil {
		if *after.ServiceStarts < *before.ServiceStarts || !finiteHALO(*after.QueueWaitSeconds) ||
			!finiteHALO(*before.QueueWaitSeconds) || *before.QueueWaitSeconds < 0 || *after.QueueWaitSeconds < *before.QueueWaitSeconds {
			return destination, nil, errors.New("queue start/wait counters reset")
		}
		starts := *after.ServiceStarts - *before.ServiceStarts
		wait := *after.QueueWaitSeconds - *before.QueueWaitSeconds
		destination.ServiceStarts, destination.QueueWaitSeconds = &starts, &wait
	}
	// Source counters are cumulative too. Match each caller/service to its own
	// previous snapshot before calculating attempt and completion deltas.
	old := make(map[string]HALOSourceCounters)
	for _, source := range before.Sources {
		old[haloSourceKey(source)] = source
	}
	sources := make([]HALOSourceMetrics, 0, len(after.Sources))
	seen := make(map[string]bool)
	for _, source := range after.Sources {
		key := haloSourceKey(source)
		if seen[key] {
			return destination, nil, errors.New("duplicate source identity")
		}
		seen[key] = true
		prior, exists := old[key]
		if !exists {
			continue
		} // A newly observed target needs its own baseline.
		delta, err := collector.sourceDelta(prior, source, duration)
		if err != nil {
			return destination, nil, err
		}
		sources = append(sources, delta)
	}
	return destination, sources, nil
}

func haloSourceKey(source HALOSourceCounters) string {
	return source.SourceIP + "|" + source.Service + "|" + source.ServiceIP
}

// sourceDelta verifies attempt conservation and differences per-replica outcomes.
// Whole-source success/failure totals remain available with incomplete attribution.
func (collector *HaloTelemetry) sourceDelta(before, after HALOSourceCounters, duration float64) (HALOSourceMetrics, error) {
	var result HALOSourceMetrics
	_, sourceErr := netip.ParseAddr(after.SourceIP)
	_, targetErr := netip.ParseAddr(after.ServiceIP)
	if after.Service == "" || sourceErr != nil || targetErr != nil || after.AttemptsStarted < before.AttemptsStarted ||
		after.Succeeded < before.Succeeded || after.Failed < before.Failed || !finiteHALO(after.DurationSeconds) ||
		!finiteHALO(before.DurationSeconds) || before.DurationSeconds < 0 || after.DurationSeconds < before.DurationSeconds || len(after.Outcomes) > 4096 {
		return result, errors.New("invalid or reset source counters")
	}
	started, success, failed := after.AttemptsStarted-before.AttemptsStarted, after.Succeeded-before.Succeeded, after.Failed-before.Failed
	if after.UnattributedCompleted < before.UnattributedCompleted {
		return result, errors.New("unattributed outcome counter reset")
	}
	// Avoid uint64 wraparound while checking open_end=open_start+started-success-failed.
	if started > ^uint64(0)-before.Open || success > before.Open+started || failed > before.Open+started-success ||
		after.Open != before.Open+started-success-failed {
		return result, errors.New("outstanding attempt accounting failed")
	}
	result = HALOSourceMetrics{Service: after.Service, ServiceIP: after.ServiceIP, SourceIP: after.SourceIP,
		AttemptsStarted: started, Succeeded: success, Failed: failed, OpenStart: before.Open, OpenEnd: after.Open,
		DurationSeconds: after.DurationSeconds - before.DurationSeconds, WindowSeconds: duration,
		PathCoverageComplete: before.PathCoverageComplete && after.PathCoverageComplete, Outcomes: make([]HALOOutcome, 0)}
	// Cumulative unattributed counts allow coverage to recover in the next clean
	// window; one startup timeout must not disable path costs for the whole epoch.
	if before.PathOutcomesSupported && after.PathOutcomesSupported {
		result.PathCoverageComplete = after.UnattributedCompleted == before.UnattributedCompleted
	}
	prior := make(map[string]HALOOutcome)
	seen := make(map[string]bool)
	for _, item := range before.Outcomes {
		prior[haloOutcomeKey(item)] = item
	}
	for _, item := range after.Outcomes {
		key := haloOutcomeKey(item)
		if key == "|" {
			return result, errors.New("path outcome has no destination identity")
		}
		if seen[key] {
			return result, errors.New("duplicate path outcome")
		}
		seen[key] = true
		old, exists := prior[key]
		if !exists {
			if !before.PathOutcomesSupported || !after.PathOutcomesSupported {
				result.PathCoverageComplete = false
				continue
			}
			// A complete cumulative provider retains all paths for its epoch.
			// A newly added path therefore had zero prior completions.
		}
		if item.Succeeded < old.Succeeded || item.Failed < old.Failed {
			return result, errors.New("path outcome counters reset")
		}
		result.Outcomes = append(result.Outcomes, HALOOutcome{InstanceIP: item.InstanceIP, NamespaceIP: item.NamespaceIP,
			Succeeded: item.Succeeded - old.Succeeded, Failed: item.Failed - old.Failed})
	}
	var attributedSuccess, attributedFailed uint64
	// A complete path breakdown must account for every terminal source outcome.
	for _, item := range result.Outcomes {
		if item.Succeeded > ^uint64(0)-attributedSuccess || item.Failed > ^uint64(0)-attributedFailed {
			return result, errors.New("path completion sum overflow")
		}
		attributedSuccess += item.Succeeded
		attributedFailed += item.Failed
	}
	if attributedSuccess != success || attributedFailed != failed {
		result.PathCoverageComplete = false
	}
	return result, nil
}

func haloOutcomeKey(item HALOOutcome) string { return item.InstanceIP + "|" + item.NamespaceIP }

// -----------------------------------------------------------------------------
// Destination host pings
// -----------------------------------------------------------------------------

// probeTargets bounds probes to one batch and eight workers. Reporting and
// packet forwarding continue while probes time out or ICMP is blocked.
func (collector *HaloTelemetry) probeTargets(ctx context.Context, interval time.Duration) {
	if !collector.probing.CompareAndSwap(false, true) {
		return
	}
	collector.mu.Lock()
	if len(collector.probes) == 0 || collector.validUntil <= unixSeconds(time.Now()) {
		collector.probing.Store(false)
		collector.mu.Unlock()
		return
	}
	// ApplyTargets replaces the map, so this batch has an immutable target set.
	targets := collector.probes
	collector.mu.Unlock()
	go func() {
		defer func() {
			collector.mu.Lock()
			defer collector.mu.Unlock()
			collector.probing.Store(false)
			if ctx.Err() == nil && len(collector.probes) > 0 && !maps.Equal(targets, collector.probes) {
				// The run loop may have consumed the update while this batch was active.
				collector.wakeProbeLocked()
			}
		}()
		jobs := make(chan string)
		var workers sync.WaitGroup
		for worker := 0; worker < min(8, len(targets)); worker++ {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for host := range jobs {
					collector.mu.Lock()
					previous := collector.pings[host]
					_, active := collector.probes[host]
					now := unixSeconds(time.Now())
					active = active && now < collector.validUntil
					collector.mu.Unlock()
					if !active || previous.MeasuredAt+interval.Seconds() > now {
						continue
					}
					total, samples := 0.0, 0
					for attempt := 0; attempt < 3 && ctx.Err() == nil; attempt++ {
						rtt, err := collector.pingHost(ctx, host)
						if err == nil && rtt >= 0 && !math.IsInf(rtt.Seconds(), 0) {
							total += rtt.Seconds()
							samples++
						}
					}
					if samples > 0 && ctx.Err() == nil {
						measuredAt := unixSeconds(time.Now())
						collector.mu.Lock()
						if _, active := collector.probes[host]; active && measuredAt < collector.validUntil {
							collector.pings[host] = PathPing{HostIP: host, RTTSeconds: total / float64(samples),
								Samples: samples, MeasuredAt: measuredAt, ValidUntil: measuredAt + 3*interval.Seconds()}
						}
						collector.mu.Unlock()
					}
				}
			}()
		}
		for host := range targets {
			select {
			case jobs <- host:
			case <-ctx.Done():
				close(jobs)
				workers.Wait()
				return
			}
		}
		close(jobs)
		workers.Wait()
	}()
}

// pingHost measures ICMP RTT only. A failed probe is not a zero RTT and is not
// counted as an application request failure. Existing root privileges suffice.
func (collector *HaloTelemetry) pingHost(ctx context.Context, host string) (rtt time.Duration, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("HALO ping panicked: %v", value)
		}
	}()
	address, err := netip.ParseAddr(host)
	if err != nil {
		return 0, err
	}
	network, listen, protocol := "ip4:icmp", "0.0.0.0", 1
	var requestType icmp.Type = ipv4.ICMPTypeEcho
	var replyType icmp.Type = ipv4.ICMPTypeEchoReply
	if address.Is6() {
		network, listen, protocol = "ip6:ipv6-icmp", "::", 58
		requestType, replyType = ipv6.ICMPTypeEchoRequest, ipv6.ICMPTypeEchoReply
	}
	connection, err := icmp.ListenPacket(network, listen)
	if err != nil {
		return 0, err
	}
	defer connection.Close()
	deadline := time.Now().Add(time.Second)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err = connection.SetDeadline(deadline); err != nil {
		return 0, err
	}
	sequence := int(collector.pingSequence.Add(1) & 0xffff)
	echo := &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: sequence, Data: []byte("oak-halo")}
	payload, err := (&icmp.Message{Type: requestType, Body: echo}).Marshal(nil)
	if err != nil {
		return 0, err
	}
	started := time.Now()
	if _, err = connection.WriteTo(payload, &net.IPAddr{IP: net.ParseIP(host)}); err != nil {
		return 0, err
	}
	buffer := make([]byte, 1500)
	for ctx.Err() == nil {
		count, peer, readErr := connection.ReadFrom(buffer)
		if readErr != nil {
			return 0, readErr
		}
		message, parseErr := icmp.ParseMessage(protocol, buffer[:count])
		if parseErr != nil || message.Type != replyType {
			continue
		}
		reply, ok := message.Body.(*icmp.Echo)
		peerAddress, parsePeerErr := netip.ParseAddr(peer.String())
		if ok && parsePeerErr == nil && peerAddress.Unmap() == address.Unmap() && reply.ID == echo.ID && reply.Seq == echo.Seq {
			return time.Since(started), nil
		}
	}
	return 0, errors.New("ping cancelled")
}
