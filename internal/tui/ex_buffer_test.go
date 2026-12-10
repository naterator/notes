//go:build !plan9

package tui

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestExQuitRefusesEditsAndForceQuitCancelsPendingSave(t *testing.T) {
	m := dirtySaveModel(t, "unsaved typed text")
	saved := string(m.Active.Content)
	if cmd := m.exQuit(false, false); cmd != nil || m.Message != unsavedExMessage || !m.Dirty {
		t.Fatalf("quit accepted unsaved edit: dirty=%t, message=%q", m.Dirty, m.Message)
	}
	assertNoteBytes(t, m, m.Active.ID, saved)
	unlock := holdNotebookLock(t, m)
	write := m.maybeAutosave(time.Now())
	if write == nil || m.exQuit(true, false) != nil || m.afterWriteDiscard == nil {
		t.Fatal("forced quit did not wait for the in-flight write to cancel")
	}
	_, quit := m.Update(write())
	assertQuitCommand(t, quit)
	unlock()
	assertNoteBytes(t, m, m.Active.ID, saved)
}

func TestExEditReloadAndSaveFirstSwitch(t *testing.T) {
	m := dirtySaveModel(t, "local edit")
	id := m.Active.ID
	if cmd := m.exEdit("", false); cmd != nil || m.Message != unsavedExMessage || m.Editor.Value() != "local edit" {
		t.Fatalf("reload did not refuse dirty buffer: %q", m.Editor.Value())
	}
	if err := os.WriteFile(filepath.Join(m.Store.Repo, id), []byte("external content\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if cmd := m.exEdit("", true); cmd != nil || m.Dirty || m.Editor.Value() != "external content\r\n" {
		t.Fatalf("forced reload: dirty=%t, value=%q", m.Dirty, m.Editor.Value())
	}
	m.Editor.replaceText("saved before missing target", 0)
	m.Dirty = true
	finishNoteWrites(m, m.exEdit("missing.md", false))
	if m.Active.ID != id || m.Dirty || m.Editor.Value() != "saved before missing target" {
		t.Fatal("missing target changed the active note or left it dirty")
	}
	assertNoteBytes(t, m, id, "saved before missing target")
}
