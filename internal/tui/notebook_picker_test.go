//go:build !plan9

package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/naterator/notes/pkg/notebook"
)

func pickerProjectFixture(t *testing.T) *Model {
	t.Helper()
	m := treeTestModel(t, map[string]string{
		"design/api-review.md":    treeNote("API design review and open questions", "#projects", "Review the public API surface."),
		"work/migration.md":       treeNote("Database migration and rollback plan", "#projects", "Test the rollback procedure before the next release."),
		"work/desktop-release.md": treeNote("Release checklist for the desktop app", "#projects #reference", "Ship the desktop build."),
		"planning/research.md":    treeNote("Research notes for the next planning session", "#projects", "Compare storage engines."),
		"build/setup.md":          treeNote("Setup guide for the new build server", "#projects", "Install the toolchain."),
		"inbox/loose.md":          treeNote("Loose untagged note", "", "No project tag here."),
		"archive/old.md":          treeNote("Archived planning notes", "#archive", "Old planning material."),
	})
	times := map[string]time.Time{
		"archive/old.md":          time.Date(2026, 12, 16, 12, 0, 0, 0, time.Local),
		"inbox/loose.md":          time.Date(2026, 12, 17, 12, 0, 0, 0, time.Local),
		"design/api-review.md":    time.Date(2026, 12, 19, 12, 0, 0, 0, time.Local),
		"planning/research.md":    time.Date(2026, 12, 23, 12, 0, 0, 0, time.Local),
		"build/setup.md":          time.Date(2026, 12, 26, 12, 0, 0, 0, time.Local),
		"work/migration.md":       time.Date(2026, 12, 27, 12, 0, 0, 0, time.Local),
		"work/desktop-release.md": time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local),
	}
	for id, modified := range times {
		path := filepath.Join(m.Store.Repo, filepath.FromSlash(id))
		if err := os.Chtimes(path, modified, modified); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	return m
}

func pickerItemIDs(items []commandItem) []string {
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if item.kind == paletteNoteItem {
			ids = append(ids, item.noteID)
		}
	}
	return ids
}

func TestNotebookPickerKeyboardArrowsEnterAndDraftCancel(t *testing.T) {
	m := pickerProjectFixture(t)
	if err := m.open("planning/research.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.Pos = 5
	m.Editor.render()
	press(m, 'i', "i", 0)
	press(m, 'X', "X", 0)
	press(m, tea.KeyEsc, "", 0)
	initialDraft := m.Editor.Value()

	// Ctrl+G a opens the all-notes picker immediately with the query focused.
	pressLeaderKey(m, 'a')
	if m.Overlay != "command" || m.picker.kind != pickerNotebook || m.picker.scope != allGroupKey {
		t.Fatalf("shortcut opened overlay=%q kind=%v scope=%q", m.Overlay, m.picker.kind, m.picker.scope)
	}
	items := m.pickerItems()
	if got := items[0].noteID; got != "work/desktop-release.md" {
		t.Fatalf("empty all-notes picker first item = %q, want newest note", got)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Modified") {
		t.Fatal("picker omitted the Modified date column")
	}
	// No Tab is needed: typing filters, arrows move the highlight, Enter opens.
	press(m, tea.KeyDown, "", 0)
	if m.CommandSelection != 1 {
		t.Fatalf("Down selected %d, want 1", m.CommandSelection)
	}
	press(m, tea.KeyUp, "", 0)
	if m.CommandSelection != 0 {
		t.Fatalf("Up selected %d, want 0", m.CommandSelection)
	}
	for _, r := range "rollback" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	if got := pickerItemIDs(m.pickerItems()); len(got) != 1 || got[0] != "work/migration.md" {
		t.Fatalf("body search results = %v, want migration note", got)
	}
	if status := ansi.Strip(m.View().Content); !strings.Contains(status, "1 of 1") || !strings.Contains(status, "in all notes") || !strings.Contains(status, "Best match") {
		t.Fatalf("picker status missing count/scope/order:\n%s", status)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.Active == nil || m.Active.ID != "work/migration.md" || m.Focus != "editor" {
		t.Fatalf("Enter opened overlay=%q active=%v focus=%q", m.Overlay, m.Active, m.Focus)
	}
	// Enter on another note uses the shared save path: the dirty research
	// draft was saved and is not dirty on the newly opened note.
	if saved, err := m.Store.Read(context.Background(), "planning/research.md"); err != nil || string(saved.Content) != initialDraft || m.Dirty {
		t.Fatalf("Enter did not save the previous draft: dirty=%t err=%v saved=%q want=%q", m.Dirty, err, saved.Content, initialDraft)
	}
	active := m.Active.ID

	// Reopen over a dirty draft, type, move and dismiss with Esc: draft, mode,
	// cursor and undo history are untouched and the temporary query is gone.
	press(m, 'i', "i", 0)
	press(m, 'Z', "Z", 0)
	press(m, tea.KeyEsc, "", 0)
	draft, pos, mode := m.Editor.Value(), m.Editor.Pos, m.Editor.Mode
	undo := len(m.Editor.Undo)
	pressLeaderKey(m, '/')
	for _, r := range "release" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	press(m, tea.KeyDown, "", 0)
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "editor" || m.Editor.Value() != draft || m.Editor.Pos != pos || m.Editor.Mode != mode || len(m.Editor.Undo) != undo || m.Active.ID != active {
		t.Fatalf("Esc did not restore draft: overlay=%q focus=%q mode=%q pos=%d/%d undo=%d/%d", m.Overlay, m.Focus, m.Editor.Mode, m.Editor.Pos, pos, len(m.Editor.Undo), undo)
	}
	pressLeaderKey(m, 'a')
	if m.CommandPrompt.Value() != "" || m.picker.query != "" {
		t.Fatalf("temporary query survived dismissal: %q", m.CommandPrompt.Value())
	}
	press(m, tea.KeyEsc, "", 0)
}

func TestNotebookPickerTagScopeCountsSortRemovalRevealAndMouse(t *testing.T) {
	m := pickerProjectFixture(t)
	m.focus("tree")
	selectTreeRoot(t, m, "projects")
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "command" || m.picker.kind != pickerNotebook || m.picker.scope != "projects" {
		t.Fatalf("Enter on group opened overlay=%q kind=%v scope=%q", m.Overlay, m.picker.kind, m.picker.scope)
	}
	if got := pickerItemIDs(m.pickerItems()); len(got) != 5 || got[0] != "design/api-review.md" {
		t.Fatalf("tag picker empty-query title order = %v", got)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "[#projects ×]") {
		t.Fatal("scoped picker omitted its scope chip")
	}
	// Ctrl+R changes only this picker; the saved sidebar preference is untouched.
	treeSort := m.Config.TUI.TreeSort
	press(m, 'r', "", tea.ModCtrl)
	if got := pickerItemIDs(m.pickerItems()); len(got) != 5 || got[0] != "work/desktop-release.md" {
		t.Fatalf("scoped empty-query newest order = %v", got)
	}
	if m.Config.TUI.TreeSort != treeSort {
		t.Fatalf("picker sort wrote tree preference: %q -> %q", treeSort, m.Config.TUI.TreeSort)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "Newest") {
		t.Fatal("picker did not display its Newest order")
	}
	// Moving the highlight and changing order retains the highlighted ID.
	for range 3 {
		press(m, tea.KeyDown, "", 0)
	}
	selected := m.pickerItems()[m.CommandSelection].noteID
	press(m, 'r', "", tea.ModCtrl)
	items := m.pickerItems()
	if got := items[m.CommandSelection].noteID; got != selected {
		t.Fatalf("order change moved highlight from %q to %q", selected, got)
	}
	if got := pickerItemIDs(items); len(got) != 5 || got[0] != "design/api-review.md" {
		t.Fatalf("A–Z order = %v", got)
	}

	for _, r := range "rollback" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	view := ansi.Strip(m.View().Content)
	if got := pickerItemIDs(m.pickerItems()); len(got) != 1 || got[0] != "work/migration.md" {
		t.Fatalf("scoped search = %v", got)
	}
	if !strings.Contains(view, "1 of 1 in #projects") || !strings.Contains(view, "5 total") || !strings.Contains(view, "Best match") {
		t.Fatalf("scoped status = %q", view)
	}
	// Ctrl+T reveals without opening: expands the scoped group, selects the
	// same key and ID, and focuses the tree while the draft stays active.
	active := m.Active
	press(m, 't', "", tea.ModCtrl)
	if m.Overlay != "" || m.Focus != "tree" || !m.Expanded["projects"] || m.Active != active {
		t.Fatalf("Ctrl+T reveal state: overlay=%q focus=%q expanded=%v active=%v", m.Overlay, m.Focus, m.Expanded, m.Active)
	}
	if row := m.Rows[m.Selected]; row.Root || row.ID != "work/migration.md" || row.Key != "projects" {
		t.Fatalf("revealed tree row = %+v", row)
	}

	// Backspace at the start of an empty query removes the scope and widens to
	// all notes; Esc then returns to the same tree position.
	selectTreeRoot(t, m, "projects")
	press(m, tea.KeyEnter, "", 0)
	press(m, tea.KeyBackspace, "", 0)
	if m.picker.scope != allGroupKey || !strings.Contains(ansi.Strip(m.View().Content), "in all notes") {
		t.Fatalf("Backspace did not remove scope: scope=%q", m.picker.scope)
	}
	if got := pickerItemIDs(m.pickerItems()); len(got) != 7 {
		t.Fatalf("unscoped picker notes = %d, want 7", len(got))
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "tree" {
		t.Fatalf("Esc after scope removal: overlay=%q focus=%q", m.Overlay, m.Focus)
	}

	// Clicking the × in the scope chip removes the scope too.
	selectTreeRoot(t, m, "projects")
	press(m, tea.KeyEnter, "", 0)
	_ = m.View()
	hit := m.picker.scopeHit
	if !hit.valid {
		t.Fatal("scoped picker did not publish a chip hit target")
	}
	overlay := m.pointerFrame.overlay
	m.Update(tea.MouseClickMsg{X: overlay.Min.X + hit.start, Y: overlay.Min.Y + hit.row, Button: tea.MouseLeft})
	if m.picker.scope != allGroupKey {
		t.Fatalf("chip × click left scope %q", m.picker.scope)
	}
	press(m, tea.KeyEsc, "", 0)
}

func TestNotebookPickerTagScopeExcludesOtherTagsAndHandlesZeroResults(t *testing.T) {
	m := pickerProjectFixture(t)
	m.focus("tree")
	selectTreeRoot(t, m, "reference")
	press(m, tea.KeyEnter, "", 0)
	for _, r := range "rollback" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	if got := pickerItemIDs(m.pickerItems()); len(got) != 0 {
		t.Fatalf("reference scope included unrelated note: %v", got)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "No matching notes") || !strings.Contains(view, "0 matches in #reference") {
		t.Fatalf("zero-result picker view:\n%s", view)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "command" || m.Active != nil {
		t.Fatalf("Enter on zero results changed state: overlay=%q active=%v", m.Overlay, m.Active)
	}
	press(m, 't', "", tea.ModCtrl)
	if m.Overlay != "command" || m.Focus != "tree" {
		t.Fatalf("Ctrl+T on zero results changed state: overlay=%q focus=%q", m.Overlay, m.Focus)
	}
	press(m, tea.KeyEsc, "", 0)
	// Esc on a startup picker goes to a usable tree with the new-note hint.
	startup, err := NewModel(context.Background(), m.Config, m.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	if startup.Overlay != "command" || startup.picker.kind != pickerNotebook || startup.Focus != "tree" {
		t.Fatalf("startup state overlay=%q kind=%v focus=%q", startup.Overlay, startup.picker.kind, startup.Focus)
	}
	press(startup, tea.KeyEsc, "", 0)
	if startup.Overlay != "" || startup.Focus != "tree" || !strings.Contains(ansi.Strip(startup.View().Content), "to create a note") {
		t.Fatalf("startup Esc state: overlay=%q focus=%q", startup.Overlay, startup.Focus)
	}
}

func TestNotebookPickerSortCyclesTypedAndEmptyOrdersSeparately(t *testing.T) {
	m := pickerProjectFixture(t)
	m.openNotebookPicker(allGroupKey)
	// Empty state starts from defaults: Newest, toggling to A–Z.
	if !strings.Contains(ansi.Strip(m.View().Content), "Newest") {
		t.Fatal("all-notes picker did not start Newest")
	}
	press(m, 'r', "", tea.ModCtrl)
	if !strings.Contains(ansi.Strip(m.View().Content), "A–Z") {
		t.Fatal("empty Ctrl+R did not switch to A–Z")
	}
	// Entering the typed state uses its own default Best match.
	for _, r := range "plan" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	bestIDs := pickerItemIDs(m.pickerItems())
	if len(bestIDs) < 2 {
		t.Fatalf("best matches = %v", bestIDs)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Best match") {
		t.Fatal("typed state did not start at Best match")
	}
	// Typed Ctrl+R cycles Best match -> Newest -> A–Z -> Best match.
	press(m, 'r', "", tea.ModCtrl)
	newest := pickerItemIDs(m.pickerItems())
	if len(newest) != len(bestIDs) || !strings.Contains(ansi.Strip(m.View().Content), "Newest") {
		t.Fatalf("typed Newest order/label: %v", newest)
	}
	press(m, 'r', "", tea.ModCtrl)
	azItems := m.pickerItems()
	if !strings.Contains(ansi.Strip(m.View().Content), "A–Z") {
		t.Fatal("typed second Ctrl+R did not reach A–Z")
	}
	for i := 1; i < len(azItems); i++ {
		if strings.ToLower(azItems[i-1].label) > strings.ToLower(azItems[i].label) {
			t.Fatalf("A–Z order not sorted: %v", pickerItemIDs(azItems))
		}
	}
	press(m, 'r', "", tea.ModCtrl)
	if got := pickerItemIDs(m.pickerItems()); strings.Join(got, ",") != strings.Join(bestIDs, ",") || !strings.Contains(ansi.Strip(m.View().Content), "Best match") {
		t.Fatalf("typed third Ctrl+R did not return to Best match: %v", got)
	}
	// Leaving the typed state restores the empty state's own A–Z order.
	for range "plan" {
		press(m, tea.KeyBackspace, "", 0)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "A–Z") || m.pickerItems()[0].noteID != "design/api-review.md" {
		t.Fatalf("leaving typed state did not restore empty order: %v", pickerItemIDs(m.pickerItems()))
	}
	press(m, tea.KeyEsc, "", 0)
	m.openNotebookPicker(allGroupKey)
	if !strings.Contains(ansi.Strip(m.View().Content), "Newest") {
		t.Fatal("new picker invocation did not reset to default order")
	}
}

func TestGeneralPaletteCtrlRKeepsNoteHitsInMatcherOrder(t *testing.T) {
	m := treeTestModel(t, map[string]string{
		"exact.md":      treeNote("topic", "#projects", "plain body"),
		"meta-topic.md": treeNote("Topic metadata notes", "#projects", "unrelated prose"),
		"body.md":       treeNote("Background reading", "#projects", "This body mentions topic in prose."),
		"fuzzy.md":      treeNote("Theory of pickling", "#projects", "no matching literal here"),
	})
	times := map[string]time.Time{
		"exact.md":      time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local),
		"meta-topic.md": time.Date(2026, 12, 28, 12, 0, 0, 0, time.Local),
		"body.md":       time.Date(2026, 12, 27, 12, 0, 0, 0, time.Local),
		"fuzzy.md":      time.Date(2026, 12, 18, 12, 0, 0, 0, time.Local),
	}
	for id, tm := range times {
		if err := os.Chtimes(filepath.Join(m.Store.Repo, filepath.FromSlash(id)), tm, tm); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if err := m.open("exact.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	pressLeaderKey(m, 'p')
	for _, r := range "topic" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	notesIn := func() []commandItem {
		var notes []commandItem
		for _, item := range m.pickerItems() {
			if item.kind == paletteNoteItem {
				notes = append(notes, item)
			}
		}
		return notes
	}
	ids := func(items []commandItem) []string {
		out := make([]string, 0, len(items))
		for _, item := range items {
			out = append(out, item.noteID)
		}
		return out
	}
	best := ids(notesIn())
	if strings.Join(best, ",") != "exact.md,meta-topic.md,body.md,fuzzy.md" && strings.Join(best, ",") != "exact.md,meta-topic.md,fuzzy.md,body.md" {
		// Metadata prefix "Topic metadata notes" outranks metadata; fuzzy is last.
		t.Fatalf("best match note order = %v", best)
	}
	if best[0] != "exact.md" || best[len(best)-1] != "fuzzy.md" {
		t.Fatalf("best match boundaries = %v", best)
	}
	// All note rows are contiguous inside the Notes section.
	items := m.pickerItems()
	noteStart, noteEnd := -1, -1
	for i, item := range items {
		if item.kind == paletteNoteItem {
			if noteStart < 0 {
				noteStart = i
			}
			noteEnd = i
		}
	}
	if noteStart < 0 || noteEnd-noteStart+1 != len(best) {
		t.Fatalf("note rows are not one coherent section: items=%d notes=%v", len(items), best)
	}
	otherOrder := func(items []commandItem, from, to int) []string {
		var out []string
		for i, item := range items {
			if i >= from && i <= to {
				continue
			}
			out = append(out, paletteItemKey(item))
		}
		return out
	}
	othersBefore := otherOrder(items, noteStart, noteEnd)
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Command palette · Best match") || !strings.Contains(view, "Modified") {
		t.Fatalf("general palette did not display best-match order/column:\n%s", view)
	}
	if strings.Contains(view, "Modified …") || strings.Contains(view, "Modif…") {
		t.Fatal("general palette cropped the Modified heading")
	}

	// The Modified heading sits on the Notes section row directly above the
	// first date cell and ends in the same terminal column.
	viewLines := strings.Split(view, "\n")
	headingRow := -1
	for i, line := range viewLines {
		if strings.Contains(line, "Notes") && strings.Contains(line, "Modified") {
			headingRow = i
			break
		}
	}
	if headingRow < 0 || headingRow+1 >= len(viewLines) {
		t.Fatalf("general palette missing Notes/Modified heading row:\n%s", view)
	}
	firstDate := formatNoteDate(times["exact.md"])
	dateRow := viewLines[headingRow+1]
	if !strings.Contains(dateRow, firstDate) || !strings.Contains(dateRow, "topic") {
		t.Fatalf("general palette first note row does not follow Modified heading: %q", dateRow)
	}
	headingRight := ansi.StringWidth(viewLines[headingRow][:strings.Index(viewLines[headingRow], "Modified")]) + ansi.StringWidth("Modified")
	dateRight := ansi.StringWidth(dateRow[:strings.Index(dateRow, firstDate)]) + ansi.StringWidth(firstDate)
	if headingRight != dateRight {
		t.Fatalf("general Modified heading ends at %d, date ends at %d:\n%q\n%q", headingRight, dateRight, viewLines[headingRow], dateRow)
	}

	// Put the highlight on a note; changing order retains that note ID.
	want := "body.md"
	for i := 0; i < noteStart; i++ {
		press(m, tea.KeyDown, "", 0)
	}
	for m.pickerItems()[m.CommandSelection].noteID != want {
		press(m, tea.KeyDown, "", 0)
	}
	press(m, 'r', "", tea.ModCtrl)
	newestItems := notesIn()
	if got := ids(newestItems); strings.Join(got, ",") != "meta-topic.md,body.md,exact.md,fuzzy.md" {
		t.Fatalf("general Newest note order = %v", got)
	}
	if got := m.pickerItems()[m.CommandSelection].noteID; got != want {
		t.Fatalf("general order change moved highlight from %q to %q", want, got)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "Command palette · Newest") {
		t.Fatal("general palette did not display Newest order")
	}
	// Non-note sections are not reordered by Ctrl+R.
	afterItems := m.pickerItems()
	afterStart, afterEnd := -1, -1
	for i, item := range afterItems {
		if item.kind == paletteNoteItem {
			if afterStart < 0 {
				afterStart = i
			}
			afterEnd = i
		}
	}
	if got := otherOrder(afterItems, afterStart, afterEnd); strings.Join(got, ",") != strings.Join(othersBefore, ",") {
		t.Fatalf("Ctrl+R reordered non-note sections: %v -> %v", othersBefore, got)
	}
	press(m, 'r', "", tea.ModCtrl)
	az := notesIn()
	for i := 1; i < len(az); i++ {
		if strings.ToLower(az[i-1].label) > strings.ToLower(az[i].label) {
			t.Fatalf("general A–Z note order = %v", ids(az))
		}
	}
	if got := m.pickerItems()[m.CommandSelection].noteID; got != want {
		t.Fatalf("general A–Z moved highlight from %q to %q", want, got)
	}
	press(m, 'r', "", tea.ModCtrl)
	if got := ids(notesIn()); strings.Join(got, ",") != strings.Join(best, ",") {
		t.Fatalf("general third Ctrl+R did not restore best order: %v", got)
	}
	press(m, tea.KeyEsc, "", 0)
}

func TestPickerTabCannotCompletePendingQueryResults(t *testing.T) {
	m := pickerProjectFixture(t)
	m.openNotebookPicker(allGroupKey)
	for _, r := range "roll" {
		press(m, r, string(r), 0)
	}
	if !m.picker.pending {
		t.Fatal("typed query was not pending")
	}
	before := m.CommandPrompt.Value()
	press(m, tea.KeyTab, "", 0)
	if m.CommandPrompt.Value() != before || !m.picker.pending || m.Overlay != "command" {
		t.Fatalf("Tab completed a stale pending result: prompt %q -> %q", before, m.CommandPrompt.Value())
	}
	settlePicker(t, m)
	press(m, tea.KeyTab, "", 0)
	if m.CommandPrompt.Value() != "work/migration.md" || m.Overlay != "command" {
		t.Fatalf("Tab completion after results arrived = %q overlay=%q", m.CommandPrompt.Value(), m.Overlay)
	}
	press(m, tea.KeyEsc, "", 0)

	// The general palette has the same pending guard.
	m2 := pickerProjectFixture(t)
	if err := m2.open("planning/research.md"); err != nil {
		t.Fatal(err)
	}
	m2.focus("editor")
	pressLeaderKey(m2, 'p')
	for _, r := range "migration" {
		press(m2, r, string(r), 0)
	}
	if !m2.picker.pending {
		t.Fatal("general palette query was not pending")
	}
	before = m2.CommandPrompt.Value()
	press(m2, tea.KeyTab, "", 0)
	if m2.CommandPrompt.Value() != before || m2.Overlay != "command" {
		t.Fatalf("general Tab completed a stale pending result: %q -> %q", before, m2.CommandPrompt.Value())
	}
	settlePicker(t, m2)
	press(m2, tea.KeyTab, "", 0)
	if m2.Overlay != "command" || m2.CommandPrompt.Value() == before {
		t.Fatalf("general Tab completion after results arrived: %q", m2.CommandPrompt.Value())
	}
}

func TestPickerPrefixFootersOnlyAdvertiseAllowedActions(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	pressLeaderKey(m, 'p')
	plain := ansi.Strip(m.View().Content)
	if strings.Contains(plain, "Ctrl+R Sort") && !strings.Contains(plain, "Ctrl+R Sort · Ctrl+T Reveal") {
		t.Fatalf("general plain footer advertised partial sort/reveal keys: %q", plain)
	}
	for _, tc := range []struct {
		key, want, unwanted string
	}{
		{"#", "Enter Filter", "Ctrl+R"},
		{">", "Enter Run", "Ctrl+R"},
		{"@", "Enter Run", "Ctrl+T"},
		{":", "Enter Run", "Ctrl+R"},
	} {
		_, _ = m.update(pressForKeyName("esc"))
		m.openCommandPalette("")
		press(m, rune(tc.key[0]), tc.key, 0)
		view := ansi.Strip(m.View().Content)
		footer := ""
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, "Move ·") {
				footer = line
			}
		}
		if !strings.Contains(footer, tc.want) || strings.Contains(footer, tc.unwanted) || !strings.Contains(footer, "Esc Close") {
			t.Fatalf("prefix %q footer = %q, want %q without %q", tc.key, footer, tc.want, tc.unwanted)
		}
	}
}

func TestGeneralPaletteKeepsSelectedNoteIDVisibleInLongScrollingList(t *testing.T) {
	files := map[string]string{}
	for i := 1; i <= 12; i++ {
		id := fmt.Sprintf("reports/report-%02d.md", i)
		files[id] = treeNote("Report", "#reports", fmt.Sprintf("Report body %d", i))
	}
	m := treeTestModel(t, files)
	store := m.paletteRecents()
	if store == nil {
		t.Fatal("missing recents store")
	}
	for i := 5; i >= 1; i-- {
		if err := store.RecordNote(fmt.Sprintf("reports/report-%02d.md", i)); err != nil {
			t.Fatal(err)
		}
	}
	m.Config.Color = "never"
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
	m.focus("tree")
	pressLeaderKey(m, 'p')
	target := "reports/report-10.md"
	found := false
	for steps := 0; steps < 200; steps++ {
		items := m.pickerItems()
		if m.CommandSelection >= 0 && m.CommandSelection < len(items) && items[m.CommandSelection].noteID == target {
			found = true
			break
		}
		press(m, tea.KeyDown, "", 0)
	}
	if !found {
		t.Fatalf("could not highlight %s; selected=%d", target, m.CommandSelection)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, target) {
		t.Fatalf("selected note ID disappeared from the scrolling general palette:\n%s", view)
	}
	if strings.Count(view, "Report") < 2 {
		t.Fatalf("general palette did not show the selected row with its details:\n%s", view)
	}
	// Moving to another duplicate-titled note swaps the visible detail ID.
	press(m, tea.KeyDown, "", 0)
	next := m.pickerItems()[m.CommandSelection].noteID
	if next == target {
		t.Fatal("Down did not move to another note")
	}
	nextView := ansi.Strip(m.View().Content)
	if !strings.Contains(nextView, next) {
		t.Fatalf("new selected note ID missing after scrolling: %q\n%s", next, nextView)
	}
	// Tiny frames keep the path detail ahead of excerpts and footer.
	m.Height = 10
	tiny := ansi.Strip(m.commandPaletteView())
	if !strings.Contains(tiny, next) {
		t.Fatalf("tiny general palette dropped the selected note ID:\n%s", tiny)
	}
	if lines := strings.Split(tiny, "\n"); len(lines) != 8 {
		t.Fatalf("tiny palette height = %d, want 8", len(lines))
	}
}

func TestGeneralPaletteRemovedRecentGuardsSelectionAndKeepsSurvivor(t *testing.T) {
	t.Run("removed highlighted recent requires fresh selection", func(t *testing.T) {
		m := pickerProjectFixture(t)
		remote := filepath.Join(m.Store.Repo, "work", "remote.md")
		if err := os.WriteFile(remote, []byte(treeNote("Remote report", "#projects", "remote body")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		// Genuine recents from opening notes: migration is newest, remote second.
		if err := m.open("work/remote.md"); err != nil {
			t.Fatal(err)
		}
		if err := m.open("work/migration.md"); err != nil {
			t.Fatal(err)
		}
		if recents := m.paletteRecentNoteIDs(); len(recents) < 2 || recents[0] != "work/migration.md" || recents[1] != "work/remote.md" {
			t.Fatalf("recents setup = %v", recents)
		}
		m.focus("editor")
		pressLeaderKey(m, 'p')
		items := m.pickerItems()
		if len(items) < 2 || items[0].noteID != "work/migration.md" || items[1].noteID != "work/remote.md" {
			t.Fatalf("initial general palette items = %v", pickerItemIDs(items))
		}
		// Move the highlight from the newest recent to the second recent.
		press(m, tea.KeyDown, "", 0)
		if got := m.pickerItems()[m.CommandSelection].noteID; got != "work/remote.md" {
			t.Fatalf("highlighted = %q, want work/remote.md", got)
		}
		if err := os.Remove(remote); err != nil {
			t.Fatal(err)
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		if !m.picker.stale || m.CommandSelection != -1 || !strings.Contains(m.DialogMessage, "no longer available") {
			t.Fatalf("removed recent state: stale=%t selection=%d dialog=%q", m.picker.stale, m.CommandSelection, m.DialogMessage)
		}
		if ids := pickerItemIDs(m.pickerItems()); len(ids) == 0 || ids[0] == "work/remote.md" || ids[0] == "design/api-review.md" && ids[1] != "work/migration.md" {
			t.Fatalf("refreshed general palette items moved unexpectedly: %v", ids)
		}
		// Enter, Tab and reveal remain blocked; no unrelated note opens.
		press(m, tea.KeyEnter, "", 0)
		before := m.CommandPrompt.Value()
		press(m, tea.KeyTab, "", 0)
		press(m, 't', "", tea.ModCtrl)
		if m.Overlay != "command" || m.Active == nil || m.Active.ID != "work/migration.md" || m.CommandPrompt.Value() != before || !m.picker.stale || m.CommandSelection != -1 {
			t.Fatalf("stale removed recent acted: overlay=%q active=%v prompt=%q stale=%t selection=%d", m.Overlay, m.Active, m.CommandPrompt.Value(), m.picker.stale, m.CommandSelection)
		}
		// Only a fresh explicit choice selects again.
		press(m, tea.KeyDown, "", 0)
		if m.picker.stale || m.DialogMessage != "" || m.CommandSelection < 0 || m.CommandSelection >= len(m.pickerItems()) {
			t.Fatalf("fresh selection failed: stale=%t selection=%d", m.picker.stale, m.CommandSelection)
		}
		press(m, tea.KeyEsc, "", 0)
	})

	t.Run("removing a different recent retains the selected survivor", func(t *testing.T) {
		m := pickerProjectFixture(t)
		other := filepath.Join(m.Store.Repo, "work", "remote.md")
		if err := os.WriteFile(other, []byte(treeNote("Remote report", "#projects", "remote body")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"work/remote.md", "planning/research.md", "work/migration.md"} {
			if err := m.open(id); err != nil {
				t.Fatal(err)
			}
		}
		if recents := m.paletteRecentNoteIDs(); len(recents) < 3 || recents[0] != "work/migration.md" || recents[1] != "planning/research.md" || recents[2] != "work/remote.md" {
			t.Fatalf("recents setup = %v", recents)
		}
		m.focus("editor")
		pressLeaderKey(m, 'p')
		press(m, tea.KeyDown, "", 0)
		if got := m.pickerItems()[m.CommandSelection].noteID; got != "planning/research.md" {
			t.Fatalf("highlighted = %q, want planning/research.md", got)
		}
		if err := os.Remove(other); err != nil {
			t.Fatal(err)
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		if m.picker.stale || m.DialogMessage != "" || m.CommandSelection < 0 || m.CommandSelection >= len(m.pickerItems()) {
			t.Fatalf("survivor selection state: stale=%t selection=%d dialog=%q", m.picker.stale, m.CommandSelection, m.DialogMessage)
		}
		if got := m.pickerItems()[m.CommandSelection].noteID; got != "planning/research.md" {
			t.Fatalf("selected survivor changed to %q", got)
		}
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "" || m.Active == nil || m.Active.ID != "planning/research.md" {
			t.Fatalf("survivor Enter: overlay=%q active=%v", m.Overlay, m.Active)
		}
	})
}

func TestGeneralPaletteCapsRecentNotesAndShowsCompactLogo(t *testing.T) {
	files := map[string]string{}
	for _, id := range []string{"a.md", "b.md", "c.md", "d.md", "e.md", "f.md", "g.md"} {
		files[id] = treeNote("Note "+strings.TrimSuffix(id, ".md"), "", "body")
	}
	m := treeTestModel(t, files)
	store := m.paletteRecents()
	if store == nil {
		t.Fatal("missing recents store")
	}
	for _, id := range []string{"g.md", "f.md", "e.md", "d.md", "c.md", "b.md", "a.md"} {
		if err := store.RecordNote(id); err != nil {
			t.Fatal(err)
		}
	}
	m.Config.Color = "always"
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	pressLeaderKey(m, 'p')
	items := m.pickerItems()
	recent, seen, notes := 0, map[string]bool{}, 0
	for _, item := range items {
		if item.kind != paletteNoteItem {
			continue
		}
		if seen[item.noteID] {
			t.Fatalf("note %q listed twice", item.noteID)
		}
		seen[item.noteID] = true
		if item.section == "Recent" {
			recent++
		} else if item.section == "Notes" {
			notes++
		}
	}
	if recent != 5 || notes != 2 {
		t.Fatalf("recent/notes split = %d/%d, want 5/2", recent, notes)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "NOTES") || !strings.Contains(view, "Command palette ·") || strings.Contains(view, "Modif…") {
		t.Fatalf("general palette compact header/logo missing:\n%s", view)
	}
	press(m, tea.KeyEsc, "", 0)
	// At the standard minimum terminal the general palette still has room for
	// the text badge in its existing header rows.
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	pressLeaderKey(m, 'p')
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "NOTES") {
		t.Fatalf("general palette hid its logo at 80x24:\n%s", view)
	}
	press(m, tea.KeyEsc, "", 0)
}

func TestNotebookPickerAsyncCancellationStaleGenerationMissingIDAndHistory(t *testing.T) {
	m := treeTestModel(t, map[string]string{
		"alpha.md": treeNote("Alpha", "", "alpha body"),
		"beta.md":  treeNote("Beta", "", "beta body"),
	})
	m.Width, m.Height = 120, 36
	m.openNotebookPicker(allGroupKey)
	m.CommandPrompt.SetValue("alpha")
	m.CommandPrompt.CursorEnd()
	m.pickerPromptChanged(true)
	staleWorker := m.pickerDue(pickerDueMsg{Instance: m.picker.instance, Generation: m.picker.generation})
	if staleWorker == nil {
		t.Fatal("typed query did not schedule work")
	}
	oldInstance := m.picker.instance
	// Close cancels the pending worker's context and advances the instance.
	press(m, tea.KeyEsc, "", 0)
	msg, ok := staleWorker().(pickerMatchMsg)
	if !ok || msg.Err == nil || !strings.Contains(msg.Err.Error(), "context canceled") {
		t.Fatalf("closed picker did not cancel worker: %+v", msg)
	}
	m.Update(msg)
	if m.Overlay != "" {
		t.Fatal("late reply reopened or changed the dismissed picker")
	}
	// Reopen and reject a reply addressed to an earlier instance.
	m.openNotebookPicker(allGroupKey)
	if m.picker.instance == oldInstance {
		t.Fatal("reopened picker reused its instance")
	}
	m.Update(pickerMatchMsg{Instance: oldInstance, Generation: 1, Revision: m.snapshotRevision, Scope: allGroupKey, Query: "", Order: notebookOrderModified, Matches: []notebookMatch{{Note: notebook.Note{ID: "ghost.md", Title: "Ghost"}}}, Total: 9})
	if got := pickerItemIDs(m.pickerItems()); len(got) != 2 || got[0] == "ghost.md" {
		t.Fatalf("stale instance reply applied: %v", got)
	}
	// Scope change invalidates an in-flight query for the previous scope.
	for _, r := range "beta" {
		press(m, r, string(r), 0)
	}
	betaWorker := m.pickerDue(pickerDueMsg{Instance: m.picker.instance, Generation: m.picker.generation})
	if betaWorker == nil {
		t.Fatal("beta query did not schedule work")
	}
	m.enterPickerScope("projects")
	m.Update(betaWorker())
	if m.picker.scope != "projects" || m.picker.pending {
		t.Fatalf("scope switch state: scope=%q pending=%t", m.picker.scope, m.picker.pending)
	}
	press(m, tea.KeyEsc, "", 0)

	// A refresh that removes the highlighted note requires a fresh selection.
	m.openNotebookPicker(allGroupKey)
	press(m, tea.KeyDown, "", 0)
	highlighted := m.pickerItems()[m.CommandSelection].noteID
	if highlighted == "" {
		t.Fatal("no highlighted note")
	}
	if err := m.Store.Delete(context.Background(), highlighted); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if m.picker.stale != true || m.CommandSelection != -1 || !strings.Contains(m.DialogMessage, "no longer available") {
		t.Fatalf("refresh removal state: stale=%t selection=%d dialog=%q", m.picker.stale, m.CommandSelection, m.DialogMessage)
	}
	press(m, tea.KeyEnter, "", 0)
	press(m, 't', "", tea.ModCtrl)
	if m.Overlay != "command" || m.Active != nil || m.Focus != "tree" {
		t.Fatalf("stale highlight acted: overlay=%q active=%v focus=%q", m.Overlay, m.Active, m.Focus)
	}
	// The next fresh navigation clears the stale notice and permits opening.
	press(m, tea.KeyDown, "", 0)
	if m.picker.stale || m.DialogMessage != "" || m.CommandSelection != 0 {
		t.Fatalf("fresh selection did not clear stale notice: stale=%t dialog=%q selection=%d", m.picker.stale, m.DialogMessage, m.CommandSelection)
	}

	// Snapshot revalidation before Enter rejects an ID that vanished from the
	// latest snapshot even if a stored row still names it.
	m.Notes = m.Notes[:0]
	m.picker.stale = false
	m.CommandSelection = 0
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "command" || m.Active != nil || !m.picker.stale || m.CommandSelection != -1 {
		t.Fatalf("missing snapshot ID was actionable: overlay=%q active=%v stale=%t selection=%d", m.Overlay, m.Active, m.picker.stale, m.CommandSelection)
	}
	press(m, tea.KeyEsc, "", 0)

	// Opening a note from the picker records only the note ID, never the raw
	// full-text query or excerpt in durable palette state.
	m2 := treeTestModel(t, map[string]string{"alpha.md": treeNote("Alpha", "", "sensitive body phrase")})
	m2.openNotebookPicker(allGroupKey)
	for _, r := range "sensitive" {
		press(m2, r, string(r), 0)
	}
	settlePicker(t, m2)
	press(m2, tea.KeyEnter, "", 0)
	if m2.Overlay != "" || m2.Active == nil || m2.Active.ID != "alpha.md" {
		t.Fatalf("search Enter did not open note: overlay=%q active=%v", m2.Overlay, m2.Active)
	}
	raw, err := os.ReadFile(m2.paletteRecents().Path())
	if err != nil {
		t.Fatal(err)
	}
	var state paletteRecentsState
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Notes) != 1 || state.Notes[0] != "alpha.md" {
		t.Fatalf("recents state = %+v, want only alpha.md", state)
	}
	if strings.Contains(string(raw), "sensitive") {
		t.Fatalf("raw search query entered durable state: %s", raw)
	}
}

func TestNotebookPickerEnterOnActiveNotePreservesEditorObject(t *testing.T) {
	m := pickerProjectFixture(t)
	if err := m.open("planning/research.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	press(m, 'i', "i", 0)
	press(m, 'Y', "Y", 0)
	press(m, tea.KeyEsc, "", 0)
	editor, draft, pos, undo := m.Editor, m.Editor.Value(), m.Editor.Pos, len(m.Editor.Undo)
	pressLeaderKey(m, 'a')
	for _, r := range "research" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	if got := m.pickerItems()[0].noteID; got != "planning/research.md" {
		t.Fatalf("selected note = %q", got)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.Focus != "editor" || m.Editor != editor || m.Editor.Value() != draft || m.Editor.Pos != pos || len(m.Editor.Undo) != undo || !m.Dirty {
		t.Fatalf("selecting the active note replaced editor state: overlay=%q focus=%q sameEditor=%t pos=%d/%d undo=%d/%d", m.Overlay, m.Focus, m.Editor == editor, m.Editor.Pos, pos, len(m.Editor.Undo), undo)
	}
}

func TestLeaderShortcutsFromStandalonePickerAndNestedDialogBoundary(t *testing.T) {
	// Startup picker with no active note: explicit global leader works.
	base := modelFixture(t, "vim")
	startup, err := NewModel(context.Background(), base.Config, base.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	if startup.Overlay != "command" || startup.picker.kind != pickerNotebook {
		t.Fatal("startup picker not open")
	}
	// Unprefixed letters and Space remain text in the picker prompt.
	for _, r := range []rune{'q', 'n', 's', ' '} {
		press(startup, r, string(r), 0)
	}
	if startup.Overlay != "command" || startup.CommandPrompt.Value() != "qns " {
		t.Fatalf("unprefixed keys acted as shortcuts: overlay=%q prompt=%q", startup.Overlay, startup.CommandPrompt.Value())
	}
	startup.CommandPrompt.SetValue("")
	startup.CommandPrompt.CursorEnd()
	// Ctrl+G b closes the standalone picker and focuses the tree.
	pressLeaderKey(startup, 'b')
	if startup.Overlay != "" || startup.Focus != "tree" {
		t.Fatalf("leader tree from picker: overlay=%q focus=%q", startup.Overlay, startup.Focus)
	}
	// Ctrl+G n closes the picker and opens the existing new-note form.
	startup.openNotebookPicker(allGroupKey)
	pressLeaderKey(startup, 'n')
	if startup.Overlay != "new" || len(startup.Fields) != 3 {
		t.Fatalf("leader new from picker: overlay=%q fields=%d", startup.Overlay, len(startup.Fields))
	}
	startup.closeOverlay()
	// Ctrl+G h closes the picker and opens help.
	startup.openNotebookPicker(allGroupKey)
	pressLeaderKey(startup, 'h')
	if startup.Overlay != "help" || startup.hasOverlay("command") {
		t.Fatalf("leader help from picker: overlay=%q stack=%+v", startup.Overlay, startup.OverlayStack)
	}
	startup.closeOverlay()
	// Ctrl+G c closes the picker and opens settings.
	startup.openNotebookPicker(allGroupKey)
	pressLeaderKey(startup, 'c')
	if startup.Overlay != "settings" || startup.Settings == nil {
		t.Fatalf("leader settings from picker: overlay=%q", startup.Overlay)
	}
	startup.closeOverlay()
	// Ctrl+G q saves, syncs and quits from the standalone picker.
	startup.openNotebookPicker(allGroupKey)
	_, _ = startup.update(pressForKeyName("ctrl+g"))
	_, quit := startup.update(pressForKeyName("q"))
	if quit == nil {
		t.Fatal("leader quit from picker did not return a command")
	}
	if _, ok := quit().(tea.QuitMsg); !ok {
		t.Fatalf("leader quit from picker returned %T", quit())
	}

	// A picker opened over a dialog keeps its protective modal boundary.
	m := modelFixture(t, "vim")
	m.openNew()
	m.Fields[0].SetValue("Draft")
	m.setOverlay("command")
	m.CommandPrompt = textinputPrompt("› ", "Find a command")
	m.initPicker(pickerGeneral, allGroupKey, true)
	press(m, 'g', "", tea.ModCtrl)
	press(m, 'q', "q", 0)
	if m.Overlay != "command" || !strings.Contains(m.Message, "Close the dialog first") {
		t.Fatalf("nested dialog boundary lost: overlay=%q message=%q", m.Overlay, m.Message)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "new" || m.Fields[0].Value() != "Draft" {
		t.Fatalf("Esc from nested palette did not restore dialog: overlay=%q draft=%q", m.Overlay, m.Fields[0].Value())
	}
}

func TestTreeDisclosureArrowFoldsAndLabelOpensPicker(t *testing.T) {
	m := pickerProjectFixture(t)
	m.Config.Color = "never"
	m.focus("tree")
	_ = m.View()
	rowIndex := -1
	for i, row := range m.Rows {
		if row.Root && row.Key == "projects" {
			rowIndex = i
			break
		}
	}
	if rowIndex < 0 {
		t.Fatal("missing #projects group")
	}
	if m.Expanded["projects"] {
		t.Fatal("fixture already expanded #projects")
	}
	frame := m.pointerFrame.tree
	y := frame.Min.Y + rowIndex - m.pointerFrame.treeStart
	arrowX := frame.Min.X + 2 + 2 + treeDisclosureColumn(m.Rows[rowIndex])
	m.Update(tea.MouseClickMsg{X: arrowX, Y: y, Button: tea.MouseLeft})
	if !m.Expanded["projects"] || m.Overlay != "" || m.Focus != "tree" {
		t.Fatalf("arrow click: expanded=%v overlay=%q focus=%q", m.Expanded["projects"], m.Overlay, m.Focus)
	}
	// Clicking the label opens the tag picker rather than folding the group.
	_ = m.View()
	labelX := arrowX + 3
	m.Update(tea.MouseClickMsg{X: labelX, Y: y, Button: tea.MouseLeft})
	if m.Overlay != "command" || m.picker.kind != pickerNotebook || m.picker.scope != "projects" {
		t.Fatalf("label click: overlay=%q kind=%v scope=%q", m.Overlay, m.picker.kind, m.picker.scope)
	}
	press(m, tea.KeyEsc, "", 0)
	// Clicking All notes label opens the all-notes picker.
	for i, row := range m.Rows {
		if row.Root && row.Key == allGroupKey {
			_ = m.View()
			frame = m.pointerFrame.tree
			y = frame.Min.Y + i - m.pointerFrame.treeStart
			arrow := treeDisclosureColumn(row)
			m.Update(tea.MouseClickMsg{X: frame.Min.X + 2 + 2 + arrow + 3, Y: y, Button: tea.MouseLeft})
			break
		}
	}
	if m.Overlay != "command" || m.picker.scope != allGroupKey {
		t.Fatalf("All notes label click: overlay=%q scope=%q", m.Overlay, m.picker.scope)
	}
}

func TestEmptyNotebookPickerEnterOffersNewNoteAction(t *testing.T) {
	base := modelFixture(t, "vim")
	if err := os.Remove(filepath.Join(base.Store.Repo, "question.md")); err != nil {
		t.Fatal(err)
	}
	m, err := NewModel(context.Background(), base.Config, base.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	if m.Overlay != "command" || m.picker.kind != pickerNotebook || len(m.Notes) != 0 {
		t.Fatalf("empty startup picker: overlay=%q kind=%v notes=%d", m.Overlay, m.picker.kind, len(m.Notes))
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "No notes yet") || !strings.Contains(view, "Press Enter to create a new note") {
		t.Fatalf("empty picker lacks the new-note offer:\n%s", view)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "new" || len(m.Fields) != 3 || m.hasOverlay("command") {
		t.Fatalf("empty picker Enter: overlay=%q fields=%d stack=%d", m.Overlay, len(m.Fields), len(m.OverlayStack))
	}
}

func TestPickerSyncRefreshPreservesDirtyDraftAndReconcilesCleanNote(t *testing.T) {
	m := pickerProjectFixture(t)
	if err := m.open("planning/research.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	press(m, 'i', "i", 0)
	press(m, 'D', "D", 0)
	press(m, tea.KeyEsc, "", 0)
	draft, editor := m.Editor.Value(), m.Editor
	// External change while the picker is open must not replace a dirty draft.
	if err := os.WriteFile(m.Active.Path, []byte("# Remote rewrite\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pressLeaderKey(m, 'a')
	m.SyncRunning = true
	m.Update(syncMsg{})
	if m.Overlay != "command" || !m.Dirty || m.Editor != editor || m.Editor.Value() != draft {
		t.Fatalf("sync while picker open changed dirty draft: overlay=%q dirty=%t sameEditor=%t", m.Overlay, m.Dirty, m.Editor == editor)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "editor" || m.Editor != editor || m.Editor.Value() != draft || !m.Dirty {
		t.Fatalf("Esc after sync lost dirty draft: overlay=%q focus=%q dirty=%t value=%q", m.Overlay, m.Focus, m.Dirty, m.Editor.Value())
	}

	// A clean active note follows the synced snapshot behind the picker without
	// closing the overlay; dismissing returns to the refreshed buffer.
	clean := pickerProjectFixture(t)
	if err := clean.open("planning/research.md"); err != nil {
		t.Fatal(err)
	}
	clean.focus("editor")
	pressLeaderKey(clean, 'a')
	if err := os.WriteFile(clean.Active.Path, []byte("# Synced clean note\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	clean.SyncRunning = true
	clean.Update(syncMsg{})
	if clean.Overlay != "command" || clean.Dirty || !strings.Contains(clean.Editor.Value(), "Synced clean note") {
		t.Fatalf("sync while picker open did not reconcile clean note: overlay=%q dirty=%t value=%q", clean.Overlay, clean.Dirty, clean.Editor.Value())
	}
	press(clean, tea.KeyEsc, "", 0)
	if clean.Overlay != "" || clean.Focus != "editor" || !strings.Contains(clean.Editor.Value(), "Synced clean note") {
		t.Fatalf("clean note after picker dismissal: overlay=%q focus=%q value=%q", clean.Overlay, clean.Focus, clean.Editor.Value())
	}
	// A vanished active note reports the error and leaves a valid focus target.
	pressLeaderKey(clean, 'a')
	if err := os.Remove(clean.Active.Path); err != nil {
		t.Fatal(err)
	}
	clean.SyncRunning = true
	clean.Update(syncMsg{})
	press(clean, tea.KeyEsc, "", 0)
	if clean.Overlay != "" || (clean.Focus != "editor" && clean.Focus != "tree") || !strings.Contains(clean.Message, "unavailable") {
		t.Fatalf("vanished active note: overlay=%q focus=%q message=%q", clean.Overlay, clean.Focus, clean.Message)
	}
}

func TestPickerStaleRemovalSurvivesSortRefreshAndIncomingMatches(t *testing.T) {
	t.Run("scoped removal survives sort, Tab and reveal until fresh navigation", func(t *testing.T) {
		m := pickerProjectFixture(t)
		m.focus("tree")
		selectTreeRoot(t, m, "projects")
		press(m, tea.KeyEnter, "", 0)
		removed := m.pickerItems()[0].noteID
		if removed != "design/api-review.md" {
			t.Fatalf("highlighted = %q", removed)
		}
		if err := os.Remove(filepath.Join(m.Store.Repo, filepath.FromSlash(removed))); err != nil {
			t.Fatal(err)
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		if !m.picker.stale || m.CommandSelection != -1 || !strings.Contains(m.DialogMessage, "no longer available") {
			t.Fatalf("removal state: stale=%t selection=%d dialog=%q", m.picker.stale, m.CommandSelection, m.DialogMessage)
		}
		// Ctrl+R re-sorts the remaining notes but keeps the guard and no row
		// highlighted.
		press(m, 'r', "", tea.ModCtrl)
		if !m.picker.stale || m.CommandSelection != -1 || len(m.pickerItems()) != 4 {
			t.Fatalf("after sort: stale=%t selection=%d items=%d", m.picker.stale, m.CommandSelection, len(m.pickerItems()))
		}
		if strings.Contains(m.View().Content, "› "+m.pickerItems()[0].label) {
			t.Fatal("stale picker still drew a highlighted row after sorting")
		}
		// Enter and Ctrl+T still refuse to act.
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "command" || m.Active != nil {
			t.Fatalf("stale Enter acted: overlay=%q active=%v", m.Overlay, m.Active)
		}
		press(m, 't', "", tea.ModCtrl)
		if m.Overlay != "command" || m.Focus != "tree" || !m.picker.stale || m.CommandSelection != -1 {
			t.Fatalf("stale reveal acted: overlay=%q focus=%q stale=%t selection=%d", m.Overlay, m.Focus, m.picker.stale, m.CommandSelection)
		}
		// Tab cannot complete a stale row.
		before := m.CommandPrompt.Value()
		press(m, tea.KeyTab, "", 0)
		if m.CommandPrompt.Value() != before || !m.picker.stale || m.CommandSelection != -1 {
			t.Fatalf("stale Tab acted: prompt %q -> %q selection=%d", before, m.CommandPrompt.Value(), m.CommandSelection)
		}
		// Another refresh still keeps the guard.
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		if !m.picker.stale || m.CommandSelection != -1 {
			t.Fatalf("refresh lost stale guard: stale=%t selection=%d", m.picker.stale, m.CommandSelection)
		}
		// Fresh explicit navigation selects and allows Enter.
		press(m, tea.KeyDown, "", 0)
		if m.picker.stale || m.DialogMessage != "" || m.CommandSelection != 0 {
			t.Fatalf("fresh navigation did not clear guard: stale=%t selection=%d dialog=%q", m.picker.stale, m.CommandSelection, m.DialogMessage)
		}
		want := m.pickerItems()[0].noteID
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "" || m.Active == nil || m.Active.ID != want {
			t.Fatalf("fresh Enter opened overlay=%q active=%v want=%q", m.Overlay, m.Active, want)
		}
	})

	t.Run("general palette stale removal survives sort and refresh", func(t *testing.T) {
		m := pickerProjectFixture(t)
		if err := m.open("planning/research.md"); err != nil {
			t.Fatal(err)
		}
		m.focus("editor")
		pressLeaderKey(m, 'p')
		selected := ""
		for i := 0; i < 80; i++ {
			item := m.pickerItems()[m.CommandSelection]
			if item.kind == paletteNoteItem && item.noteID == "work/migration.md" {
				selected = item.noteID
				break
			}
			press(m, tea.KeyDown, "", 0)
		}
		if selected == "" {
			t.Fatal("could not highlight migration note in general palette")
		}
		if err := os.Remove(filepath.Join(m.Store.Repo, "work", "migration.md")); err != nil {
			t.Fatal(err)
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		if !m.picker.stale || m.CommandSelection != -1 || !strings.Contains(m.DialogMessage, "no longer available") {
			t.Fatalf("general removal state: stale=%t selection=%d dialog=%q", m.picker.stale, m.CommandSelection, m.DialogMessage)
		}
		press(m, 'r', "", tea.ModCtrl)
		if !m.picker.stale || m.CommandSelection != -1 {
			t.Fatalf("general sort lost stale guard: stale=%t selection=%d", m.picker.stale, m.CommandSelection)
		}
		press(m, tea.KeyEnter, "", 0)
		press(m, 't', "", tea.ModCtrl)
		if m.Overlay != "command" || m.Active.ID != "planning/research.md" || m.Focus != "editor" || !m.picker.stale {
			t.Fatalf("general stale Enter/reveal acted: overlay=%q active=%q focus=%q stale=%t", m.Overlay, m.Active.ID, m.Focus, m.picker.stale)
		}
		before := m.CommandPrompt.Value()
		press(m, tea.KeyTab, "", 0)
		if m.CommandPrompt.Value() != before || !m.picker.stale {
			t.Fatalf("general stale Tab acted: %q -> %q", before, m.CommandPrompt.Value())
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		if !m.picker.stale || m.CommandSelection != -1 {
			t.Fatalf("general refresh lost stale guard: stale=%t selection=%d", m.picker.stale, m.CommandSelection)
		}
		// Typed query change is a fresh search and selects its best result.
		for _, r := range "research" {
			press(m, r, string(r), 0)
		}
		settlePicker(t, m)
		if m.picker.stale || len(m.pickerItems()) == 0 || m.CommandSelection != 0 {
			t.Fatalf("fresh query did not clear general stale guard: stale=%t items=%d selection=%d", m.picker.stale, len(m.pickerItems()), m.CommandSelection)
		}
		if got := m.pickerItems()[0].noteID; got != "planning/research.md" {
			t.Fatalf("fresh general query selected %q", got)
		}
	})

	t.Run("zero matches before incoming note keeps stale guard", func(t *testing.T) {
		m := pickerProjectFixture(t)
		m.openNotebookPicker(allGroupKey)
		for _, r := range "rollback" {
			press(m, r, string(r), 0)
		}
		settlePicker(t, m)
		if ids := pickerItemIDs(m.pickerItems()); len(ids) != 1 || ids[0] != "work/migration.md" {
			t.Fatalf("query results = %v", ids)
		}
		if err := os.Remove(filepath.Join(m.Store.Repo, "work", "migration.md")); err != nil {
			t.Fatal(err)
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		settlePicker(t, m)
		if !m.picker.stale || m.CommandSelection != -1 || len(m.pickerItems()) != 0 {
			t.Fatalf("zero-result removal state: stale=%t selection=%d items=%d", m.picker.stale, m.CommandSelection, len(m.pickerItems()))
		}
		if view := ansi.Strip(m.View().Content); !strings.Contains(view, "No matching notes") || !strings.Contains(view, "no longer available") {
			t.Fatalf("zero-result stale view:\n%s", view)
		}
		// A new incoming note that matches the same query appears without
		// becoming actionable from the stale highlight.
		incoming := filepath.Join(m.Store.Repo, "planning", "incoming.md")
		if err := os.WriteFile(incoming, []byte(treeNote("Incoming rollback guide", "#projects", "rollback procedure")), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		settlePicker(t, m)
		if ids := pickerItemIDs(m.pickerItems()); len(ids) != 1 || ids[0] != "planning/incoming.md" {
			t.Fatalf("incoming results = %v", ids)
		}
		if !m.picker.stale || m.CommandSelection != -1 || !strings.Contains(m.DialogMessage, "no longer available") {
			t.Fatalf("incoming matches cleared stale guard: stale=%t selection=%d dialog=%q", m.picker.stale, m.CommandSelection, m.DialogMessage)
		}
		press(m, tea.KeyEnter, "", 0)
		press(m, 't', "", tea.ModCtrl)
		before := m.CommandPrompt.Value()
		press(m, tea.KeyTab, "", 0)
		if m.Overlay != "command" || m.Active != nil || m.Focus != "tree" || m.CommandPrompt.Value() != before || !m.picker.stale {
			t.Fatalf("stale guard failed with incoming matches: overlay=%q active=%v focus=%q prompt=%q stale=%t", m.Overlay, m.Active, m.Focus, m.CommandPrompt.Value(), m.picker.stale)
		}
		press(m, tea.KeyDown, "", 0)
		if m.picker.stale || m.DialogMessage != "" || m.CommandSelection != 0 {
			t.Fatalf("fresh navigation after incoming did not clear guard: stale=%t selection=%d", m.picker.stale, m.CommandSelection)
		}
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "" || m.Active == nil || m.Active.ID != "planning/incoming.md" {
			t.Fatalf("fresh Enter opened overlay=%q active=%v", m.Overlay, m.Active)
		}
	})
}

func TestPickerTagCompletionKeepsSingleMarkerAndEntersScope(t *testing.T) {
	check := func(t *testing.T, m *Model) {
		t.Helper()
		for _, r := range "#proje" {
			press(m, r, string(r), 0)
		}
		if m.picker.mode != '#' {
			t.Fatalf("mode = %q, want tag mode", m.picker.mode)
		}
		press(m, tea.KeyTab, "", 0)
		if got := m.CommandPrompt.Value(); got != "#projects" {
			t.Fatalf("tag Tab completion = %q, want #projects with one marker", got)
		}
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "command" || m.picker.kind != pickerNotebook || m.picker.scope != "projects" || m.CommandPrompt.Value() != "" {
			t.Fatalf("Tab+Enter tag scope: overlay=%q kind=%v scope=%q prompt=%q", m.Overlay, m.picker.kind, m.picker.scope, m.CommandPrompt.Value())
		}
		for _, r := range "rollback" {
			press(m, r, string(r), 0)
		}
		settlePicker(t, m)
		if got := pickerItemIDs(m.pickerItems()); len(got) != 1 || got[0] != "work/migration.md" {
			t.Fatalf("scoped query after tag completion = %v", got)
		}
		press(m, tea.KeyEnter, "", 0)
		if m.Active == nil || m.Active.ID != "work/migration.md" {
			t.Fatalf("Enter after tag completion opened %v", m.Active)
		}
	}

	t.Run("general palette", func(t *testing.T) {
		m := pickerProjectFixture(t)
		m.focus("tree")
		pressLeaderKey(m, 'p')
		check(t, m)
	})
	t.Run("notes picker", func(t *testing.T) {
		m := pickerProjectFixture(t)
		m.openNotebookPicker(allGroupKey)
		check(t, m)
	})
}

func TestPickerSortDuringPendingRefreshKeepsRemovalGuard(t *testing.T) {
	m := pickerProjectFixture(t)
	m.openNotebookPicker(allGroupKey)
	for _, r := range "rollback" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	if ids := pickerItemIDs(m.pickerItems()); len(ids) != 1 || ids[0] != "work/migration.md" {
		t.Fatalf("initial query results = %v", ids)
	}
	if err := os.Remove(filepath.Join(m.Store.Repo, "work", "migration.md")); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if !m.picker.pending || m.picker.cause != pickerCauseRefresh {
		t.Fatalf("refresh did not start pending refresh: pending=%t cause=%v", m.picker.pending, m.picker.cause)
	}
	// Capture the refresh worker before sorting, then sort while it is delayed.
	staleWorker := m.pickerDue(pickerDueMsg{Instance: m.picker.instance, Generation: m.picker.generation})
	if staleWorker == nil {
		t.Fatal("refresh did not start a worker")
	}
	press(m, 'r', "", tea.ModCtrl)
	if !m.picker.pending || m.picker.cause != pickerCauseRefresh {
		t.Fatalf("sort replaced pending refresh intent: pending=%t cause=%v", m.picker.pending, m.picker.cause)
	}
	// The delayed refresh reply from before the sort is ignored.
	m.Update(staleWorker())
	if m.picker.stale || m.CommandSelection != 0 {
		t.Fatalf("stale refresh reply applied after sort: stale=%t selection=%d", m.picker.stale, m.CommandSelection)
	}
	settlePicker(t, m)
	if len(m.pickerItems()) != 0 || !m.picker.stale || m.CommandSelection != -1 || !strings.Contains(m.DialogMessage, "no longer available") {
		t.Fatalf("sorted refresh removal state: items=%d stale=%t selection=%d dialog=%q", len(m.pickerItems()), m.picker.stale, m.CommandSelection, m.DialogMessage)
	}
	// Enter, reveal and Tab remain blocked; no replacement was selected.
	press(m, tea.KeyEnter, "", 0)
	press(m, 't', "", tea.ModCtrl)
	before := m.CommandPrompt.Value()
	press(m, tea.KeyTab, "", 0)
	if m.Overlay != "command" || m.Active != nil || m.Focus != "tree" || m.CommandPrompt.Value() != before || !m.picker.stale {
		t.Fatalf("removal guard lost after pending refresh+sort: overlay=%q active=%v focus=%q prompt=%q stale=%t", m.Overlay, m.Active, m.Focus, m.CommandPrompt.Value(), m.picker.stale)
	}
	press(m, tea.KeyDown, "", 0)
	if m.picker.stale || m.DialogMessage != "" || m.CommandSelection != 0 {
		t.Fatalf("fresh navigation did not clear guard: stale=%t selection=%d", m.picker.stale, m.CommandSelection)
	}
	press(m, tea.KeyEsc, "", 0)
}

func TestStaleEmptyNotebookEnterDoesNotOpenNewNote(t *testing.T) {
	m := treeTestModel(t, map[string]string{"only.md": treeNote("Only note", "", "body")})
	m.openNotebookPicker(allGroupKey)
	press(m, tea.KeyDown, "", 0) // explicit selection
	press(m, tea.KeyUp, "", 0)
	if m.CommandSelection != 0 || m.picker.stale {
		t.Fatalf("setup selection=%d stale=%t", m.CommandSelection, m.picker.stale)
	}
	if err := os.Remove(filepath.Join(m.Store.Repo, "only.md")); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if len(m.Notes) != 0 || len(m.pickerItems()) != 0 || !m.picker.stale || m.CommandSelection != -1 {
		t.Fatalf("last-note removal state: notes=%d items=%d stale=%t selection=%d", len(m.Notes), len(m.pickerItems()), m.picker.stale, m.CommandSelection)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "command" || m.hasOverlay("new") || len(m.Fields) != 0 {
		t.Fatalf("stale Enter opened a new-note action: overlay=%q stack=%d fields=%d", m.Overlay, len(m.OverlayStack), len(m.Fields))
	}
	// A fresh query edit is explicit intent and clears the stale guard, so an
	// empty notebook can still offer the new-note action.
	press(m, 'a', "a", 0)
	press(m, tea.KeyBackspace, "", 0)
	settlePicker(t, m)
	if m.picker.stale {
		t.Fatal("fresh query did not clear stale guard in empty notebook")
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "new" || len(m.Fields) != 3 || m.hasOverlay("command") {
		t.Fatalf("fresh empty-notebook Enter: overlay=%q fields=%d stack=%d", m.Overlay, len(m.Fields), len(m.OverlayStack))
	}
}

func TestStandalonePickerLeaderBlocksNoteTargetActionsUntilOpenOrReveal(t *testing.T) {
	m := pickerProjectFixture(t)
	m.focus("tree")
	m.openNotebookPicker(allGroupKey)
	for _, r := range "build/setup" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	if ids := pickerItemIDs(m.pickerItems()); len(ids) != 1 || ids[0] != "build/setup.md" {
		t.Fatalf("search results = %v", ids)
	}
	noteCount := len(m.Notes)
	for _, key := range []rune{'d', 'm', 't', 'l', 'u'} {
		pressLeaderKey(m, key)
		if m.Overlay != "command" || m.picker.kind != pickerNotebook || m.picker.scope != allGroupKey {
			t.Fatalf("Ctrl+G %c closed or changed the picker: overlay=%q kind=%v", key, m.Overlay, m.picker.kind)
		}
		if m.CommandPrompt.Value() != "build/setup" || m.picker.query != "build/setup" {
			t.Fatalf("Ctrl+G %c changed the query: %q", key, m.CommandPrompt.Value())
		}
		if m.CommandSelection != 0 || m.picker.stale || len(m.pickerItems()) != 1 || m.pickerItems()[0].noteID != "build/setup.md" {
			t.Fatalf("Ctrl+G %c changed the highlight: selection=%d", key, m.CommandSelection)
		}
		if len(m.OverlayStack) != 1 || m.hasOverlay("note-batch") || m.hasOverlay("tags") || m.hasOverlay(duplicateOverlay) {
			t.Fatalf("Ctrl+G %c opened a note-target dialog: stack=%+v", key, m.OverlayStack)
		}
		if len(m.Notes) != noteCount || !strings.Contains(m.Message, "Open or reveal the note first") || !strings.Contains(m.DialogMessage, "Open or reveal the note first") {
			t.Fatalf("Ctrl+G %c target safety: notes=%d message=%q dialog=%q", key, len(m.Notes), m.Message, m.DialogMessage)
		}
		view := ansi.Strip(m.View().Content)
		if !strings.Contains(view, "Open or reveal the note first") || !strings.Contains(view, "› build/setup") || !strings.Contains(view, "Setup guide for the new build server") {
			t.Fatalf("Ctrl+G %c did not show the safe-target hint with the picker intact:\n%s", key, view)
		}
	}
	// Safe app/navigation leader shortcuts still work from the standalone picker.
	pressLeaderKey(m, 'p')
	if m.Overlay != "command" || m.picker.kind != pickerGeneral {
		t.Fatalf("Ctrl+G p from notes picker: overlay=%q kind=%v", m.Overlay, m.picker.kind)
	}
	press(m, tea.KeyEsc, "", 0)

	// After opening the highlighted note, note-target actions use that note.
	pressLeaderKey(m, 'a')
	for _, r := range "build/setup" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	press(m, tea.KeyEnter, "", 0)
	if m.Active == nil || m.Active.ID != "build/setup.md" || m.Overlay != "" {
		t.Fatalf("Enter did not open highlighted note: active=%v overlay=%q", m.Active, m.Overlay)
	}
	pressLeaderKey(m, 't')
	if m.Overlay != "tags" || m.tagTarget.ID != "build/setup.md" {
		t.Fatalf("tags after open targeted %q overlay=%q", m.tagTarget.ID, m.Overlay)
	}
	press(m, tea.KeyEsc, "", 0)

	// After revealing, note-target actions use the revealed tree row.
	pressLeaderKey(m, 'a')
	for _, r := range "work/migration" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	press(m, 't', "", tea.ModCtrl)
	if m.Overlay != "" || m.Focus != "tree" {
		t.Fatalf("reveal state: overlay=%q focus=%q", m.Overlay, m.Focus)
	}
	if row := m.Rows[m.Selected]; row.ID != "work/migration.md" {
		t.Fatalf("revealed row = %+v", row)
	}
	pressLeaderKey(m, 't')
	if m.Overlay != "tags" || m.tagTarget.ID != "work/migration.md" {
		t.Fatalf("tags after reveal targeted %q overlay=%q", m.tagTarget.ID, m.Overlay)
	}
}

func TestPickerLeaderTargetHintClearsOnFreshSelection(t *testing.T) {
	m := pickerProjectFixture(t)
	m.openNotebookPicker(allGroupKey)
	for _, r := range "rollback" {
		press(m, r, string(r), 0)
	}
	settlePicker(t, m)
	pressLeaderKey(m, 'd')
	if m.DialogMessage != pickerLeaderTargetHint || m.Message != pickerLeaderTargetHint {
		t.Fatalf("blocked leader hint: dialog=%q message=%q", m.DialogMessage, m.Message)
	}
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Open or reveal the note first") || strings.Contains(view, "work/migration.md") || strings.Contains(view, "Test the rollback procedure before the next release.") {
		t.Fatalf("blocked leader hint did not replace details cleanly:\n%s", view)
	}
	// A fresh keyboard selection clears only the transient hint and brings
	// back the selected note's path and excerpt.
	press(m, tea.KeyDown, "", 0)
	if m.DialogMessage != "" || m.Message != "" || m.picker.stale {
		t.Fatalf("fresh selection kept transient hint: dialog=%q message=%q stale=%t", m.DialogMessage, m.Message, m.picker.stale)
	}
	view = ansi.Strip(m.View().Content)
	if !strings.Contains(view, "work/migration.md") || !strings.Contains(view, "Test the rollback procedure before the next release.") || strings.Contains(view, "Open or reveal the note first") {
		t.Fatalf("fresh selection did not restore selected details:\n%s", view)
	}
	// A fresh mouse selection clears the same hint.
	pressLeaderKey(m, 'l')
	if m.DialogMessage != pickerLeaderTargetHint {
		t.Fatalf("second blocked leader hint: %q", m.DialogMessage)
	}
	_ = m.View()
	clicked := false
	for row, index := range m.paletteMouseRows {
		items := m.pickerItems()
		if index >= 0 && index < len(items) && items[index].noteID == "work/migration.md" {
			overlay := m.pointerFrame.overlay
			m.Update(tea.MouseClickMsg{X: overlay.Min.X + 3, Y: overlay.Min.Y + row, Button: tea.MouseLeft})
			clicked = true
			break
		}
	}
	if !clicked {
		t.Fatal("picker row mouse target missing")
	}
	if m.DialogMessage != "" || m.Message != "" {
		t.Fatalf("mouse selection kept transient hint: dialog=%q message=%q", m.DialogMessage, m.Message)
	}
	if view := ansi.Strip(m.View().Content); !strings.Contains(view, "work/migration.md") || strings.Contains(view, "Open or reveal the note first") {
		t.Fatalf("mouse selection did not restore selected details:\n%s", view)
	}
}

func TestTraditionalUndoShortcutIgnoredWhilePickerOpen(t *testing.T) {
	m := modelFixture(t, "traditional")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	before := m.Editor.Value()
	for _, r := range "proof946" {
		press(m, r, string(r), 0)
	}
	typed := m.Editor.Value()
	if typed == before || !strings.HasPrefix(typed, "proof946") {
		t.Fatalf("fixture typing failed: %q", typed)
	}
	pressLeaderKey(m, 'a')
	if m.Overlay != "command" || m.picker.kind != pickerNotebook {
		t.Fatalf("picker did not open: overlay=%q kind=%v", m.Overlay, m.picker.kind)
	}
	prompt := m.CommandPrompt.Value()
	press(m, '_', "", tea.ModCtrl)
	if m.Editor.Value() != typed || m.Overlay != "command" || m.CommandPrompt.Value() != prompt {
		t.Fatalf("Ctrl+_ while picker open changed hidden draft: %q -> %q overlay=%q", typed, m.Editor.Value(), m.Overlay)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "editor" || m.Editor.Value() != typed {
		t.Fatalf("dismiss picker lost draft: overlay=%q focus=%q value=%q", m.Overlay, m.Focus, m.Editor.Value())
	}
	// With no overlay, Traditional Ctrl+_ still undoes the entry edit.
	press(m, '_', "", tea.ModCtrl)
	if m.Editor.Value() == typed {
		t.Fatal("Ctrl+_ with no overlay did not undo the editor entry")
	}
}

func TestNativeLogoClearsOnPickerCloseAndReappearsOnReopen(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.logoPhase = logoVisible
	m.logoCols = logoColumns(fallbackCellWidth, fallbackCellHeight)
	m.openNotebookPicker(allGroupKey)
	_ = m.View()
	if !m.logoOnScreen || !strings.Contains(m.View().Content, string(kitty.Placeholder)) {
		t.Fatal("native logo was not drawn in the picker")
	}
	_, closeCmd := m.Update(pressForKeyName("esc"))
	if m.Overlay != "" || m.logoOnScreen || !m.logoCleared || closeCmd == nil {
		t.Fatalf("close did not clear logo state: overlay=%q onScreen=%t cleared=%t cmd=%v", m.Overlay, m.logoOnScreen, m.logoCleared, closeCmd != nil)
	}
	_, reopenCmd := m.Update(pressForKeyName("ctrl+g"))
	if reopenCmd == nil {
		t.Fatal("ctrl+g leader returned no command")
	}
	_, reopenCmd = m.Update(pressForKeyName("a"))
	if m.Overlay != "command" || m.picker.kind != pickerNotebook || m.logoCleared || reopenCmd == nil {
		t.Fatalf("reopen did not re-transmit logo: overlay=%q kind=%v cleared=%t cmd=%v", m.Overlay, m.picker.kind, m.logoCleared, reopenCmd != nil)
	}
	_ = m.View()
	if !m.logoOnScreen || !strings.Contains(m.View().Content, string(kitty.Placeholder)) {
		t.Fatal("native logo did not reappear after reopening the picker")
	}
}
