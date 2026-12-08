package containerd

import (
	"encoding/json"
	"testing"
)

func TestHALOProviderRequiresExplicitCounters(t *testing.T) {
	good := map[string]any{"schema": 1, "epoch": "provider", "observed_at": 1000, "ready": true,
		"processed": 0, "arrivals": 0, "sources": []any{}}
	for _, field := range []string{"schema", "epoch", "observed_at", "ready", "processed", "arrivals", "sources"} {
		for _, makeNull := range []bool{false, true} {
			copy := make(map[string]any)
			for key, value := range good {
				copy[key] = value
			}
			if makeNull {
				copy[field] = nil
			} else {
				delete(copy, field)
			}
			payload, _ := json.Marshal(copy)
			if _, err := decodeHALOProvider(payload, 1000); err == nil {
				t.Fatalf("missing/null %s was accepted", field)
			}
		}
	}
	payload, _ := json.Marshal(good)
	snapshot, err := decodeHALOProvider(payload, 1000)
	if err != nil || snapshot.Processed != 0 {
		t.Fatal("explicit real zero was not accepted", err)
	}
}

func TestHALOProviderRejectsStaleAndFutureSnapshots(t *testing.T) {
	for _, timestamp := range []float64{999, 1001} {
		payload, _ := json.Marshal(map[string]any{"schema": 1, "epoch": "provider", "observed_at": timestamp,
			"ready": true, "processed": 1, "arrivals": 1, "sources": []any{}})
		if _, err := decodeHALOProvider(payload, 1000); err == nil {
			t.Fatal("unusable snapshot accepted")
		}
	}
}

func TestHALOCPUSetParser(t *testing.T) {
	for text, want := range map[string]int{"0": 1, "0-3": 4, "0-2,4,6-7": 6, "1,1": 1} {
		got, err := cpuSetCount(text)
		if err != nil || got != want {
			t.Fatalf("%q: %d %v", text, got, err)
		}
	}
	for _, text := range []string{"", "-1", "3-1", "a", "1-2-3"} {
		if _, err := cpuSetCount(text); err == nil {
			t.Fatal("invalid CPU set accepted", text)
		}
	}
}
