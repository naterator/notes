//go:build !plan9

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/naterator/notes/pkg/notebook"
)

func TestEditorLinkAtCursor(t *testing.T) {
	for _, tc := range []struct{ line, under, target string }{
		{"Read [the plan](work/plan.md).", "the plan", "work/plan.md"},
		{"See [参考](<dir/a file.md> \"title\") and more", "参", "dir/a file.md"},
		{"(work/plan.md), then write", "plan", "work/plan.md"},
		{"Go to [docs](https://example.com/a(b)).", "docs", "https://example.com/a(b)"},
		{"Go <mailto:user@example.org> now", "user", "mailto:user@example.org"},
		{"Read https://example.org/x, then go", "example", "https://example.org/x"},
		{"Ordinary paragraph", "paragraph", ""},
	} {
		e := NewEditor("vim", "first line\r\n"+tc.line+"\r\n")
		e.Pos = len([]rune("first line\r\n" + tc.line[:strings.Index(tc.line, tc.under)]))
		if link := e.linkAtCursor(); link != tc.target {
			t.Errorf("link at %q in %q = %q, want %q", tc.under, tc.line, link, tc.target)
		}
	}
}

func TestVimFollowNoteLinkSavesBeforeSwitching(t *testing.T) {
	m := modelFixture(t, "vim")
	for _, path := range []string{"work/start.md", "work/plan.md", "bare.md"} {
		if _, err := m.Store.Create(t.Context(), notebook.NewOptions{Path: path, Title: path}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.open("work/start.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	const edited = "[plan](plan.md) and latest unsaved text\r\n"
	m.Editor.replaceText(edited, 2)
	m.Dirty = true
	press(m, 'g', "g", 0)
	press(m, 'f', "f", 0)
	if m.Active.ID != "work/plan.md" || m.Dirty {
		t.Fatalf("relative gf did not open target: %s, dirty=%t", m.Active.ID, m.Dirty)
	}
	assertNoteBytes(t, m, "work/start.md", edited)
	m.Editor.replaceText("bare.md", 0)
	press(m, 'g', "g", 0)
	press(m, 'f', "f", 0)
	if m.Active.ID != "bare.md" {
		t.Fatalf("bare gf opened %s", m.Active.ID)
	}
	m.Editor.replaceText("missing.md", 0)
	press(m, 'g', "g", 0)
	press(m, 'f', "f", 0)
	if m.Active.ID != "bare.md" || m.Message != `Can't find file "missing.md"` {
		t.Fatalf("missing link active=%q, message=%q", m.Active.ID, m.Message)
	}
}

func TestVimExternalLinkUsesLocalOpenerOrRemoteCopy(t *testing.T) {
	m := modelFixture(t, "vim")
	for _, invalid := range []string{"javascript:alert(1)", "file:///etc/hosts", "https:missing-host"} {
		if cmd := m.followExternalLink(invalid); cmd != nil || !strings.Contains(m.Message, "Only HTTP") {
			t.Fatalf("refused link %q started a command", invalid)
		}
	}
	t.Setenv("SSH_CONNECTION", "remote")
	const target = "https://example.org/a?x=1&y=2"
	if cmd := m.followExternalLink(target); cmd == nil || fmt.Sprint(cmd()) != target || !strings.Contains(m.Message, "SSH") {
		t.Fatal("remote gx did not use OSC 52")
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return
	}
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	used := filepath.Join(dir, "opened")
	t.Setenv("NOTES_TEST_OPENED", used)
	opener := "open"
	if runtime.GOOS == "linux" {
		opener = "xdg-open"
	}
	if err := os.WriteFile(filepath.Join(dir, opener), []byte("#!/bin/sh\nprintf '%s' \"$1\" > \"$NOTES_TEST_OPENED\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if msg := m.followExternalLink(target)().(externalLinkDone); msg.err != nil {
		t.Fatal(msg.err)
	}
	if got, err := os.ReadFile(used); err != nil || string(got) != target {
		t.Fatalf("opener received %q, error %v", got, err)
	}
}
