//go:build darwin || linux || windows

package repolock

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAcquireAcrossProcesses(t *testing.T) {
	const childPath = "NOTES_TEST_LOCK_CHILD_PATH"
	if path := os.Getenv(childPath); path != "" {
		release, err := Acquire(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		fmt.Println("ready")
		_, _ = io.Copy(io.Discard, os.Stdin)
		return
	}

	path := filepath.Join(t.TempDir(), "notebook.lock")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, executable, "-test.run=^TestAcquireAcrossProcesses$")
	child.Env = append(os.Environ(), childPath+"="+path)
	child.Stderr = os.Stderr
	stdin, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	stdout, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if child.ProcessState == nil {
			_ = child.Process.Kill()
			_ = child.Wait()
		}
	}()
	if ready, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || ready != "ready\n" {
		t.Fatalf("lock holder readiness = %q, %v", ready, err)
	}

	busy, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if release, err := Acquire(busy, path); err == nil {
		release()
		t.Fatal("acquired a lock still held by another process")
	} else if !errors.Is(err, ErrBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("contended acquisition = %v, want busy deadline", err)
	}
	// Terminate the holder without running its deferred unlock.
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil {
		t.Fatal("lock holder exited normally after termination")
	}

	release, err := Acquire(ctx, path)
	if err != nil {
		t.Fatalf("acquire after lock holder exit: %v", err)
	}
	release()
}
