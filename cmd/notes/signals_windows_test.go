//go:build windows

package main

import (
	"errors"
	"io/fs"
	"testing"

	"golang.org/x/sys/windows"
)

func TestIsBrokenPipeRecognizesWindowsClosedPipeWrites(t *testing.T) {
	closedWrite := &fs.PathError{Op: "write", Path: "/dev/stdout", Err: windows.ERROR_NO_DATA}
	if !isBrokenPipe(closedWrite) {
		t.Fatal("ERROR_NO_DATA from a closed pipe write was not recognized")
	}
	if !isBrokenPipe(windows.ERROR_BROKEN_PIPE) {
		t.Fatal("ERROR_BROKEN_PIPE was not recognized")
	}
	if isBrokenPipe(errors.New("unrelated output failure")) {
		t.Fatal("unrelated error was treated as a broken pipe")
	}
	if isQuietBrokenPipe(closedWrite) != true {
		t.Fatal("plain closed pipe write was not treated as quiet")
	}
	if isQuietBrokenPipe(SavedSyncError{Err: closedWrite}) {
		t.Fatal("saved write sync failure was treated as a quiet broken pipe")
	}
	if isQuietBrokenPipe(errors.New("unrelated output failure")) {
		t.Fatal("unrelated error was treated as a quiet broken pipe")
	}
}
