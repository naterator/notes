//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPickerPromptIsTemporaryPlainEntry(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.openNotebookPicker(allGroupKey)
	for _, r := range "alpha" {
		press(m, r, string(r), 0)
	}
	if m.CommandPrompt.Value() != "alpha" || m.picker.query != "alpha" {
		t.Fatalf("picker query = %q / %q", m.CommandPrompt.Value(), m.picker.query)
	}
	// 'i' is ordinary query text while the picker prompt owns input; there is
	// no separate Vim navigation mode after Esc.
	press(m, 'i', "i", 0)
	if m.CommandPrompt.Value() != "alphai" {
		t.Fatalf("letter key was not text in the picker: %q", m.CommandPrompt.Value())
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "editor" {
		t.Fatalf("Esc did not dismiss the whole picker: overlay=%q focus=%q", m.Overlay, m.Focus)
	}
	m.openNotebookPicker(allGroupKey)
	if m.CommandPrompt.Value() != "" || m.picker.query != "" {
		t.Fatalf("picker query survived across invocations: %q", m.CommandPrompt.Value())
	}
}

func TestPickerPromptFlattensPastedNewlines(t *testing.T) {
	m := modelFixture(t, "vim")
	m.openNotebookPicker(allGroupKey)
	m.Update(tea.PasteMsg{Content: "left\nright"})
	if strings.ContainsRune(m.CommandPrompt.Value(), '\n') {
		t.Fatalf("picker query accepted a newline: %q", m.CommandPrompt.Value())
	}
}

func TestEditorSearchHistorySurvivesPickerDismissal(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	press(m, '/', "/", 0)
	for _, r := range "Question" {
		press(m, r, string(r), 0)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.NoteSearch != "Question" {
		t.Fatalf("in-note search did not accept: overlay=%q pattern=%q", m.Overlay, m.NoteSearch)
	}
	press(m, 'g', "", tea.ModCtrl)
	press(m, 'a', "a", 0)
	if m.Overlay != "command" || m.picker.kind != pickerNotebook {
		t.Fatal("all-notes picker did not open over the editor")
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, '/', "/", 0)
	if m.Overlay != "find" || len(m.noteSearchHistory) != 1 || m.noteSearchHistory[0] != "Question" {
		t.Fatalf("editor search history lost: overlay=%q history=%v", m.Overlay, m.noteSearchHistory)
	}
	press(m, tea.KeyUp, "", 0)
	if m.noteSearchInput == nil || m.noteSearchInput.field.Value() != "Question" {
		t.Fatal("up arrow did not recall the editor search")
	}
}
