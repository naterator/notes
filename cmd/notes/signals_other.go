//go:build !aix && !darwin && !dragonfly && !freebsd && !illumos && !linux && !netbsd && !openbsd && !solaris && !windows

package main

import "context"

func configureSignals() (context.Context, func()) { return context.Background(), func() {} }

func isBrokenPipe(error) bool { return false }
