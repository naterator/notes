//go:build windows

package repolock

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// Acquire uses an on-disk byte-range lock on Windows. The lock is released by
// the kernel when the descriptor closes, including after an owning process
// exits, and the returned release function can run on any goroutine.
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
	contended := false
	for {
		var overlapped windows.Overlapped
		err = windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlapped)
		if err == nil {
			if err := ctx.Err(); err != nil {
				_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &overlapped)
				_ = f.Close()
				return nil, lockContextError(contended, err)
			}
			return func() {
				_ = windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &overlapped)
				_ = f.Close()
			}, nil
		}
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			contended = true
		} else {
			_ = f.Close()
			return nil, err
		}
		if err := lockWait(ctx, contended); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
}
