package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestManagedHarnessVersions(t *testing.T) {
	for _, tc := range []struct {
		id, version string
		want        bool
	}{
		{"pi", "0.85.1", true}, {"codex", "0.153.4", true},
		{"pi", "1.5.2", runtime.GOOS == "linux"}, {"codex", "0.169.0", runtime.GOOS == "linux"},
		{"pi", "1.5.3", false}, {"codex", "0.170.0", false},
		{"opencode", "1.18.35", true}, {"opencode", "1.18.36", false},
		{"pi", "", false}, {"unknown", "0.85.1", false},
	} {
		if got := managedHarnessVersion(tc.id, tc.version); got != tc.want {
			t.Errorf("%s %s: supported=%t, want %t", tc.id, tc.version, got, tc.want)
		}
	}
}

func TestPiLibraryVersionGate(t *testing.T) {
	if !managedChatPlatform() {
		t.Skip("managed execution platform unavailable")
	}
	dir := t.TempDir()
	cli := filepath.Join(dir, "dist", "cli.js")
	for _, version := range []string{"0.85.1", "1.5.2", "1.5.3"} {
		if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"version":"`+version+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
		err := validatePiLibraryBinary(binary{args: []string{cli}})
		if (err == nil) != managedHarnessVersion("pi", version) {
			t.Fatalf("version %s: %v", version, err)
		}
	}
}
