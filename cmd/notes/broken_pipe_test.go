package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestCLIHelperProcess runs the real main function in a child test process.
// The parent points stdout at a pipe whose read end is already closed so the
// process observes a genuinely broken output pipe, not a synthetic writer.
func TestCLIHelperProcess(t *testing.T) {
	if os.Getenv("NOTES_TEST_HELPER_PROCESS") != "1" {
		return
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("NOTES_TEST_HELPER_ARGS")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Args = append([]string{"notes"}, args...)
	main()
	os.Exit(0)
}

func runWithClosedStdout(t *testing.T, args ...string) (string, int) {
	t.Helper()
	payload, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	readEnd, writeEnd, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := readEnd.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestCLIHelperProcess$")
	cmd.Env = append(os.Environ(),
		"NOTES_TEST_HELPER_PROCESS=1",
		"NOTES_TEST_HELPER_ARGS="+string(payload),
	)
	cmd.Stdin = strings.NewReader("")
	cmd.Stdout = writeEnd
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		writeEnd.Close()
		t.Fatal(err)
	}
	writeEnd.Close()
	waitErr := cmd.Wait()
	code := 0
	if waitErr != nil {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			t.Fatalf("helper wait: %v", waitErr)
		}
		code = exitErr.ExitCode()
	}
	stderr := errOut.String()
	if strings.Contains(stderr, "GOCOVERDIR") {
		t.Fatalf("helper process emitted a GOCOVERDIR warning: %q", stderr)
	}
	return stderr, code
}

func isolatedGitCLI(t *testing.T) (configPath, repo string) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath = filepath.Join(base, "config.toml")
	repo = filepath.Join(base, "repo")
	initTestRepo(t, []string{"--config", configPath, "--repo", repo})
	for _, kv := range [][]string{
		{"user.name", "Notes Test"},
		{"user.email", "notes@example.invalid"},
		{"commit.gpgsign", "false"},
	} {
		if out, err := exec.Command("git", "-C", repo, "config", kv[0], kv[1]).CombinedOutput(); err != nil {
			t.Fatalf("git config %v: %v: %s", kv, err, out)
		}
	}
	return configPath, repo
}

func gitCLI(t *testing.T, repo string, args ...string) string {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", repo}, args...)...)
	out, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func assertCommittedOnce(t *testing.T, repo string, wantPaths ...string) {
	t.Helper()
	if status := gitCLI(t, repo, "status", "--porcelain"); status != "" {
		t.Fatalf("worktree is not clean after automatic sync: %q", status)
	}
	if count := gitCLI(t, repo, "rev-list", "--count", "HEAD"); count != "1" {
		t.Fatalf("commit count = %s, want 1", count)
	}
	tree := strings.Split(gitCLI(t, repo, "ls-tree", "-r", "--name-only", "-z", "HEAD"), "\x00")
	for _, want := range wantPaths {
		found := false
		for _, path := range tree {
			if path == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("automatic sync commit %v does not contain %q", tree, want)
		}
	}
}

func TestWritesStillSyncWhenStdoutPipeReaderIsGone(t *testing.T) {
	t.Run("new", func(t *testing.T) {
		configPath, repo := isolatedGitCLI(t)
		stderr, code := runWithClosedStdout(t, "--config", configPath, "--repo", repo, "new", "Pipe Note", "--path", "pipe.md")
		if code != 0 || stderr != "" {
			t.Fatalf("new with closed stdout: exit %d, stderr %q", code, stderr)
		}
		if _, err := os.Stat(filepath.Join(repo, "pipe.md")); err != nil {
			t.Fatalf("new did not save note: %v", err)
		}
		assertCommittedOnce(t, repo, "pipe.md")
	})

	t.Run("move", func(t *testing.T) {
		configPath, repo := isolatedGitCLI(t)
		if err := os.WriteFile(filepath.Join(repo, "source.md"), []byte("# Source\n"), 0600); err != nil {
			t.Fatal(err)
		}
		stderr, code := runWithClosedStdout(t, "--config", configPath, "--repo", repo, "move", "source.md", "moved.md")
		if code != 0 || stderr != "" {
			t.Fatalf("move with closed stdout: exit %d, stderr %q", code, stderr)
		}
		if _, err := os.Stat(filepath.Join(repo, "source.md")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("move left source: %v", err)
		}
		if _, err := os.Stat(filepath.Join(repo, "moved.md")); err != nil {
			t.Fatalf("move did not save destination: %v", err)
		}
		assertCommittedOnce(t, repo, "moved.md")
	})

	t.Run("journal add", func(t *testing.T) {
		configPath, repo := isolatedGitCLI(t)
		stderr, code := runWithClosedStdout(t, "--config", configPath, "--repo", repo, "journal", "add", "entry from closed pipe")
		if code != 0 || stderr != "" {
			t.Fatalf("journal add with closed stdout: exit %d, stderr %q", code, stderr)
		}
		journal := gitCLI(t, repo, "ls-tree", "-r", "--name-only", "HEAD")
		if !strings.HasSuffix(journal, ".md") || strings.Contains(journal, "\n") {
			t.Fatalf("journal commit paths = %q", journal)
		}
		body, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(journal)))
		if err != nil || !strings.Contains(string(body), "entry from closed pipe") {
			t.Fatalf("journal entry = %q, %v", body, err)
		}
		assertCommittedOnce(t, repo, journal)
	})

	t.Run("journal create", func(t *testing.T) {
		configPath, repo := isolatedGitCLI(t)
		stderr, code := runWithClosedStdout(t, "--config", configPath, "--repo", repo, "journal", "--date", "2026-12-20")
		if code != 0 || stderr != "" {
			t.Fatalf("journal with closed stdout: exit %d, stderr %q", code, stderr)
		}
		journal := gitCLI(t, repo, "ls-tree", "-r", "--name-only", "HEAD")
		if !strings.HasSuffix(journal, ".md") || strings.Contains(journal, "\n") {
			t.Fatalf("journal commit paths = %q", journal)
		}
		assertCommittedOnce(t, repo, journal)
	})
}

func TestClosedReadOnlyPipelineExitsQuietly(t *testing.T) {
	base := t.TempDir()
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "loose.md"), []byte("# Loose\n\nBody\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, command := range [][]string{{"list", "--relative"}, {"show", "loose.md"}} {
		stderr, code := runWithClosedStdout(t, append([]string{"--config", configPath, "--repo", repo}, command...)...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v with closed stdout: exit %d, stderr %q", command, code, stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(repo, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("read-only closed pipeline touched Git: %v", err)
	}
}

func TestSavedWriteSyncFailureStillExits3WithClosedStdout(t *testing.T) {
	configPath, repo := isolatedGitCLI(t)
	if out, err := exec.Command("git", "-C", repo, "config", "user.name", "").CombinedOutput(); err != nil {
		t.Fatalf("clear user.name: %v: %s", err, out)
	}
	stderr, code := runWithClosedStdout(t, "--config", configPath, "--repo", repo, "new", "Saved", "--path", "saved.md")
	if code != 3 {
		t.Fatalf("new with failed sync: exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stderr, "note saved locally, but sync failed") || !strings.Contains(stderr, "user.name") {
		t.Fatalf("sync failure stderr = %q", stderr)
	}
	if _, err := os.Stat(filepath.Join(repo, "saved.md")); err != nil {
		t.Fatalf("saved note was lost: %v", err)
	}
	if err := exec.Command("git", "-C", repo, "rev-parse", "--verify", "HEAD").Run(); err == nil {
		t.Fatal("failed sync unexpectedly created a commit")
	}

	// A journal write that saves but cannot sync takes the same exit path.
	stderr, code = runWithClosedStdout(t, "--config", configPath, "--repo", repo, "journal", "add", "still saved")
	if code != 3 {
		t.Fatalf("journal add with failed sync: exit %d, stderr %q", code, stderr)
	}
	if !strings.Contains(stderr, "note saved locally, but sync failed") {
		t.Fatalf("journal sync failure stderr = %q", stderr)
	}
}
