package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/naterator/notes/internal/config"
	notebook "github.com/naterator/notes/pkg/notebook"
)

func runCLI(t *testing.T, in string, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	app := New(strings.NewReader(in), &out, &errOut)
	err := app.Execute(context.Background(), args)
	return out.String(), errOut.String(), err
}

func recoveryBundles(t *testing.T, stateHome string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(stateHome, "notes", "recovery"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "delete-") {
			names = append(names, entry.Name())
		}
	}
	return names
}

func TestCLIDeleteWritesVerifiedRecoveryAndReportsPath(t *testing.T) {
	base := t.TempDir()
	stateHome := filepath.Join(base, "state")
	t.Setenv("XDG_STATE_HOME", stateHome)
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, args)
	original := []byte("# Exact\r\n\r\nTabs\tand unicode ☃\r\nno final newline")
	notePath := filepath.Join(repo, "exact.md")
	if err := os.WriteFile(notePath, original, 0600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, err := runCLI(t, "", append(append([]string{}, args...), "delete", "exact.md", "--yes")...)
	if err != nil {
		t.Fatalf("delete failed: %v", err)
	}
	if stdout != "" {
		t.Fatalf("delete wrote to stdout: %q", stdout)
	}
	if _, err := os.Stat(notePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("deleted note still exists: %v", err)
	}
	prefix := "Recovery folder: "
	if !strings.HasPrefix(stderr, prefix) || !strings.HasSuffix(stderr, "\n") {
		t.Fatalf("delete recovery path format = %q", stderr)
	}
	recoveryDir := strings.TrimSuffix(strings.TrimPrefix(stderr, prefix), "\n")
	if stderr != prefix+recoveryDir+"\n" || recoveryDir == "" {
		t.Fatalf("delete recovery path = %q", stderr)
	}
	evalRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	evalRecovery, err := filepath.EvalSymlinks(recoveryDir)
	if err != nil {
		t.Fatal(err)
	}
	if rel, err := filepath.Rel(evalRepo, evalRecovery); err != nil || rel == "." || !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("recovery folder is inside notebook: %q, %v", rel, err)
	}

	bundle, err := notebook.LoadRecoveryBundle(recoveryDir)
	if err != nil {
		t.Fatalf("CLI recovery folder is not a valid bundle: %v", err)
	}
	if bundle.Operation != "delete" || len(bundle.Entries) != 1 || bundle.Entries[0].ID != "exact.md" || !bundle.Entries[0].Deleted || bundle.Entries[0].Restored {
		t.Fatalf("CLI recovery bundle = %#v", bundle)
	}
	copied, err := os.ReadFile(bundle.EntryPath("exact.md"))
	if err != nil || !bytes.Equal(copied, original) {
		t.Fatalf("recovery bytes = %q, %v; want %q", copied, err, original)
	}

	store := notebook.New(repo, config.DefaultStateDir())
	occupant := []byte("# occupant\n")
	if err := os.WriteFile(notePath, occupant, 0600); err != nil {
		t.Fatal(err)
	}
	occupied := store.RestoreRecovery(context.Background(), bundle)
	if len(occupied.Items) != 1 || occupied.Items[0].Status != notebook.BatchFailed || !errors.Is(occupied.Items[0].Err, notebook.ErrRecoveryDestinationOccupied) {
		t.Fatalf("occupied restore = %#v", occupied.Items)
	}
	if got, err := os.ReadFile(notePath); err != nil || !bytes.Equal(got, occupant) {
		t.Fatalf("occupied restore changed original path: %q, %v", got, err)
	}
	restored, err := store.RestoreRecoveryEntry(context.Background(), bundle, "exact.md", "exact-restored.md")
	if err != nil || restored.ID != "exact-restored.md" {
		t.Fatalf("alternate restore = %#v, %v", restored, err)
	}
	if got, err := os.ReadFile(filepath.Join(repo, "exact-restored.md")); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("alternate restored bytes = %q, %v; want %q", got, err, original)
	}
}

func TestCLIDeleteRequiresConfirmationBeforeRecovery(t *testing.T) {
	base := t.TempDir()
	stateHome := filepath.Join(base, "state")
	t.Setenv("XDG_STATE_HOME", stateHome)
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, args)
	original := []byte("# Keep\n\nexact\n")
	notePath := filepath.Join(repo, "keep.md")
	if err := os.WriteFile(notePath, original, 0600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := runCLI(t, "y\n", append(append([]string{}, args...), "delete", "keep.md")...)
	if ExitCode(err) != 2 || stdout != "" || stderr != "" {
		t.Fatalf("unconfirmed delete: exit %d, stdout %q, stderr %q, error %v", ExitCode(err), stdout, stderr, err)
	}
	if got, readErr := os.ReadFile(notePath); readErr != nil || !bytes.Equal(got, original) {
		t.Fatalf("unconfirmed delete changed note: %q, %v", got, readErr)
	}
	if bundles := recoveryBundles(t, stateHome); len(bundles) != 0 {
		t.Fatalf("unconfirmed delete created recovery bundles: %v", bundles)
	}
}

func TestCLIDeleteRetainsRecoveryBundles(t *testing.T) {
	// The recovery path is reported on stderr without adding anything to
	// stdout, and repeated deletions keep earlier bundles for manual retention.
	base := t.TempDir()
	stateHome := filepath.Join(base, "state")
	t.Setenv("XDG_STATE_HOME", stateHome)
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, args)
	for _, id := range []string{"one.md", "two.md"} {
		if err := os.WriteFile(filepath.Join(repo, id), []byte("# "+id+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, err := runCLI(t, "", append(append([]string{}, args...), "delete", id, "--yes")...)
		if err != nil || stdout != "" || !strings.HasPrefix(stderr, "Recovery folder: ") {
			t.Fatalf("delete %s: stdout %q, stderr %q, error %v", id, stdout, stderr, err)
		}
	}
	if bundles := recoveryBundles(t, stateHome); len(bundles) != 2 {
		t.Fatalf("expected both recovery bundles retained, got %v", bundles)
	}
}

func TestCLIDeleteBackupFailureLeavesOriginalIntact(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, args)
	original := []byte("# Keep\r\n\r\nunchanged")
	notePath := filepath.Join(repo, "keep.md")
	if err := os.WriteFile(notePath, original, 0600); err != nil {
		t.Fatal(err)
	}
	// Put the state directory inside the notebook so recovery preparation
	// refuses to write there and the delete must stop before unlinking.
	insideState := filepath.Join(repo, "state")
	t.Setenv("XDG_STATE_HOME", insideState)
	stdout, stderr, err := runCLI(t, "", append(append([]string{}, args...), "delete", "keep.md", "--yes")...)
	if ExitCode(err) != 1 || stdout != "" || stderr != "" {
		t.Fatalf("failed backup: exit %d, stdout %q, stderr %q, error %v", ExitCode(err), stdout, stderr, err)
	}
	if !strings.Contains(err.Error(), "outside the notebook") {
		t.Fatalf("failed backup error = %v", err)
	}
	if got, readErr := os.ReadFile(notePath); readErr != nil || !bytes.Equal(got, original) {
		t.Fatalf("failed backup changed original: %q, %v", got, readErr)
	}
	if bundles := recoveryBundles(t, insideState); len(bundles) != 0 {
		t.Fatalf("failed backup left bundles: %v", bundles)
	}
}

func TestCLIDeleteCancellationAndChangedRevisionLeaveOriginalIntact(t *testing.T) {
	base := t.TempDir()
	stateHome := filepath.Join(base, "state")
	t.Setenv("XDG_STATE_HOME", stateHome)
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, args)
	store := notebook.New(repo, config.DefaultStateDir())
	original := []byte("# Keep\n\noriginal bytes")
	notePath := filepath.Join(repo, "keep.md")
	if err := os.WriteFile(notePath, original, 0600); err != nil {
		t.Fatal(err)
	}
	note, err := store.Read(context.Background(), "keep.md")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout, stderr bytes.Buffer
	app := New(strings.NewReader(""), &stdout, &stderr)
	if err := app.deleteCapturedNote(ctx, store, note); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled delete = %v, want context.Canceled", err)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("canceled delete output: stdout %q, stderr %q", stdout.String(), stderr.String())
	}
	if got, readErr := os.ReadFile(notePath); readErr != nil || !bytes.Equal(got, original) {
		t.Fatalf("canceled delete changed original: %q, %v", got, readErr)
	}
	if bundles := recoveryBundles(t, stateHome); len(bundles) != 0 {
		t.Fatalf("canceled delete created recovery bundles: %v", bundles)
	}

	changed := []byte("# Changed after read\n\nnew bytes")
	if err := os.WriteFile(notePath, changed, 0600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	if err := app.deleteCapturedNote(context.Background(), store, note); !errors.Is(err, notebook.ErrChanged) {
		t.Fatalf("changed revision delete = %v, want ErrChanged", err)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Fatalf("changed revision delete output: stdout %q, stderr %q", stdout.String(), stderr.String())
	}
	if got, readErr := os.ReadFile(notePath); readErr != nil || !bytes.Equal(got, changed) {
		t.Fatalf("changed revision delete altered note: %q, %v", got, readErr)
	}
	if bundles := recoveryBundles(t, stateHome); len(bundles) != 0 {
		t.Fatalf("changed revision delete created recovery bundles: %v", bundles)
	}
}
