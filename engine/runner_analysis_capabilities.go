package main

import "runtime"

// Records are added only after the native no-inference catalog and dispatch
// fixture passes for that exact adapter/platform/version. This is independent
// from ordinary managed execution compatibility.
func sessionAnalysisProbeRecorded(harness, version string) bool {
	if runtime.GOARCH != "amd64" {
		return false
	}
	switch runtime.GOOS {
	case "windows":
		return harness == "pi" && version == "0.85.1" || harness == "opencode" && version == "1.18.35" || harness == "codex" && version == "0.153.4"
	case "linux":
		// December 1: actual Linux parent/helper catalog and dispatch probes.
		return harness == "pi" && version == "1.5.2" || harness == "codex" && version == "0.169.0"
	default:
		return false
	}
}

func (a *app) checkSessionAnalysisAdapter(harness string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.checkSessionAnalysisAdapterLocked(harness)
}

// Caller holds a.mu, including scheduler paths that already own application state.
func (a *app) checkSessionAnalysisAdapterLocked(harness string) error {
	for _, profile := range a.harnesses {
		if profile.ID != harness {
			continue
		}
		if profile.Available && profile.Compatible && managedChatPlatform() && sessionAnalysisProbeRecorded(harness, profile.InstalledVersion) {
			return nil
		}
		return controlError(409, "Session analysis is unavailable for "+harness+" "+profile.InstalledVersion+" on "+runtime.GOOS+": the restricted native tool surface has no recorded passing probe for this profile.")
	}
	return controlError(409, "The selected analysis harness is unavailable.")
}
