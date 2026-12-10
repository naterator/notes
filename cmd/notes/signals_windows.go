//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

func configureSignals() (context.Context, func()) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func isBrokenPipe(err error) bool { return errors.Is(err, syscall.ERROR_BROKEN_PIPE) }
