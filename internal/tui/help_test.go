//go:build !plan9

package tui

import (
	"strings"
	"testing"

	"github.com/naterator/notes/pkg/notebook"
)

func TestShortcutHelpDocumentGeneratesRegistryRowsAndSections(t *testing.T) {
	m := &Model{Focus: "tree", Flavor: "vim"}
	doc := m.shortcutHelpDocument()
	if doc.Legend == "" || doc.Footer == "" {
		t.Fatalf("help framing missing: %+v", doc)
	}
	wantActions := Actions()
	rows := map[string]shortcutHelpRow{}
	for _, section := range doc.Sections {
		for _, row := range section.Rows {
			if row.ActionID != "" {
				if _, exists := rows[row.ActionID]; exists {
					t.Fatalf("action %q appears twice", row.ActionID)
				}
				rows[row.ActionID] = row
			}
		}
	}
	for _, action := range wantActions {
		row, ok := rows[action.ID]
		if !ok {
			t.Fatalf("registry action %q missing from help", action.ID)
		}
		if row.Label != action.Label || row.Keys != KeyLabels(action.Keys) {
			t.Fatalf("help row for %q = %+v, want label/key labels from registry", action.ID, row)
		}
		if len(action.Commands) > 0 && !strings.Contains(row.Aliases, ":"+action.Commands[0]) {
			t.Fatalf("help row for %q lost command aliases: %q", action.ID, row.Aliases)
		}
	}
	for _, title := range []string{"Vim NORMAL", "Vim EDITS", "Vim INSERT", "Vim VISUAL", "Search and Ex", "Traditional", "Differences from Vim", "Settings"} {
		if !helpSectionNamed(doc.Sections, title) {
			t.Fatalf("missing generated/help reference section %q", title)
		}
	}
}

func helpSectionNamed(sections []shortcutHelpSection, title string) bool {
	for _, section := range sections {
		if section.Title == title {
			return true
		}
	}
	return false
}

func TestShortcutHelpAvailabilityUsesUnderlyingContext(t *testing.T) {
	m := &Model{Focus: "editor", Flavor: "vim", Active: &notebook.Note{}, Editor: ptrEditor(NewEditor("vim", "text"))}
	doc := m.shortcutHelpDocument()
	find := shortcutHelpAction(doc, ActionFindID)
	if !find.Available {
		t.Fatal("find should be available with an active editor")
	}
	m.Editor = nil
	doc = m.shortcutHelpDocument()
	find = shortcutHelpAction(doc, ActionFindID)
	if find.Available {
		t.Fatal("find should be dimmed without an active editor")
	}

	// The help overlay itself must retain the pane context it replaced.
	m.Editor = ptrEditor(NewEditor("vim", "text"))
	m.Overlay = "help"
	m.OverlayStack = []overlayFrame{{Overlay: "", Focus: "editor", Flavor: "vim", EditorMode: "NORMAL"}}
	if !shortcutHelpAction(m.shortcutHelpDocument(), ActionFindID).Available {
		t.Fatal("help overlay lost the underlying editor context")
	}
}

func shortcutHelpAction(doc shortcutHelpDocument, id string) shortcutHelpRow {
	for _, section := range doc.Sections {
		for _, row := range section.Rows {
			if row.ActionID == id {
				return row
			}
		}
	}
	return shortcutHelpRow{}
}

func TestFilterShortcutHelpUsesPaletteMatcherAndPreservesSections(t *testing.T) {
	m := &Model{Focus: "tree", Flavor: "vim"}
	doc := m.shortcutHelpDocument()
	filtered := filterShortcutHelp(doc, "sync")
	if filtered.Empty != "" || len(filtered.Sections) == 0 {
		t.Fatalf("sync filter unexpectedly empty: %+v", filtered)
	}
	for _, section := range filtered.Sections {
		for _, row := range section.Rows {
			if row.ActionID != "" && !strings.Contains(strings.ToLower(strings.Join([]string{row.Label, row.Description, row.Aliases}, " ")), "sync") {
				t.Fatalf("non-matching action survived filter: %+v", row)
			}
		}
	}
	if got := filterShortcutHelp(doc, "not-a-command"); got.Empty == "" || len(got.Sections) != 0 {
		t.Fatalf("no-match filter = %+v, want empty notice", got)
	}
	if got := filterShortcutHelp(doc, ""); len(got.Sections) != len(doc.Sections) {
		t.Fatalf("empty filter changed section count: %d -> %d", len(doc.Sections), len(got.Sections))
	}
}

func TestShortcutHelpColumnsAreColumnMajorAtPlanBreakpoints(t *testing.T) {
	cells := []shortcutHelpCell{
		{Text: "0", Heading: true}, {Text: "1"}, {Text: "2"}, {Text: "3"},
		{Text: "4"}, {Text: "5"}, {Text: "6"},
	}
	if got := shortcutHelpColumns(cells, 119); len(got) != 1 || len(got[0]) != len(cells) {
		t.Fatalf("one-column help = %#v", got)
	}
	two := shortcutHelpColumns(cells, 120)
	if len(two) != 2 || len(two[0]) != 4 || len(two[1]) != 3 || two[0][3].Text != "3" || two[1][0].Text != "4" {
		t.Fatalf("two-column help is not column-major: %#v", two)
	}
	three := shortcutHelpColumns(cells, 170)
	if len(three) != 3 || len(three[0]) != 3 || len(three[1]) != 3 || len(three[2]) != 1 || three[1][0].Text != "3" || three[2][0].Text != "6" {
		t.Fatalf("three-column help is not column-major: %#v", three)
	}
}

func TestShortcutHelpStateFilteringAndNavigation(t *testing.T) {
	var s shortcutHelpState
	var event shortcutHelpEvent
	s, event = s.update("/", "", 100, 10)
	if event != shortcutHelpChanged || !s.Filtering {
		t.Fatalf("slash did not enter filter mode: %+v event=%d", s, event)
	}
	s, event = s.update("", "sync", 100, 10)
	if event != shortcutHelpChanged || s.Query != "sync" || s.Offset != 0 {
		t.Fatalf("filter text = %+v event=%d", s, event)
	}
	s, event = s.update("backspace", "", 100, 10)
	if event != shortcutHelpChanged || s.Query != "syn" {
		t.Fatalf("backspace = %+v event=%d", s, event)
	}
	s, event = s.update("enter", "", 100, 10)
	if event != shortcutHelpChanged || s.Filtering {
		t.Fatalf("enter did not finish filtering: %+v event=%d", s, event)
	}
	s, event = s.update("j", "", 20, 5)
	if event != shortcutHelpChanged || s.Offset != 1 {
		t.Fatalf("j offset = %+v event=%d", s, event)
	}
	s, event = s.update("G", "", 20, 5)
	if event != shortcutHelpChanged || s.Offset != 15 {
		t.Fatalf("G offset = %+v event=%d", s, event)
	}
	s, event = s.update("esc", "", 20, 5)
	if event != shortcutHelpClose {
		t.Fatalf("esc did not close unfiltered help: %+v event=%d", s, event)
	}

	s = shortcutHelpState{Filtering: true, Query: "sync", Offset: 5}
	s, event = s.update("esc", "", 20, 5)
	if event != shortcutHelpChanged || s.Query != "" || s.Filtering || s.Offset != 0 {
		t.Fatalf("esc did not clear active filter first: %+v event=%d", s, event)
	}
	s, event = s.update("esc", "", 20, 5)
	if event != shortcutHelpClose {
		t.Fatalf("second esc did not close cleared filter: %+v event=%d", s, event)
	}
}

func TestShortcutHelpFormatsKeysAliasesAndDifferences(t *testing.T) {
	m := &Model{Focus: "tree", Flavor: "vim"}
	doc := m.shortcutHelpDocument()
	text := ""
	for _, section := range doc.Sections {
		for _, row := range section.Rows {
			text += formatShortcutHelpRow(row) + "\n"
		}
	}
	if !strings.Contains(text, "Ctrl+G") || strings.Contains(text, "ctrl+g") {
		t.Fatalf("key labels were not normalized: %q", text)
	}
	if !strings.Contains(text, ":w / :write") {
		t.Fatalf("write aliases missing from help: %q", text)
	}
	if !strings.Contains(text, "Leader in every mode") {
		t.Fatalf("Differences from Vim rows missing: %q", text)
	}
	for _, keys := range []string{"Ctrl+N / Ctrl+P", "qa / q / @a / @@", "Ctrl+O / Ctrl+I", `\zs / \ze`, "/plan/e"} {
		if !strings.Contains(text, keys) {
			t.Errorf("Vim reference is missing %s", keys)
		}
	}
	for _, cell := range shortcutHelpCells(doc) {
		if cell.Text == "" {
			t.Fatal("help emitted an empty cell")
		}
	}
}

func TestRenderShortcutHelpKeepsLegendSingleAndHonorsTerminalColumnWidth(t *testing.T) {
	m := &Model{Width: 200}
	m.Config.Color = "never"
	doc := m.shortcutHelpDocument()
	view := m.renderShortcutHelp(doc, 170, 90)
	if strings.Count(view, doc.Legend) != 1 {
		t.Fatalf("legend rendered %d times, want once", strings.Count(view, doc.Legend))
	}
	if !strings.Contains(view, "Differences from Vim") || !strings.Contains(view, "Settings") {
		t.Fatal("rendered help lost generated sections")
	}
	if strings.Contains(view, "\x1b[") {
		t.Fatal("color-off help contains style escapes")
	}
}
