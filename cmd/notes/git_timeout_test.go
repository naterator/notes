package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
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
	gitName := "git"
	gitBody := []byte("#!/bin/sh\nexec sleep 5\n")
	if runtime.GOOS == "windows" {
		// Windows does not execute .cmd files directly through CreateProcess.
		// Copy this test binary instead; TestMain dispatches the guarded
		// git.exe invocation into a five-second sleeper.
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		gitName = "git.exe"
		gitBody, err = os.ReadFile(exe)
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("NOTES_TEST_FAKE_GIT", "1")
	}
	if err := os.WriteFile(filepath.Join(base, gitName), gitBody, 0700); err != nil {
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
