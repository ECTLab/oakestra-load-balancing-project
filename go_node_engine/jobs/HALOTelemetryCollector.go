package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"go_node_engine/logger"
	"go_node_engine/model"
	"math"
	"net/netip"
	"sync/atomic"
	"time"
)

// HALOTelemetryCollector keeps one baseline per container/allocation/provider
// epoch. Collection is independent of legacy monitoring and network publication.
type HALOTelemetryCollector struct {
	Reader   model.HALOResourceReader
	Interval time.Duration
	previous map[string]model.HALOResourceSnapshot
	epoch    string
	sequence uint64
	start    time.Time
	sending  atomic.Bool
	running  atomic.Bool
}

func (collector *HALOTelemetryCollector) Run(ctx context.Context,
	publish func(model.HALOTelemetryWindow) error) error {
	interval := collector.Interval
	if interval == 0 {
		interval = 5 * time.Second
	}
	if interval < 0 || collector.Reader == nil || publish == nil {
		return errors.New("invalid HALO collector configuration")
	}
	if !collector.running.CompareAndSwap(false, true) {
		return errors.New("HALO collector already running")
	}
	defer collector.running.Store(false)
	var epoch [16]byte
	if _, err := rand.Read(epoch[:]); err != nil {
		return err
	}
	collector.epoch = hex.EncodeToString(epoch[:])
	collector.sequence = 0
	collector.previous = make(map[string]model.HALOResourceSnapshot)
	collector.start = time.Now()
	collector.Collect(collector.start) // Establish real cumulative baselines first.
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			window := collector.Collect(time.Now())
			if collector.sending.CompareAndSwap(false, true) {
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
		}
	}
}

// Collect never guesses zero requests after a restart, reset or missing snapshot.
// It is called only by the collector loop; network sends receive a copied window.
func (collector *HALOTelemetryCollector) Collect(now time.Time) model.HALOTelemetryWindow {
	collector.sequence++
	window := model.HALOTelemetryWindow{Schema: 1, Kind: "telemetry", Epoch: collector.epoch, Sequence: collector.sequence,
		Start: float64(collector.start.UnixNano()) / 1e9, End: float64(now.UnixNano()) / 1e9,
		Instances: make([]model.HALODestinationMetrics, 0), Sources: make([]model.HALOSourceMetrics, 0)}
	snapshots, err := collector.readSnapshots()
	if err != nil {
		logger.WarnLogger().Printf("HALO resource snapshot incomplete: %v", err)
	}
	next := make(map[string]model.HALOResourceSnapshot)
	for _, current := range snapshots {
		key := fmt.Sprintf("%s/%d", current.Service, current.Instance)
		if _, duplicate := next[key]; duplicate {
			continue
		}
		next[key] = current
		previous, exists := collector.previous[key]
		if !exists || previous.Revision != current.Revision || previous.Provider.Epoch != current.Provider.Epoch {
			continue
		}
		destination, sources, deltaErr := HALOWindowDelta(previous, current)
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

func finiteHALO(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func (collector *HALOTelemetryCollector) readSnapshots() (snapshots []model.HALOResourceSnapshot, err error) {
	defer func() {
		if value := recover(); value != nil {
			snapshots = nil
			err = fmt.Errorf("HALO resource reader panicked: %v", value)
		}
	}()
	return collector.Reader.ReadHALOSnapshot()
}

// HALOWindowDelta differences cumulative counters once and verifies accounting.
func HALOWindowDelta(previous, current model.HALOResourceSnapshot) (model.HALODestinationMetrics, []model.HALOSourceMetrics, error) {
	var destination model.HALODestinationMetrics
	duration := current.CapturedAt.Sub(previous.CapturedAt).Seconds()
	before, after := previous.Provider, current.Provider
	if current.Revision != previous.Revision || before.Epoch != after.Epoch ||
		duration <= 0 || duration > 3600 || !finiteHALO(duration) ||
		!finiteHALO(current.CPUSeconds) || !finiteHALO(previous.CPUSeconds) || current.CPUSeconds < previous.CPUSeconds ||
		after.Processed < before.Processed || after.Arrivals < before.Arrivals || after.ObservedAt <= before.ObservedAt {
		return destination, nil, errors.New("counter reset, changed allocation or invalid duration")
	}
	destination = model.HALODestinationMetrics{Service: current.Service, Instance: current.Instance,
		AllocationID: current.Revision, AllocatedCores: current.AllocatedCores,
		AllocationValid: current.AllocationValid && previous.AllocationValid,
		CPUSeconds:      current.CPUSeconds - previous.CPUSeconds, Processed: after.Processed - before.Processed,
		Arrivals: after.Arrivals - before.Arrivals, Ready: after.Ready, WindowSeconds: duration}
	if before.ServiceStarts != nil && after.ServiceStarts != nil &&
		before.QueueWaitSeconds != nil && after.QueueWaitSeconds != nil {
		if *after.ServiceStarts < *before.ServiceStarts || !finiteHALO(*after.QueueWaitSeconds) ||
			!finiteHALO(*before.QueueWaitSeconds) || *before.QueueWaitSeconds < 0 || *after.QueueWaitSeconds < *before.QueueWaitSeconds {
			return destination, nil, errors.New("queue cohort counters reset")
		}
		starts := *after.ServiceStarts - *before.ServiceStarts
		wait := *after.QueueWaitSeconds - *before.QueueWaitSeconds
		destination.ServiceStarts, destination.QueueWaitSeconds = &starts, &wait
	}
	old := make(map[string]model.HALOSourceCounters)
	for _, source := range before.Sources {
		old[haloSourceKey(source)] = source
	}
	sources := make([]model.HALOSourceMetrics, 0, len(after.Sources))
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
		delta, err := haloSourceDelta(prior, source, duration)
		if err != nil {
			return destination, nil, err
		}
		sources = append(sources, delta)
	}
	return destination, sources, nil
}

func haloSourceKey(source model.HALOSourceCounters) string {
	return source.SourceIP + "|" + source.Service + "|" + source.ServiceIP
}

func haloSourceDelta(before, after model.HALOSourceCounters, duration float64) (model.HALOSourceMetrics, error) {
	var result model.HALOSourceMetrics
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
	result = model.HALOSourceMetrics{Service: after.Service, ServiceIP: after.ServiceIP, SourceIP: after.SourceIP,
		AttemptsStarted: started, Succeeded: success, Failed: failed, OpenStart: before.Open, OpenEnd: after.Open,
		DurationSeconds: after.DurationSeconds - before.DurationSeconds, WindowSeconds: duration,
		PathCoverageComplete: before.PathCoverageComplete && after.PathCoverageComplete, Outcomes: make([]model.HALOOutcome, 0)}
	// Cumulative unattributed counts allow coverage to recover in the next clean
	// window; one startup timeout must not disable path costs for the whole epoch.
	if before.PathOutcomesSupported && after.PathOutcomesSupported {
		result.PathCoverageComplete = after.UnattributedCompleted == before.UnattributedCompleted
	}
	prior := make(map[string]model.HALOOutcome)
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
		result.Outcomes = append(result.Outcomes, model.HALOOutcome{InstanceIP: item.InstanceIP, NamespaceIP: item.NamespaceIP,
			Succeeded: item.Succeeded - old.Succeeded, Failed: item.Failed - old.Failed})
	}
	var attributedSuccess, attributedFailed uint64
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

func haloOutcomeKey(item model.HALOOutcome) string { return item.InstanceIP + "|" + item.NamespaceIP }
