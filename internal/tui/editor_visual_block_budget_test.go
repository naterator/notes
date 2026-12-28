//go:build !plan9

package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func visualBlockLimitText(size int) string {
	return limitFixtureText("a\nb\n", size)
}

func visualBlockLimitModel(t *testing.T, content string) *Model {
	t.Helper()
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.Text = []rune(content)
	m.Editor.Pos = 0
	m.Editor.Undo, m.Editor.Redo = nil, nil
	m.Editor.undoBytes, m.Editor.redoBytes = 0, 0
	m.Editor.rev++
	m.Editor.displayCacheSet = false
	m.Dirty = false
	return m
}

func startTwoRowVisualBlockInsert(t *testing.T, m *Model) {
	t.Helper()
	press(m, 'v', "", tea.ModCtrl)
	if m.Editor.Mode != "VISUAL_BLOCK" {
		t.Fatalf("Ctrl+V reached %s", m.Editor.Mode)
	}
	press(m, 'j', "j", 0)
	press(m, 'I', "I", 0)
	if m.Editor.blockInput == nil || m.Editor.Mode != "INSERT" {
		t.Fatalf("block insert did not stage input: mode=%s block=%v", m.Editor.Mode, m.Editor.blockInput != nil)
	}
}

func TestVisualBlockInsertRejectsOversizedAggregateBeforeChangingRow(t *testing.T) {
	original := visualBlockLimitText(maxEditable - 1)
	m := visualBlockLimitModel(t, original)
	m.Editor.Undo = []editorSnapshot{{Text: "older", Pos: 0}}
	m.Editor.undoBytes = len("older")
	m.Editor.Redo = []editorSnapshot{{Text: "redo", Pos: 0}}
	m.Editor.redoBytes = len("redo")
	rev := m.Editor.Revision()
	startTwoRowVisualBlockInsert(t, m)
	if m.Editor.Revision() != rev || m.Editor.Value() != original {
		t.Fatal("entering block insert changed the buffer or revision")
	}
	press(m, 'z', "z", 0)
	if got := m.Editor.Value(); got != original || m.Editor.Revision() != rev || m.Dirty {
		t.Fatalf("rejected key changed state: len=%d rev=%d/%d dirty=%t", len(got), m.Editor.Revision(), rev, m.Dirty)
	}
	if !strings.Contains(m.Message, "2 MiB") || !strings.Contains(m.Message, "limit") {
		t.Fatalf("oversized block key notice = %q", m.Message)
	}
	if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != "older" || m.Editor.undoBytes != len("older") ||
		len(m.Editor.Redo) != 1 || m.Editor.Redo[0].Text != "redo" || m.Editor.redoBytes != len("redo") {
		t.Fatalf("rejected key changed history: undo=%d/%d redo=%d/%d", len(m.Editor.Undo), m.Editor.undoBytes, len(m.Editor.Redo), m.Editor.redoBytes)
	}
	press(m, tea.KeyEsc, "", 0)
	if got := m.Editor.Value(); got != original || m.Editor.Revision() != rev || m.Dirty || m.Editor.Mode != "NORMAL" || m.Editor.blockInput != nil {
		t.Fatalf("escape after rejection changed state: len=%d rev=%d/%d dirty=%t mode=%s", len(got), m.Editor.Revision(), rev, m.Dirty, m.Editor.Mode)
	}
	if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != "older" || m.Editor.undoBytes != len("older") ||
		len(m.Editor.Redo) != 1 || m.Editor.Redo[0].Text != "redo" || m.Editor.redoBytes != len("redo") {
		t.Fatalf("escape after rejection changed history: undo=%d/%d redo=%d/%d", len(m.Editor.Undo), m.Editor.undoBytes, len(m.Editor.Redo), m.Editor.redoBytes)
	}
}

func TestVisualBlockInsertRejectsOversizedPasteAndPreservesDirty(t *testing.T) {
	original := visualBlockLimitText(maxEditable - 1)
	m := visualBlockLimitModel(t, original)
	m.Dirty = true
	m.Editor.Undo = []editorSnapshot{{Text: "older", Pos: 0}}
	m.Editor.undoBytes = len("older")
	m.Editor.Redo = []editorSnapshot{{Text: "redo", Pos: 0}}
	m.Editor.redoBytes = len("redo")
	rev := m.Editor.Revision()
	startTwoRowVisualBlockInsert(t, m)
	_, cmd := m.Update(tea.PasteMsg{Content: "z"})
	finishNoteWrites(m, cmd)
	if got := m.Editor.Value(); got != original || m.Editor.Revision() != rev || !m.Dirty {
		t.Fatalf("rejected paste changed state: len=%d rev=%d/%d dirty=%t", len(got), m.Editor.Revision(), rev, m.Dirty)
	}
	if !strings.Contains(m.Message, "2 MiB") {
		t.Fatalf("oversized block paste notice = %q", m.Message)
	}
	if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != "older" || m.Editor.undoBytes != len("older") ||
		len(m.Editor.Redo) != 1 || m.Editor.Redo[0].Text != "redo" || m.Editor.redoBytes != len("redo") {
		t.Fatalf("rejected paste changed history: undo=%d/%d redo=%d/%d", len(m.Editor.Undo), m.Editor.undoBytes, len(m.Editor.Redo), m.Editor.redoBytes)
	}
	press(m, tea.KeyEsc, "", 0)
	if got := m.Editor.Value(); got != original || m.Editor.Revision() != rev || !m.Dirty || len(m.Editor.Undo) != 1 || len(m.Editor.Redo) != 1 {
		t.Fatalf("escape after rejected paste changed state: len=%d rev=%d/%d dirty=%t undo=%d redo=%d", len(got), m.Editor.Revision(), rev, m.Dirty, len(m.Editor.Undo), len(m.Editor.Redo))
	}
}

func TestVisualBlockInsertExactFitMultibyteAndPaste(t *testing.T) {
	t.Run("ascii exact fit by key", func(t *testing.T) {
		original := visualBlockLimitText(maxEditable - 2)
		m := visualBlockLimitModel(t, original)
		startTwoRowVisualBlockInsert(t, m)
		press(m, 'z', "z", 0)
		press(m, tea.KeyEsc, "", 0)
		want := "za\nzb\n" + limitFixtureText("", maxEditable-6)
		if got := m.Editor.Value(); got != want || len(got) != maxEditable || !m.Dirty || m.Editor.blockInput != nil {
			t.Fatalf("exact-fit block insert: len=%d dirty=%t block=%v", len(got), m.Dirty, m.Editor.blockInput != nil)
		}
		if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != original {
			t.Fatalf("exact-fit block insert undo entries = %d, want one pre-block snapshot", len(m.Editor.Undo))
		}
	})
	t.Run("multibyte exact fit by paste", func(t *testing.T) {
		original := visualBlockLimitText(maxEditable - 4)
		m := visualBlockLimitModel(t, original)
		startTwoRowVisualBlockInsert(t, m)
		rev := m.Editor.Revision()
		_, cmd := m.Update(tea.PasteMsg{Content: "é"})
		finishNoteWrites(m, cmd)
		filler := limitFixtureText("", maxEditable-8)
		preview := "éa\nb\n" + filler
		if got := m.Editor.Value(); got != preview || m.Editor.Revision() != rev || m.Dirty {
			t.Fatalf("multibyte paste preview = %q len=%d rev=%d/%d dirty=%t", got[:6], len(got), m.Editor.Revision(), rev, m.Dirty)
		}
		press(m, tea.KeyEsc, "", 0)
		want := "éa\néb\n" + filler
		if got := m.Editor.Value(); got != want || len(got) != maxEditable || !m.Dirty || len(m.Editor.Undo) != 1 {
			t.Fatalf("multibyte exact-fit block paste: len=%d dirty=%t undo=%d", len(got), m.Dirty, len(m.Editor.Undo))
		}
	})
	t.Run("multibyte one byte over by key", func(t *testing.T) {
		original := visualBlockLimitText(maxEditable - 3)
		m := visualBlockLimitModel(t, original)
		m.Editor.Undo = []editorSnapshot{{Text: "older", Pos: 0}}
		m.Editor.undoBytes = len("older")
		m.Editor.Redo = []editorSnapshot{{Text: "redo", Pos: 0}}
		m.Editor.redoBytes = len("redo")
		rev := m.Editor.Revision()
		startTwoRowVisualBlockInsert(t, m)
		press(m, 'é', "é", 0)
		if got := m.Editor.Value(); got != original || m.Editor.Revision() != rev || m.Dirty || !strings.Contains(m.Message, "2 MiB") {
			t.Fatalf("rejected multibyte block input: len=%d rev=%d/%d dirty=%t message=%q", len(got), m.Editor.Revision(), rev, m.Dirty, m.Message)
		}
		if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != "older" || m.Editor.undoBytes != len("older") ||
			len(m.Editor.Redo) != 1 || m.Editor.Redo[0].Text != "redo" || m.Editor.redoBytes != len("redo") {
			t.Fatalf("rejected multibyte block changed history: undo=%d/%d redo=%d/%d", len(m.Editor.Undo), m.Editor.undoBytes, len(m.Editor.Redo), m.Editor.redoBytes)
		}
		press(m, tea.KeyEsc, "", 0)
		if got := m.Editor.Value(); got != original || m.Editor.Revision() != rev || m.Dirty || len(m.Editor.Undo) != 1 || len(m.Editor.Redo) != 1 {
			t.Fatal("escape after rejected multibyte block changed state")
		}
	})
}

func TestVisualBlockInsertDoesNotAutosavePartialBlock(t *testing.T) {
	original := visualBlockLimitText(maxEditable - 2)
	m := visualBlockLimitModel(t, original)
	m.Dirty = true
	m.LastEdit = time.Now().Add(-time.Hour)
	notePath := filepath.Join(m.Store.Repo, "question.md")
	before, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	startTwoRowVisualBlockInsert(t, m)
	press(m, 'z', "z", 0)
	if got := m.Editor.Value(); !strings.HasPrefix(got, "za\nb\n") {
		t.Fatalf("valid staged key was not previewed on the first row: %q", got[:4])
	}
	if cmd := m.maybeAutosave(time.Now()); cmd != nil || m.notebookWrite != nil {
		t.Fatal("autosave ran while a Visual Block insert was staged")
	}
	after, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("mid-block autosave wrote the partial first row to disk")
	}
	press(m, 'y', "y", 0)
	if !strings.Contains(m.Message, "2 MiB") {
		t.Fatalf("second char should be rejected over aggregate limit: %q", m.Message)
	}
	if got := m.Editor.Value(); !strings.HasPrefix(got, "za\nb\n") {
		t.Fatal("rejected second char altered the valid staged prefix")
	}
	press(m, tea.KeyEsc, "", 0)
	want := "za\nzb\n" + limitFixtureText("", maxEditable-6)
	if got := m.Editor.Value(); got != want || len(got) != maxEditable || !m.Dirty {
		t.Fatalf("staged exact-fit block = len %d dirty=%t", len(got), m.Dirty)
	}
	if err := m.save(); err != nil {
		t.Fatalf("staged exact-fit block did not save: %v", err)
	}
	assertNoteBytes(t, m, "question.md", want)
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatal("staged block did not undo in one step")
	}
}

func TestVisualBlockInsertPreservesNormalInsertKeys(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("ab\nab\n", 0)
	m.Dirty = false
	startTwoRowVisualBlockInsert(t, m)
	press(m, 'x', "x", 0)
	press(m, tea.KeyLeft, "", 0) // left arrow: moves before x in the staged insert
	press(m, 'z', "z", 0)
	press(m, tea.KeyEsc, "", 0)
	if got := m.Editor.Value(); got != "zxab\nzxab\n" || !m.Dirty {
		t.Fatalf("x Left z Esc = %q, dirty=%t, want zx on both rows", got, m.Dirty)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != "ab\nab\n" {
		t.Fatalf("undo after left-moved block = %q", got)
	}

	// Enter keeps ordinary Insert meaning instead of being silently ignored.
	m.Editor.Pos = 0
	startTwoRowVisualBlockInsert(t, m)
	press(m, tea.KeyEnter, "", 0)
	press(m, tea.KeyEsc, "", 0)
	if got := m.Editor.Value(); got != "\nab\nab\n" || strings.Contains(m.Message, "single-line") {
		t.Fatalf("Enter in block insert = %q message=%q", got, m.Message)
	}
}

func savedVisualBlockModel(t *testing.T, content string) *Model {
	t.Helper()
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.Text = []rune(content)
	m.Editor.Pos = 0
	m.Editor.rev++
	m.Editor.displayCacheSet = false
	m.Editor.Undo, m.Editor.Redo = nil, nil
	m.Editor.undoBytes, m.Editor.redoBytes = 0, 0
	m.Dirty = true
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	if m.Dirty {
		t.Fatal("baseline save did not clear dirty state")
	}
	return m
}

func TestVisualBlockInsertCtrlGLeaderCommitsWholeBlock(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  rune
	}{
		{name: "save and quit", key: 'q'},
		{name: "save", key: 's'},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := savedVisualBlockModel(t, "a\nb\n")
			startTwoRowVisualBlockInsert(t, m)
			press(m, 'z', "z", 0)
			if m.Editor.Value() != "za\nb\n" || m.Dirty || len(m.Editor.Undo) != 0 {
				t.Fatalf("provisional block input: value=%q dirty=%t undo=%d", m.Editor.Value(), m.Dirty, len(m.Editor.Undo))
			}
			press(m, 'g', "", tea.ModCtrl)
			if !m.Leader || m.Editor.blockInput != nil || m.Editor.Mode != "NORMAL" || m.Editor.Value() != "za\nzb\n" || !m.Dirty {
				t.Fatalf("Ctrl+G did not commit block: leader=%t block=%v mode=%s value=%q dirty=%t", m.Leader, m.Editor.blockInput != nil, m.Editor.Mode, m.Editor.Value(), m.Dirty)
			}
			assertNoteBytes(t, m, "question.md", "a\nb\n")
			press(m, tc.key, string(tc.key), 0)
			assertNoteBytes(t, m, "question.md", "za\nzb\n")
			if m.Leader {
				t.Fatal("leader remained active after action")
			}
		})
	}
}

func TestVisualBlockInsertReconcileAndBackgroundSyncPreserveInProgressText(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("a\nb\n", 0)
	m.Dirty = false
	startTwoRowVisualBlockInsert(t, m)
	press(m, 'z', "z", 0)
	if m.Editor.Value() != "za\nb\n" || m.Dirty {
		t.Fatalf("provisional input = %q dirty=%t", m.Editor.Value(), m.Dirty)
	}
	if err := m.reconcileActive(); err != nil {
		t.Fatal(err)
	}
	if got := m.Editor.Value(); got != "za\nb\n" {
		t.Fatalf("reconcile dropped in-progress block text: %q", got)
	}
	if !m.dialogPausesSync() {
		t.Fatal("background sync is not paused during Visual Block insert")
	}
	m.Config.Git.AutoSync = true
	m.NextDue = time.Time{}
	m.Update(tickMsg(time.Now()))
	if m.Editor.Value() != "za\nb\n" || m.SyncRunning || m.notebookWrite != nil {
		t.Fatalf("background tick dropped or saved provisional block: value=%q syncing=%t write=%v", m.Editor.Value(), m.SyncRunning, m.notebookWrite != nil)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if got := m.Editor.Value(); got != "za\nb\n" {
		t.Fatalf("refresh dropped in-progress block text: %q", got)
	}
	press(m, tea.KeyEsc, "", 0)
	if got := m.Editor.Value(); got != "za\nzb\n" || !m.Dirty {
		t.Fatalf("committed block after paused sync = %q dirty=%t", got, m.Dirty)
	}
}

func TestVisualBlockInsertFocusAndExplicitActionsCommitWholeBlock(t *testing.T) {
	t.Run("focus change", func(t *testing.T) {
		m := savedVisualBlockModel(t, "a\nb\n")
		startTwoRowVisualBlockInsert(t, m)
		press(m, 'z', "z", 0)
		m.focus("tree")
		if got := m.Editor.Value(); got != "za\nzb\n" || !m.Dirty || m.Editor.blockInput != nil || len(m.Editor.Undo) != 1 || m.Focus != "tree" {
			t.Fatalf("focus change: value=%q dirty=%t block=%v focus=%s undo=%d", got, m.Dirty, m.Editor.blockInput != nil, m.Focus, len(m.Editor.Undo))
		}
	})
	t.Run("explicit save", func(t *testing.T) {
		m := savedVisualBlockModel(t, "a\nb\n")
		startTwoRowVisualBlockInsert(t, m)
		press(m, 'z', "z", 0)
		finishNoteWrites(m, m.action("save"))
		if got := m.Editor.Value(); got != "za\nzb\n" || m.Dirty || m.Editor.blockInput != nil {
			t.Fatalf("explicit save: value=%q dirty=%t block=%v", got, m.Dirty, m.Editor.blockInput != nil)
		}
		assertNoteBytes(t, m, "question.md", "za\nzb\n")
	})
	t.Run("mouse tree click", func(t *testing.T) {
		m := savedVisualBlockModel(t, "a\nb\n")
		startTwoRowVisualBlockInsert(t, m)
		press(m, 'z', "z", 0)
		_ = m.View()
		frame := m.pointerFrame.tree
		m.Update(tea.MouseClickMsg{X: frame.Min.X + 1, Y: frame.Min.Y, Button: tea.MouseLeft})
		if got := m.Editor.Value(); got != "za\nzb\n" || !m.Dirty || m.Editor.blockInput != nil || len(m.Editor.Undo) != 1 {
			t.Fatalf("tree click: value=%q dirty=%t block=%v undo=%d", got, m.Dirty, m.Editor.blockInput != nil, len(m.Editor.Undo))
		}
	})
	t.Run("opening the all-notes picker commits the whole block without saving", func(t *testing.T) {
		m := savedVisualBlockModel(t, "a\nb\n")
		startTwoRowVisualBlockInsert(t, m)
		press(m, 'z', "z", 0)
		if m.Editor.blockInput == nil {
			t.Fatal("fixture did not stage a visual block insert")
		}
		pressLeaderKey(m, 'a')
		if m.Overlay != "command" || m.picker.kind != pickerNotebook {
			t.Fatalf("leader a opened overlay=%q kind=%v", m.Overlay, m.picker.kind)
		}
		if got := m.Editor.Value(); got != "za\nzb\n" || !m.Dirty || m.Editor.blockInput != nil || len(m.Editor.Undo) != 1 {
			t.Fatalf("picker open: value=%q dirty=%t block=%v undo=%d", got, m.Dirty, m.Editor.blockInput != nil, len(m.Editor.Undo))
		}
		press(m, tea.KeyEsc, "", 0)
		if m.Overlay != "" || m.Focus != "editor" || m.Editor.Value() != "za\nzb\n" || !m.Dirty {
			t.Fatalf("dismiss picker: overlay=%q focus=%q value=%q dirty=%t", m.Overlay, m.Focus, m.Editor.Value(), m.Dirty)
		}
	})
	t.Run("mouse double click and drag", func(t *testing.T) {
		m := savedVisualBlockModel(t, "a\nb\n")
		startTwoRowVisualBlockInsert(t, m)
		press(m, 'z', "z", 0)
		_ = m.View()
		origin := m.pointerFrame.editor.Min
		m.Update(tea.MouseClickMsg{X: origin.X, Y: origin.Y, Button: tea.MouseLeft})
		m.Update(tea.MouseMotionMsg{X: origin.X + 1, Y: origin.Y, Button: tea.MouseLeft})
		if got := m.Editor.Value(); got != "za\nzb\n" || !m.Dirty || m.Editor.blockInput != nil || len(m.Editor.Undo) != 1 {
			t.Fatalf("mouse selection: value=%q dirty=%t block=%v undo=%d", got, m.Dirty, m.Editor.blockInput != nil, len(m.Editor.Undo))
		}
	})
}

func TestVisualBlockInsertCommitsBeforeSubstitutionSnapshot(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("a\nb\n", 0)
	m.Dirty = false
	startTwoRowVisualBlockInsert(t, m)
	press(m, 'z', "z", 0)
	if got := m.Editor.Value(); got != "za\nb\n" {
		t.Fatalf("provisional block = %q", got)
	}
	if err := m.startSubstitution(1, 2, exSubstitution{"a", "A"}, "g"); err != nil {
		t.Fatal(err)
	}
	if got := m.Editor.Value(); got != "zA\nzb\n" || m.Editor.blockInput != nil || !m.Dirty || len(m.Editor.Undo) != 2 {
		t.Fatalf("substitution snapshot lost block: value=%q block=%v dirty=%t undo=%d", got, m.Editor.blockInput != nil, m.Dirty, len(m.Editor.Undo))
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != "za\nzb\n" {
		t.Fatalf("undo after substitution = %q, want committed block", got)
	}
}

func TestVisualBlockInsertSurvivesBackgroundSyncMessages(t *testing.T) {
	for _, tc := range []struct {
		name string
		msg  syncMsg
		exit bool
	}{
		{name: "success", msg: syncMsg{}},
		{name: "skipped", msg: syncMsg{skipped: true, dueAfter: time.Minute}},
		{name: "exit after success", msg: syncMsg{}, exit: true},
		{name: "exit after skipped", msg: syncMsg{skipped: true, dueAfter: time.Minute}, exit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.focus("editor")
			m.Editor.replaceText("a\nb\n", 0)
			m.Dirty = false
			startTwoRowVisualBlockInsert(t, m)
			press(m, 'z', "z", 0)
			rev := m.Editor.Revision()
			if got := m.Editor.Value(); got != "za\nb\n" || m.Editor.Mode != "INSERT" || m.Editor.blockInput == nil {
				t.Fatalf("provisional block: value=%q mode=%s block=%v", got, m.Editor.Mode, m.Editor.blockInput != nil)
			}
			m.SyncRunning = true
			m.SyncGeneration = m.WriteGeneration
			m.ExitAfterSync = tc.exit
			_, cmd := m.update(tc.msg)
			if cmd != nil {
				t.Fatal("sync message returned a command instead of deferring or canceling exit")
			}
			if got := m.Editor.Value(); got != "za\nb\n" || m.Editor.Mode != "INSERT" || m.Editor.blockInput == nil ||
				m.Editor.Revision() != rev || m.Dirty || m.SyncRunning || m.ExitAfterSync {
				t.Fatalf("sync message disturbed staged block: value=%q mode=%s block=%v rev=%d/%d dirty=%t syncing=%t exit=%t",
					got, m.Editor.Mode, m.Editor.blockInput != nil, m.Editor.Revision(), rev, m.Dirty, m.SyncRunning, m.ExitAfterSync)
			}
			if !tc.exit && !m.SyncPending {
				t.Fatal("staged block was not treated as pending local edits")
			}
			if tc.exit && !strings.Contains(m.Message, "Exit canceled") {
				t.Fatalf("exit-after-sync message = %q", m.Message)
			}
			// The next key must still be Insert text, not a Normal-mode command.
			press(m, 'y', "y", 0)
			if got := m.Editor.Value(); got != "zya\nb\n" || m.Editor.Mode != "INSERT" || m.Editor.blockInput == nil {
				t.Fatalf("after sync message next key = %q mode=%s", got, m.Editor.Mode)
			}
			press(m, tea.KeyEsc, "", 0)
			if got := m.Editor.Value(); got != "zya\nzyb\n" || m.Editor.Mode != "NORMAL" || !m.Dirty || len(m.Editor.Undo) != 1 {
				t.Fatalf("committed block after sync message = %q mode=%s dirty=%t undo=%d", got, m.Editor.Mode, m.Dirty, len(m.Editor.Undo))
			}
		})
	}
}

func TestVisualBlockInsertPassiveMouseAndSameFocusKeepStaging(t *testing.T) {
	m := savedVisualBlockModel(t, "a\nb\n")
	startTwoRowVisualBlockInsert(t, m)
	press(m, 'z', "z", 0)
	rev := m.Editor.Revision()
	_ = m.View()
	origin := m.pointerFrame.editor.Min
	m.Update(tea.MouseMotionMsg{X: origin.X + 1, Y: origin.Y})
	m.Update(tea.MouseReleaseMsg{X: origin.X + 1, Y: origin.Y, Button: tea.MouseLeft})
	m.focus("editor")
	if got := m.Editor.Value(); got != "za\nb\n" || m.Editor.Mode != "INSERT" || m.Editor.blockInput == nil || m.Dirty || m.Editor.Revision() != rev {
		t.Fatalf("passive mouse/same focus committed staged block: value=%q mode=%s block=%v dirty=%t rev=%d/%d",
			got, m.Editor.Mode, m.Editor.blockInput != nil, m.Dirty, m.Editor.Revision(), rev)
	}
	press(m, tea.KeyEsc, "", 0)
	if got := m.Editor.Value(); got != "za\nzb\n" || !m.Dirty || len(m.Editor.Undo) != 1 {
		t.Fatalf("Escape after passive events = %q dirty=%t undo=%d", got, m.Dirty, len(m.Editor.Undo))
	}
}

func TestVisualBlockCompletionHonorsAggregateByteLimit(t *testing.T) {
	const prefix = "a alpha\nb\n"
	for _, tc := range []struct {
		name       string
		size       int
		wantNotice bool
	}{
		// The completed single row fits, but repeating it on both rows would
		// exceed the aggregate editor limit.
		{name: "reject over budget", size: maxEditable - 6, wantNotice: true},
		{name: "exact fit", size: maxEditable - 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := limitFixtureText(prefix, tc.size)
			filler := strings.TrimPrefix(original, prefix)
			m := visualBlockLimitModel(t, original)
			rev := m.Editor.Revision()
			startTwoRowVisualBlockInsert(t, m)
			press(m, 'a', "a", 0)
			preview := "aa alpha\nb\n" + filler
			if got := m.Editor.Value(); got != preview || m.Editor.Revision() != rev || m.Dirty {
				t.Fatalf("prefix insert preview: len=%d dirty=%t rev=%d/%d", len(got), m.Dirty, m.Editor.Revision(), rev)
			}
			press(m, 'n', "", tea.ModCtrl)
			if tc.wantNotice {
				if got := m.Editor.Value(); got != preview || m.Editor.Revision() != rev || m.Dirty || !strings.Contains(m.Message, "2 MiB") || len(m.Editor.Undo) != 0 {
					t.Fatalf("rejected completion changed state: len=%d dirty=%t rev=%d/%d message=%q undo=%d", len(got), m.Dirty, m.Editor.Revision(), rev, m.Message, len(m.Editor.Undo))
				}
				press(m, tea.KeyEsc, "", 0)
				want := "aa alpha\nab\n" + filler
				if got := m.Editor.Value(); got != want || len(got) != tc.size+2 || !m.Dirty || len(m.Editor.Undo) != 1 {
					t.Fatalf("commit after rejected completion: len=%d (want %d) dirty=%t undo=%d", len(got), tc.size+2, m.Dirty, len(m.Editor.Undo))
				}
				return
			}
			completed := "alphaa alpha\nb\n" + filler
			if got := m.Editor.Value(); got != completed || m.Editor.Revision() != rev || m.Dirty || strings.Contains(m.Message, "2 MiB") {
				t.Fatalf("exact-fit completion preview: len=%d dirty=%t rev=%d/%d message=%q", len(got), m.Dirty, m.Editor.Revision(), rev, m.Message)
			}
			press(m, tea.KeyEsc, "", 0)
			want := "alphaa alpha\nalphab\n" + filler
			if got := m.Editor.Value(); got != want || len(got) != maxEditable || !m.Dirty || len(m.Editor.Undo) != 1 {
				t.Fatalf("exact-fit completion commit: len=%d dirty=%t undo=%d", len(got), m.Dirty, len(m.Editor.Undo))
			}
		})
	}
}
