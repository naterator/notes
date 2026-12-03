package syncgit

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/naterator/notes/pkg/notebook"
)

func TestSyncMovesUnstagedNoteAndPreservesRemoteState(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "notes")

	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "old", Path: "old.md"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(c.Store.Repo, "old.md"), filepath.Join(c.Store.Repo, "new.md")); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(context.Background(), "", false); err != nil {
		t.Fatalf("syncing an unstaged move: %v", err)
	}

	if _, err := os.Stat(filepath.Join(c.Store.Repo, "old.md")); !os.IsNotExist(err) {
		t.Fatalf("old path still exists after move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(c.Store.Repo, "new.md")); err != nil {
		t.Fatalf("new path missing after move: %v", err)
	}
	if err := exec.Command("git", "--git-dir", remote, "cat-file", "-e", "main:old.md").Run(); err == nil {
		t.Fatal("remote retained the old note path")
	}
	if err := exec.Command("git", "--git-dir", remote, "cat-file", "-e", "main:new.md").Run(); err != nil {
		t.Fatalf("remote is missing the new note path: %v", err)
	}
	if got := git(t, "-C", c.Store.Repo, "status", "--porcelain=v1"); got != "" {
		t.Fatalf("move left the worktree dirty: %q", got)
	}
}

func TestStatusReportsBothEndpointsForStagedRename(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "notes")

	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "old", Path: "old.md"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(c.Store.Repo, "old.md"), filepath.Join(c.Store.Repo, "new.md")); err != nil {
		t.Fatal(err)
	}
	git(t, "-C", c.Store.Repo, "add", "-A")

	status, err := c.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !hasBlocker(status, "rename_or_copy") {
		t.Fatalf("staged rename blocker missing: %+v", status.Blockers)
	}
	for _, want := range []string{"old.md", "new.md"} {
		found := false
		for _, path := range status.Dirty {
			if path == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("status omitted staged rename endpoint %q: %+v", want, status.Dirty)
		}
	}
	if err := c.Sync(context.Background(), "", false); err == nil || !strings.Contains(err.Error(), "staged changes") {
		t.Fatalf("staged rename was not blocked by sync: %v", err)
	}
}
