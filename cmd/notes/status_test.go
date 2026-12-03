package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/naterator/notes/internal/syncgit"
)

func TestSyncStatusRendersBlockersInHumanAndJSONModes(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	initTestRepo(t, args)
	if err := os.WriteFile(filepath.Join(repo, "pending.md"), []byte("# pending\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "attachment.bin"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	jsonOutput, err := run(t, "", append(args, "sync", "status", "--json")...)
	if err != nil {
		t.Fatal(err)
	}
	var status syncgit.Status
	if err := json.Unmarshal([]byte(jsonOutput), &status); err != nil {
		t.Fatalf("invalid status JSON %q: %v", jsonOutput, err)
	}
	if status.Branch != "main" || len(status.Dirty) != 1 || status.Dirty[0] != "pending.md" {
		t.Fatalf("status JSON omitted local facts: %+v", status)
	}
	foundOrigin, foundAttachment := false, false
	for _, blocker := range status.Blockers {
		foundOrigin = foundOrigin || blocker.Code == "origin_missing"
		foundAttachment = foundAttachment || blocker.Code == "untracked_file"
	}
	if !foundOrigin || !foundAttachment {
		t.Fatalf("status JSON omitted blockers: %+v", status.Blockers)
	}
	human, err := run(t, "", append(args, "sync", "status")...)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"branch: main", "ahead: unknown", "blocker: origin_missing", "blocker: untracked_file"} {
		if !strings.Contains(human, want) {
			t.Fatalf("human status omitted %q: %q", want, human)
		}
	}
}
