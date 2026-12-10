package repolock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestAcquireBusyPreservesContextDeadline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "repo.lock")
	release, err := Acquire(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	secondRelease, err := Acquire(ctx, path)
	if err == nil {
		secondRelease()
		t.Skip("platform does not provide a cross-process advisory lock")
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("busy acquisition error = %v, want ErrBusy", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("busy acquisition error = %v, want context deadline", err)
	}
}

func TestAcquirePreCanceledContextIsNotBusy(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	release, err := Acquire(ctx, filepath.Join(t.TempDir(), "repo.lock"))
	if release != nil {
		release()
		t.Fatal("pre-canceled acquisition returned a release function")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled acquisition error = %v, want context canceled", err)
	}
	if errors.Is(err, ErrBusy) {
		t.Fatalf("pre-canceled acquisition error = %v, unexpectedly busy", err)
	}
}

func TestAcquireUnrelatedErrorIsNotBusy(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(parent, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	release, err := Acquire(context.Background(), filepath.Join(parent, "repo.lock"))
	if err == nil {
		release()
		t.Skip("platform does not access the lock path")
	}
	if errors.Is(err, ErrBusy) {
		t.Fatalf("unrelated lock-path error = %v, unexpectedly busy", err)
	}
}

func TestLockContextErrorPreservesContentionAtDeadlineBoundary(t *testing.T) {
	if err := lockContextError(true, context.DeadlineExceeded); !errors.Is(err, ErrBusy) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("contended deadline = %v, want busy and deadline", err)
	}
	if err := lockContextError(true, context.Canceled); !errors.Is(err, ErrBusy) || !errors.Is(err, context.Canceled) {
		t.Fatalf("contended cancellation = %v, want busy and cancellation", err)
	}
	if err := lockContextError(false, context.DeadlineExceeded); errors.Is(err, ErrBusy) {
		t.Fatalf("uncontended deadline = %v, unexpectedly busy", err)
	}
}
