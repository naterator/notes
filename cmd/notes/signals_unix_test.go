//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package main

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"
	"time"
)

func TestConfigureSignalsCancelsCommandContext(t *testing.T) {
	ctx, stop := configureSignals()
	defer stop()
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("SIGTERM did not cancel command context")
	}
}

func TestQuietBrokenPipeKeepsSavedSyncFailure(t *testing.T) {
	closedWrite := &fs.PathError{Op: "write", Path: "/dev/stdout", Err: syscall.EPIPE}
	if !isQuietBrokenPipe(closedWrite) {
		t.Fatal("closed pipe write was not treated as quiet")
	}
	if isQuietBrokenPipe(SavedSyncError{Err: closedWrite}) {
		t.Fatal("saved write sync failure was treated as a quiet broken pipe")
	}
	if isQuietBrokenPipe(errors.New("unrelated output failure")) {
		t.Fatal("unrelated error was treated as a quiet broken pipe")
	}
}
