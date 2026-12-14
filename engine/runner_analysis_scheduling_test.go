package main

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestRunnerAnalysisSchedulingLock(t *testing.T) {
	version := "0.85.1"
	if runtime.GOOS == "linux" {
		version = "1.5.2"
	}
	for _, tc := range []struct {
		name       string
		profiles   []Harness
		wantAccept bool
	}{
		{"supported", []Harness{{ID: "pi", InstalledVersion: version, Available: true, Compatible: true}}, managedChatPlatform() && sessionAnalysisProbeRecorded("pi", version)},
		{"unprobed version", []Harness{{ID: "pi", InstalledVersion: "unprobed", Available: true, Compatible: true}}, false},
		{"incompatible", []Harness{{ID: "pi", InstalledVersion: version, Available: true}}, false},
		{"unavailable", []Harness{{ID: "pi", InstalledVersion: version, Compatible: true}}, false},
		{"missing", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, execution, _ := analysisFixture(t)
			execution.State, execution.TurnID = "idle", ""
			execution.Applied.Harness = "pi"
			execution.Desired = execution.Applied
			a.mu.Lock()
			a.harnesses = tc.profiles
			delete(a.runs, execution.SessionID)
			err := a.writeSQLLocked(a.ctx, func(st *sqliteSessionTx) error {
				return st.putRunnerExecution(execution)
			})
			if err != nil {
				a.mu.Unlock()
				t.Fatal(err)
			}
			// Match runner creation/recovery: schedule with app.mu already held.
			// No retained input exists, so even a supported profile starts no provider.
			returned := make(chan error, 1)
			go func() { returned <- a.runner.scheduleLocked(execution.ID) }()
			select {
			case err = <-returned:
				a.mu.Unlock()
			case <-time.After(time.Second):
				// Release the simulated caller lock so the old regression can unwind
				// and fixture cleanup does not hang behind its leaked scheduler.
				a.mu.Unlock()
				select {
				case <-returned:
				case <-time.After(2 * time.Second):
					t.Fatal("scheduler remained blocked after releasing the caller mutex")
				}
				t.Fatal("scheduler reacquired its caller's application mutex")
			}
			if (err == nil) != tc.wantAccept {
				t.Fatalf("scheduler compatibility result: %v; want accepted=%t", err, tc.wantAccept)
			}
			if err != nil && !strings.Contains(err.Error(), "unavailable") {
				t.Fatalf("expected an actionable compatibility rejection, got %v", err)
			}
			// Capture validation owns its lock instead; both paths keep one policy.
			if err := a.checkSessionAnalysisAdapter("pi"); (err == nil) != tc.wantAccept {
				t.Fatalf("unlocked validation disagrees: %v", err)
			}
			current, err := a.store.readRunnerExecution(a.ctx, execution.ID)
			if err != nil || current.State != "idle" || current.TurnID != "" || a.runs[execution.SessionID] != nil {
				t.Fatalf("compatibility-only scheduling unexpectedly started work: %+v, %v", current, err)
			}
		})
	}
}
