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

func TestSyncPinsPushRevisionWhenSameBranchCommitArrivesAfterMerge(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	a := clone(t, base, remote, "client")
	if _, err := a.Store.Create(t.Context(), notebook.NewOptions{Title: "base", Path: "base.md"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	b := clone(t, base, remote, "remote-writer")
	if _, err := b.Store.Create(t.Context(), notebook.NewOptions{Title: "remote", Path: "remote.md"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Sync(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.Create(t.Context(), notebook.NewOptions{Title: "local", Path: "local.md"}); err != nil {
		t.Fatal(err)
	}

	shimDir := t.TempDir()
	shim := filepath.Join(shimDir, "git")
	if err := os.WriteFile(shim, []byte("#!/bin/sh\nrepo=$2\nif [ \"$3\" = push ] && [ -f \"$NOTES_PUSH_RACE\" ]; then\n  printf '# late\\n' > \"$repo/late.md\"\n  env -u GIT_INDEX_FILE \"$NOTES_REAL_GIT\" -C \"$repo\" add late.md\n  env -u GIT_INDEX_FILE \"$NOTES_REAL_GIT\" -C \"$repo\" commit -m late\n  rm -f \"$NOTES_PUSH_RACE\"\nfi\nshift 2\nexec \"$NOTES_REAL_GIT\" -C \"$repo\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(base, "push-race")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NOTES_REAL_GIT", realGit)
	t.Setenv("NOTES_PUSH_RACE", marker)
	err = a.Sync(context.Background(), "", false)
	if err == nil || !strings.Contains(err.Error(), "branch or HEAD changed") {
		t.Fatalf("same-branch commit during push was not detected: %v", err)
	}
	remoteHead := git(t, "--git-dir", remote, "rev-parse", "main")
	localHead := git(t, "-C", a.Store.Repo, "rev-parse", "HEAD")
	if remoteHead == localHead {
		t.Fatal("external same-branch commit was included in the pinned push")
	}
	status, err := a.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !status.ReceiptKnown || status.LastCommit != remoteHead {
		t.Fatalf("receipt did not identify exact pushed revision: %+v, remote=%s", status, remoteHead)
	}
	if _, err := exec.Command(realGit, "--git-dir", remote, "cat-file", "-e", "main:late.md").CombinedOutput(); err == nil {
		t.Fatal("external commit unexpectedly reached the remote")
	}
	if err := a.Sync(context.Background(), "", false); err != nil {
		t.Fatalf("retry after same-branch commit: %v", err)
	}
	if got := git(t, "--git-dir", remote, "show", "main:late.md"); got != "# late" {
		t.Fatalf("retry did not publish external commit: %q", got)
	}
}

func TestSyncRejectsCommitArrivingImmediatelyAfterMerge(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	a := clone(t, base, remote, "client")
	if _, err := a.Store.Create(t.Context(), notebook.NewOptions{Title: "base", Path: "base.md"}); err != nil {
		t.Fatal(err)
	}
	if err := a.Sync(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	b := clone(t, base, remote, "remote-writer")
	if _, err := b.Store.Create(t.Context(), notebook.NewOptions{Title: "remote", Path: "remote.md"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Sync(context.Background(), "", false); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Store.Create(t.Context(), notebook.NewOptions{Title: "local", Path: "local.md"}); err != nil {
		t.Fatal(err)
	}

	shimDir := t.TempDir()
	shim := filepath.Join(shimDir, "git")
	if err := os.WriteFile(shim, []byte("#!/bin/sh\nrepo=$2\nif [ \"$3\" = merge ] && [ -f \"$NOTES_MERGE_RACE\" ]; then\n  \"$NOTES_REAL_GIT\" -C \"$repo\" \"$@\"\n  status=$?\n  if [ $status -eq 0 ]; then\n    printf '# post merge\\n' > \"$repo/post-merge.md\"\n    env -u GIT_INDEX_FILE \"$NOTES_REAL_GIT\" -C \"$repo\" add post-merge.md\n    env -u GIT_INDEX_FILE \"$NOTES_REAL_GIT\" -C \"$repo\" commit -m post-merge\n    rm -f \"$NOTES_MERGE_RACE\"\n  fi\n  exit $status\nfi\nshift 2\nexec \"$NOTES_REAL_GIT\" -C \"$repo\" \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(base, "merge-race")
	if err := os.WriteFile(marker, nil, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NOTES_REAL_GIT", realGit)
	t.Setenv("NOTES_MERGE_RACE", marker)
	err = a.Sync(context.Background(), "", false)
	if err == nil || !strings.Contains(err.Error(), "HEAD changed") {
		t.Fatalf("post-merge commit was not detected: %v", err)
	}
	if _, err := exec.Command(realGit, "--git-dir", remote, "cat-file", "-e", "main:post-merge.md").CombinedOutput(); err == nil {
		t.Fatal("post-merge commit was pushed before validation")
	}
	if err := a.Sync(context.Background(), "", false); err != nil {
		t.Fatalf("retry after post-merge commit: %v", err)
	}
	if got := git(t, "--git-dir", remote, "show", "main:post-merge.md"); got != "# post merge" {
		t.Fatalf("retry did not publish post-merge commit: %q", got)
	}
}
