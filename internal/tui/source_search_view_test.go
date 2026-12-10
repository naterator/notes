//go:build !plan9

package tui

import (
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/config"
)

func TestSearchPaintWindowStaysBoundedOnLongLine(t *testing.T) {
	text := []rune(strings.Repeat("x", searchPaintContextRunes*4))
	visibleStart, visibleEnd := searchPaintContextRunes*2, searchPaintContextRunes*2+12
	start, end := searchPaintWindow(text, visibleStart, visibleEnd)
	if want := visibleStart - searchPaintContextRunes - 1; start != want {
		t.Fatalf("window start = %d, want %d", start, want)
	}
	if want := visibleEnd + searchPaintContextRunes + 1; end != want {
		t.Fatalf("window end = %d, want %d", end, want)
	}
	maxWindow := searchPaintContextRunes*2 + (visibleEnd - visibleStart) + 4
	if got := end - start; got > maxWindow {
		t.Fatalf("long-line repaint window = %d runes, exceeds bound", got)
	}
}

func TestSearchPaintWindowKeepsCRLFAtomicAtContextEdges(t *testing.T) {
	text := []rune(strings.Repeat("x", searchPaintContextRunes) + "\r\nneedle\r\n" + strings.Repeat("x", searchPaintContextRunes))
	needle := strings.Index(string(text), "needle")
	start, end := searchPaintWindow(text, needle, needle+len("needle"))
	if start > 0 && text[start-1] == '\r' && text[start] == '\n' {
		t.Fatal("window starts between CRLF runes")
	}
	if end < len(text) && text[end-1] == '\r' && text[end] == '\n' {
		t.Fatal("window ends between CRLF runes")
	}
}

func TestSearchPaintUsesVisibleSliceOfFullCache(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	raw := "before needle\nvisible needle\nafter needle"
	m.Editor.replaceText(raw, 0)
	m.NoteSearch, m.noteSearchHighlighted = "needle", true
	all := []searchMatch{{Start: 7, End: 13, ByteStart: 7, ByteEnd: 13}, {Start: 22, End: 28, ByteStart: 22, ByteEnd: 28}, {Start: 35, End: 41, ByteStart: 35, ByteEnd: 41}}
	m.noteSearchCache = noteSearchCache{query: "needle", caseMode: m.Config.TUI.SearchCase, revision: m.Editor.Revision(), valid: true, matches: all}
	visibleStart := strings.Index(raw, "visible")
	visibleEnd := strings.Index(raw, "after")
	frame := editorProjection{editor: m.Editor, revision: m.Editor.Revision(), rows: []textProjection{{source: sourceRange{
		start: sourcePosition{byteOffset: visibleStart, runeOffset: visibleStart},
		end:   sourcePosition{byteOffset: visibleEnd, runeOffset: visibleEnd},
	}}}}
	got := m.searchHighlightRanges(frame)
	if len(got) == 0 || len(got) >= len(all) {
		t.Fatalf("visible full-cache slice = %#v, want a strict visible subset", got)
	}
	if len(got) != 1 || got[0].Start != 22 {
		t.Fatalf("visible full-cache slice = %#v, want only visible match", got)
	}
}

func TestSearchPaintAfterEditScansOnlyVisibleNoteWindow(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.Config.Color = "always"
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
	block := strings.Repeat("filler\n", 80)
	content := "needle\n" + block + "needle\n" + block + "needle\n"
	m.Editor.replaceText(content, 0)
	target := len([]rune("needle\n" + block))
	m.Editor.Pos = target
	m.Editor.render()
	m.NoteSearch, m.noteSearchHighlighted = "needle", true
	m.noteSearchCache = noteSearchCache{}
	m.focus("editor")
	m.View()
	if m.noteSearchCache.valid {
		t.Fatal("View populated the full keyboard search cache after an edit")
	}
	got := m.searchHighlightRanges(m.editorFrame)
	if len(got) != 1 || got[0].Start != target {
		t.Fatalf("bounded repaint matches = %#v, want only visible match at %d", got, target)
	}
}

func TestSearchPaintIncludesMatchCrossingViewportBoundary(t *testing.T) {
	raw := "prefix\nfoo\nbar\nsuffix"
	e := NewEditor("vim", raw)
	barByte := strings.Index(raw, "bar")
	barRune := utf8.RuneCountInString(raw[:barByte])
	frame := editorProjection{
		editor:   &e,
		revision: e.Revision(),
		rows: []textProjection{{source: sourceRange{
			start: sourcePosition{byteOffset: barByte, runeOffset: barRune},
			end:   sourcePosition{byteOffset: barByte + len("bar"), runeOffset: barRune + 3},
		}}},
	}
	m := &Model{Editor: &e, NoteSearch: "foo\nbar", NoteSearchWord: false, Config: configForSearchPaint()}
	got, err := m.boundedSearchMatches(frame)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || raw[got[0].ByteStart:got[0].ByteEnd] != "foo\nbar" {
		t.Fatalf("boundary match = %#v, want foo\\nbar", got)
	}
}

func configForSearchPaint() config.Config {
	c := config.Defaults("")
	c.TUI.SearchCase = "match"
	return c
}
