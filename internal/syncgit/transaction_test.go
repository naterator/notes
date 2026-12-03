package syncgit

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/naterator/notes/pkg/notebook"
)

func TestSyncAllowsWritesDuringDelayedFetchAndPush(t *testing.T) {
	skipPOSIXShell(t)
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
	fetchGate := filepath.Join(base, "release-fetch")
	pushGate := filepath.Join(base, "release-push")
	ssh := filepath.Join(base, "delayed-ssh")
	script := `#!/bin/sh
for arg do
  case "$arg" in
    git-upload-pack*) gate=$NOTES_SSH_FETCH_GATE ;;
    git-receive-pack*) gate=$NOTES_SSH_PUSH_GATE ;;
    *) continue ;;
  esac
  printf '%s\n' "$arg" >> "$NOTES_SSH_MARKER"
  while [ ! -f "$gate" ]; do sleep 0.02; done
  exec sh -c "$arg"
done
exit 1
`
	if err := os.WriteFile(ssh, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOTES_SSH_MARKER", marker)
	t.Setenv("NOTES_SSH_FETCH_GATE", fetchGate)
	t.Setenv("NOTES_SSH_PUSH_GATE", pushGate)
	t.Setenv("GIT_SSH_COMMAND", ssh)
	git(t, "-C", c.Store.Repo, "remote", "set-url", "origin", "ssh://notes"+remote)
	c.Timeout = 30 * time.Second

	firstDone := make(chan error, 1)
	go func() { firstDone <- c.Sync(t.Context(), "", true) }()
	waitForSSHCommand(t, marker, "git-upload-pack", firstDone)
	fetchWrite, cancelFetchWrite := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancelFetchWrite()
	note, err := c.Store.Read(fetchWrite, "one.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Save(fetchWrite, note.ID, note.Revision(), []byte("# changed once\n")); err != nil {
		t.Fatalf("save during delayed fetch: %v", err)
	}
	note, err = c.Store.Read(fetchWrite, "one.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Save(fetchWrite, note.ID, note.Revision(), []byte("# changed twice\n")); err != nil {
		t.Fatalf("second save during delayed fetch: %v", err)
	}
	if err := os.WriteFile(fetchGate, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := <-firstDone; err == nil || !strings.Contains(err.Error(), "note files changed during remote check") {
		t.Fatalf("fetch race did not preserve local edits: %v", err)
	}

	secondDone := make(chan error, 1)
	go func() { secondDone <- c.Sync(t.Context(), "", true) }()
	waitForSSHCommand(t, marker, "git-receive-pack", secondDone)
	pushWrite, cancelPushWrite := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancelPushWrite()
	note, err = c.Store.Read(pushWrite, "one.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Save(pushWrite, note.ID, note.Revision(), []byte("# changed during push\n")); err != nil {
		t.Fatalf("save during delayed push: %v", err)
	}
	if err := os.WriteFile(pushGate, nil, 0600); err != nil {
		t.Fatal(err)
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

func waitForSSHCommand(t *testing.T, marker, command string, done <-chan error) {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		data, _ := os.ReadFile(marker)
		if strings.Contains(string(data), command) {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("sync ended before %s: %v (log %q)", command, err, data)
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s (log %q)", command, data)
		case <-poll.C:
		}
	}
}
