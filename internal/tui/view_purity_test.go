//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// View must not resize a live widget just because the current frame is
// narrower than its configured width. Bubbles text inputs keep their
// horizontal viewport in the model, so mutating one during View makes a
// later frame jump the caret without an input event.
func TestViewDoesNotMutateWidgetGeometry(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	editorWidth, editorHeight := m.Editor.Area.Width(), m.Editor.Area.Height()

	m.Overlay = ""
	_ = m.View()
	if got := m.Editor.Area.Width(); got != editorWidth || m.Editor.Area.Height() != editorHeight {
		t.Fatalf("View changed editor size: got %dx%d, want %dx%d", got, m.Editor.Area.Height(), editorWidth, editorHeight)
	}

	m.openCommandPalette("")
	m.CommandPrompt.SetValue(strings.Repeat("command ", 20))
	m.CommandPrompt.CursorEnd()
	m.CommandPrompt.SetWidth(60)
	commandWidth, commandPos := m.CommandPrompt.Width(), m.CommandPrompt.Position()
	before := append([]notebookMatch(nil), m.picker.matches...)
	_ = m.View()
	if got := m.CommandPrompt.Width(); got != commandWidth {
		t.Fatalf("View changed command width: got %d, want %d", got, commandWidth)
	}
	if got := m.CommandPrompt.Position(); got != commandPos {
		t.Fatalf("View changed command position: got %d, want %d", got, commandPos)
	}
	if len(before) != len(m.picker.matches) {
		t.Fatalf("View rescanned or replaced picker matches: before=%d after=%d", len(before), len(m.picker.matches))
	}
	m.closeOverlay()

	m.openNotebookPicker(allGroupKey)
	m.CommandPrompt.SetValue(strings.Repeat("note ", 30))
	m.CommandPrompt.CursorEnd()
	m.CommandPrompt.SetWidth(60)
	commandWidth, commandPos = m.CommandPrompt.Width(), m.CommandPrompt.Position()
	matchesBefore := len(m.picker.matches)
	_ = m.View()
	if got := m.CommandPrompt.Width(); got != commandWidth {
		t.Fatalf("View changed notes picker width: got %d, want %d", got, commandWidth)
	}
	if got := m.CommandPrompt.Position(); got != commandPos {
		t.Fatalf("View changed notes picker position: got %d, want %d", got, commandPos)
	}
	if got := len(m.picker.matches); got != matchesBefore {
		t.Fatalf("View changed stored matches: got %d, want %d", got, matchesBefore)
	}
	m.closeOverlay()

	m.openNew()
	for i := range m.Fields {
		m.Fields[i].SetValue(strings.Repeat("field ", 15))
		m.Fields[i].CursorEnd()
		m.Fields[i].SetWidth(60)
	}
	fieldWidths := make([]int, len(m.Fields))
	fieldPositions := make([]int, len(m.Fields))
	for i := range m.Fields {
		fieldWidths[i] = m.Fields[i].Width()
		fieldPositions[i] = m.Fields[i].Position()
	}
	_ = m.View()
	for i := range m.Fields {
		if got := m.Fields[i].Width(); got != fieldWidths[i] {
			t.Fatalf("View changed field %d width: got %d, want %d", i, got, fieldWidths[i])
		}
		if got := m.Fields[i].Position(); got != fieldPositions[i] {
			t.Fatalf("View changed field %d position: got %d, want %d", i, got, fieldPositions[i])
		}
	}
}
