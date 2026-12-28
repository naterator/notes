//go:build !plan9

package tui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

func pressTagText(m *Model, text string) {
	for _, r := range text {
		press(m, r, string(r), 0)
	}
}

func writeTagNote(t *testing.T, m *Model, id, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(m.Store.Repo, filepath.FromSlash(id)), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.open(id); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
}

func reopenTagNote(t *testing.T, m *Model, id string) *Model {
	t.Helper()
	store := notebook.New(m.Config.Repo, m.Config.StateDir)
	reopened, err := NewModel(context.Background(), m.Config, store, id)
	if err != nil {
		t.Fatal(err)
	}
	return reopened
}

func testTagEditReplaceReportedUndo(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	original := m.Editor.Value()
	press(m, 'R', "R", 0)
	if m.Editor.Mode != "REPLACE" {
		t.Fatalf("mode = %q, want REPLACE", m.Editor.Mode)
	}
	pressLeaderKey(m, 't')
	if m.Overlay != "tags" || m.tagTarget.ID != "question.md" {
		t.Fatalf("tag dialog did not open: overlay=%q target=%q", m.Overlay, m.tagTarget.ID)
	}
	pressTagText(m, "urgent")
	if m.Prompt.Value() != "urgent" {
		t.Fatalf("dialog prompt = %q", m.Prompt.Value())
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.Editor.Mode != "REPLACE" || len(m.Active.Tags) != 1 || m.Active.Tags[0] != "urgent" {
		t.Fatalf("tag edit state: overlay=%q mode=%q tags=%v", m.Overlay, m.Editor.Mode, m.Active.Tags)
	}
	taggedBytes, _, err := notebook.ReplaceTags([]byte(original), []string{"urgent"})
	if err != nil {
		t.Fatal(err)
	}
	tagged := string(taggedBytes)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("tagged body = %q, want %q", got, tagged)
	}
	if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != original {
		t.Fatalf("tag edit missing its own undo entry: %+v", m.Editor.Undo)
	}
	assertEditorHistoryCounters(t, m.Editor)
	entries, tracked := len(m.Editor.Undo), m.Editor.undoBytes
	press(m, tea.KeyEsc, "", 0)
	if m.Editor.Mode != "NORMAL" {
		t.Fatalf("Esc mode = %q", m.Editor.Mode)
	}
	if len(m.Editor.Undo) != entries || m.Editor.undoBytes != tracked {
		t.Fatalf("Esc without typing added an undo entry: entries %d->%d bytes %d->%d", entries, len(m.Editor.Undo), tracked, m.Editor.undoBytes)
	}
	for i, snapshot := range m.Editor.Undo {
		if snapshot.Text == "" {
			t.Fatalf("undo entry %d is empty after tag edit", i)
		}
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("undo after Replace tag edit = %q, want original %q", got, original)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("redo of tag edit = %q, want %q", got, tagged)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'u', "u", 0)
	pressLeaderKey(m, 'q')
	if m.Dirty {
		t.Fatal("save-quit left the note dirty")
	}
	disk, err := os.ReadFile(filepath.Join(m.Store.Repo, "question.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != original {
		t.Fatalf("saved bytes after undo = %q, want %q", disk, original)
	}
	reopened := reopenTagNote(t, m, "question.md")
	if got := reopened.Editor.Value(); got != original {
		t.Fatalf("reopened body = %q, want %q", got, original)
	}
}

func testTagEditReplacePostDialogUndoRedoAutosave(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	original := m.Editor.Value()
	press(m, 'R', "R", 0)
	pressLeaderKey(m, 't')
	pressTagText(m, "urgent")
	press(m, tea.KeyEnter, "", 0)
	tagged := m.Editor.Value()
	if tagged == original || m.Editor.Mode != "REPLACE" {
		t.Fatalf("tag edit state: mode=%q value=%q", m.Editor.Mode, tagged)
	}
	pressTagText(m, "body")
	typed := m.Editor.Value()
	if typed == tagged {
		t.Fatal("Replace typing after the tag dialog made no change")
	}
	finishNoteWrites(m, m.maybeAutosave(m.LastEdit.Add(5*time.Second)))
	if m.Dirty {
		t.Fatal("autosave did not clear dirty state")
	}
	disk, err := os.ReadFile(filepath.Join(m.Store.Repo, "question.md"))
	if err != nil || string(disk) != typed {
		t.Fatalf("autosaved bytes = %q, %v; want %q", disk, err, typed)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, tea.KeyEsc, "", 0)
	if m.Editor.Mode != "NORMAL" {
		t.Fatalf("Esc mode = %q", m.Editor.Mode)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("undo after autosaved Replace typing = %q, want tagged %q", got, tagged)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != typed {
		t.Fatalf("redo of Replace typing = %q, want %q", got, typed)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'u', "u", 0)
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("undo of tag edit = %q, want original %q", got, original)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("redo of tag edit = %q, want tagged %q", got, tagged)
	}
	assertEditorHistoryCounters(t, m.Editor)
	pressLeaderKey(m, 'q')
	disk, err = os.ReadFile(filepath.Join(m.Store.Repo, "question.md"))
	if err != nil || string(disk) != tagged {
		t.Fatalf("saved tagged bytes = %q, %v; want %q", disk, err, tagged)
	}
	reopened := reopenTagNote(t, m, "question.md")
	if got := reopened.Editor.Value(); got != tagged {
		t.Fatalf("reopened tagged body = %q, want %q", got, tagged)
	}
}

func testTagEditReplaceBothSides(t *testing.T) {
	m := modelFixture(t, "vim")
	original := "# Question?\n\nalpha\nbeta\n"
	writeTagNote(t, m, "question.md", original)
	m.Editor.Pos = len([]rune(original[:strings.Index(original, "alpha")]))
	m.Editor.render()
	press(m, 'R', "R", 0)
	pressTagText(m, "ALPHA")
	beforeTag := strings.Replace(original, "alpha", "ALPHA", 1)
	if got := m.Editor.Value(); got != beforeTag {
		t.Fatalf("pre-dialog Replace edit = %q, want %q", got, beforeTag)
	}
	pressLeaderKey(m, 't')
	if m.Overlay != "tags" || m.Editor.Mode != "REPLACE" {
		t.Fatalf("tag dialog state: overlay=%q mode=%q", m.Overlay, m.Editor.Mode)
	}
	disk, err := os.ReadFile(filepath.Join(m.Store.Repo, "question.md"))
	if err != nil || string(disk) != beforeTag {
		t.Fatalf("pre-dialog Replace edit not saved before dialog: %q, %v", disk, err)
	}
	pressTagText(m, "urgent")
	press(m, tea.KeyEnter, "", 0)
	taggedBytes, _, err := notebook.ReplaceTags([]byte(beforeTag), []string{"urgent"})
	if err != nil {
		t.Fatal(err)
	}
	tagged := string(taggedBytes)
	if got := m.Editor.Value(); got != tagged || m.Editor.Mode != "REPLACE" {
		t.Fatalf("tagged Replace buffer = %q (mode %q), want %q", got, m.Editor.Mode, tagged)
	}
	m.Editor.Pos = len([]rune(tagged[:strings.Index(tagged, "beta")]))
	m.Editor.render()
	pressTagText(m, "BETA")
	afterTag := strings.Replace(tagged, "beta", "BETA", 1)
	if got := m.Editor.Value(); got != afterTag {
		t.Fatalf("post-dialog Replace edit = %q, want %q", got, afterTag)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, tea.KeyEsc, "", 0)
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("undo post-dialog edit = %q, want tagged %q", got, tagged)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != beforeTag {
		t.Fatalf("undo tag edit = %q, want pre-tag edit %q", got, beforeTag)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("undo pre-dialog edit = %q, want original %q", got, original)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != beforeTag {
		t.Fatalf("redo pre-dialog edit = %q, want %q", got, beforeTag)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("redo tag edit = %q, want %q", got, tagged)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != afterTag {
		t.Fatalf("redo post-dialog edit = %q, want %q", got, afterTag)
	}
	assertEditorHistoryCounters(t, m.Editor)
	finishNoteWrites(m, m.maybeAutosave(m.LastEdit.Add(5*time.Second)))
	disk, err = os.ReadFile(filepath.Join(m.Store.Repo, "question.md"))
	if err != nil || string(disk) != afterTag {
		t.Fatalf("saved bytes = %q, %v; want %q", disk, err, afterTag)
	}
	reopened := reopenTagNote(t, m, "question.md")
	if got := reopened.Editor.Value(); got != afterTag {
		t.Fatalf("reopened body = %q, want %q", got, afterTag)
	}
}

func testTagEditNamedRegisters(t *testing.T) {
	m := modelFixture(t, "vim")
	original := "# Question?\n\nkeep me\nsecond\n"
	writeTagNote(t, m, "question.md", original)
	m.Editor.Pos = len([]rune(original[:strings.Index(original, "keep me")]))
	m.Editor.render()
	press(m, '"', `"`, 0)
	press(m, 'a', "a", 0)
	press(m, 'y', "y", 0)
	press(m, 'y', "y", 0)
	if got := m.Editor.registers.named[0].text; got != "keep me\n" {
		t.Fatalf("named register a = %q", got)
	}
	m.Editor.Pos = len([]rune(original[:strings.Index(original, "second")]))
	m.Editor.render()
	press(m, 'y', "y", 0)
	press(m, 'y', "y", 0)
	if got := m.Editor.Register; got != "second\n" {
		t.Fatalf("unnamed register = %q", got)
	}
	pressLeaderKey(m, 't')
	pressTagText(m, "urgent")
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" {
		t.Fatalf("tag dialog stayed open: %q", m.Overlay)
	}
	if got := m.Editor.registers.named[0].text; got != "keep me\n" {
		t.Fatalf("named register a after retagging = %q", got)
	}
	if got := m.Editor.registers.yank.text; got != "second\n" {
		t.Fatalf("yank register after retagging = %q", got)
	}
	if got := m.Editor.Register; got != "second\n" {
		t.Fatalf("unnamed register after retagging = %q", got)
	}
	before := m.Editor.Value()
	press(m, '"', `"`, 0)
	press(m, 'a', "a", 0)
	press(m, 'p', "p", 0)
	got := m.Editor.Value()
	if got == before || strings.Count(got, "keep me\n") != strings.Count(before, "keep me\n")+1 {
		t.Fatalf("named register put after retagging: before %q after %q", before, got)
	}
}

func testTagEditBulkReplaceHistory(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	original := m.Editor.Value()
	press(m, '"', `"`, 0)
	press(m, 'a', "a", 0)
	press(m, 'y', "y", 0)
	press(m, 'y', "y", 0)
	if got := m.Editor.registers.named[0].text; got != "# Question?\n" {
		t.Fatalf("named register = %q", got)
	}
	other := treeFixtureNote(t, m, "other.md", "old")
	press(m, 'R', "R", 0)
	pressTagText(m, "Draft")
	beforeTag := m.Editor.Value()
	if beforeTag == original {
		t.Fatal("Replace edit before bulk dialog made no change")
	}
	finishTreeCommands(m, m.openTreeBatch("Tags", []string{"question.md", other.ID}))
	if m.Overlay != "note-batch" || m.treeBatch == nil || len(m.treeBatch.notes) != 2 {
		t.Fatalf("bulk tag dialog did not load: overlay=%q state=%+v", m.Overlay, m.treeBatch)
	}
	if m.Editor.Mode != "REPLACE" {
		t.Fatalf("bulk dialog lost Replace mode: %q", m.Editor.Mode)
	}
	disk, err := os.ReadFile(filepath.Join(m.Store.Repo, "question.md"))
	if err != nil || string(disk) != beforeTag {
		t.Fatalf("pre-dialog edit not saved before bulk dialog: %q, %v", disk, err)
	}
	m.Prompt.SetValue("+urgent")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	wantPreview := []string{"question.md +urgent", other.ID + " +urgent"}
	if !m.treeBatch.confirmed || !slices.Equal(m.treeBatch.preview, wantPreview) {
		t.Fatalf("bulk preview = %q, want %q", m.treeBatch.preview, wantPreview)
	}
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	if !m.treeBatch.finished || m.Editor.Mode != "REPLACE" {
		t.Fatalf("bulk result: finished=%t mode=%q", m.treeBatch.finished, m.Editor.Mode)
	}
	taggedBytes, err := notebook.AddTags([]byte(beforeTag), []string{"urgent"})
	if err != nil {
		t.Fatal(err)
	}
	tagged := string(taggedBytes)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("bulk tagged active body = %q, want %q", got, tagged)
	}
	if got := m.Editor.registers.named[0].text; got != "# Question?\n" {
		t.Fatalf("named register after bulk retagging = %q", got)
	}
	m.treeBatchKey(pressForKeyName("esc"))
	if m.treeBatch != nil || m.Overlay != "" {
		t.Fatalf("bulk dialog did not close: overlay=%q state=%v", m.Overlay, m.treeBatch)
	}
	pressTagText(m, "go")
	afterTag := m.Editor.Value()
	if afterTag == tagged {
		t.Fatal("Replace typing after bulk retagging made no change")
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, tea.KeyEsc, "", 0)
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("undo post-bulk edit = %q, want tagged %q", got, tagged)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != beforeTag {
		t.Fatalf("undo bulk tag edit = %q, want pre-bulk edit %q", got, beforeTag)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("undo pre-bulk edit = %q, want original %q", got, original)
	}
	assertEditorHistoryCounters(t, m.Editor)
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != beforeTag {
		t.Fatalf("redo pre-bulk edit = %q, want %q", got, beforeTag)
	}
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != tagged {
		t.Fatalf("redo bulk tag edit = %q, want %q", got, tagged)
	}
	press(m, 'r', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != afterTag {
		t.Fatalf("redo post-bulk edit = %q, want %q", got, afterTag)
	}
	assertEditorHistoryCounters(t, m.Editor)
}
