//go:build plan9

package repolock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Plan 9 exposes exclusive-use files through the ModeExclusive permission bit.
// The kernel releases that ownership when the descriptor closes, including
// after a process dies. O_EXCL handles the first creation race, while opening
// an existing DMEXCL file lets a later owner acquire it after an abnormal exit.
func Acquire(ctx context.Context, path string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600|os.ModeExclusive)
		if errors.Is(err, os.ErrExist) {
			info, statErr := os.Stat(path)
			if statErr != nil {
				return nil, statErr
			}
			if !info.Mode().IsRegular() {
				return nil, &os.PathError{Op: "lock", Path: path, Err: os.ErrInvalid}
			}
			// Existing lock files may have been created on another OS.
			if info.Mode()&os.ModeExclusive == 0 {
				if err := os.Chmod(path, info.Mode()|os.ModeExclusive); err != nil {
					return nil, err
				}
			}
			f, err = os.OpenFile(path, os.O_RDWR, 0600)
		}
		if err == nil {
			if err := ctx.Err(); err != nil {
				_ = f.Close()
				return nil, err
			}
			return func() { _ = f.Close() }, nil
		}
		if !plan9LockBusy(err) {
			return nil, err
		}
		timer := time.NewTimer(20 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// Plan 9 file servers report exclusive-use conflicts as text.
func plan9LockBusy(err error) bool {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		err = pathErr.Err
	}
	message := err.Error()
	return strings.HasSuffix(message, "file is locked") ||
		strings.HasSuffix(message, "exclusive lock") ||
		strings.HasSuffix(message, "exclusive use file already open")
}
