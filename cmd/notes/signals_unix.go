//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

import (
	"context"
	"errors"
	"os/signal"
	"syscall"
)

func configureSignals() (context.Context, func()) {
	// A closed downstream pipe should return EPIPE so the command can exit
	// quietly, including when the shell has pipefail enabled. Interrupts use a
	// context so Git and updater commands can clean up before returning.
	signal.Ignore(syscall.SIGPIPE)
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

func isBrokenPipe(err error) bool { return errors.Is(err, syscall.EPIPE) }
