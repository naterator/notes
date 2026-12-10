//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package repolock

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Acquire obtains an advisory lock while honoring cancellation. The open file
// descriptor remains live for the lifetime of the returned release function,
// so the kernel drops the lock if the process exits unexpectedly.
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
		err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			if err = ctx.Err(); err == nil {
				return func() {
					_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
					_ = f.Close()
				}, nil
			}
			_ = f.Close()
			return nil, lockContextError(contended, err)
		}
		if errors.Is(err, unix.EWOULDBLOCK) {
			contended = true
		} else if !errors.Is(err, unix.EINTR) {
			_ = f.Close()
			return nil, err
		}
		if err := lockWait(ctx, contended); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
}
