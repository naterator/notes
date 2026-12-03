package syncgit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/naterator/notes/pkg/notebook"
)

func TestSyncAllowsWritesDuringDelayedFetchAndPush(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "client")
	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "one", Path: "one.md"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}
	b := clone(t, base, remote, "remote-writer")
	if _, err := b.Store.Create(t.Context(), notebook.NewOptions{Title: "remote", Path: "remote.md"}); err != nil {
		t.Fatal(err)
	}
	if err := b.Sync(t.Context(), "", false); err != nil {
		t.Fatal(err)
	}

	marker := filepath.Join(base, "ssh.log")
	ssh := filepath.Join(base, "delayed-ssh")
	if err := os.WriteFile(ssh, []byte("#!/bin/sh\ncommand=\nfor arg do\ncase \"$arg\" in\ngit-upload-pack*|git-receive-pack*) command=\"$arg\";;\nesac\ndone\nprintf '%s\\n' \"$command\" >> \"$NOTES_SSH_MARKER\"\nif [ -z \"$command\" ]; then exit 1; fi\nsleep 1\nexec sh -c \"$command\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOTES_SSH_MARKER", marker)
	t.Setenv("GIT_SSH_COMMAND", ssh)
	git(t, "-C", c.Store.Repo, "remote", "set-url", "origin", "ssh://notes"+remote)

	firstDone := make(chan error, 1)
	go func() { firstDone <- c.Sync(t.Context(), "", true) }()
	waitForSSHCommand(t, marker, "git-upload-pack", 1)
	start := time.Now()
	note, err := c.Store.Read(t.Context(), "one.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Save(t.Context(), note.ID, note.Revision(), []byte("# changed once\n")); err != nil {
		t.Fatalf("save during delayed fetch: %v", err)
	}
	note, err = c.Store.Read(t.Context(), "one.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Save(t.Context(), note.ID, note.Revision(), []byte("# changed twice\n")); err != nil {
		t.Fatalf("second save during delayed fetch: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 700*time.Millisecond {
		t.Fatalf("note saves waited for remote fetch: %s", elapsed)
	}
	if err := <-firstDone; err == nil || !strings.Contains(err.Error(), "note files changed during remote check") {
		t.Fatalf("fetch race did not preserve local edits: %v", err)
	}

	secondDone := make(chan error, 1)
	go func() { secondDone <- c.Sync(t.Context(), "", true) }()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, _ := os.ReadFile(marker)
		if strings.Count(string(data), "git-receive-pack") >= 1 {
			break
		}
		select {
		case err := <-secondDone:
			t.Fatalf("retry ended before push: %v (log %q)", err, data)
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	if data, _ := os.ReadFile(marker); strings.Count(string(data), "git-receive-pack") < 1 {
		select {
		case err := <-secondDone:
			t.Fatalf("retry ended before push: %v (log %q)", err, data)
		default:
			t.Fatalf("timed out waiting for git-receive-pack (log %q)", data)
		}
	}
	note, err = c.Store.Read(t.Context(), "one.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Save(t.Context(), note.ID, note.Revision(), []byte("# changed during push\n")); err != nil {
		t.Fatalf("save during delayed push: %v", err)
	}
	if err := <-secondDone; err == nil || !strings.Contains(err.Error(), "push succeeded but new local edits remain pending") {
		t.Fatalf("push race did not preserve local edits: %v", err)
	}

	if err := c.Sync(t.Context(), "", true); err != nil {
		t.Fatalf("retry after fetch and push races: %v", err)
	}
	if got := git(t, "--git-dir", remote, "show", "main:remote.md"); !strings.Contains(got, "# remote") {
		t.Fatalf("remote edit was lost during retry: %q", got)
	}
	if got := git(t, "--git-dir", remote, "show", "main:one.md"); got != "# changed during push" {
		t.Fatalf("last local edit was not pushed: %q", got)
	}
}

func waitForSSHCommand(t *testing.T, marker, command string, count int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, _ := os.ReadFile(marker)
		if strings.Count(string(data), command) >= count {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	data, _ := os.ReadFile(marker)
	t.Fatalf("timed out waiting for %s (log %q)", command, data)
}
