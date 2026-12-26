package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFrankenOctaneSettingsJSON(t *testing.T) {
	// A site saved before Octane's settings existed reads as defaults, and
	// writes back without the new keys.
	var old Franken
	if err := json.Unmarshal([]byte(`{"tag":"v1.14.0","worker":true,"port":44001}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Workers != 0 || old.NoWatch || old.WorkerCount() != DefaultOctaneWorkers || !old.AutoReload() {
		t.Errorf("old = %+v, count %d, reload %v", old, old.WorkerCount(), old.AutoReload())
	}
	out, _ := json.Marshal(old)
	if strings.Contains(string(out), "workers") || strings.Contains(string(out), "noWatch") {
		t.Errorf("defaults are written back: %s", out)
	}

	set := Franken{Tag: "v1.14.0", Port: 44001, Workers: 6, NoWatch: true}
	out, _ = json.Marshal(set)
	if !strings.Contains(string(out), `"workers":6`) || !strings.Contains(string(out), `"noWatch":true`) {
		t.Errorf("settings not written: %s", out)
	}
	var back Franken
	if err := json.Unmarshal(out, &back); err != nil {
		t.Fatal(err)
	}
	if back.WorkerCount() != 6 || back.AutoReload() {
		t.Errorf("back = %+v", back)
	}
}

func TestOctaneWorkerLimits(t *testing.T) {
	if DefaultOctaneWorkers != 2 || MaxOctaneWorkers != 64 {
		t.Errorf("limits = %d..%d", DefaultOctaneWorkers, MaxOctaneWorkers)
	}
}

func TestWorkerCountIsClamped(t *testing.T) {
	for in, want := range map[int]int{-5: DefaultOctaneWorkers, 0: DefaultOctaneWorkers, 1: 1, 64: 64, 65: 64, 100000: 64} {
		if got := (Franken{Workers: in}).WorkerCount(); got != want {
			t.Errorf("Workers %d -> %d, want %d", in, got, want)
		}
	}
}
