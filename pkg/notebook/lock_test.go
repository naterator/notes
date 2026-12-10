package notebook

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreLockBusyUsesNotebookSentinel(t *testing.T) {
	base := t.TempDir()
	first := New(filepath.Join(base, "repo"), filepath.Join(base, "state"))
	second := New(first.Repo, first.StateDir)
	release, err := first.Lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	secondRelease, err := second.Lock(ctx)
	if err == nil {
		secondRelease()
		t.Skip("platform does not provide a cross-process advisory lock")
	}
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("store lock error = %v, want notebook.ErrBusy", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("store lock error = %v, want context deadline", err)
	}
}
