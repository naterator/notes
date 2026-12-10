//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestNoteSearchPreviewAndEscapeRestoreViewport(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.sizeEditor()
	m.Editor.replaceText(strings.Repeat("a wrapped line "+strings.Repeat("wide界", 25)+"\n", 45)+"target\n", 0)
	m.Editor.jumpLine(14)
	m.View()
	beforePos, beforeScroll := m.Editor.Pos, m.Editor.Area.ScrollYOffset()
	before := ansi.Strip(m.Editor.view())
	press(m, '/', "/", 0)
	for _, r := range "target" {
		press(m, r, string(r), 0)
	}
	if m.Editor.Pos == beforePos || m.Editor.Area.ScrollYOffset() == beforeScroll {
		t.Fatal("typing a search did not move the viewport")
	}
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	if !strings.Contains(rows[len(rows)-3], "/target") || strings.Contains(strings.Join(rows, "\n"), "Find in current note") {
		t.Fatalf("expected a search field on the first footer row, got %q", rows[len(rows)-5:])
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Editor.Pos != beforePos || m.Editor.Area.ScrollYOffset() != beforeScroll {
		t.Fatalf("Esc restored position %d/%d and top %d/%d", m.Editor.Pos, beforePos, m.Editor.Area.ScrollYOffset(), beforeScroll)
	}
	if got := ansi.Strip(m.Editor.view()); got != before {
		wantRows := strings.Split(before, "\n")
		gotRows := strings.Split(got, "\n")
		for i := range min(len(gotRows), len(wantRows)) {
			if gotRows[i] != wantRows[i] {
				t.Fatalf("restored row %d = %q, want %q", i, gotRows[i], wantRows[i])
			}
		}
		t.Fatalf("restored %d rows, want %d", len(gotRows), len(wantRows))
	}
}

func TestNoteSearchHistoryAndEmptyRepeat(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("alpha beta alpha gamma alpha", 0)
	for _, pattern := range []string{"alpha", "beta"} {
		press(m, '/', "/", 0)
		for _, r := range pattern {
			press(m, r, string(r), 0)
		}
		press(m, tea.KeyEnter, "", 0)
	}
	press(m, '?', "?", 0)
	press(m, 'r', "r", 0)
	press(m, tea.KeyUp, "", 0)
	press(m, tea.KeyUp, "", 0)
	if got := m.noteSearchInput.field.Value(); got != "alpha" {
		t.Fatalf("older history = %q", got)
	}
	press(m, tea.KeyDown, "", 0)
	press(m, tea.KeyDown, "", 0)
	if got := m.noteSearchInput.field.Value(); got != "r" {
		t.Fatalf("restored draft = %q", got)
	}
	press(m, 'u', "", tea.ModCtrl)
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.Editor.Pos != 6 || m.NoteSearch != "beta" || !strings.Contains(m.Message, "search hit TOP, continuing at BOTTOM") {
		t.Fatalf("empty backward repeat: overlay %q, cursor %d, query %q, message %q", m.Overlay, m.Editor.Pos, m.NoteSearch, m.Message)
	}
	for i := range maxNoteSearchHistory + 10 {
		m.rememberNoteSearch(fmt.Sprint(i))
	}
	if len(m.noteSearchHistory) != maxNoteSearchHistory || m.noteSearchHistory[0] != "10" {
		t.Fatalf("history failed to retain the last %d searches: %q", maxNoteSearchHistory, m.noteSearchHistory)
	}
}

func TestNoteSearchFooterFieldEditing(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("alpha beta alpha", 0)
	press(m, '/', "/", 0)
	press(m, 'r', "", tea.ModCtrl)
	press(m, 'w', "", tea.ModCtrl)
	if got := m.noteSearchInput.field.Value(); got != "alpha" || m.Editor.Pos != 11 {
		t.Fatalf("insert cursor word = %q at %d", got, m.Editor.Pos)
	}
	press(m, tea.KeyLeft, "", 0)
	press(m, 'w', "", tea.ModCtrl)
	if got := m.noteSearchInput.field.Value(); got != "a" {
		t.Fatalf("delete word to the left = %q", got)
	}
	press(m, tea.KeyBackspace, "", 0)
	if m.Overlay != "find" || m.noteSearchInput.field.Value() != "a" {
		t.Fatal("Backspace at the beginning should leave a nonempty line open")
	}
	press(m, tea.KeyRight, "", 0)
	press(m, tea.KeyBackspace, "", 0)
	press(m, tea.KeyBackspace, "", 0)
	if m.Overlay != "" || m.Editor.Pos != 0 {
		t.Fatal("Backspace on an empty search did not cancel")
	}
}

func TestNoteSearchSourceHighlightsAcrossWrappedRows(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Config.Color = "always"
	m.Config.TUI.MarkdownFormatting = false
	m.Editor.replaceText(strings.Repeat("界", 34)+"\tmatch tail\r\n\r\nnext match", 0)
	press(m, '/', "/", 0)
	m.updateNoteSearchInput(tea.PasteMsg{Content: "match"})
	press(m, tea.KeyEnter, "", 0)
	frame := m.View().Content
	styles := m.markdownStyles().roles.colors
	if want := styles[roleSearch].Render("match"); !strings.Contains(frame, want) {
		t.Fatalf("missing second source match with search colors: %q", frame)
	}
	if want := styles[roleCurSearch].Bold(true).Render("match"); !strings.Contains(frame, want) {
		t.Fatalf("missing current source match with bold current-search colors: %q", frame)
	}
	if m.Editor.Value() != strings.Repeat("界", 34)+"\tmatch tail\r\n\r\nnext match" {
		t.Fatal("painting a match changed the note")
	}
}

func TestRenderedNoteSearchMatchesOnlyVisibleSourceCells(t *testing.T) {
	m := markdownViewModel(t, "intro\n\n**needle** tail\n\n[click](https://needle.example)\n\n"+strings.Repeat("padding\n", 70)+"\n**needle** near the end\n")
	m.Config.Color = "always"
	m.Editor.Pos = 0
	m.Editor.render()
	m.NoteSearch = "needle"
	m.match(searchForward)
	styles := m.markdownStyles().roles.colors
	frame := m.View().Content
	if !strings.Contains(frame, styles[roleCurSearch].Bold(true).Render("needle")) {
		t.Fatal("incremental and accepted search could not paint the editable row")
	}
	if strings.Contains(frame, styles[roleSearch].Render("needle")) {
		t.Fatal("search highlighted a hidden destination as if it were visible source")
	}
	markdownViewAtEnd(m)
	frame = m.View().Content
	if !strings.Contains(frame, styles[roleSearch].Render("needle")) {
		t.Fatal("scrolled-in rendered text was not highlighted from its source range")
	}
}
