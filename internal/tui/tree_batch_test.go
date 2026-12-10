//go:build !plan9

package tui

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

func finishTreeCommands(m *Model, command tea.Cmd) {
	if command == nil {
		return
	}
	switch result := command().(type) {
	case tea.BatchMsg:
		for _, child := range result {
			finishTreeCommands(m, child)
		}
	case treeBatchDone:
		finishTreeCommands(m, m.finishTreeBatch(result))
	case notebookWriteDone:
		finishTreeCommands(m, m.finishNotebookWrite(result))
	}
}

func treeFixtureNote(t *testing.T, m *Model, id string, tags ...string) notebook.Note {
	t.Helper()
	note, err := m.Store.Create(m.Context, notebook.NewOptions{Title: id, Path: id, Tags: tags})
	if err != nil {
		t.Fatal(err)
	}
	return note
}

func TestTreeSelectionDeduplicatesAcrossGroupsAfterRefresh(t *testing.T) {
	m := modelFixture(t, "vim")
	note := treeFixtureNote(t, m, "another.md", "work/project")
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	m.focus("tree")
	m.treeFold("R")
	var positions []int
	for i, row := range m.Rows {
		if row.ID == note.ID {
			positions = append(positions, i)
		}
	}
	if len(positions) != 3 {
		t.Fatalf("fixture requires three occurrences, got %v", positions)
	}
	m.Selected = positions[0]
	press(m, 'V', "V", 0)
	m.Selected = positions[len(positions)-1]
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{note.ID, "question.md"}) {
		t.Fatalf("selection after refresh = %v", got)
	}
	m.Config.Color = "never"
	if !strings.Contains(m.View().Content, "[VISUAL]") {
		t.Fatal("tree selection did not show Visual mode")
	}
	finishTreeCommands(m, m.action("delete-note"))
	if m.treeSelection.active || m.Overlay != "note-batch" || slices.Index(m.treeBatch.ids, note.ID) < 0 || len(m.treeBatch.ids) != 2 {
		t.Fatalf("delete confirmation did not capture distinct IDs: %+v", m.treeBatch)
	}
	if _, err := m.Store.Read(m.Context, note.ID); err != nil {
		t.Fatal("preview removed a note before confirmation", err)
	}
}

func TestTreeDeleteRevisionRetryAndRestoreToFreePath(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	finishTreeCommands(m, m.action("delete-note"))
	if m.treeBatch == nil || len(m.treeBatch.notes) != 1 {
		t.Fatalf("delete did not load its preview: %+v", m.treeBatch)
	}
	title, preview := m.treeBatchView(100)
	if title != "Delete 1 note" || !strings.Contains(preview, "question.md") || !strings.Contains(strings.ReplaceAll(preview, "\n", ""), m.Store.RecoveryDirectory()) {
		t.Fatalf("delete confirmation did not show the target and recovery folder: %q // %q", title, preview)
	}
	if _, err := os.Stat(m.Store.RecoveryDirectory()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("opening the confirmation created recovery state: %v", err)
	}
	path := filepath.Join(m.Store.Repo, "question.md")
	external := "# External\r\nbody\r\n"
	if err := os.WriteFile(path, []byte(external), 0600); err != nil {
		t.Fatal(err)
	}
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	if !m.treeBatch.finished || !strings.Contains(m.DialogMessage, "changed") {
		t.Fatalf("delete did not refuse the changed revision: %s", m.DialogMessage)
	}
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("r")))
	if m.treeBatch.finished || len(m.treeBatch.notes) != 1 || string(m.treeBatch.notes[0].Content) != external {
		t.Fatal("retry did not refresh the pending revision and reconfirm")
	}
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	recovery := m.treeBatch.recovery
	if !m.treeBatch.finished || recovery == "" || m.Active != nil || !m.SyncPending {
		t.Fatalf("delete completion did not reconcile the editor and sync: %+v", m.treeBatch)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("confirmed delete left the original: %v", err)
	}
	m.treeBatchKey(pressForKeyName("esc"))
	if err := os.WriteFile(path, []byte("Replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	finishTreeCommands(m, m.action("restore-note"))
	m.Prompt.SetValue(recovery)
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	if m.treeBatch.restoreID != "question.md" {
		t.Fatalf("occupied restore path did not offer a new destination: %+v", m.treeBatch)
	}
	m.treeBatchKey(pressForKeyName("r"))
	m.Prompt.SetValue("recovered")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	restored, err := m.Store.Read(m.Context, "recovered.md")
	if err != nil || string(restored.Content) != external {
		t.Fatalf("alternate restore bytes = %q, error %v", restored.Content, err)
	}
	if current, err := os.ReadFile(path); err != nil || string(current) != "Replacement" {
		t.Fatalf("alternate restore changed the occupied original: %q / %v", current, err)
	}
}

func TestTreeBatchMovesAndBulkTagsUpdateOnlyCompletedNotes(t *testing.T) {
	m := modelFixture(t, "vim")
	first := treeFixtureNote(t, m, "first.md", "old")
	second := treeFixtureNote(t, m, "second.md", "old")
	treeFixtureNote(t, m, "moved/second.md")
	if err := m.open(first.ID); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.Pos = len(m.Editor.Text)
	m.Editor.render()
	press(m, 'i', "i", 0)
	press(m, 'q', "q", 0)
	finishTreeCommands(m, m.openTreeBatch("Tags", []string{first.ID, second.ID}))
	m.Prompt.SetValue("+new -old")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	if !m.treeBatch.confirmed || len(m.treeBatch.preview) != 2 {
		t.Fatalf("bulk tags did not show a preview: %+v", m.treeBatch)
	}
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	for _, id := range []string{first.ID, second.ID} {
		note, err := m.Store.Read(m.Context, id)
		if err != nil || !note.HasTagPrefix("new") || note.HasTagPrefix("old") || id == first.ID && !strings.HasSuffix(string(note.Content), "\n\nq") {
			t.Fatalf("bulk tag result for %s: %q / %v", id, note.Content, err)
		}
	}
	m.treeBatchKey(pressForKeyName("esc"))
	finishTreeCommands(m, m.openTreeBatch("Move", []string{first.ID, second.ID}))
	m.Prompt.SetValue("moved")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	if !m.treeBatch.finished || len(m.treeBatch.ids) != 1 || m.treeBatch.ids[0] != second.ID || m.Active == nil || m.Active.ID != "moved/first.md" {
		t.Fatalf("partial move lost active or outstanding targets: %+v", m.treeBatch)
	}
	if _, err := m.Store.Read(m.Context, second.ID); err != nil {
		t.Fatal("failed move changed its source", err)
	}
}

func TestTreeBatchMutationDoesNotRepeatAfterRefreshFailure(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	target := treeFixtureNote(t, m, "batch-refresh.md")
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}

	// Enter the ordinary bulk-tags flow, then stop between the successful
	// mutation worker and finishTreeBatch so refresh can fail independently.
	finishTreeCommands(m, m.openTreeBatch("Tags", []string{target.ID}))
	if m.treeBatch == nil || len(m.treeBatch.notes) != 1 {
		t.Fatalf("tags action did not load its target: %+v", m.treeBatch)
	}
	m.Prompt.SetValue("+once")
	if cmd := m.treeBatchKey(pressForKeyName("enter")); cmd != nil {
		t.Fatal("tags preview started work before confirmation")
	}
	cmd := m.treeBatchKey(pressForKeyName("enter"))
	if cmd == nil {
		t.Fatal("tags apply did not start")
	}
	done, ok := cmd().(treeBatchDone)
	if !ok || done.err != nil || len(done.result.CompletedIDs()) != 1 {
		t.Fatalf("tags mutation result = %#v, want one completed write", done)
	}

	// The mutation has reached disk. Make only the subsequent sidebar refresh
	// fail, leaving the active editor and the mutated target available for
	// verification. A regular file is a deterministic List failure.
	want, err := os.ReadFile(target.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(want), "#once") != 1 {
		t.Fatalf("successful mutation bytes = %q, want one #once tag", want)
	}
	originalRepo := m.Store.Repo
	brokenRepo := filepath.Join(t.TempDir(), "repo-file")
	if err := os.WriteFile(brokenRepo, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	m.Store.Repo = brokenRepo
	defer func() { m.Store.Repo = originalRepo }()

	if next := m.finishTreeBatch(done); next != nil {
		t.Fatalf("refresh failure returned a retry command: %v", next)
	}
	if m.treeBatch == nil || !m.treeBatch.finished || !strings.Contains(m.DialogMessage, "not a notebook directory") {
		t.Fatalf("completed mutation lost refresh failure: state=%+v dialog=%q", m.treeBatch, m.DialogMessage)
	}
	if !strings.Contains(m.Message, "Tags completed for 1 notes") {
		t.Fatalf("completion message lost after refresh failure: %q", m.Message)
	}
	if m.Active == nil || m.Active.ID != "question.md" || m.Dirty {
		t.Fatalf("refresh failure changed active editor state: active=%v dirty=%t", m.Active, m.Dirty)
	}
	if retry := m.treeBatchKey(pressForKeyName("r")); retry != nil {
		t.Fatal("completed tags action remained eligible for retry")
	}
	got, err := os.ReadFile(target.Path)
	if err != nil || string(got) != string(want) || strings.Count(string(got), "#once") != 1 {
		t.Fatalf("mutation was repeated or bytes changed: got %q, err=%v, want %q", got, err, want)
	}
}
