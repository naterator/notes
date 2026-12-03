package syncgit

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/naterator/notes/pkg/notebook"
)

func hasBlocker(status Status, code string) bool {
	for _, blocker := range status.Blockers {
		if blocker.Code == code {
			return true
		}
	}
	return false
}

func TestStatusReportsLocalFactsWhenSyncIsBlocked(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "notes")
	git(t, "-C", c.Store.Repo, "remote", "remove", "origin")
	if err := os.WriteFile(filepath.Join(c.Store.Repo, "pending.md"), []byte("# pending\n"), 0600); err != nil {
		t.Fatal(err)
	}
	status, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if status.Branch != "main" || len(status.Dirty) != 1 || status.Dirty[0] != "pending.md" {
		t.Fatalf("status hid local facts: %+v", status)
	}
	if status.AheadKnown || status.BehindKnown {
		t.Fatalf("tracking counts were reported as known without origin: %+v", status)
	}
	if !hasBlocker(status, "origin_missing") {
		t.Fatalf("missing-origin blocker absent: %+v", status.Blockers)
	}

	if err := os.WriteFile(filepath.Join(c.Store.Repo, "attachment.bin"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	git(t, "-C", c.Store.Repo, "add", "pending.md")
	git(t, "-C", c.Store.Repo, "config", "--unset", "user.name")
	git(t, "-C", c.Store.Repo, "config", "--unset", "user.email")
	status, err = c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"staged_changes", "non_note_change", "untracked_file", "missing_user_name", "missing_user_email", "origin_missing"} {
		if !hasBlocker(status, code) {
			t.Fatalf("blocker %q absent from %+v", code, status.Blockers)
		}
	}
	encoded, err := json.Marshal(status)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"blockers"`) || !strings.Contains(string(encoded), `"origin_missing"`) {
		t.Fatalf("JSON status omitted structured blockers: %s", encoded)
	}
}

func TestStatusPropagatesPerCommandDeadline(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	client := clone(t, base, remote, "notes")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := filepath.Join(bin, "git")
	if err := os.WriteFile(shim, []byte("#!/bin/sh\nrepo=$2\nshift 2\nif [ \"$1\" = symbolic-ref ]; then sleep 2; fi\nexec \"$NOTES_REAL_GIT\" -C \"$repo\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NOTES_REAL_GIT", realGit)
	client.Timeout = 50 * time.Millisecond
	_, err = client.Status(context.Background())
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("status deadline was misclassified: %v", err)
	}
}

func TestSyncReceiptsUseCanonicalRepositoryIdentity(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remoteA := filepath.Join(base, "remote-a.git")
	remoteB := filepath.Join(base, "remote-b.git")
	git(t, "init", "--bare", "-b", "main", remoteA)
	git(t, "init", "--bare", "-b", "main", remoteB)
	a := clone(t, base, remoteA, "a")
	b := clone(t, base, remoteB, "b")
	state := filepath.Join(base, "shared-state")
	a.Store.StateDir = state
	b.Store.StateDir = state
	if _, err := a.Store.Create(t.Context(), notebook.NewOptions{Title: "A", Path: "a.md"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	aStatus, err := a.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !aStatus.ReceiptKnown || aStatus.LastCommit == "" {
		t.Fatalf("canonical receipt was not visible: %+v", aStatus)
	}
	bStatus, err := b.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if bStatus.ReceiptKnown || bStatus.LastCommit != "" || bStatus.LastSync != "" {
		t.Fatalf("independent repository inherited receipt: %+v", bStatus)
	}
	legacy := filepath.Join(state, "last-sync")
	if err := os.WriteFile(legacy, []byte("2099-01-01T00:00:00Z\nlegacy-commit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	bStatus, err = b.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if bStatus.ReceiptKnown || bStatus.LastCommit != "" {
		t.Fatalf("legacy unscoped receipt was treated as owned: %+v", bStatus)
	}
	alias := filepath.Join(base, "a-alias")
	if err := os.Symlink(a.Store.Repo, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	aliasClient := Client{Store: notebook.New(alias, state), Timeout: a.Timeout}
	aliasStatus, err := aliasClient.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !aliasStatus.ReceiptKnown || aliasStatus.LastCommit != aStatus.LastCommit {
		t.Fatalf("repository alias did not share canonical receipt: %+v vs %+v", aliasStatus, aStatus)
	}
	files, err := filepath.Glob(filepath.Join(state, "*.tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("atomic receipt left temporary files: %v", files)
	}
}

func TestSyncCommitOnlyPreservesIndependentIndexChange(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "notes")
	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "note", Path: "note.md"}); err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	shim := filepath.Join(shimDir, "git")
	if err := os.WriteFile(shim, []byte("#!/bin/sh\nrepo=$2\nshift 2\nif [ \"$1\" = commit ] && [ -f \"$NOTES_STAGE_RACE\" ]; then\n  printf 'keep staged' > \"$repo/unrelated.txt\"\n  env -u GIT_INDEX_FILE \"$NOTES_REAL_GIT\" -C \"$repo\" add unrelated.txt\n  rm -f \"$NOTES_STAGE_RACE\"\nfi\nexec \"$NOTES_REAL_GIT\" -C \"$repo\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	flag := filepath.Join(base, "stage-race")
	if err := os.WriteFile(flag, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NOTES_REAL_GIT", realGit)
	t.Setenv("NOTES_STAGE_RACE", flag)
	err = c.Sync(context.Background(), "", false)
	if err == nil || !strings.Contains(err.Error(), "Git index changed during sync") {
		t.Fatalf("independent index change was not preserved: %v", err)
	}
	status, err := exec.Command(realGit, "-C", c.Store.Repo, "status", "--porcelain=v1").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(status), "A  unrelated.txt") {
		t.Fatalf("unrelated staged work was lost: %q", status)
	}
	if _, err := exec.Command(realGit, "-C", c.Store.Repo, "rev-parse", "--verify", "HEAD").CombinedOutput(); err != nil {
		t.Fatalf("intended note was not committed: %v", err)
	}
	if _, err := exec.Command(realGit, "--git-dir", remote, "cat-file", "-e", "main:note.md").CombinedOutput(); err == nil {
		t.Fatal("unrelated index race pushed the local note")
	}
	if err := exec.Command(realGit, "-C", c.Store.Repo, "reset").Run(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(c.Store.Repo, "unrelated.txt")); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(context.Background(), "", false); err != nil {
		t.Fatalf("retry after independent index change: %v", err)
	}
	if _, err := exec.Command(realGit, "--git-dir", remote, "cat-file", "-e", "main:note.md").CombinedOutput(); err != nil {
		t.Fatalf("retry did not push intended note: %v", err)
	}
}

func TestSyncLeavesSameNoteEditPendingAcrossCommit(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "notes")
	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "note", Path: "note.md"}); err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	shim := filepath.Join(shimDir, "git")
	if err := os.WriteFile(shim, []byte("#!/bin/sh\nrepo=$2\nshift 2\nif [ \"$1\" = commit ] && [ -f \"$NOTES_EDIT_RACE\" ]; then\n  printf '# changed during commit\\n' > \"$repo/note.md\"\n  rm -f \"$NOTES_EDIT_RACE\"\nfi\nexec \"$NOTES_REAL_GIT\" -C \"$repo\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	flag := filepath.Join(base, "edit-race")
	if err := os.WriteFile(flag, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NOTES_REAL_GIT", realGit)
	t.Setenv("NOTES_EDIT_RACE", flag)
	err = c.Sync(context.Background(), "", false)
	if err == nil || !strings.Contains(err.Error(), "note files changed during sync") {
		t.Fatalf("same-note edit was not left pending: %v", err)
	}
	if got := git(t, "-C", c.Store.Repo, "show", "HEAD:note.md"); !strings.Contains(got, "# note") {
		t.Fatalf("staged snapshot did not remain the committed version: %q", got)
	}
	if got, readErr := os.ReadFile(filepath.Join(c.Store.Repo, "note.md")); readErr != nil || string(got) != "# changed during commit\n" {
		t.Fatalf("same-note edit was lost: %q (%v)", got, readErr)
	}
	if _, err := exec.Command(realGit, "--git-dir", remote, "cat-file", "-e", "main:note.md").CombinedOutput(); err == nil {
		t.Fatal("same-note edit race pushed before review")
	}
	if err := c.Sync(context.Background(), "", false); err != nil {
		t.Fatalf("retry after same-note edit: %v", err)
	}
	if got := git(t, "--git-dir", remote, "show", "main:note.md"); got != "# changed during commit" {
		t.Fatalf("retry did not publish edited note: %q", got)
	}
}
