//go:build !plan9

package tui

import (
	"context"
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

func copyLinkFromTree(t *testing.T, m *Model, id string) string {
	t.Helper()
	m.focus("tree")
	found := false
	for i, row := range m.Rows {
		if !row.Root && row.ID == id {
			m.Selected = i
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("tree has no row for %s", id)
	}
	cmd := m.copyNoteLink()
	if cmd == nil {
		t.Fatalf("copy link for %s returned no command: %s", id, m.Message)
	}
	return fmt.Sprint(cmd())
}

func followLinkText(t *testing.T, m *Model, text string) {
	t.Helper()
	m.focus("editor")
	m.Editor.replaceText(text, 1)
	press(m, 'g', "g", 0)
	press(m, 'f', "f", 0)
}

func TestCopiedLinksFollowIntendedNoteAcrossFolders(t *testing.T) {
	m := modelFixture(t, "vim")
	ids := []string{
		"plan.md",
		"work/plan.md",
		"work/work/plan.md",
		"release checklist (a).md",
		"work/release checklist (a).md",
		"work/sub/release checklist (a).md",
		"work/work/sub/release checklist (a).md",
		"notes (draft)/plan (final).md",
		"work/notes (draft)/plan (final).md",
		"work/from.md",
	}
	for _, id := range ids {
		if _, err := m.Store.Create(context.Background(), notebook.NewOptions{Title: "Note " + id, Path: id}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	m.Config.TUI.Clipboard = "osc52"
	for _, tc := range []struct {
		target string
		source string
	}{
		{"plan.md", "work/from.md"},
		{"work/plan.md", "work/from.md"},
		{"release checklist (a).md", "work/from.md"},
		{"work/sub/release checklist (a).md", "work/from.md"},
		{"notes (draft)/plan (final).md", "work/from.md"},
	} {
		t.Run(tc.target, func(t *testing.T) {
			copied := copyLinkFromTree(t, m, tc.target)
			if !strings.Contains(copied, "](/") {
				t.Fatalf("copied link for %s is not notebook-root anchored: %q", tc.target, copied)
			}
			if err := m.open(tc.source); err != nil {
				t.Fatal(err)
			}
			followLinkText(t, m, copied+"\n")
			got := ""
			if m.Active != nil {
				got = m.Active.ID
			}
			if got != tc.target {
				t.Fatalf("following copied link %q from %s opened %q, want %q", copied, tc.source, got, tc.target)
			}
		})
	}
}

func TestFollowNoteLinkKeepsOrdinaryRelativeLinks(t *testing.T) {
	m := modelFixture(t, "vim")
	for _, id := range []string{"plan.md", "work/plan.md", "work/from.md", "other/from.md", "work/missing.md"} {
		if _, err := m.Store.Create(context.Background(), notebook.NewOptions{Title: "Note " + id, Path: id}); err != nil {
			t.Fatalf("create %s: %v", id, err)
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, source, link, want string
	}{
		{"current directory first", "work/from.md", "[plan](plan.md)\n", "work/plan.md"},
		{"parent relative", "work/from.md", "[plan](../plan.md)\n", "plan.md"},
		{"root relative path", "work/from.md", "[plan](work/plan.md)\n", "work/plan.md"},
		{"root fallback", "other/from.md", "[plan](plan.md)\n", "plan.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := m.open(tc.source); err != nil {
				t.Fatal(err)
			}
			followLinkText(t, m, tc.link)
			got := ""
			if m.Active != nil {
				got = m.Active.ID
			}
			if got != tc.want {
				t.Fatalf("following ordinary link %q from %s opened %q, want %q", tc.link, tc.source, got, tc.want)
			}
		})
	}
	if err := m.open("work/from.md"); err != nil {
		t.Fatal(err)
	}
	followLinkText(t, m, "[missing](/missing.md)\n")
	got := ""
	if m.Active != nil {
		got = m.Active.ID
	}
	if got != "work/from.md" || m.Message != `Can't find file "/missing.md"` {
		t.Fatalf("root-anchored missing link fell back to a local namesake: active=%q message=%q", got, m.Message)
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
