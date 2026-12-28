//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestEditorFrameNativeCursorAcrossFocusAndModes(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	assertCursor := func(x, y int, shape tea.CursorShape) {
		t.Helper()
		cursor := m.View().Cursor
		if cursor == nil || cursor.Blink || cursor.Shape != shape || cursor.Position != (tea.Position{X: x, Y: y}) {
			t.Fatalf("cursor = %+v, want steady shape %d at (%d,%d)", cursor, shape, x, y)
		}
	}
	m.focus("editor")
	text := "# Test\r\n" + strings.Repeat("word ", 28) + "end\r\n"
	m.Editor.replaceText(text, 0)
	origin := m.layout().editorCursorOrigin()
	assertCursor(origin.X, origin.Y, tea.CursorBlock)
	press(m, 'd', "d", 0)
	assertCursor(origin.X, origin.Y, tea.CursorUnderline)
	press(m, tea.KeyEsc, "", 0)
	press(m, 'R', "R", 0)
	assertCursor(origin.X, origin.Y, tea.CursorUnderline)
	press(m, tea.KeyEsc, "", 0)
	press(m, 'i', "i", 0)
	assertCursor(origin.X, origin.Y, tea.CursorBar)
	press(m, tea.KeyEsc, "", 0)
	press(m, 'v', "v", 0)
	assertCursor(origin.X, origin.Y, tea.CursorBlock)
	press(m, tea.KeyEsc, "", 0)
	m.Editor.Pos = len([]rune(text)) - 3
	m.Editor.render()
	cursor := m.View().Cursor
	if cursor == nil || cursor.Position.Y <= origin.Y+1 {
		t.Fatalf("cursor did not follow the wrapped CRLF line: %+v", cursor)
	}
	for _, key := range []rune{'/', '?'} {
		press(m, key, string(key), 0)
		footer := m.layout().footerCursorOrigin()
		assertCursor(footer.X+1, footer.Y, tea.CursorBlock)
		press(m, tea.KeyEsc, "", 0)
	}
	press(m, ':', ":", 0)
	_ = m.View()
	palette := m.layout().paletteCursorOrigin(m.pointerFrame.overlay, m.palettePromptRow())
	assertCursor(palette.X+3, palette.Y, tea.CursorBlock)
	press(m, tea.KeyEsc, "", 0)
	m.focus("tree")
	if cursor := m.View().Cursor; cursor != nil {
		t.Fatalf("tree unexpectedly owns a cursor: %+v", cursor)
	}
	m.openNotebookPicker(allGroupKey)
	_ = m.View()
	picker := m.layout().paletteCursorOrigin(m.pointerFrame.overlay, m.palettePromptRow())
	assertCursor(picker.X+2, picker.Y, tea.CursorBlock)
}

func TestVimReplaceRestoresOverwrittenCharactersAndUndoesAsOneEdit(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	original := "abc\r\ndef\r\n"
	m.Editor.replaceText(original, 0)
	press(m, 'R', "R", 0)
	press(m, 'x', "x", 0)
	press(m, 'q', "q", 0)
	press(m, tea.KeyBackspace, "", 0)
	press(m, '界', "界", 0)
	press(m, tea.KeyEsc, "", 0)
	if got := m.Editor.Value(); got != "x界c\r\ndef\r\n" {
		t.Fatalf("replacement = %q", got)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("replacement undo = %q, want %q", got, original)
	}
}
