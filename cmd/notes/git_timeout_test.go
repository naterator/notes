package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGitSetupAndManualSyncUseConfiguredTimeout(t *testing.T) {
	base := t.TempDir()
	cfg := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("[git]\ntimeout = \"50ms\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "git"), []byte("#!/bin/sh\nexec sleep 5\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", base+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	for _, command := range []string{"init", "sync"} {
		if command == "sync" {
			if err := os.Mkdir(filepath.Join(repo, ".git"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		started := time.Now()
		_, err := run(t, "", "--config", cfg, "--repo", repo, command)
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 2*time.Second {
			t.Fatalf("%s took %s, error %v", command, time.Since(started), err)
		}
	}
}
