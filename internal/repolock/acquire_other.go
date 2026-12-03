//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !plan9 && !solaris && !windows

package repolock

import "context"

// Acquire is a process-local no-op on platforms without a portable advisory
// locking primitive in the standard library. Operations remain serialized by
// the caller's process and retain cancellation behavior.
func Acquire(ctx context.Context, _ string) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return func() {}, nil
}
