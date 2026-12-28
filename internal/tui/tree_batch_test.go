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
	m := plainModelFixture(t, "vim")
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
	m := plainModelFixture(t, "vim")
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
	m := plainModelFixture(t, "vim")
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
	wantPreview := []string{first.ID + " +new -old", second.ID + " +new -old"}
	if !m.treeBatch.confirmed || !reflect.DeepEqual(m.treeBatch.preview, wantPreview) {
		t.Fatalf("bulk tag preview = %q, want %q (%+v)", m.treeBatch.preview, wantPreview, m.treeBatch)
	}
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	wantResult := []string{"completed " + first.ID, "completed " + second.ID}
	if !m.treeBatch.finished || !reflect.DeepEqual(m.treeBatch.preview, wantResult) {
		t.Fatalf("bulk tag result = %q, want %q", m.treeBatch.preview, wantResult)
	}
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

func TestTreeBatchBulkTagPreviewMatchesExactAppliedChanges(t *testing.T) {
	m := plainModelFixture(t, "vim")
	clientA := treeFixtureNote(t, m, "client-a.md", "work/client")
	clientB := treeFixtureNote(t, m, "client-b.md", "work/client")
	beforeA, err := os.ReadFile(clientA.Path)
	if err != nil {
		t.Fatal(err)
	}
	finishTreeCommands(m, m.openTreeBatch("Tags", []string{clientA.ID, clientB.ID}))
	m.Prompt.SetValue("+work")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	wantPreview := []string{clientA.ID + " +work", clientB.ID + " +work"}
	if !m.treeBatch.confirmed || !reflect.DeepEqual(m.treeBatch.preview, wantPreview) {
		t.Fatalf("+work preview = %q, want %q", m.treeBatch.preview, wantPreview)
	}
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	wantResult := []string{"completed " + clientA.ID, "completed " + clientB.ID}
	if !m.treeBatch.finished || !reflect.DeepEqual(m.treeBatch.preview, wantResult) {
		t.Fatalf("+work result = %q, want %q", m.treeBatch.preview, wantResult)
	}
	for _, id := range []string{clientA.ID, clientB.ID} {
		note, err := m.Store.Read(m.Context, id)
		if err != nil || !slices.Contains(note.Tags, "work") || !slices.Contains(note.Tags, "work/client") {
			t.Fatalf("+work tags for %s = %v, %v", id, note.Tags, err)
		}
	}
	afterA, err := os.ReadFile(clientA.Path)
	if err != nil || string(afterA) == string(beforeA) || !strings.Contains(string(afterA), "#work") {
		t.Fatalf("+work did not write the managed #work token: %q, %v", afterA, err)
	}
	m.treeBatchKey(pressForKeyName("esc"))

	// Fresh fixtures where only the child tag exists: -work must preview and
	// apply as skipped instead of claiming a removal.
	fresh := plainModelFixture(t, "vim")
	childA := treeFixtureNote(t, fresh, "child-a.md", "work/client")
	childB := treeFixtureNote(t, fresh, "child-b.md", "work/client")
	beforeChildA, err := os.ReadFile(childA.Path)
	if err != nil {
		t.Fatal(err)
	}
	beforeChildB, err := os.ReadFile(childB.Path)
	if err != nil {
		t.Fatal(err)
	}
	finishTreeCommands(fresh, fresh.openTreeBatch("Tags", []string{childA.ID, childB.ID}))
	fresh.Prompt.SetValue("-work")
	finishTreeCommands(fresh, fresh.treeBatchKey(pressForKeyName("enter")))
	wantPreview = []string{childA.ID + " skipped", childB.ID + " skipped"}
	if !fresh.treeBatch.confirmed || !reflect.DeepEqual(fresh.treeBatch.preview, wantPreview) {
		t.Fatalf("-work preview = %q, want %q", fresh.treeBatch.preview, wantPreview)
	}
	finishTreeCommands(fresh, fresh.treeBatchKey(pressForKeyName("enter")))
	wantResult = []string{"skipped " + childA.ID, "skipped " + childB.ID}
	if !fresh.treeBatch.finished || !reflect.DeepEqual(fresh.treeBatch.preview, wantResult) {
		t.Fatalf("-work result = %q, want %q", fresh.treeBatch.preview, wantResult)
	}
	afterChildA, err := os.ReadFile(childA.Path)
	if err != nil || string(afterChildA) != string(beforeChildA) {
		t.Fatalf("-work changed child-a bytes: %q, %v", afterChildA, err)
	}
	afterChildB, err := os.ReadFile(childB.Path)
	if err != nil || string(afterChildB) != string(beforeChildB) {
		t.Fatalf("-work changed child-b bytes: %q, %v", afterChildB, err)
	}

	// One batch with both an exact removal and an exact-token skip.
	mixed := plainModelFixture(t, "vim")
	exact := treeFixtureNote(t, mixed, "exact.md", "work", "work/client")
	child := treeFixtureNote(t, mixed, "child.md", "work/client")
	beforeChild, err := os.ReadFile(child.Path)
	if err != nil {
		t.Fatal(err)
	}
	finishTreeCommands(mixed, mixed.openTreeBatch("Tags", []string{exact.ID, child.ID}))
	mixed.Prompt.SetValue("-work")
	finishTreeCommands(mixed, mixed.treeBatchKey(pressForKeyName("enter")))
	wantPreview = []string{exact.ID + " -work", child.ID + " skipped"}
	if !mixed.treeBatch.confirmed || !reflect.DeepEqual(mixed.treeBatch.preview, wantPreview) {
		t.Fatalf("mixed -work preview = %q, want %q", mixed.treeBatch.preview, wantPreview)
	}
	finishTreeCommands(mixed, mixed.treeBatchKey(pressForKeyName("enter")))
	wantResult = []string{"completed " + exact.ID, "skipped " + child.ID}
	if !mixed.treeBatch.finished || !reflect.DeepEqual(mixed.treeBatch.preview, wantResult) {
		t.Fatalf("mixed -work result = %q, want %q", mixed.treeBatch.preview, wantResult)
	}
	exactNote, err := mixed.Store.Read(mixed.Context, exact.ID)
	if err != nil || slices.Contains(exactNote.Tags, "work") || !slices.Contains(exactNote.Tags, "work/client") {
		t.Fatalf("mixed -work exact tags = %v, %v", exactNote.Tags, err)
	}
	childNote, err := mixed.Store.Read(mixed.Context, child.ID)
	if err != nil || !slices.Equal(childNote.Tags, []string{"work/client"}) {
		t.Fatalf("mixed -work child tags = %v, %v", childNote.Tags, err)
	}
	afterChild, err := os.ReadFile(child.Path)
	if err != nil || string(afterChild) != string(beforeChild) {
		t.Fatalf("mixed -work changed skipped child bytes: %q, %v", afterChild, err)
	}
}

func TestTreeBatchBulkTagsRejectChangedRevision(t *testing.T) {
	m := plainModelFixture(t, "vim")
	first := treeFixtureNote(t, m, "first.md", "old")
	second := treeFixtureNote(t, m, "second.md", "old")
	finishTreeCommands(m, m.openTreeBatch("Tags", []string{first.ID, second.ID}))
	m.Prompt.SetValue("+new -old")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	wantPreview := []string{first.ID + " +new -old", second.ID + " +new -old"}
	if !reflect.DeepEqual(m.treeBatch.preview, wantPreview) {
		t.Fatalf("preview before conflict = %q, want %q", m.treeBatch.preview, wantPreview)
	}
	beforeSecond, err := os.ReadFile(second.Path)
	if err != nil {
		t.Fatal(err)
	}
	external := []byte("# first.md\n\nChanged after preview\n")
	if err := os.WriteFile(first.Path, external, 0600); err != nil {
		t.Fatal(err)
	}
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	if !m.treeBatch.finished || len(m.treeBatch.preview) != 2 {
		t.Fatalf("changed revision result = %+v", m.treeBatch)
	}
	if !strings.HasPrefix(m.treeBatch.preview[0], "failed "+first.ID+" · ") || !strings.Contains(m.treeBatch.preview[0], "changed") {
		t.Fatalf("changed revision was not rejected for the first note: %q", m.treeBatch.preview[0])
	}
	if m.treeBatch.preview[1] != "unattempted "+second.ID {
		t.Fatalf("remaining note = %q, want unattempted", m.treeBatch.preview[1])
	}
	if !reflect.DeepEqual(m.treeBatch.ids, []string{first.ID, second.ID}) {
		t.Fatalf("retry ids = %v", m.treeBatch.ids)
	}
	afterFirst, err := os.ReadFile(first.Path)
	if err != nil || string(afterFirst) != string(external) {
		t.Fatalf("rejected apply overwrote external bytes: %q, %v", afterFirst, err)
	}
	afterSecond, err := os.ReadFile(second.Path)
	if err != nil || string(afterSecond) != string(beforeSecond) {
		t.Fatalf("unattempted note changed: %q, %v", afterSecond, err)
	}
	// Retry reloads the fresh revisions instead of reapplying the old proposal.
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("r")))
	if m.treeBatch.finished || m.treeBatch.confirmed || len(m.treeBatch.notes) != 2 || string(m.treeBatch.notes[0].Content) != string(external) || string(m.treeBatch.notes[1].Content) != string(beforeSecond) || len(m.treeBatch.tagEdits) != 0 {
		t.Fatalf("retry did not reload revisions and drop the old proposal: %+v", m.treeBatch)
	}
	m.treeBatchKey(pressForKeyName("esc"))

	// Skipped rows also verify their preview revision before reporting success.
	skipModel := plainModelFixture(t, "vim")
	skipA := treeFixtureNote(t, skipModel, "skip-a.md", "work/client")
	skipB := treeFixtureNote(t, skipModel, "skip-b.md", "work/client")
	finishTreeCommands(skipModel, skipModel.openTreeBatch("Tags", []string{skipA.ID, skipB.ID}))
	skipModel.Prompt.SetValue("-work")
	finishTreeCommands(skipModel, skipModel.treeBatchKey(pressForKeyName("enter")))
	wantPreview = []string{skipA.ID + " skipped", skipB.ID + " skipped"}
	if !reflect.DeepEqual(skipModel.treeBatch.preview, wantPreview) {
		t.Fatalf("skip preview = %q, want %q", skipModel.treeBatch.preview, wantPreview)
	}
	beforeSkipB, err := os.ReadFile(skipB.Path)
	if err != nil {
		t.Fatal(err)
	}
	externalSkip := []byte("# skip-a.md\n\nChanged skipped row\n")
	if err := os.WriteFile(skipA.Path, externalSkip, 0600); err != nil {
		t.Fatal(err)
	}
	finishTreeCommands(skipModel, skipModel.treeBatchKey(pressForKeyName("enter")))
	if !skipModel.treeBatch.finished || len(skipModel.treeBatch.preview) != 2 ||
		!strings.HasPrefix(skipModel.treeBatch.preview[0], "failed "+skipA.ID+" · ") ||
		!strings.Contains(skipModel.treeBatch.preview[0], "changed") ||
		skipModel.treeBatch.preview[1] != "unattempted "+skipB.ID {
		t.Fatalf("stale skipped row result = %q", skipModel.treeBatch.preview)
	}
	afterSkipA, err := os.ReadFile(skipA.Path)
	if err != nil || string(afterSkipA) != string(externalSkip) {
		t.Fatalf("stale skipped row was overwritten: %q, %v", afterSkipA, err)
	}
	afterSkipB, err := os.ReadFile(skipB.Path)
	if err != nil || string(afterSkipB) != string(beforeSkipB) {
		t.Fatalf("unattempted skipped row changed: %q, %v", afterSkipB, err)
	}
}

func TestTreeBatchBulkTagsCannotApplyWithoutPreview(t *testing.T) {
	m := plainModelFixture(t, "vim")
	note := treeFixtureNote(t, m, "nopreview.md", "old")
	before, err := os.ReadFile(note.Path)
	if err != nil {
		t.Fatal(err)
	}
	m.Prompt.SetValue("+new -old")
	if m.treeBatch != nil {
		t.Fatal("fixture already had a tree batch")
	}
	state := &treeBatchState{operation: "Tags", store: m.Store, ids: []string{note.ID}, notes: []notebook.Note{note}}
	command := m.runTreeBatch(state)
	if command == nil {
		t.Fatal("runTreeBatch did not start")
	}
	done, ok := command().(treeBatchDone)
	if !ok || done.err == nil || !strings.Contains(done.err.Error(), "review the tag changes") {
		t.Fatalf("unpreviewed bulk tags = %+v, want review error", done)
	}
	after, err := os.ReadFile(note.Path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("unpreviewed bulk tags changed the note: %q, %v", after, err)
	}
}

func TestTreeBatchBulkTagsApplyConfirmedProposal(t *testing.T) {
	m := plainModelFixture(t, "vim")
	note := treeFixtureNote(t, m, "proposal.md", "old")
	finishTreeCommands(m, m.openTreeBatch("Tags", []string{note.ID}))
	m.Prompt.SetValue("+new -old")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	wantPreview := []string{note.ID + " +new -old"}
	if !m.treeBatch.confirmed || !reflect.DeepEqual(m.treeBatch.preview, wantPreview) {
		t.Fatalf("preview = %q, want %q", m.treeBatch.preview, wantPreview)
	}
	// Even if the prompt text changes after confirmation, apply uses the
	// proposal the user actually reviewed.
	m.Prompt.SetValue("+other")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	got, err := m.Store.Read(m.Context, note.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(got.Tags, "new") || slices.Contains(got.Tags, "old") || slices.Contains(got.Tags, "other") {
		t.Fatalf("applied tags = %v, want the confirmed +new -old proposal", got.Tags)
	}
	if !m.treeBatch.finished || !reflect.DeepEqual(m.treeBatch.preview, []string{"completed " + note.ID}) {
		t.Fatalf("result = %q", m.treeBatch.preview)
	}
}

func TestTreeBatchMutationDoesNotRepeatAfterRefreshFailure(t *testing.T) {
	m := plainModelFixture(t, "vim")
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
