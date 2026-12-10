//go:build !plan9

package tui

import (
	"image/color"
	"strings"
	"testing"
	"unicode/utf8"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
)

func TestScreenLayoutCursorOriginsTrackSearchHeightAndBodyFrame(t *testing.T) {
	l := screenLayout{bodyHeight: 19}
	for _, tc := range []struct {
		name string
		h    int
		want struct{ editor, search, footer tea.Position }
	}{
		{name: "text logo", h: 5, want: struct{ editor, search, footer tea.Position }{
			editor: tea.Position{X: 2, Y: 9}, search: tea.Position{X: 4, Y: 4}, footer: tea.Position{X: 2, Y: 27},
		}},
		{name: "native logo", h: 4, want: struct{ editor, search, footer tea.Position }{
			editor: tea.Position{X: 2, Y: 8}, search: tea.Position{X: 4, Y: 3}, footer: tea.Position{X: 2, Y: 26},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := l.editorCursorOrigin(tc.h); got != tc.want.editor {
				t.Fatalf("editor origin = %+v, want %+v", got, tc.want.editor)
			}
			if got := l.searchCursorOrigin(tc.h); got != tc.want.search {
				t.Fatalf("search origin = %+v, want %+v", got, tc.want.search)
			}
			if got := l.footerCursorOrigin(tc.h); got != tc.want.footer {
				t.Fatalf("footer origin = %+v, want %+v", got, tc.want.footer)
			}
		})
	}
}

func TestPaletteCursorOriginUsesCenteredPanelAndPrompt(t *testing.T) {
	l := screenLayout{}
	got := l.paletteCursorOrigin(100, 30, 56, 28)
	want := tea.Position{X: 24, Y: 4}
	if got != want {
		t.Fatalf("palette input origin = %+v, want %+v", got, want)
	}
}

func TestSearchCursorMatchesRenderedQuery(t *testing.T) {
	for _, logo := range []struct {
		name  string
		phase logoPhase
	}{
		{name: "text logo", phase: logoUnavailable},
		{name: "native logo", phase: logoVisible},
	} {
		t.Run(logo.name, func(t *testing.T) {
			m := modelFixture(t, "vim")
			m.Config.Color = "always"
			m.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI256})
			m.logoPhase = logo.phase
			m.logoCols = logoColumns(fallbackCellWidth, fallbackCellHeight)

			assertCursor := func(text string, atEnd bool) {
				t.Helper()
				view := m.View()
				for row, line := range strings.Split(ansi.Strip(view.Content), "\n") {
					prefix, _, found := strings.Cut(line, text)
					if !found {
						continue
					}
					col := lipgloss.Width(prefix)
					if atEnd {
						col += lipgloss.Width(text)
					}
					want := tea.Position{X: col, Y: row}
					if view.Cursor == nil || view.Cursor.Position != want {
						t.Fatalf("cursor = %+v, want %+v for search text %q", view.Cursor, want, text)
					}
					return
				}
				t.Fatalf("search text %q not found in the rendered frame", text)
			}

			press(m, tea.KeyEsc, "", 0)
			assertCursor(m.Query.Placeholder, false)
			press(m, 'i', "i", 0)
			press(m, '界', "界", 0)
			assertCursor("界", true)
		})
	}
}

func TestCursorWidgetCursorSelectsNativeOrVirtualPath(t *testing.T) {
	input := textinput.New()
	input.Focus()
	input.SetValue("界")
	input.CursorEnd()

	if got := cursorWidgetCursor(&input, true); got == nil {
		t.Fatal("native cursor was not returned")
	}
	if input.VirtualCursor() {
		t.Fatal("native path left the virtual cursor enabled")
	}
	if got := cursorWidgetCursor(&input, false); got != nil {
		t.Fatalf("virtual path returned a frame cursor: %+v", got)
	}
	if !input.VirtualCursor() {
		t.Fatal("virtual fallback was not enabled")
	}
}

func TestEditorCursorFromProjectionUsesDisplayedCellAndKeepsStyle(t *testing.T) {
	e := ptrEditor(NewEditor("vim", "**界**"))
	e.Pos = 2
	widget := tea.NewCursor(99, 99)
	widget.Color = color.RGBA{R: 0x12, G: 0x34, B: 0x56, A: 0xff}
	widget.Blink = true
	widget.Shape = tea.CursorBar
	start := sourcePosition{byteOffset: 0, runeOffset: 0}
	end := sourcePosition{byteOffset: len("**界**"), runeOffset: utf8.RuneCountInString("**界**")}
	p := editorProjection{
		editor:   e,
		revision: e.Revision(),
		rows: []textProjection{{
			width:  2,
			source: sourceRange{start: start, end: end},
			cells: []cellRange{
				{start: 0, end: 1, source: sourceRange{start: start, end: sourcePosition{byteOffset: 2, runeOffset: 2}}},
				{start: 1, end: 2, source: sourceRange{start: sourcePosition{byteOffset: 2, runeOffset: 2}, end: sourcePosition{byteOffset: 5, runeOffset: 3}}},
			},
		}},
	}
	got := editorCursorFromProjection(widget, e, &p)
	if got == nil || got.Position != (tea.Position{X: 1, Y: 0}) {
		t.Fatalf("projected cursor = %+v, want cell 1,0", got)
	}
	if got.Color != widget.Color || got.Shape != widget.Shape || !got.Blink {
		t.Fatalf("projection changed widget cursor style: got %+v, want %+v", got, widget)
	}
}

func TestOffsetFrameCursorCopiesAndMakesShapeSteady(t *testing.T) {
	widget := tea.NewCursor(3, 4)
	widget.Blink = true
	widget.Color = color.RGBA{R: 0xaa, G: 0xbb, B: 0xcc, A: 0xff}
	got := offsetFrameCursor(widget, tea.Position{X: 2, Y: 7}, tea.CursorUnderline)
	if got == widget || got.Position != (tea.Position{X: 5, Y: 11}) {
		t.Fatalf("offset cursor = %+v, want copied position 5,11", got)
	}
	if got.Shape != tea.CursorUnderline || got.Blink || got.Color != widget.Color {
		t.Fatalf("offset cursor style = %+v, want steady underline accent", got)
	}
	if widget.Position != (tea.Position{X: 3, Y: 4}) || !widget.Blink {
		t.Fatal("offset mutated the widget cursor")
	}
}

func TestCursorShapesFollowNeovimModesAndOperators(t *testing.T) {
	for _, tc := range []struct {
		name, flavor, mode, prefix string
		want                       tea.CursorShape
	}{
		{name: "vim normal", flavor: "vim", mode: "NORMAL", want: tea.CursorBlock},
		{name: "vim visual", flavor: "vim", mode: "VISUAL", want: tea.CursorBlock},
		{name: "vim visual line", flavor: "vim", mode: "VISUAL_LINE", want: tea.CursorBlock},
		{name: "vim insert", flavor: "vim", mode: "INSERT", want: tea.CursorBar},
		{name: "vim replace", flavor: "vim", mode: "REPLACE", want: tea.CursorUnderline},
		{name: "traditional entry", flavor: "traditional", mode: "ENTRY", want: tea.CursorBar},
		{name: "traditional command", flavor: "traditional", mode: "COMMAND", want: tea.CursorBlock},
		{name: "delete motion", flavor: "vim", mode: "NORMAL", prefix: "d", want: tea.CursorUnderline},
		{name: "change object", flavor: "vim", mode: "NORMAL", prefix: "ci", want: tea.CursorUnderline},
		{name: "g motion is not operator", flavor: "vim", mode: "NORMAL", prefix: "g", want: tea.CursorBlock},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := cursorShapeForEditor(tc.flavor, tc.mode, tc.prefix); got != tc.want {
				t.Fatalf("shape = %v, want %v", got, tc.want)
			}
		})
	}
	for _, owner := range []cursorOwner{cursorOwnerSearch, cursorOwnerFooter, cursorOwnerPalette} {
		if got := cursorShapeForOwner(owner, "vim", "INSERT", ""); got != tea.CursorBlock {
			t.Fatalf("owner %d shape = %v, want block", owner, got)
		}
	}
}

func TestFrameCursorUsesFocusedInputAndEditorProjection(t *testing.T) {
	m := &Model{Width: 100, Height: 30, Focus: "search", SearchMode: "INPUT", Query: textinput.New()}
	m.Query.Focus()
	m.Query.SetValue("界")
	m.Query.CursorEnd()
	cursorWidgetCursor(&m.Query, true)
	search := m.frameCursor(m.layout(), nil)
	if search == nil || search.Position != (tea.Position{X: 8, Y: 4}) || search.Shape != tea.CursorBlock {
		t.Fatalf("search frame cursor = %+v, want 8,4 block", search)
	}

	m.Focus = "editor"
	m.Editor = ptrEditor(NewEditor("vim", "**界**"))
	m.Editor.SetSize(30, 8)
	m.Editor.Area.Focus()
	m.Editor.Pos = 2
	m.Editor.render()
	cursorWidgetCursor(&m.Editor.Area, true)
	p := editorProjection{
		editor:   m.Editor,
		revision: m.Editor.Revision(),
		rows: []textProjection{{
			width:  2,
			source: sourceRange{start: sourcePosition{}, end: sourcePosition{byteOffset: len("**界**"), runeOffset: 5}},
			cells:  []cellRange{{start: 0, end: 1, source: sourceRange{start: sourcePosition{}, end: sourcePosition{byteOffset: 2, runeOffset: 2}}}, {start: 1, end: 2, source: sourceRange{start: sourcePosition{byteOffset: 2, runeOffset: 2}, end: sourcePosition{byteOffset: 5, runeOffset: 3}}}},
		}},
	}
	editor := m.frameCursor(m.layout(), &p)
	if editor == nil || editor.Position != (tea.Position{X: 3, Y: 9}) || editor.Shape != tea.CursorBlock {
		t.Fatalf("editor frame cursor = %+v, want projected 3,9 block", editor)
	}

	m.Overlay = "help"
	if got := m.frameCursor(m.layout(), nil); got != nil {
		t.Fatalf("non-input overlay exposed cursor: %+v", got)
	}
}
