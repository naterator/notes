package repolock

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// ErrBusy reports that a repository lock was contended until the caller's
// context ended. A returned error also unwraps to that context error, so
// callers can distinguish retryable contention without losing cancellation or
// deadline semantics:
//
//	errors.Is(err, ErrBusy)
//	errors.Is(err, context.DeadlineExceeded)
//
// A context that was already canceled before lock acquisition, or an
// unrelated filesystem/locking error, is returned without ErrBusy.
var ErrBusy = errors.New("repository lock busy")

func lockWait(ctx context.Context, contended bool) error {
	timer := time.NewTimer(20 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return lockContextError(contended, ctx.Err())
	case <-timer.C:
		return nil
	}
}

// lockContextError preserves the fact that a caller waited on a contended
// lock even when the lock becomes available at the same instant that the
// caller's context expires. Without this boundary check, callers can mistake
// a retryable repository lock timeout for an unrelated write failure.
func lockContextError(contended bool, err error) error {
	if err == nil || !contended {
		return err
	}
	return fmt.Errorf("%w: %w", ErrBusy, err)
}

// ID returns a short stable identifier for a repository. Symlink aliases of
// an existing repository resolve to the same identifier, allowing state such
// as sync receipts to be scoped to the repository rather than to a notebook
// process or configured path.
func ID(repo string) (string, error) {
	abs, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	digest := sha256.Sum256([]byte(filepath.Clean(abs)))
	return hex.EncodeToString(digest[:8]), nil
}

// Path returns a stable lock filename for a repository. The prefix is kept
// separate so existing application locks and independent Git transaction
// locks can coexist without changing their on-disk names.
func Path(stateDir, repo, prefix string) (string, error) {
	id, err := ID(repo)
	if err != nil {
		return "", err
	}
	return filepath.Join(stateDir, prefix+id+".lock"), nil
}

// Acquire obtains an advisory repository lock while honoring cancellation.
