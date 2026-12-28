//go:build !plan9

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

func historyBytes(history []editorSnapshot) int {
	total := 0
	for _, snapshot := range history {
		total += len(snapshot.Text)
	}
	return total
}

func assertEditorHistoryCounters(t *testing.T, e *Editor) {
	t.Helper()
	if got := historyBytes(e.Undo); got > editorUndoBudget || got != e.undoBytes || e.undoBytes < 0 {
		t.Fatalf("undo history: bytes=%d tracked=%d budget=%d entries=%d", got, e.undoBytes, editorUndoBudget, len(e.Undo))
	}
	if got := historyBytes(e.Redo); got > editorUndoBudget || got != e.redoBytes || e.redoBytes < 0 {
		t.Fatalf("redo history: bytes=%d tracked=%d budget=%d entries=%d", got, e.redoBytes, editorUndoBudget, len(e.Redo))
	}
}

func TestEditorUndoHistoryHasByteBudget(t *testing.T) {
	e := NewEditor("vim", "")
	// Keep the large snapshots without repeatedly wrapping a 1 MiB line.
	body := strings.Repeat(strings.Repeat("x", 511)+"\n", 1<<11)[1:]
	e.Text = []rune("z" + body)
	e.Pos = len(e.Text)
	for i := 0; i < 20; i++ {
		// Keep each state large enough that the old entry-count-only limit
		// would exceed the budget quickly.
		e.pushUndo(editorSnapshot{Text: fmt.Sprintf("%c%s", 'a'+rune(i%26), body)})
	}
	if got := historyBytes(e.Undo); got > editorUndoBudget || got != e.undoBytes {
		t.Fatalf("undo history exceeded byte budget: bytes=%d tracked=%d budget=%d entries=%d", got, e.undoBytes, editorUndoBudget, len(e.Undo))
	}
	if len(e.Undo) >= 20 {
		t.Fatal("byte budget did not discard old snapshots")
	}
	assertEditorHistoryCounters(t, &e)

	for range 4 {
		e.UndoEdit()
		if got := historyBytes(e.Redo); got > editorUndoBudget || got != e.redoBytes {
			t.Fatalf("redo history exceeded byte budget: bytes=%d tracked=%d", got, e.redoBytes)
		}
		assertEditorHistoryCounters(t, &e)
	}
	for range 4 {
		e.RedoEdit()
		assertEditorHistoryCounters(t, &e)
	}
	t.Run("repeated tag rebuilds", testEditorUndoBudgetTagEditRebuilds)
	t.Run("tag dialog", testDialogTagUndoBudget)
	t.Run("bulk tag path", testBulkTagUndoBudget)
}

func testEditorUndoBudgetTagEditRebuilds(t *testing.T) {
	body := strings.Repeat(strings.Repeat("x", 511)+"\n", 1<<11)[1:]
	e := ptrEditor(NewEditor("vim", "z"+body))
	for i := 0; i < 10; i++ {
		content, err := notebook.AddTags([]byte(e.Value()), []string{fmt.Sprintf("tag%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		e = editorAfterTagEdit(e, string(content), 80, 24)
		assertEditorHistoryCounters(t, e)
	}
	if got := historyBytes(e.Undo); got == 0 || got > editorUndoBudget || e.undoBytes != got || len(e.Undo) >= 10 {
		t.Fatalf("repeated tag rebuilds kept %d bytes in %d entries (tracked %d, budget %d)", got, len(e.Undo), e.undoBytes, editorUndoBudget)
	}
	if len(e.Redo) != 0 || e.redoBytes != 0 {
		t.Fatalf("tag rebuild kept a redo stack: entries=%d bytes=%d", len(e.Redo), e.redoBytes)
	}
	wantLen, wantPrefix := len(e.Value()), "Tags: #tag0"
	for range 4 {
		e.UndoEdit()
		assertEditorHistoryCounters(t, e)
		if len(e.Value()) == 0 {
			t.Fatal("undo after repeated tag rebuilds emptied the note")
		}
	}
	for range 4 {
		e.RedoEdit()
		assertEditorHistoryCounters(t, e)
	}
	if len(e.Value()) != wantLen || !strings.HasPrefix(e.Value(), wantPrefix) {
		t.Fatalf("undo/redo after tag rebuilds did not restore the tagged body: len=%d prefix=%q", len(e.Value()), e.Value()[:min(12, len(e.Value()))])
	}

	// A pending Replace typing group also enters the bounded history.
	r := ptrEditor(NewEditor("vim", "z"+body))
	r.beginReplace()
	r.replaceInput("y")
	for i := 0; i < 10; i++ {
		content, err := notebook.AddTags([]byte(r.Value()), []string{fmt.Sprintf("replace%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		r = editorAfterTagEdit(r, string(content), 80, 24)
		assertEditorHistoryCounters(t, r)
	}
	if got := historyBytes(r.Undo); got == 0 || got > editorUndoBudget || len(r.Undo) >= 11 {
		t.Fatalf("replace tag rebuilds kept %d bytes in %d entries (budget %d)", got, len(r.Undo), editorUndoBudget)
	}
}

func largeTagFixture(t *testing.T) *Model {
	t.Helper()
	m := modelFixture(t, "vim")
	content := "# Large\n\n" + strings.Repeat(strings.Repeat("x", 511)+"\n", 1<<11)
	if err := os.WriteFile(filepath.Join(m.Store.Repo, "question.md"), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	if got := len([]rune(m.Editor.Value())); got < 1<<20 {
		t.Fatalf("large fixture note = %d runes, want about 1 MiB", got)
	}
	return m
}

func testDialogTagUndoBudget(t *testing.T) {
	m := largeTagFixture(t)
	tags := make([]string, 0, 10)
	for i := 0; i < 10; i++ {
		tags = append(tags, fmt.Sprintf("tag%d", i))
		if cmd := m.action("tags"); cmd != nil {
			finishNoteWrites(m, cmd)
		}
		if m.Overlay != "tags" {
			t.Fatalf("dialog tag edit %d did not open: %q", i, m.Overlay)
		}
		m.Prompt.SetValue(strings.Join(tags, " "))
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "" || len(m.Active.Tags) != len(tags) {
			t.Fatalf("dialog tag edit %d: overlay=%q tags=%v", i, m.Overlay, m.Active.Tags)
		}
		assertEditorHistoryCounters(t, m.Editor)
	}
	got := historyBytes(m.Editor.Undo)
	if got == 0 || got > editorUndoBudget || got != m.Editor.undoBytes || len(m.Editor.Undo) >= 10 {
		t.Fatalf("dialog tag edits: retained=%d tracked=%d entries=%d budget=%d", got, m.Editor.undoBytes, len(m.Editor.Undo), editorUndoBudget)
	}
	if len(m.Editor.Redo) != 0 || m.Editor.redoBytes != 0 {
		t.Fatalf("dialog tag edits kept a redo stack: entries=%d bytes=%d", len(m.Editor.Redo), m.Editor.redoBytes)
	}
	want := m.Editor.Value()
	for range 4 {
		press(m, 'u', "u", 0)
		assertEditorHistoryCounters(t, m.Editor)
		if len(m.Editor.Value()) == 0 {
			t.Fatal("dialog tag undo emptied the note")
		}
	}
	for range 4 {
		press(m, 'r', "", tea.ModCtrl)
		assertEditorHistoryCounters(t, m.Editor)
	}
	if m.Editor.Value() != want {
		t.Fatal("dialog tag undo/redo did not restore the tagged body")
	}
}

func testBulkTagUndoBudget(t *testing.T) {
	m := largeTagFixture(t)
	other := treeFixtureNote(t, m, "other.md", "old")
	for i := 0; i < 10; i++ {
		finishTreeCommands(m, m.openTreeBatch("Tags", []string{"question.md", other.ID}))
		if m.treeBatch == nil || m.Overlay != "note-batch" {
			t.Fatalf("bulk tag edit %d did not open: overlay=%q state=%v", i, m.Overlay, m.treeBatch)
		}
		m.Prompt.SetValue(fmt.Sprintf("+batch%d", i))
		finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
		if !m.treeBatch.confirmed {
			t.Fatalf("bulk tag edit %d did not preview", i)
		}
		finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
		if !m.treeBatch.finished {
			t.Fatalf("bulk tag edit %d did not finish", i)
		}
		assertEditorHistoryCounters(t, m.Editor)
		m.treeBatchKey(pressForKeyName("esc"))
		if m.treeBatch != nil {
			t.Fatal("bulk tag dialog did not close")
		}
	}
	got := historyBytes(m.Editor.Undo)
	if got == 0 || got > editorUndoBudget || got != m.Editor.undoBytes || len(m.Editor.Undo) >= 10 {
		t.Fatalf("bulk tag edits: retained=%d tracked=%d entries=%d budget=%d", got, m.Editor.undoBytes, len(m.Editor.Undo), editorUndoBudget)
	}
	if len(m.Editor.Redo) != 0 || m.Editor.redoBytes != 0 {
		t.Fatalf("bulk tag edits kept a redo stack: entries=%d bytes=%d", len(m.Editor.Redo), m.Editor.redoBytes)
	}
	want := m.Editor.Value()
	for range 4 {
		press(m, 'u', "u", 0)
		assertEditorHistoryCounters(t, m.Editor)
		if len(m.Editor.Value()) == 0 {
			t.Fatal("bulk tag undo emptied the note")
		}
	}
	for range 4 {
		press(m, 'r', "", tea.ModCtrl)
		assertEditorHistoryCounters(t, m.Editor)
	}
	if m.Editor.Value() != want {
		t.Fatal("bulk tag undo/redo did not restore the tagged body")
	}
}

func TestCountedVisualIndentRejectsAtomically(t *testing.T) {
	e := NewEditor("vim", "a\nb\n")
	e.Mode = "VISUAL_LINE"
	e.VisualStart = 0
	e.Pos = len(e.Text) - 1
	before, undo := e.Value(), append([]editorSnapshot(nil), e.Undo...)
	if _, changed := e.handleVisual(">", 1_000_000); changed {
		t.Fatal("oversized counted indent was applied")
	}
	if e.Value() != before || len(e.Undo) != len(undo) {
		t.Fatalf("rejected indent changed editor state: text=%q undo=%d/%d", e.Value(), len(e.Undo), len(undo))
	}
	if changed := e.handleNormal("."); changed {
		t.Fatal("dot repeated an oversized indent")
	}
	if e.Value() != before || len(e.Undo) != len(undo) {
		t.Fatal("rejected dot indent changed editor state")
	}
}

func benchmarkEditorNearLimit() *Editor {
	content := strings.Repeat("line\n", maxEditable/5)
	return ptrEditor(NewEditor("vim", content))
}

func BenchmarkEditorMotionNearLimit(b *testing.B) {
	e := benchmarkEditorNearLimit()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.move("j", 1)
	}
}

func BenchmarkEditorTypingNearLimit(b *testing.B) {
	e := benchmarkEditorNearLimit()
	e.Pos = 0
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.insert("x")
		e.deleteRange(e.Pos-1, e.Pos)
	}
}

func BenchmarkEditorUndoNearLimit(b *testing.B) {
	e := benchmarkEditorNearLimit()
	e.Pos = len(e.Text)
	e.insert("x")
	e.pushUndo(editorSnapshot{Text: e.Value()[:len(e.Value())-1], Pos: len(e.Text) - 1})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.UndoEdit()
		e.RedoEdit()
	}
}
