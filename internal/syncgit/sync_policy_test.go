package syncgit

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/naterator/notes/pkg/notebook"
)

func TestSyncSkipsApprovedUntrackedJunkButBlocksAttachments(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "notes")
	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "one", Path: "one.md"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".DS_Store", "Thumbs.db", "desktop.ini", "draft~", ".#draft", "draft.swp"} {
		if err := os.WriteFile(filepath.Join(c.Store.Repo, name), []byte("junk"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Sync(t.Context(), "", false); err != nil {
		t.Fatalf("approved incidental files blocked sync: %v", err)
	}
	status := git(t, "-C", c.Store.Repo, "status", "--porcelain=v1")
	if !strings.Contains(status, ".DS_Store") || !strings.Contains(status, "draft.swp") {
		t.Fatalf("approved files were staged or removed: %q", status)
	}
	if err := os.WriteFile(filepath.Join(c.Store.Repo, "photo.png"), []byte("attachment"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(t.Context(), "", false); err == nil || !strings.Contains(err.Error(), "non-note") {
		t.Fatalf("untracked attachment did not block sync: %v", err)
	}
	if err := os.Remove(filepath.Join(c.Store.Repo, "photo.png")); err != nil {
		t.Fatal(err)
	}
	if err := gitOutput(t, c.Store.Repo, "add", "-f", ".DS_Store"); err != nil {
		t.Fatal(err)
	}
	if err := c.Sync(t.Context(), "", false); err == nil || !strings.Contains(err.Error(), "staged") {
		t.Fatalf("tracked incidental file bypassed staged-work guard: %v", err)
	}
}

func TestSyncHonorsRepositoryCommitSigningPolicy(t *testing.T) {
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "signed")
	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "signed", Path: "signed.md"}); err != nil {
		t.Fatal(err)
	}
	gpg := filepath.Join(base, "gpg-fail")
	if err := os.WriteFile(gpg, []byte("#!/bin/sh\nexit 42\n"), 0700); err != nil {
		t.Fatal(err)
	}
	git(t, "-C", c.Store.Repo, "config", "commit.gpgsign", "true")
	git(t, "-C", c.Store.Repo, "config", "user.signingkey", "test-key")
	git(t, "-C", c.Store.Repo, "config", "gpg.program", gpg)
	if err := c.Sync(t.Context(), "", false); err == nil || !strings.Contains(strings.ToLower(err.Error()), "sign") {
		t.Fatalf("signing failure was not reported: %v", err)
	}
	if got := git(t, "-C", c.Store.Repo, "status", "--porcelain=v1"); !strings.Contains(got, "signed.md") {
		t.Fatalf("signing failure did not leave the note pending: %q", got)
	}
}

func TestSyncCancelsSlowCommitSignerAndLeavesNotePending(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "slow-signed")
	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "slow signed", Path: "slow.md"}); err != nil {
		t.Fatal(err)
	}
	gpg := filepath.Join(base, "gpg-slow")
	if err := os.WriteFile(gpg, []byte("#!/bin/sh\nsleep 3\nexit 42\n"), 0700); err != nil {
		t.Fatal(err)
	}
	git(t, "-C", c.Store.Repo, "config", "commit.gpgsign", "true")
	git(t, "-C", c.Store.Repo, "config", "user.signingkey", "test-key")
	git(t, "-C", c.Store.Repo, "config", "gpg.program", gpg)
	c.Timeout = 500 * time.Millisecond
	if err := c.Sync(t.Context(), "", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("slow signer cancellation was not reported as a deadline: %v", err)
	}
	if got := git(t, "-C", c.Store.Repo, "status", "--porcelain=v1"); !strings.Contains(got, "slow.md") {
		t.Fatalf("slow signer failure did not leave the note pending: %q", got)
	}
	if _, err := os.Stat(filepath.Join(c.Store.Repo, ".git", "index.lock")); !os.IsNotExist(err) {
		t.Fatalf("slow signer cancellation left index.lock: %v", err)
	}
}

func TestSyncPreservesDeadlineDuringIdentityLookup(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	c := clone(t, base, remote, "slow-identity")
	if _, err := c.Store.Create(t.Context(), notebook.NewOptions{Title: "identity", Path: "identity.md"}); err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	shim := filepath.Join(shimDir, "git")
	shimBody := `#!/bin/sh
if [ "$1" = "-C" ]; then
    shift 2
fi
if [ "$1" = "config" ] && [ "$2" = "--get" ] && [ "$3" = "user.name" ]; then
    exec sleep 3
fi
exec "` + realGit + `" -C "` + c.Store.Repo + `" "$@"
`
	if err := os.WriteFile(shim, []byte(shimBody), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	c.Timeout = 200 * time.Millisecond
	if err := c.Sync(t.Context(), "", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("identity lookup timeout was not reported as a deadline: %v", err)
	}
}

func TestSyncDoesNotCommitAfterStagedDiffDeadlineAndRetries(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	git(t, "init", "--bare", "-b", "main", remote)
	client := clone(t, base, remote, "notes")
	if _, err := client.Store.Create(t.Context(), notebook.NewOptions{Title: "retry", Path: "retry.md"}); err != nil {
		t.Fatal(err)
	}
	shimDir := t.TempDir()
	stateDir := filepath.Join(base, "shim-state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	shim := filepath.Join(shimDir, "git")
	shimBody := `#!/bin/sh
repo=$2
shift 2
if [ "$1" = diff ] && [ "$2" = --cached ] && [ "$3" = --quiet ] && [ -f "$NOTES_DIFF_STATE/armed" ]; then
    rm -f "$NOTES_DIFF_STATE/armed"
    if [ "$NOTES_DIFF_MODE" = timeout ]; then
        touch "$NOTES_DIFF_STATE/diff-started"
        exec sleep 3
    fi
fi
if [ "$1" = reset ] && [ "$NOTES_DIFF_MODE" = timeout ] && [ -f "$NOTES_DIFF_STATE/diff-started" ]; then
    sleep 0.6
fi
"$NOTES_REAL_GIT" -C "$repo" "$@"
status=$?
if [ "$1" = add ] && [ "$status" -eq 0 ]; then touch "$NOTES_DIFF_STATE/armed"; fi
exit "$status"
`
	if err := os.WriteFile(shim, []byte(shimBody), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("NOTES_REAL_GIT", realGit)
	t.Setenv("NOTES_DIFF_STATE", stateDir)
	t.Setenv("NOTES_DIFF_MODE", "timeout")
	// Leave headroom for earlier Git commands when other packages run under
	// the race detector. The shim still blocks past this per-command deadline.
	client.Timeout = 2 * time.Second
	err = client.Sync(t.Context(), "", false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("staged diff deadline was not reported: %v", err)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "diff-started")); err != nil {
		t.Fatalf("Git did not reach the staged diff: %v", err)
	}
	status, err := exec.Command(realGit, "-C", client.Store.Repo, "status", "--porcelain=v1").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(status), "A  retry.md") {
		t.Fatalf("timed-out staged diff left an index entry: %q", status)
	}
	if _, err := exec.Command(realGit, "-C", client.Store.Repo, "rev-parse", "--verify", "HEAD").CombinedOutput(); err == nil {
		t.Fatal("timed-out staged diff committed a note")
	}
	if _, err := os.Stat(filepath.Join(client.Store.Repo, ".git", "index.lock")); !os.IsNotExist(err) {
		t.Fatalf("timed-out staged diff left index.lock: %v", err)
	}

	t.Setenv("NOTES_DIFF_MODE", "normal")
	client.Timeout = 2 * time.Second
	if err := client.Sync(t.Context(), "", false); err != nil {
		t.Fatalf("retry after staged diff deadline: %v", err)
	}
	if _, err := exec.Command(realGit, "-C", client.Store.Repo, "rev-parse", "--verify", "HEAD").CombinedOutput(); err != nil {
		t.Fatalf("successful retry did not create a commit: %v", err)
	}
	if status, err := exec.Command(realGit, "-C", client.Store.Repo, "status", "--porcelain=v1").CombinedOutput(); err != nil || len(status) != 0 {
		t.Fatalf("successful retry left index/worktree changes: %q (%v)", status, err)
	}
}

func TestRunUsesContextDeadlineAndDoesNotReadTerminalInput(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	bin := t.TempDir()
	probe := filepath.Join(bin, "git")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nif read -r line; then printf 'input:%s' \"$line\"; else printf 'eof'; fi\n"), 0700); err != nil {
		t.Fatal(err)
	}
	originalPath := os.Getenv("PATH")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+originalPath)
	g := Client{Store: notebook.New(t.TempDir(), t.TempDir()), Timeout: time.Second}
	output, err := g.run(t.Context(), false, "probe")
	if err != nil {
		t.Fatal(err)
	}
	if output != "eof" {
		t.Fatalf("Git helper received terminal input: %q", output)
	}
	if err := os.WriteFile(probe, []byte("#!/bin/sh\nkill -STOP $$\n"), 0700); err != nil {
		t.Fatal(err)
	}
	g.Timeout = 20 * time.Millisecond
	_, err = g.run(t.Context(), false, "probe")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Git helper timeout was not reported as a deadline: %v", err)
	}
}

func TestRunKillsAHelperAfterGitLeaderExits(t *testing.T) {
	skipPOSIXShell(t)
	gitIsolation(t)
	bin := t.TempDir()
	probe := filepath.Join(bin, "git")
	helperPID := filepath.Join(bin, "helper.pid")
	if err := os.WriteFile(probe, []byte("#!/bin/sh\n(sh -c 'trap \"\" TERM; while :; do sleep 1; done') &\nprintf '%s' \"$!\" > \"$HELPER_PID\"\ntrap 'exit 0' TERM\nwait\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HELPER_PID", helperPID)
	client := Client{Store: notebook.New(t.TempDir(), t.TempDir()), Timeout: time.Second}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := client.run(ctx, false, "probe")
		done <- err
	}()
	startDeadline := time.Now().Add(time.Second)
	for time.Now().Before(startDeadline) {
		if _, err := os.Stat(helperPID); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(helperPID); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("helper command cancellation was not reported: %v", err)
	}
	data, err := os.ReadFile(helperPID)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(data))
	if err != nil {
		t.Fatal(err)
	}
	killDeadline := time.Now().Add(time.Second)
	for time.Now().Before(killDeadline) {
		if err := probeProcessAlive(pid); err != nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("helper process %d survived process-group cancellation", pid)
}

func TestSnapshotPathsRejectsSymlinksAndFIFOsWithoutReadingThem(t *testing.T) {
	base := t.TempDir()
	client := Client{Store: notebook.New(base, filepath.Join(base, "state"))}
	if err := os.WriteFile(filepath.Join(base, "target.md"), []byte("note"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "target.md"), filepath.Join(base, "link.md")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := client.snapshotPaths([]string{"link.md"}); err == nil || !strings.Contains(err.Error(), "non-regular") {
		t.Fatalf("symlink snapshot was accepted: %v", err)
	}
	fifo := filepath.Join(base, "pipe.md")
	if err := makeSnapshotFIFO(fifo); err != nil {
		t.Skipf("FIFOs unavailable: %v", err)
	}
	start := time.Now()
	if _, err := client.snapshotPaths([]string{"pipe.md"}); err == nil || !strings.Contains(err.Error(), "non-regular") {
		t.Fatalf("FIFO snapshot was accepted: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("FIFO snapshot blocked while reading: %s", elapsed)
	}
}

func gitOutput(t *testing.T, dir string, args ...string) error {
	t.Helper()
	return exec.Command("git", append([]string{"-C", dir}, args...)...).Run()
}
