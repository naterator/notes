//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/windows"
)

func configureSignals() (context.Context, func()) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

// isBrokenPipe reports whether err is a closed downstream pipe. Windows
// returns ERROR_NO_DATA for writes to a pipe whose reader has closed and
// ERROR_BROKEN_PIPE for related pipe failures.
func isBrokenPipe(err error) bool {
	return errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_NO_DATA)
}
