package repolock

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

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
func Acquire(ctx context.Context, path string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			if err = ctx.Err(); err == nil {
				return func() {
					_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
					_ = f.Close()
				}, nil
			}
			_ = f.Close()
			return nil, err
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, err
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = f.Close()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
