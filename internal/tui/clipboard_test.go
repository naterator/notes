//go:build !plan9

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestClipboardCopyAndReadLocalHelper(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("the fake helper uses a POSIX shell")
	}
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("WAYLAND_DISPLAY", "test")
	t.Setenv("DISPLAY", "")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("NOTES_TEST_CLIPBOARD", filepath.Join(dir, "clipboard"))
	copyName, readName := "pbcopy", "pbpaste"
	if runtime.GOOS == "linux" {
		copyName, readName = "wl-copy", "wl-paste"
	}
	copyPath := filepath.Join(dir, copyName)
	writeHelper := func(path, script string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeHelper(copyPath, `exec /bin/cat > "$NOTES_TEST_CLIPBOARD"`)
	writeHelper(filepath.Join(dir, readName), `exec /bin/cat "$NOTES_TEST_CLIPBOARD"`)
	const copied = "wide 界\nsecond"
	copyResults := copyToClipboard(t.Context(), "auto", "wide 界\r\nsecond")().(tea.BatchMsg)
	if len(copyResults) != 2 || fmt.Sprint(copyResults[0]()) != copied {
		t.Fatal("copy did not emit OSC 52 with LF line endings")
	}
	if msg := copyResults[1]().(clipboardCopyDone); msg.err != nil {
		t.Fatal(msg.err)
	}
	if got, err := readSystemClipboard(t.Context(), "auto"); err != nil || got != copied {
		t.Fatalf("read clipboard = %q, error %v", got, err)
	}
	writeHelper(copyPath, "exit 17")
	if _, err := clipboardProcess(t.Context(), false, "data"); err == nil || !strings.Contains(err.Error(), "exit status 17") {
		t.Fatalf("failing helper returned %v", err)
	}
	writeHelper(copyPath, "exec /bin/sleep 30")
	start := time.Now()
	if _, err := clipboardProcess(t.Context(), false, "data"); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 3*time.Second {
		t.Fatalf("hung helper returned %v after %s", err, time.Since(start))
	}
	if err := os.Remove(copyPath); err != nil {
		t.Fatal(err)
	}
	if _, err := clipboardProcess(t.Context(), false, "data"); err == nil || !strings.Contains(err.Error(), "No local clipboard helper") {
		t.Fatalf("missing helper returned %v", err)
	}
}

func TestClipboardRemoteAndOff(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "test")
	if got := fmt.Sprint(copyToClipboard(t.Context(), "auto", "remote")()); got != "remote" {
		t.Fatalf("remote clipboard command = %q, want only OSC 52", got)
	}
	if _, err := readSystemClipboard(t.Context(), "auto"); err == nil || !strings.Contains(err.Error(), "SSH") {
		t.Fatalf("remote clipboard read returned %v", err)
	}
	if cmd := copyToClipboard(t.Context(), "off", "off"); cmd != nil {
		t.Fatal("clipboard off emitted a command")
	}
}
