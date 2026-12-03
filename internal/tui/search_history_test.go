//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestSearchEditorKeepsUndoAndRejectsNewlines(t *testing.T) {
	m := modelFixture(t, "vim")
	for _, r := range "alpha" {
		press(m, r, string(r), 0)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.QueryVim == nil || m.QueryVim.Value() != "alpha" {
		t.Fatalf("search editor was not initialized from the field: %#v", m.QueryVim)
	}
	e := m.QueryVim

	press(m, 'i', "i", 0)
	press(m, 'x', "x", 0)
	press(m, tea.KeyEsc, "", 0)
	if got := m.Query.Value(); got != "alphax" {
		t.Fatalf("search insert was not committed: %q", got)
	}
	press(m, 'u', "u", 0)
	if got := m.Query.Value(); got != "alpha" {
		t.Fatalf("search undo lost its preserved history: %q", got)
	}
	if m.QueryVim != e {
		t.Fatal("Esc rebuilt the search editor and discarded its history")
	}

	press(m, 'o', "o", 0)
	if strings.ContainsRune(m.Query.Value(), '\n') || strings.ContainsRune(m.QueryVim.Value(), '\n') {
		t.Fatalf("single-line search accepted a newline: field=%q editor=%q", m.Query.Value(), m.QueryVim.Value())
	}
	press(m, 'i', "i", 0)
	m.Query.SetCursor(len([]rune(m.Query.Value())))
	m.Update(tea.PasteMsg{Content: "left\nright"})
	if got := m.Query.Value(); got != "alphaleft right" {
		t.Fatalf("multiline search paste was not flattened: %q", got)
	}
	if strings.ContainsRune(m.QueryVim.Value(), '\n') {
		t.Fatalf("search editor contains a hidden newline after paste: %q", m.QueryVim.Value())
	}
}

func TestTraditionalSearchDoesNotEnterVimCommandMode(t *testing.T) {
	m := modelFixture(t, "traditional")
	press(m, 'a', "a", 0)
	press(m, tea.KeyEsc, "", 0)
	if m.QueryVim == nil || m.QueryVim.Flavor != "traditional" || m.QueryVim.Mode != "ENTRY" {
		t.Fatalf("traditional search escaped into Vim mode: editor=%#v", m.QueryVim)
	}
	press(m, 'u', "u", 0)
	if got := m.Query.Value(); got != "au" {
		t.Fatalf("traditional search key became undo: %q", got)
	}
}
