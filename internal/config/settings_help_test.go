package config

import (
	"strings"
	"testing"
)

func TestAutoSyncTimingHintCoversOpenSettingsAndInFlightWork(t *testing.T) {
	found := false
	for _, setting := range Settings() {
		if setting.Key != "git.auto_sync" {
			continue
		}
		found = true
		timing := strings.ToLower(setting.Timing)
		if strings.Contains(timing, "after closing settings") {
			t.Fatalf("git.auto_sync timing still waits for Settings to close: %q", setting.Timing)
		}
		if strings.Contains(setting.Timing, ";") {
			t.Fatalf("git.auto_sync timing should read as sentences without a semicolon: %q", setting.Timing)
		}
		for _, want := range []string{"settings open", "turning it off", "current sync", "finish"} {
			if !strings.Contains(timing, want) {
				t.Fatalf("git.auto_sync timing %q does not explain %q", setting.Timing, want)
			}
		}
	}
	if !found {
		t.Fatal("git.auto_sync is missing from Settings()")
	}
}
