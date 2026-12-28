//go:build !plan9

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/pkg/notebook"
)

func openDuplicateFixture(t *testing.T) *Model {
	t.Helper()
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	return m
}

func openDuplicatePrompt(t *testing.T, m *Model) {
	t.Helper()
	pressLeaderKey(m, 'u')
	if m.Overlay != duplicateOverlay {
		t.Fatalf("leader Ctrl+G u opened overlay %q, want %q (message %q)", m.Overlay, duplicateOverlay, m.Message)
	}
}

func pasteDuplicateTitle(m *Model, title string) {
	m.Update(tea.PasteMsg{Content: title})
}

func submitDuplicateTitle(t *testing.T, m *Model, title string) {
	t.Helper()
	pasteDuplicateTitle(m, title)
	if m.Prompt.Value() != title {
		t.Fatalf("prompt value = %q, want %q", m.Prompt.Value(), title)
	}
	press(m, tea.KeyEnter, "", 0)
}

func duplicateNotes(t *testing.T, m *Model) []notebook.Note {
	t.Helper()
	notes, err := m.Store.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return notes
}

func TestDuplicateRegistryLeaderHelpPaletteAndExDiscoverability(t *testing.T) {
	action, ok := ActionByID(ActionDuplicateID)
	if !ok {
		t.Fatal("duplicate action missing from registry")
	}
	if action.LegacyID != "duplicate" || action.Leader != "u" || len(action.Commands) != 1 || action.Commands[0] != "duplicate" {
		t.Fatalf("duplicate action metadata = %#v", action)
	}
	if action.Group != "Note" || action.Label == "" || action.Description == "" {
		t.Fatalf("duplicate action help metadata = %#v", action)
	}
	if action.Available(nil) {
		t.Fatal("duplicate available without an active note")
	}
	for _, context := range []ActionContext{ContextNormal, ContextInsert, ContextVisual, ContextEntry, ContextCommand, ContextTree, ContextSearchInput, ContextSearchNavigation, ContextDialog} {
		got, ok := ActionForSequence("ctrl+g u", context, FlavorVim)
		if !ok || got.ID != ActionDuplicateID {
			t.Fatalf("Ctrl+G u in context %d = %#v, %t", context, got, ok)
		}
	}
	if got, ok := ActionForCommand(":duplicate"); !ok || got.ID != ActionDuplicateID {
		t.Fatalf(":duplicate command = %#v, %t", got, ok)
	}

	m := openDuplicateFixture(t)
	if !action.Available(m) {
		t.Fatal("duplicate unavailable with an active note")
	}
	doc := m.shortcutHelpDocument()
	foundHelp := false
	for _, section := range doc.Sections {
		for _, row := range section.Rows {
			if row.ActionID != ActionDuplicateID {
				continue
			}
			foundHelp = true
			if row.Keys != "Ctrl+G u" || row.Label != action.Label || !strings.Contains(row.Aliases, ":duplicate") || !row.Available {
				t.Fatalf("help row = %#v", row)
			}
		}
	}
	if !foundHelp {
		t.Fatal("built-in shortcut help omitted the duplicate action")
	}

	// The main Ctrl+G p picker lists the action without a filter and finds it
	// with the duplicate query, with the Ex alias and shortcut attached.
	m.openCommandPalette("")
	items := m.paletteCommands()
	foundPicker := false
	for _, item := range items {
		if item.action == "duplicate" {
			foundPicker = true
			if item.group != paletteNotes || item.label != action.Label || !strings.Contains(item.keyHint, "Ctrl+G u") || item.vimHint() != ":duplicate" {
				t.Fatalf("picker duplicate item = %#v", item)
			}
		}
	}
	if !foundPicker {
		t.Fatal("main command picker omitted the duplicate action")
	}
	matches := m.matchingCommands(items, "duplicate")
	if len(matches) == 0 || matches[0].action != "duplicate" {
		t.Fatalf("picker duplicate query = %#v", matches)
	}
	m.closeOverlay()

	noActive := modelFixture(t, "vim")
	noActive.openCommandPalette("")
	for _, item := range noActive.paletteCommands() {
		if item.action == "duplicate" {
			t.Fatal("main command picker listed duplicate without an active note")
		}
	}
	if got := noActive.runEx(ParseEx(":duplicate")); got != nil || noActive.Message != "Open a note first" {
		t.Fatalf(":duplicate without active note = %v, %q", got, noActive.Message)
	}

	helpModel := openDuplicateFixture(t)
	helpModel.openHelp("duplicate")
	if view := ansi.Strip(helpModel.View().Content); !strings.Contains(view, "Duplicate active note") || !strings.Contains(view, "Ctrl+G u") {
		t.Fatalf("shortcut help view omitted the duplicate action: %q", view)
	}

	leaderModel := openDuplicateFixture(t)
	leaderModel.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	press(leaderModel, 'g', "", tea.ModCtrl)
	leaderModel.Update(leaderPopupDue(leaderModel.leaderGeneration))
	if view := ansi.Strip(leaderModel.View().Content); !strings.Contains(view, "Ctrl+G shortcuts") || !strings.Contains(view, "u duplicate") {
		t.Fatalf("leader popup omitted the duplicate shortcut: %q", view)
	}
	press(leaderModel, tea.KeyEsc, "", 0)
	if leaderModel.Leader {
		t.Fatal("Esc did not close the leader popup")
	}
}

func TestSpaceLeaderDuplicateUsesActiveNoteAndExistingLeaderKeysRemain(t *testing.T) {
	m := modelFixture(t, "vim")
	if _, err := m.Store.Create(context.Background(), notebook.NewOptions{Title: "Other note", Path: "other.md"}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("tree")
	for i, row := range m.Rows {
		if row.ID == "other.md" {
			m.Selected = i
		}
	}
	if row, ok := m.currentTreeRow(); !ok || row.ID != "other.md" {
		t.Fatalf("tree selection = %#v, %t; want other.md", row, ok)
	}
	// Space is the default leader. The duplicate action targets the active
	// note, not the tree selection.
	press(m, ' ', " ", 0)
	press(m, 'u', "u", 0)
	if m.Overlay != duplicateOverlay {
		t.Fatalf("Space u opened %q, want duplicate", m.Overlay)
	}
	submitDuplicateTitle(t, m, "Active copy")
	if m.Active == nil || !strings.HasSuffix(m.Active.ID, "-active-copy.md") || m.Active.ID == "question.md" {
		t.Fatalf("active after Space u duplicate = %v", m.Active)
	}
	if !strings.HasPrefix(string(m.Active.Content), "# Active copy\n\n") || strings.Contains(string(m.Active.Content), "Other note") {
		t.Fatalf("duplicate used wrong source: %q", m.Active.Content)
	}
	if got := duplicateNotes(t, m); len(got) != 3 {
		t.Fatalf("notes after duplicate = %d, want 3", len(got))
	}

	// Configured backslash leader uses the same registry binding.
	m2 := openDuplicateFixture(t)
	m2.Config.TUI.Leader = "backslash"
	press(m2, '\\', `\`, 0)
	press(m2, 'u', "u", 0)
	if m2.Overlay != duplicateOverlay {
		t.Fatalf("backslash u opened %q, want duplicate", m2.Overlay)
	}
	press(m2, tea.KeyEsc, "", 0)
	if m2.Overlay != "" {
		t.Fatalf("Esc left overlay %q", m2.Overlay)
	}

	// Space d still prepares the delete batch, and Space n still opens the
	// new-note form.
	m3 := openDuplicateFixture(t)
	press(m3, ' ', " ", 0)
	press(m3, 'd', "d", 0)
	if m3.Overlay != "note-batch" || m3.treeBatch == nil || m3.treeBatch.operation != "Delete" {
		t.Fatalf("Space d = overlay %q, batch %#v", m3.Overlay, m3.treeBatch)
	}
	if m3.treeBatch.ids == nil || len(m3.treeBatch.ids) != 1 || m3.treeBatch.ids[0] != "question.md" {
		t.Fatalf("Space d targets = %v", m3.treeBatch.ids)
	}
	m4 := openDuplicateFixture(t)
	press(m4, ' ', " ", 0)
	press(m4, 'n', "n", 0)
	if m4.Overlay != "new" {
		t.Fatalf("Space n opened %q, want new", m4.Overlay)
	}
}

func TestDuplicateDirtyBufferSavesLatestThenClonesAndOpens(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	source := bom + "---\r\ntitle: Metadata\r\n---\r\n\r\nOld title\r\n=====\r\n\r\nTags: #keep\r\n\r\nBody #inline stays.\r\n"
	m := modelFixture(t, "vim")
	if err := os.WriteFile(filepath.Join(m.Store.Repo, "question.md"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.Mode = "INSERT"
	m.Editor.Pos = len(m.Editor.Text)
	for _, r := range "Latest edit" {
		press(m, r, string(r), 0)
	}
	if !m.Dirty {
		t.Fatal("typing did not make the source buffer dirty")
	}
	latest := source + "Latest edit"

	// Space u saves the latest buffer through the existing save-first queue
	// before opening the title prompt.
	pressLeaderKey(m, 'u')
	if m.Overlay != duplicateOverlay {
		t.Fatalf("duplicate overlay = %q, want %q", m.Overlay, duplicateOverlay)
	}
	if m.Dirty || m.notebookWrite != nil {
		t.Fatalf("save-first did not finish before prompt: dirty=%t write=%v", m.Dirty, m.notebookWrite)
	}
	assertNoteBytes(t, m, "question.md", latest)
	if got := duplicateNotes(t, m); len(got) != 1 {
		t.Fatalf("triggering duplicate created %d notes, want 1", len(got))
	}
	if m.Focus != "editor" || m.Prompt.Value() != "" {
		t.Fatalf("prompt state focus=%q value=%q", m.Focus, m.Prompt.Value())
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Duplicate note") || !strings.Contains(view, "New title") || !strings.Contains(view, "Enter create copy · Esc cancel") {
		t.Fatalf("duplicate dialog view = %q", view)
	}
	if strings.Contains(view, "> New title") || strings.Contains(view, "New title: >") {
		t.Fatalf("duplicate dialog kept a redundant prompt: %q", view)
	}

	// Paste supplies the new title; Enter creates and opens the clone.
	m.Update(tea.PasteMsg{Content: "Fresh title"})
	if m.Prompt.Value() != "Fresh title" {
		t.Fatalf("pasted prompt value = %q", m.Prompt.Value())
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.notebookWrite != nil {
		t.Fatalf("after Enter: overlay=%q write=%v dialog=%q", m.Overlay, m.notebookWrite, m.DialogMessage)
	}
	if m.Active == nil || m.Active.ID == "question.md" || filepath.Dir(m.Active.ID) != "." || !strings.HasSuffix(m.Active.ID, "-fresh-title.md") {
		t.Fatalf("clone was not opened alongside source: %v", m.Active)
	}
	cloneID := m.Active.ID
	wantClone := bom + "---\r\ntitle: Metadata\r\n---\r\n\r\nFresh title\r\n=====\r\n\r\nTags: #keep\r\n\r\nBody #inline stays.\r\nLatest edit"
	if string(m.Active.Content) != wantClone || m.Editor.Value() != wantClone {
		t.Fatalf("clone content = %q, want %q", m.Active.Content, wantClone)
	}
	if m.Active.Title != "Fresh title" || !m.Active.HasTagPrefix("keep") || !m.Active.HasTagPrefix("inline") {
		t.Fatalf("clone metadata = title %q tags %v", m.Active.Title, m.Active.Tags)
	}
	assertNoteBytes(t, m, "question.md", latest)
	assertNoteBytes(t, m, cloneID, wantClone)
	if got := duplicateNotes(t, m); len(got) != 2 {
		t.Fatalf("notes after clone = %d, want 2", len(got))
	}
	if m.Focus != "editor" || m.Dirty || m.WriteGeneration != 2 || m.PendingWrites["question.md"] == 0 || m.PendingWrites[cloneID] == 0 {
		t.Fatalf("clone state focus=%q dirty=%t writes=%d pending=%v", m.Focus, m.Dirty, m.WriteGeneration, m.PendingWrites)
	}
	if m.Saved != m.Active.Revision() {
		t.Fatal("clone saved revision does not match the opened note")
	}
	if !strings.Contains(m.Message, "Duplicated as "+cloneID) {
		t.Fatalf("success message = %q", m.Message)
	}
}

func TestDuplicateDialogValidationPasteAndCancel(t *testing.T) {
	m := openDuplicateFixture(t)
	original, err := os.ReadFile(filepath.Join(m.Store.Repo, "question.md"))
	if err != nil {
		t.Fatal(err)
	}
	openDuplicatePrompt(t, m)

	// The title field has one clear label with no redundant widget prompt or
	// placeholder, and its native cursor aligns with the start of the label's
	// input area. Rendering must not mutate the shared model prompt.
	promptPrompt, promptPlaceholder := m.Prompt.Prompt, m.Prompt.Placeholder
	promptWidth, promptPos := m.Prompt.Width(), m.Prompt.Position()
	view := m.View()
	plain := ansi.Strip(view.Content)
	var titleLine string
	titleRow := -1
	for row, line := range strings.Split(plain, "\n") {
		if at := strings.Index(line, duplicateTitleLabel); at >= 0 {
			titleLine, titleRow = line, row
			break
		}
	}
	if titleRow < 0 {
		t.Fatalf("duplicate dialog omitted the title label: %q", plain)
	}
	if strings.Contains(titleLine, ">") || strings.Contains(titleLine, "New title:") {
		t.Fatalf("duplicate title line has a redundant prompt/placeholder: %q", titleLine)
	}
	labelAt := strings.Index(titleLine, duplicateTitleLabel)
	wantCursor := tea.Position{X: lipgloss.Width(titleLine[:labelAt+len(duplicateTitleLabel)]), Y: titleRow}
	if view.Cursor == nil || view.Cursor.Position != wantCursor {
		t.Fatalf("empty duplicate title cursor = %+v, want %+v (line %q)", view.Cursor, wantCursor, titleLine)
	}
	if m.Prompt.Prompt != promptPrompt || m.Prompt.Placeholder != promptPlaceholder || m.Prompt.Width() != promptWidth || m.Prompt.Position() != promptPos {
		t.Fatalf("duplicate dialog view mutated the shared prompt: %#v", m.Prompt)
	}

	// Empty and whitespace-only titles are rejected without closing the
	// prompt or writing anything.
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != duplicateOverlay || !strings.Contains(m.DialogMessage, "title is required") || m.notebookWrite != nil {
		t.Fatalf("empty title: overlay=%q dialog=%q write=%v", m.Overlay, m.DialogMessage, m.notebookWrite)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "title is required") {
		t.Fatal("validation error was not visible in the dialog")
	}
	pasteDuplicateTitle(m, "   ")
	if m.DialogMessage != "" {
		t.Fatalf("editing title did not clear validation message: %q", m.DialogMessage)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != duplicateOverlay || !strings.Contains(m.DialogMessage, "title is required") {
		t.Fatalf("blank title: overlay=%q dialog=%q", m.Overlay, m.DialogMessage)
	}

	// Control characters are rejected by the shared title validation when a
	// title reaches the dialog handler.
	if cmd := m.duplicateNote("Bad\ttitle"); cmd != nil || m.Overlay != duplicateOverlay || !strings.Contains(m.DialogMessage, "control characters") {
		t.Fatalf("control title: cmd=%v overlay=%q dialog=%q", cmd, m.Overlay, m.DialogMessage)
	}

	// A question mark is ordinary title text in this dialog, not help.
	m.Prompt.SetValue("")
	pasteDuplicateTitle(m, "Why? Now")
	if m.Overlay != duplicateOverlay || m.Prompt.Value() != "Why? Now" {
		t.Fatalf("question mark in title: overlay=%q value=%q", m.Overlay, m.Prompt.Value())
	}
	typedView := m.View()
	typedPlain := ansi.Strip(typedView.Content)
	typedLine, typedRow := "", -1
	for row, line := range strings.Split(typedPlain, "\n") {
		if strings.Contains(line, duplicateTitleLabel+"Why? Now") {
			typedLine, typedRow = line, row
			break
		}
	}
	if typedRow < 0 {
		t.Fatalf("typed duplicate title line missing: %q", typedPlain)
	}
	whyAt := strings.Index(typedLine, duplicateTitleLabel+"Why? Now")
	wantTypedCursor := tea.Position{X: lipgloss.Width(typedLine[:whyAt+len(duplicateTitleLabel+"Why? Now")]), Y: typedRow}
	if typedView.Cursor == nil || typedView.Cursor.Position != wantTypedCursor {
		t.Fatalf("typed duplicate title cursor = %+v, want %+v (line %q)", typedView.Cursor, wantTypedCursor, typedLine)
	}

	// Esc cancels without creating or changing the source note.
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.notebookWrite != nil {
		t.Fatalf("Esc cancel: overlay=%q write=%v", m.Overlay, m.notebookWrite)
	}
	if got := duplicateNotes(t, m); len(got) != 1 {
		t.Fatalf("canceled prompt created %d notes", len(got))
	}
	after, err := os.ReadFile(filepath.Join(m.Store.Repo, "question.md"))
	if err != nil || string(after) != string(original) {
		t.Fatalf("canceled prompt changed source: %q, %v", after, err)
	}
	if m.Active == nil || m.Active.ID != "question.md" || m.Editor.Value() != string(original) {
		t.Fatalf("canceled prompt changed active note: %v", m.Active)
	}

	// Ctrl+C also cancels the prompt.
	openDuplicatePrompt(t, m)
	pasteDuplicateTitle(m, "Discard me")
	press(m, 'c', "", tea.ModCtrl)
	if m.Overlay != "" || len(duplicateNotes(t, m)) != 1 {
		t.Fatalf("Ctrl+C cancel: overlay=%q notes=%d", m.Overlay, len(duplicateNotes(t, m)))
	}

	// The shared prompt still belongs to its other dialog after the duplicate
	// dialog's label-only rendering.
	m.openTags()
	tagsView := ansi.Strip(m.View().Content)
	if m.Overlay != "tags" || !strings.Contains(tagsView, "Edit tags") || strings.Contains(tagsView, "Duplicate note") {
		t.Fatalf("tags dialog after duplicate = %q", tagsView)
	}
	press(m, tea.KeyEsc, "", 0)
}

func TestDuplicatePromptErrorsAndCancellationKeepBufferForRetry(t *testing.T) {
	t.Run("lock wait and cancel then retry", func(t *testing.T) {
		m := openDuplicateFixture(t)
		openDuplicatePrompt(t, m)
		pasteDuplicateTitle(m, "Locked copy")
		unlock := holdNotebookLock(t, m)
		_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		assertWaitingForLock(t, m, cmd)
		if m.Overlay != duplicateOverlay || m.Prompt.Value() != "Locked copy" || len(duplicateNotes(t, m)) != 1 {
			t.Fatalf("waiting state: overlay=%q prompt=%q notes=%d", m.Overlay, m.Prompt.Value(), len(duplicateNotes(t, m)))
		}
		// Esc cancels the pending write but leaves the prompt and its title
		// intact so the user can retry.
		press(m, tea.KeyEsc, "", 0)
		done := cmd().(notebookWriteDone)
		if next := m.finishNotebookWrite(done); next != nil {
			t.Fatalf("canceled waiting write returned %v", next)
		}
		if m.Overlay != duplicateOverlay || m.notebookWrite != nil || !strings.Contains(m.DialogMessage, "Canceled duplicate note") {
			t.Fatalf("after cancel: overlay=%q write=%v dialog=%q", m.Overlay, m.notebookWrite, m.DialogMessage)
		}
		if m.Prompt.Value() != "Locked copy" || len(duplicateNotes(t, m)) != 1 {
			t.Fatalf("canceled prompt state: prompt=%q notes=%d", m.Prompt.Value(), len(duplicateNotes(t, m)))
		}
		unlock()
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "" || m.Active == nil || !strings.HasSuffix(m.Active.ID, "-locked-copy.md") {
			t.Fatalf("retry did not create clone: overlay=%q active=%v dialog=%q", m.Overlay, m.Active, m.DialogMessage)
		}
		if got := duplicateNotes(t, m); len(got) != 2 {
			t.Fatalf("after retry notes = %d, want 2", len(got))
		}
	})

	t.Run("missing source", func(t *testing.T) {
		m := openDuplicateFixture(t)
		openDuplicatePrompt(t, m)
		pasteDuplicateTitle(m, "Missing source copy")
		if err := os.Remove(filepath.Join(m.Store.Repo, "question.md")); err != nil {
			t.Fatal(err)
		}
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != duplicateOverlay || m.notebookWrite != nil || m.Prompt.Value() != "Missing source copy" {
			t.Fatalf("missing source state: overlay=%q write=%v prompt=%q", m.Overlay, m.notebookWrite, m.Prompt.Value())
		}
		if m.DialogMessage == "" || !strings.Contains(ansi.Strip(m.View().Content), "question.md") {
			t.Fatalf("missing source error not shown: %q", m.DialogMessage)
		}
		if m.Active == nil || m.Active.ID != "question.md" || m.Editor.Value() != "# Question?\n\n" {
			t.Fatalf("missing source lost active buffer: %v %q", m.Active, m.Editor.Value())
		}
		if got := duplicateNotes(t, m); len(got) != 0 {
			t.Fatalf("missing source created notes: %d", len(got))
		}
		press(m, tea.KeyEsc, "", 0)
		if m.Overlay != "" {
			t.Fatalf("Esc did not close error prompt: %q", m.Overlay)
		}
	})

	t.Run("external edit after opening prompt fails without cloning", func(t *testing.T) {
		m := openDuplicateFixture(t)
		before := m.Editor.Value()
		openDuplicatePrompt(t, m)
		pasteDuplicateTitle(m, "Stale copy")
		const external = "# External change\n\nNew disk body.\n"
		if err := os.WriteFile(filepath.Join(m.Store.Repo, "question.md"), []byte(external), 0600); err != nil {
			t.Fatal(err)
		}
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != duplicateOverlay || m.notebookWrite != nil || m.Prompt.Value() != "Stale copy" {
			t.Fatalf("stale prompt state: overlay=%q write=%v prompt=%q", m.Overlay, m.notebookWrite, m.Prompt.Value())
		}
		if !strings.Contains(m.DialogMessage, "changed on disk") {
			t.Fatalf("stale prompt error = %q", m.DialogMessage)
		}
		if got := duplicateNotes(t, m); len(got) != 1 {
			t.Fatalf("stale prompt created %d notes", len(got))
		}
		if disk, err := os.ReadFile(filepath.Join(m.Store.Repo, "question.md")); err != nil || string(disk) != external {
			t.Fatalf("stale prompt changed external source: %q, %v", disk, err)
		}
		if m.Active == nil || m.Active.ID != "question.md" || m.Editor.Value() != before {
			t.Fatalf("stale prompt changed visible buffer: %v %q", m.Active, m.Editor.Value())
		}
	})
}

func TestDuplicateCanceledAfterCommitFinishesOnce(t *testing.T) {
	m := openDuplicateFixture(t)
	openDuplicatePrompt(t, m)
	pasteDuplicateTitle(m, "Committed copy")
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || m.notebookWrite == nil {
		t.Fatal("duplicate write did not start")
	}
	done, ok := cmd().(notebookWriteDone)
	if !ok {
		t.Fatalf("duplicate command returned %T", cmd())
	}
	if done.result.err != nil || !done.result.committed || done.result.note.ID == "" {
		t.Fatalf("duplicate result = %+v, want a committed note", done.result)
	}
	m.notebookWrite.canceled = true
	if next := m.finishNotebookWrite(done); next != nil {
		t.Fatalf("committed cancellation returned another command: %v", next)
	}
	if m.notebookWrite != nil || m.Overlay != "" || m.Active == nil || m.Active.ID != done.result.note.ID {
		t.Fatalf("committed cancellation left stale UI: pending=%v overlay=%q active=%v", m.notebookWrite != nil, m.Overlay, m.Active)
	}
	if got := duplicateNotes(t, m); len(got) != 2 {
		t.Fatalf("committed cancellation notes = %d, want 2", len(got))
	}
	if m.Active.Title != "Committed copy" || m.Dirty {
		t.Fatalf("committed clone state: title=%q dirty=%t", m.Active.Title, m.Dirty)
	}
}

func TestDuplicateExCommandAndMainPaletteRunPrompt(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*testing.T, *Model)
	}{
		{"Ex command", func(t *testing.T, m *Model) {
			press(m, ':', ":", 0)
			if m.Overlay != "command" || m.CommandPrompt.Value() != ":" {
				t.Fatalf("Ex prompt did not open: overlay=%q value=%q", m.Overlay, m.CommandPrompt.Value())
			}
			m.updateCommandFilter(tea.PasteMsg{Content: "duplicate"})
			if !strings.Contains(ansi.Strip(m.View().Content), "› Duplicate active note") {
				t.Fatal("Ex prompt did not select the duplicate command")
			}
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			finishNoteWrites(m, cmd)
		}},
		{"main palette", func(t *testing.T, m *Model) {
			pressLeaderKey(m, 'p')
			if m.Overlay != "command" {
				t.Fatalf("palette did not open: %q", m.Overlay)
			}
			m.updateCommandFilter(tea.PasteMsg{Content: "duplicate"})
			matches := m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value())
			index := -1
			for i, item := range matches {
				if item.action == "duplicate" {
					index = i
					break
				}
			}
			if index < 0 {
				t.Fatalf("main picker matches = %#v", matches)
			}
			m.CommandSelection = index
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			finishNoteWrites(m, cmd)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := openDuplicateFixture(t)
			tc.run(t, m)
			if m.Overlay != duplicateOverlay || m.Focus != "editor" || len(duplicateNotes(t, m)) != 1 {
				t.Fatalf("after %s: overlay=%q focus=%q notes=%d dialog=%q", tc.name, m.Overlay, m.Focus, len(duplicateNotes(t, m)), m.DialogMessage)
			}
			submitDuplicateTitle(t, m, "Picker copy")
			if m.Active == nil || !strings.HasSuffix(m.Active.ID, "-picker-copy.md") || len(duplicateNotes(t, m)) != 2 {
				t.Fatalf("palette-created clone: active=%v notes=%d", m.Active, len(duplicateNotes(t, m)))
			}
		})
	}

	for _, input := range []string{":duplicate title", ":2duplicate", ":duplicate!"} {
		parsed := ParseEx(input)
		if parsed.Kind != ExParseError {
			t.Fatalf("ParseEx(%q) = %#v, want ExParseError", input, parsed)
		}
	}
	if parsed := ParseEx(":duplicate"); parsed.Kind != ExParseCommand || parsed.Command != "duplicate" || parsed.Args != "" {
		t.Fatalf("ParseEx(:duplicate) = %#v", parsed)
	}
	exItem := exPaletteItem(ParseEx(":duplicate"))
	if exItem.label != "Duplicate active note" || exItem.group != paletteNotes {
		t.Fatalf("Ex duplicate palette item = %#v", exItem)
	}
}

func TestDuplicateTooLargeBufferAndResultAreRejected(t *testing.T) {
	t.Run("retitled result exceeds editor limit", func(t *testing.T) {
		m := openDuplicateFixture(t)
		prefix := "# A\n\n"
		content := prefix + strings.Repeat("x", maxEditable-len(prefix))
		m.Editor.Text = []rune(content)
		m.Editor.Pos = 0
		m.Dirty = false
		openDuplicatePrompt(t, m)
		submitDuplicateTitle(t, m, "A title that makes the copy too large")
		if m.Overlay != duplicateOverlay || m.DialogMessage != noteLimitMessage {
			t.Fatalf("over-limit result: overlay=%q dialog=%q", m.Overlay, m.DialogMessage)
		}
		if got := duplicateNotes(t, m); len(got) != 1 {
			t.Fatalf("over-limit result created %d notes", len(got))
		}
	})

	t.Run("buffer exceeds editor limit", func(t *testing.T) {
		m := openDuplicateFixture(t)
		m.Editor.Text = make([]rune, maxEditable+1)
		m.Editor.Pos = 0
		m.Dirty = false
		openDuplicatePrompt(t, m)
		submitDuplicateTitle(t, m, "Simple title")
		if m.Overlay != duplicateOverlay || m.DialogMessage != noteLimitMessage {
			t.Fatalf("over-limit buffer: overlay=%q dialog=%q", m.Overlay, m.DialogMessage)
		}
		if got := duplicateNotes(t, m); len(got) != 1 {
			t.Fatalf("over-limit buffer created %d notes", len(got))
		}
	})
}

func TestDuplicateDirtyConflictStopsBeforePrompt(t *testing.T) {
	m := openDuplicateFixture(t)
	m.Editor.Mode = "INSERT"
	m.Editor.Pos = len(m.Editor.Text)
	for _, r := range "local edit" {
		press(m, r, string(r), 0)
	}
	if !m.Dirty {
		t.Fatal("buffer not dirty")
	}
	const external = "# External while dirty\n"
	if err := os.WriteFile(filepath.Join(m.Store.Repo, "question.md"), []byte(external), 0600); err != nil {
		t.Fatal(err)
	}
	pressLeaderKey(m, 'u')
	if m.Overlay != "conflict" || !m.Dirty || !strings.Contains(m.DialogMessage, "changed on disk") {
		t.Fatalf("dirty conflict state: overlay=%q dirty=%t dialog=%q", m.Overlay, m.Dirty, m.DialogMessage)
	}
	if got := duplicateNotes(t, m); len(got) != 1 {
		t.Fatalf("dirty conflict created %d notes", len(got))
	}
	if disk, err := os.ReadFile(filepath.Join(m.Store.Repo, "question.md")); err != nil || string(disk) != external {
		t.Fatalf("dirty conflict overwrote external source: %q, %v", disk, err)
	}
	if !strings.Contains(m.Editor.Value(), "local edit") || m.Active == nil || m.Active.ID != "question.md" {
		t.Fatalf("dirty conflict lost buffer: active=%v value=%q", m.Active, m.Editor.Value())
	}
}
