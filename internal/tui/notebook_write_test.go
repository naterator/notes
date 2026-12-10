//go:build !plan9

package tui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

// Drive just the asynchronous notebook mutations. Sync and timer commands
// are still controlled separately by the model tests.
func finishNoteWrites(m *Model, cmd tea.Cmd) tea.Cmd {
	for cmd != nil && m.notebookWrite != nil && m.notebookWrite.cancel != nil {
		done, ok := cmd().(notebookWriteDone)
		if !ok {
			panic("expected a notebook write completion")
		}
		cmd = m.finishNotebookWrite(done)
	}
	return cmd
}

func (m *Model) save() error {
	cmd := m.action("save")
	if cmd == nil {
		if m.Overlay == "save-error" || m.Overlay == "conflict" {
			return errors.New(m.DialogMessage)
		}
		return nil
	}
	done := cmd().(notebookWriteDone)
	finishNoteWrites(m, m.finishNotebookWrite(done))
	return done.result.err
}

func holdNotebookLock(t *testing.T, m *Model) func() {
	t.Helper()
	other := notebook.New(m.Store.Repo, m.Store.StateDir)
	release, err := other.Lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if release != nil {
			release()
		}
	})
	return func() {
		release()
		release = nil
	}
}

func assertWaitingForLock(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("no notebook write attempt")
	}
	done := cmd().(notebookWriteDone)
	if !errors.Is(done.result.err, notebook.ErrBusy) {
		t.Fatalf("lock contention: got %v, want ErrBusy", done.result.err)
	}
	if next := m.finishNotebookWrite(done); next != nil {
		t.Fatal("lock contention scheduled an immediate retry")
	}
	if !strings.Contains(m.notebookWriteStatus(), "Waiting for") {
		t.Fatalf("lock wait status: %q", m.notebookWriteStatus())
	}
}

func assertNoteBytes(t *testing.T, m *Model, id, want string) {
	t.Helper()
	note, err := m.Store.Read(context.Background(), id)
	if err != nil || string(note.Content) != want {
		t.Fatalf("read %s: got %q, %v, want %q", id, note.Content, err, want)
	}
}

func TestBusyAutosaveKeepsTyping(t *testing.T) {
	m := dirtySaveModel(t, "type with the lock held: ")
	m.Editor.Mode = "INSERT"
	unlock := holdNotebookLock(t, m)
	assertWaitingForLock(t, m, m.maybeAutosave(time.Now()))
	for _, ch := range "quick x" {
		press(m, ch, string(ch), 0)
	}
	if m.Overlay != "" || !m.Dirty {
		t.Fatalf("autosave took over typing: overlay=%q dirty=%t", m.Overlay, m.Dirty)
	}
	unlock()
	finishNoteWrites(m, m.maybeAutosave(time.Now()))
	assertNoteBytes(t, m, "question.md", "type with the lock held: quick x")
	if m.Dirty || m.WriteGeneration != 1 {
		t.Fatalf("autosave dirty=%t writes=%d, want one write", m.Dirty, m.WriteGeneration)
	}
}

func TestBusySwitchKeepsFirstTargetAndLatestSource(t *testing.T) {
	m := dirtySaveModel(t, "latest ")
	for _, name := range []string{"b.md", "c.md"} {
		if err := os.WriteFile(filepath.Join(m.Store.Repo, name), []byte(name+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	unlock := holdNotebookLock(t, m)
	assertWaitingForLock(t, m, m.openAfterSave("b.md"))
	m.Editor.Mode = "INSERT"
	for _, ch := range "quick x" {
		press(m, ch, string(ch), 0)
	}
	if cmd := m.openAfterSave("c.md"); cmd != nil || !strings.Contains(m.Message, "b.md") || m.Active.ID != "question.md" {
		t.Fatalf("second action replaced first: active=%s message=%q", m.Active.ID, m.Message)
	}
	unlock()
	finishNoteWrites(m, m.maybeAutosave(time.Now()))
	assertNoteBytes(t, m, "question.md", "latest quick x")
	if m.Active.ID != "b.md" || m.Dirty || m.WriteGeneration != 1 || m.notebookWrite != nil {
		t.Fatalf("open completion: active=%s dirty=%t writes=%d", m.Active.ID, m.Dirty, m.WriteGeneration)
	}
}

func TestSaveCompletionLeavesLaterEditsDirty(t *testing.T) {
	m := dirtySaveModel(t, "before")
	if err := os.WriteFile(filepath.Join(m.Store.Repo, "b.md"), []byte("B\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := m.openAfterSave("b.md")
	// A successful result still describes the buffer when the save started.
	m.Editor.Mode = "INSERT"
	press(m, '!', "!", 0)
	next := m.finishNotebookWrite(cmd().(notebookWriteDone))
	assertNoteBytes(t, m, "question.md", "before")
	if m.Active.ID != "question.md" || !m.Dirty || next == nil {
		t.Fatalf("stale save ran the pending switch: active=%s dirty=%t command=%v", m.Active.ID, m.Dirty, next)
	}
	finishNoteWrites(m, next)
	assertNoteBytes(t, m, "question.md", "before!")
	if m.Active.ID != "b.md" || m.Dirty {
		t.Fatalf("latest save did not open target: active=%s dirty=%t", m.Active.ID, m.Dirty)
	}
}

func TestBusySwitchFailuresPreserveSource(t *testing.T) {
	for _, changed := range []bool{false, true} {
		name := "missing destination"
		if changed {
			name = "source revision conflict"
		}
		t.Run(name, func(t *testing.T) {
			m := dirtySaveModel(t, "keep my edits")
			unlock := holdNotebookLock(t, m)
			assertWaitingForLock(t, m, m.openAfterSave("missing.md"))
			unlock()
			if changed {
				if err := os.WriteFile(m.Active.Path, []byte("competing edit"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			finishNoteWrites(m, m.maybeAutosave(time.Now()))
			if m.Active.ID != "question.md" || m.Editor.Value() != "keep my edits" || m.Dirty != changed || m.notebookWrite != nil {
				t.Fatalf("failed switch lost source: active=%s editor=%q dirty=%t", m.Active.ID, m.Editor.Value(), m.Dirty)
			}
			if changed {
				initial := m.DialogMessage
				_, _ = m.update(syncMsg{})
				if m.Overlay != "conflict" || !strings.Contains(initial, "changed") || m.DialogMessage != initial {
					t.Fatalf("sync replaced recovery message: %q to %q", initial, m.DialogMessage)
				}
				assertNoteBytes(t, m, "question.md", "competing edit")
			} else {
				assertNoteBytes(t, m, "question.md", "keep my edits")
				if !strings.Contains(m.Message, "missing.md") {
					t.Fatalf("missing target had no useful error: %q", m.Message)
				}
			}
		})
	}
}

func TestBusyWriteDeadlineAndCancellationPreserveBuffer(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		m := dirtySaveModel(t, "still editing")
		unlock := holdNotebookLock(t, m)
		assertWaitingForLock(t, m, m.action("save"))
		if cancel {
			_, _ = m.update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		} else {
			_, _ = m.update(tickMsg(m.notebookWrite.deadline))
		}
		unlock()
		if m.notebookWrite != nil || m.Overlay != "" || m.Editor.Value() != "still editing" || !m.Dirty {
			t.Fatalf("cancel=%t lost editor state: overlay=%q dirty=%t", cancel, m.Overlay, m.Dirty)
		}
	}
}

func TestSaveFirstActionsWaitForLock(t *testing.T) {
	for _, tc := range []struct {
		name   string
		action func(*Model) tea.Cmd
		check  func(*Model) bool
	}{
		{"explicit save", func(m *Model) tea.Cmd { return m.action("save") }, func(m *Model) bool { return m.Overlay == "" }},
		{"new form", func(m *Model) tea.Cmd { return m.action("new") }, func(m *Model) bool { return m.Overlay == "new" }},
		{"tags form", func(m *Model) tea.Cmd { return m.action("tags") }, func(m *Model) bool { return m.Overlay == "tags" }},
		{"refresh", func(m *Model) tea.Cmd { return m.action("refresh") }, func(m *Model) bool { return len(m.Notes) == 2 }},
		{"sync", func(m *Model) tea.Cmd { return m.action("sync") }, func(m *Model) bool { return m.SyncRunning && m.SyncGeneration == 1 }},
		{"search shortcut", func(m *Model) tea.Cmd { return m.action("search") }, func(m *Model) bool { return m.Focus == "search" && m.SearchMode == "INPUT" }},
		{"next pane", func(m *Model) tea.Cmd {
			_, _ = m.update(tea.KeyPressMsg{Code: 'w', Mod: tea.ModCtrl})
			_, cmd := m.update(tea.KeyPressMsg{Code: 'w', Text: "w"})
			return cmd
		}, func(m *Model) bool { return m.Focus == "search" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := dirtySaveModel(t, "unsaved work")
			if err := os.WriteFile(filepath.Join(m.Store.Repo, "external.md"), []byte("new external note"), 0600); err != nil {
				t.Fatal(err)
			}
			unlock := holdNotebookLock(t, m)
			assertWaitingForLock(t, m, tc.action(m))
			if m.Focus != "editor" || m.Overlay != "" || !m.Dirty || m.SyncRunning {
				t.Fatalf("save-first action ran before its save: focus=%s overlay=%s dirty=%t", m.Focus, m.Overlay, m.Dirty)
			}
			unlock()
			finishNoteWrites(m, m.maybeAutosave(time.Now()))
			if m.Dirty || m.notebookWrite != nil || m.WriteGeneration != 1 || !tc.check(m) {
				t.Fatalf("action did not finish once: focus=%s overlay=%s dirty=%t writes=%d message=%q", m.Focus, m.Overlay, m.Dirty, m.WriteGeneration, m.Message)
			}
			assertNoteBytes(t, m, "question.md", "unsaved work")
		})
	}
}

func TestNotebookMutationsWaitForLock(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(*Model)
		submit  func(*Model) tea.Cmd
		check   func(*Model) bool
	}{
		{"create", func(m *Model) {
			m.openNew()
			m.Fields[0].SetValue("Lock example")
			m.Field = 2
		}, func(m *Model) tea.Cmd {
			_, cmd := m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
			return cmd
		}, func(m *Model) bool { return strings.Contains(m.Active.ID, "-lock-example.md") && len(m.Notes) == 2 }},
		{"journal", func(*Model) {}, func(m *Model) tea.Cmd {
			return m.action("journal")
		}, func(m *Model) bool { return strings.HasPrefix(m.Active.ID, "journal/") && len(m.Notes) == 2 }},
		{"tags", func(m *Model) {
			m.openTags()
			m.Prompt.SetValue("held")
		}, func(m *Model) tea.Cmd {
			_, cmd := m.update(tea.KeyPressMsg{Code: tea.KeyEnter})
			return cmd
		}, func(m *Model) bool {
			return m.Active.ID == "question.md" && strings.Contains(string(m.Active.Content), "#held")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.focus("editor")
			unlock := holdNotebookLock(t, m)
			tc.prepare(m)
			assertWaitingForLock(t, m, tc.submit(m))
			if m.Active.ID != "question.md" || m.WriteGeneration != 0 {
				t.Fatal("mutation ran while the lock was held")
			}
			unlock()
			finishNoteWrites(m, m.maybeAutosave(time.Now()))
			if m.notebookWrite != nil || m.WriteGeneration != 1 || !tc.check(m) {
				t.Fatalf("mutation did not finish once: active=%s writes=%d message=%q", m.Active.ID, m.WriteGeneration, m.Message)
			}
		})
	}
}

func TestCreateDoesNotRepeatAfterOpeningFails(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.openNew()
	cmd := m.createNote(notebook.NewOptions{Title: "created then removed"})
	done := cmd().(notebookWriteDone)
	if done.result.err != nil {
		t.Fatal(done.result.err)
	}
	if err := os.Remove(done.result.note.Path); err != nil {
		t.Fatal(err)
	}
	if cmd := m.finishNotebookWrite(done); cmd != nil || m.notebookWrite != nil {
		t.Fatalf("completed mutation was restarted: %v", cmd)
	}
	if m.Active.ID != "question.md" || m.WriteGeneration != 1 || !strings.Contains(m.Message, "Could not open it") {
		t.Fatalf("post-create failure lost original state: active=%s writes=%d message=%q", m.Active.ID, m.WriteGeneration, m.Message)
	}
}

func TestCanceledCommittedCreateFinishesOnce(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.openNew()
	cmd := m.createNote(notebook.NewOptions{Title: "canceled after commit", Now: time.Now()})
	if cmd == nil || m.notebookWrite == nil {
		t.Fatal("create did not start")
	}
	done, ok := cmd().(notebookWriteDone)
	if !ok {
		t.Fatalf("create command returned %T", cmd())
	}
	if done.result.err != nil || !done.result.committed || done.result.note.ID == "" {
		t.Fatalf("create result = %+v, want a committed note", done.result)
	}
	// The cancel key can race a completed worker before Bubble Tea delivers its
	// result. The disk mutation must still get its one UI finalization.
	m.notebookWrite.canceled = true
	if next := m.finishNotebookWrite(done); next != nil {
		t.Fatalf("committed cancellation returned another command: %v", next)
	}
	if m.notebookWrite != nil || m.Overlay != "" || m.Active == nil || m.Active.ID != done.result.note.ID {
		t.Fatalf("committed cancellation left stale UI: pending=%v overlay=%q active=%v", m.notebookWrite != nil, m.Overlay, m.Active)
	}
	notes, err := m.Store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 2 {
		t.Fatalf("committed create was repeated or hidden: %d notes", len(notes))
	}
}

func TestCanceledCommittedJournalLeavesLaterSourceEditsDirty(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	cmd := m.openJournal()
	if cmd == nil || m.notebookWrite == nil {
		t.Fatal("journal action did not start")
	}
	done, ok := cmd().(notebookWriteDone)
	if !ok {
		t.Fatalf("journal command returned %T", cmd())
	}
	if done.result.err != nil || !done.result.committed || done.result.note.ID == "" {
		t.Fatalf("journal result = %+v, want a committed journal", done.result)
	}
	m.Editor.Mode = "INSERT"
	press(m, '!', "!", 0)
	m.notebookWrite.canceled = true
	if next := m.finishNotebookWrite(done); next != nil {
		t.Fatalf("canceled journal returned another command: %v", next)
	}
	if m.notebookWrite != nil || m.Active == nil || m.Active.ID != "question.md" || !m.Dirty || !strings.Contains(m.Editor.Value(), "!") {
		t.Fatalf("canceled journal changed source lifecycle: pending=%v active=%v dirty=%t value=%q", m.notebookWrite != nil, m.Active, m.Dirty, m.Editor.Value())
	}
	if _, err := os.Stat(filepath.Join(m.Store.Repo, done.result.note.ID)); err != nil {
		t.Fatalf("committed journal disappeared: %v", err)
	}
}

func TestStaleWriteCompletionDoesNotInstallWrongNote(t *testing.T) {
	m := dirtySaveModel(t, "stale source")
	if err := os.WriteFile(filepath.Join(m.Store.Repo, "other.md"), []byte("other\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := m.action("save")
	if cmd == nil {
		t.Fatal("save did not start")
	}
	done, ok := cmd().(notebookWriteDone)
	if !ok {
		t.Fatalf("save command returned %T", cmd())
	}
	// Simulate a replacement editor arriving before the worker result. Normal
	// update paths use the same identity guard when a reload/switch wins the
	// race.
	m.Dirty = false
	if err := m.open("other.md"); err != nil {
		t.Fatal(err)
	}
	otherRevision := m.Saved
	if next := m.finishNotebookWrite(done); next != nil {
		t.Fatalf("stale completion returned a command: %v", next)
	}
	if m.Active == nil || m.Active.ID != "other.md" || m.Saved != otherRevision || m.Dirty {
		t.Fatalf("stale completion replaced current note: active=%v dirty=%t", m.Active, m.Dirty)
	}
	if got := m.PendingWrites["question.md"]; got == 0 {
		t.Fatalf("committed stale source was not retained as pending: %+v", m.PendingWrites)
	}
}

func TestTagReloadConflictDoesNotFinalizeMutation(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.openTags()
	m.Prompt.SetValue("new-tag")
	if cmd := m.applyTags(); cmd == nil || m.notebookWrite == nil {
		t.Fatal("tag edit did not start")
	}
	p := m.notebookWrite
	done := notebookWriteDone{
		request: p,
		result: notebookWriteResult{
			id:         "question.md",
			note:       *m.Active,
			changed:    true,
			committed:  true,
			noteLoaded: true,
			err:        notebook.ErrChanged,
		},
	}
	if next := m.finishNotebookWrite(done); next != nil {
		t.Fatalf("tag conflict returned a follow-up command: %v", next)
	}
	if m.notebookWrite != nil || m.Active == nil || m.Active.ID != "question.md" || m.Overlay != "tags" || !strings.Contains(m.DialogMessage, "Could not reload it") {
		t.Fatalf("tag reload conflict finalized or discarded recovery: pending=%v active=%v overlay=%q message=%q", m.notebookWrite != nil, m.Active, m.Overlay, m.DialogMessage)
	}
}

func TestExplicitActionWaitsBehindAutosaveButSecondExplicitIsRejected(t *testing.T) {
	m := dirtySaveModel(t, "waiting source")
	for _, id := range []string{"b.md", "c.md"} {
		if err := os.WriteFile(filepath.Join(m.Store.Repo, id), []byte(id+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	unlock := holdNotebookLock(t, m)
	autosave := m.maybeAutosave(time.Now())
	assertWaitingForLock(t, m, autosave)
	first := m.openAfterSave("b.md")
	if first == nil || m.notebookWrite == nil || m.notebookWrite.action.label != "open b.md" {
		t.Fatalf("first explicit action did not coalesce with autosave: cmd=%v pending=%v", first, m.notebookWrite)
	}
	assertWaitingForLock(t, m, first)
	if second := m.openAfterSave("c.md"); second != nil || !strings.Contains(m.Message, "open b.md") {
		t.Fatalf("second explicit action replaced first: cmd=%v message=%q", second, m.Message)
	}
	unlock()
	finishNoteWrites(m, m.maybeAutosave(time.Now()))
	if m.Active == nil || m.Active.ID != "b.md" {
		t.Fatalf("coalesced action opened wrong note: %v", m.Active)
	}
}
