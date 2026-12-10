package main

import (
	"runtime"
	"testing"
)

func TestSessionAnalysisProbeRecorded(t *testing.T) {
	for _, tc := range []struct {
		harness, version, platform string
	}{
		{"pi", "0.85.1", "windows"},
		{"opencode", "1.18.35", "windows"},
		{"codex", "0.153.4", "windows"},
		{"pi", "1.5.2", "linux"},
		{"codex", "0.169.0", "linux"},
		{"pi", "1.5.3", ""},
		{"codex", "0.170.0", ""},
		{"opencode", "1.18.36", ""},
		{"unknown", "1.5.2", ""},
	} {
		want := runtime.GOARCH == "amd64" && tc.platform != "" && runtime.GOOS == tc.platform
		if got := sessionAnalysisProbeRecorded(tc.harness, tc.version); got != want {
			t.Errorf("%s %s on %s: got %t, want %t", tc.harness, tc.version, runtime.GOOS, got, want)
		}
	}
}
