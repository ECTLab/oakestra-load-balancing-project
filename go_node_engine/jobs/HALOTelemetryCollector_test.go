package jobs

import (
	"go_node_engine/model"
	"testing"
	"time"
)

func counterFixture() (model.HALOResourceSnapshot, model.HALOResourceSnapshot) {
	before := model.HALOResourceSnapshot{Service: "app.ns.web.ns", Instance: 1, Revision: "container/cpu/provider-1",
		CPUSeconds: 100, AllocatedCores: 2, AllocationValid: true, CapturedAt: time.Unix(1000, 0),
		Provider: model.HALOProviderSnapshot{Schema: 1, Epoch: "provider-1", ObservedAt: 1000, Ready: true, Processed: 100,
			Sources: []model.HALOSourceCounters{{Service: "app.ns.target.ns", ServiceIP: "10.30.0.1", SourceIP: "10.1.0.1",
				AttemptsStarted: 100, Succeeded: 90, Failed: 5, Open: 5}}}}
	after := before
	after.CPUSeconds = 109
	after.CapturedAt = before.CapturedAt.Add(5 * time.Second)
	after.Provider = before.Provider
	after.Provider.ObservedAt = 1005
	after.Provider.Processed = 550
	after.Provider.Sources = []model.HALOSourceCounters{{Service: "app.ns.target.ns", ServiceIP: "10.30.0.1", SourceIP: "10.1.0.1",
		AttemptsStarted: 120, Succeeded: 108, Failed: 6, Open: 6}}
	return before, after
}

func TestHALOWindowUsesCPUCoreSecondsAndAllCompletedAttempts(t *testing.T) {
	before, after := counterFixture()
	destination, sources, err := HALOWindowDelta(before, after)
	if err != nil {
		t.Fatal(err)
	}
	if destination.CPUSeconds != 9 || destination.Processed != 450 || destination.AllocatedCores != 2 || destination.WindowSeconds != 5 {
		t.Fatal("incorrect window delta", destination)
	}
	if len(sources) != 1 || sources[0].AttemptsStarted != 20 || sources[0].Succeeded != 18 || sources[0].Failed != 1 ||
		sources[0].OpenStart != 5 || sources[0].OpenEnd != 6 {
		t.Fatal("incorrect source delta", sources)
	}
	if destination.QueueWaitSeconds != nil {
		t.Fatal("unavailable queue became measured zero")
	}
}

func TestHALORejectsResetsAndMixedAllocation(t *testing.T) {
	for _, mutate := range []func(*model.HALOResourceSnapshot){
		func(s *model.HALOResourceSnapshot) { s.CPUSeconds = 99 },
		func(s *model.HALOResourceSnapshot) { s.Revision = "new-container" },
		func(s *model.HALOResourceSnapshot) { s.Provider.Epoch = "new-provider" },
		func(s *model.HALOResourceSnapshot) { s.Provider.Processed = 1 },
		func(s *model.HALOResourceSnapshot) { s.Provider.Sources[0].Open = 99 },
		func(s *model.HALOResourceSnapshot) { s.Provider.Sources[0].AttemptsStarted = 1 },
	} {
		before, after := counterFixture()
		mutate(&after)
		if _, _, err := HALOWindowDelta(before, after); err == nil {
			t.Fatal("reset/mixed window accepted")
		}
	}
}

func TestHALOPathCoverageRecoversAfterUnattributedWindow(t *testing.T) {
	before, after := counterFixture()
	before.Provider.Sources[0].PathOutcomesSupported = true
	after.Provider.Sources[0].PathOutcomesSupported = true
	before.Provider.Sources[0].Outcomes = []model.HALOOutcome{{NamespaceIP: "10.1.2.1", Succeeded: 90, Failed: 5}}
	after.Provider.Sources[0].Outcomes = []model.HALOOutcome{{NamespaceIP: "10.1.2.1", Succeeded: 108, Failed: 5}}
	after.Provider.Sources[0].UnattributedCompleted = 1
	_, first, err := HALOWindowDelta(before, after)
	if err != nil || first[0].PathCoverageComplete {
		t.Fatal("unattributed failure was assigned to a path", err)
	}
	next := after
	next.CapturedAt = next.CapturedAt.Add(5 * time.Second)
	next.Provider.ObservedAt += 5
	next.Provider.Sources = append([]model.HALOSourceCounters(nil), after.Provider.Sources...)
	next.Provider.Sources[0].AttemptsStarted += 10
	next.Provider.Sources[0].Succeeded += 10
	next.Provider.Sources[0].Outcomes = []model.HALOOutcome{{NamespaceIP: "10.1.2.1", Succeeded: 118, Failed: 5}}
	_, second, err := HALOWindowDelta(after, next)
	if err != nil || !second[0].PathCoverageComplete || second[0].Outcomes[0].Succeeded != 10 {
		t.Fatal("clean window did not regain measured path coverage", err, second)
	}
}

type panickingHALOReader struct{}

func (panickingHALOReader) ReadHALOSnapshot() ([]model.HALOResourceSnapshot, error) {
	panic("deliberately faulty reader")
}

func TestHALOReaderPanicInvalidatesWindowWithoutInventingData(t *testing.T) {
	collector := HALOTelemetryCollector{Reader: panickingHALOReader{}, previous: make(map[string]model.HALOResourceSnapshot), start: time.Now()}
	window := collector.Collect(time.Now())
	if len(window.Instances) != 0 || len(window.Sources) != 0 {
		t.Fatal("panicking reader produced telemetry")
	}
}
