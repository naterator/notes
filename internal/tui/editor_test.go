//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func key(code rune, text string) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code, Text: text} }
func TestVimModeAndLiteralTabs(t *testing.T) {
	e := NewEditor("vim", "# Héllo\n")
	if e.Mode != "NORMAL" {
		t.Fatal(e.Mode)
	}
	e.Handle(key('i', "i"))
	e.Handle(key(tea.KeyTab, ""))
	e.Handle(key('?', "?"))
	e.Escape()
	if !strings.HasPrefix(e.Value(), "\t?#") || e.Mode != "NORMAL" {
		t.Fatalf("value %q mode %q", e.Value(), e.Mode)
	}
	e.UndoEdit()
	if e.Value() != "# Héllo\n" {
		t.Fatalf("undo: %q", e.Value())
	}
	e.RedoEdit()
	if !strings.HasPrefix(e.Value(), "\t?#") {
		t.Fatalf("redo: %q", e.Value())
	}
}
func TestTraditionalAndOperator(t *testing.T) {
	e := NewEditor("traditional", "first line\nsecond line\n")
	if e.Mode != "ENTRY" {
		t.Fatal(e.Mode)
	}
	e.Handle(key(tea.KeyTab, ""))
	if e.Value()[0] != '\t' {
		t.Fatal("tab changed")
	}
	e.Escape()
	if e.Mode != "COMMAND" {
		t.Fatal(e.Mode)
	}
	e.UndoEdit()
	if e.Value() != "first line\nsecond line\n" {
		t.Fatalf("traditional undo erased source: %q", e.Value())
	}
	e.Pos = 1
	e.handleNormal("d")
	e.handleNormal("d")
	if strings.Contains(e.Value(), "first line") {
		t.Fatalf("dd: %q", e.Value())
	}
}

func TestTraditionalEntryUndoKeepsEntryMode(t *testing.T) {
	e := NewEditor("traditional", "first line\n")
	e.Pos = len(e.Text)
	e.Handle(key('x', "x"))
	e.Handle(key('y', "y"))
	if e.Value() != "first line\nxy" || e.Mode != "ENTRY" {
		t.Fatalf("entry typing: value=%q mode=%q", e.Value(), e.Mode)
	}
	if !e.Handle(tea.KeyPressMsg{Code: '_', Mod: tea.ModCtrl}) { // Ctrl-_
		t.Fatal("Ctrl-_ was not handled in entry mode")
	}
	if e.Value() != "first line\n" || e.Mode != "ENTRY" {
		t.Fatalf("entry undo: value=%q mode=%q", e.Value(), e.Mode)
	}
	e.Handle(key('z', "z"))
	e.Escape()
	e.UndoEdit()
	if e.Value() != "first line\n" {
		t.Fatalf("undo after a second entry group: %q", e.Value())
	}
}

func TestTraditionalSameSelectionReplacementDoesNotDirtyRevision(t *testing.T) {
	e := NewEditor("traditional", "alpha beta\n")
	e.SelectionStart, e.Pos, e.Selecting = 6, 10, true
	e.render()
	rev := e.Revision()
	e.Paste("beta")
	if e.Value() != "alpha beta\n" || e.Revision() != rev {
		t.Fatalf("same selection replacement changed state: value=%q rev=%d/%d", e.Value(), e.Revision(), rev)
	}
}

func TestVimNormalPasteIsOneUndoableEdit(t *testing.T) {
	e := NewEditor("vim", "one\ntwo\n")
	e.Pos = 1
	before := e.snapshot()
	if !e.Paste("X\nY") {
		t.Fatal("normal paste did not change the buffer")
	}
	e.pushUndo(before)
	if e.Value() != "oX\nYne\ntwo\n" {
		t.Fatalf("normal paste value: %q", e.Value())
	}
	e.UndoEdit()
	if e.Value() != "one\ntwo\n" {
		t.Fatalf("normal paste undo: %q", e.Value())
	}
}

func TestVimNormalBracketedPasteIsLiteralAndUndoable(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.Mode = "NORMAL"
	m.Editor.Pos = 0
	original := m.Editor.Value()
	_, _ = m.Update(tea.PasteMsg{Content: "literal\ntext"})
	if got := m.Editor.Value(); !strings.HasPrefix(got, "literal\ntext") || !m.Dirty {
		t.Fatalf("normal bracketed paste: value=%q dirty=%t", got, m.Dirty)
	}
	m.Editor.UndoEdit()
	if got := m.Editor.Value(); got != original {
		t.Fatalf("normal bracketed paste undo: %q", got)
	}
}

func TestVimReplaceSameCharacterDoesNotDirtyRevision(t *testing.T) {
	e := NewEditor("vim", "abc\n")
	rev := e.Revision()
	e.handleNormal("r")
	e.handleNormal("a")
	if e.Value() != "abc\n" || e.Revision() != rev || len(e.Undo) != 0 {
		t.Fatalf("same-character replace changed state: value=%q rev=%d/%d undo=%d", e.Value(), e.Revision(), rev, len(e.Undo))
	}
}
func TestTraditionalSelectionReplacesUnicodeText(t *testing.T) {
	e := NewEditor("traditional", "naïve café")
	e.Pos = len(e.Text)
	e.render()
	for i := 0; i < 4; i++ {
		e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
	}
	if got := e.Area.Value(); !strings.Contains(got, "⟦café⟧") {
		t.Fatalf("selection is not visible: %q", got)
	}
	e.insert("tea")
	if e.Value() != "naïve tea" || e.Selecting {
		t.Fatalf("selection was not replaced: %q", e.Value())
	}
	e.Escape()
	e.UndoEdit()
	if e.Value() != "naïve café" {
		t.Fatalf("selection replacement did not undo: %q", e.Value())
	}
	for _, deleteKey := range []rune{tea.KeyBackspace, tea.KeyDelete} {
		e = NewEditor("traditional", "αβγδ")
		e.Pos = len(e.Text)
		e.render()
		for i := 0; i < 2; i++ {
			e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft, Mod: tea.ModShift})
		}
		e.Handle(tea.KeyPressMsg{Code: deleteKey})
		if e.Value() != "αβ" {
			t.Fatalf("key %d did not delete selection: %q", deleteKey, e.Value())
		}
	}
}
func TestVimCountAndRepeat(t *testing.T) {
	e := NewEditor("vim", "one\ntwo\nthree\n")
	e.handleNormal("2")
	e.handleNormal("d")
	e.handleNormal("d")
	if e.Value() != "three\n" {
		t.Fatalf("2dd: %q", e.Value())
	}
	e.handleNormal(".")
	if e.Value() != "" {
		t.Fatalf("repeat dd: %q", e.Value())
	}
}
func TestVimLinewisePutAndOpenUndo(t *testing.T) {
	e := NewEditor("vim", "one\ntwo\n")
	e.handleNormal("y")
	e.handleNormal("y")
	e.handleNormal("p")
	if e.Value() != "one\none\ntwo\n" {
		t.Fatalf("yy/p: %q", e.Value())
	}
	e.UndoEdit()
	if e.Value() != "one\ntwo\n" {
		t.Fatalf("put undo: %q", e.Value())
	}
	e.handleNormal("o")
	e.Handle(key('x', "x"))
	e.Escape()
	e.UndoEdit()
	if e.Value() != "one\ntwo\n" {
		t.Fatalf("open-line insert was not one undo step: %q", e.Value())
	}
}
func TestVimCountedLineJumps(t *testing.T) {
	e := NewEditor("vim", "one\ntwo\nthree\n")
	e.handleNormal("2")
	e.handleNormal("G")
	if e.Pos != len([]rune("one\n")) {
		t.Fatalf("2G position: %d", e.Pos)
	}
	e.handleNormal("3")
	e.handleNormal("g")
	e.handleNormal("g")
	if e.Pos != len([]rune("one\ntwo\n")) {
		t.Fatalf("3gg position: %d", e.Pos)
	}
}
func TestReverseVisualSelectionAndChangeUndo(t *testing.T) {
	e := NewEditor("vim", "one two three")
	e.Pos = len([]rune("one tw"))
	e.handleNormal("v")
	e.handleNormal("b")
	if got := e.Area.Value(); got != "one two three" {
		t.Fatalf("Visual mode changed the display text: %q", got)
	}
	e.handleNormal("y")
	if got := e.Area.Value(); strings.Contains(got, "⟦") || strings.Contains(got, "⟧") {
		t.Fatalf("selection markers remain after yank: %q", got)
	}
	if e.Register != "two" {
		t.Fatalf("reverse selection missed start character: %q", e.Register)
	}
	e.Pos = len([]rune("one tw"))
	e.handleNormal("v")
	e.handleNormal("b")
	e.handleNormal("c")
	e.Handle(key('X', "X"))
	e.Escape()
	if e.Value() != "one X three" {
		t.Fatalf("visual change: %q", e.Value())
	}
	e.UndoEdit()
	if e.Value() != "one two three" {
		t.Fatalf("visual change undo failed: %q", e.Value())
	}
}

func TestVimVisualSelectionReversesSelectedCells(t *testing.T) {
	for _, tc := range []struct {
		name, text, mode, want string
		anchor, head, width    int
	}{
		{"backward", "one two three", "VISUAL", "two", 6, 4, 30},
		{"joined emoji", "a👩‍💻bc", "VISUAL", "👩‍💻b", 1, 4, 30},
		{"wide tab and CRLF", "a\t界é\r\nnext", "VISUAL", "界é", 1, 3, 30},
		{"wrapped linewise", "alpha beta gamma δέλτα\r\nSECOND\r\nlast", "VISUAL_LINE", "alphabetagammaδέλτα", 0, 0, 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := modelFixture(t, "vim")
			m.Config.Color = "always"
			e := NewEditor("vim", tc.text)
			m.Editor = &e
			e.SetSize(tc.width, 8)
			e.Mode, e.VisualStart, e.Pos = tc.mode, tc.anchor, tc.head
			e.render()
			m.refreshStyles()
			row, col, top := e.Area.Line(), e.Area.Column(), e.Area.ScrollYOffset()
			view := e.view()
			screen := uv.NewScreenBuffer(e.Area.Width(), e.Area.Height())
			uv.NewStyledString(view).Draw(&screen, screen.Bounds())
			var selected strings.Builder
			for y := range e.Area.Height() {
				for x := range e.Area.Width() {
					if cell := screen.CellAt(x, y); cell != nil && cell.Style.Attrs&uv.AttrReverse != 0 {
						selected.WriteString(cell.Content)
					}
				}
			}
			if got := strings.Join(strings.Fields(selected.String()), ""); got != tc.want {
				t.Fatalf("highlighted text = %q, want %q; rendered %q", got, tc.want, view)
			}
			if e.Area.Line() != row || e.Area.Column() != col || e.Area.ScrollYOffset() != top || e.Value() != tc.text || strings.ContainsAny(ansi.Strip(view), "⟦⟧") {
				t.Fatal("selection rendering changed the cursor, viewport, or buffer")
			}
		})
	}
}
func TestReverseVisualLineSelection(t *testing.T) {
	e := NewEditor("vim", "one\ntwo\nthree\n")
	e.Pos = len([]rune("one\ntwo\n"))
	e.handleNormal("V")
	e.handleNormal("k")
	e.handleNormal("y")
	if e.Register != "two\nthree\n" {
		t.Fatalf("reverse line selection: %q", e.Register)
	}
}
func TestVimChangeLineAndRepeatChange(t *testing.T) {
	e := NewEditor("vim", "first\nsecond\n")
	e.handleNormal("c")
	e.handleNormal("c")
	e.Handle(key('N', "N"))
	e.Escape()
	if e.Value() != "N\nsecond\n" {
		t.Fatalf("cc merged with next line: %q", e.Value())
	}
	e.UndoEdit()
	if e.Value() != "first\nsecond\n" {
		t.Fatalf("cc undo: %q", e.Value())
	}
	e = NewEditor("vim", "alpha beta gamma")
	e.handleNormal("c")
	e.handleNormal("w")
	e.Handle(key('o', "o"))
	e.Handle(key('n', "n"))
	e.Handle(key('e', "e"))
	e.Escape()
	if e.Value() != "one beta gamma" {
		t.Fatalf("cw: %q", e.Value())
	}
	e.Pos = len([]rune("one "))
	e.handleNormal(".")
	if e.Value() != "one one gamma" {
		t.Fatalf("dot did not repeat cw insertion: %q", e.Value())
	}
	e.UndoEdit()
	if e.Value() != "one beta gamma" {
		t.Fatalf("repeated change undo: %q", e.Value())
	}
}
func TestVimRepeatVisualEdits(t *testing.T) {
	e := NewEditor("vim", "cat dog sun")
	e.handleNormal("v")
	e.handleNormal("l")
	e.handleNormal("l")
	e.handleNormal("c")
	for _, r := range "fox" {
		e.Handle(key(r, string(r)))
	}
	e.Escape()
	e.Pos = len([]rune("fox "))
	e.handleNormal(".")
	if e.Value() != "fox fox sun" {
		t.Fatalf("visual change repeat: %q", e.Value())
	}
	e.UndoEdit()
	if e.Value() != "fox dog sun" {
		t.Fatalf("repeated visual change undo: %q", e.Value())
	}
	e = NewEditor("vim", "abc def ghi")
	e.handleNormal("v")
	e.handleNormal("l")
	e.handleNormal("d")
	e.Pos = len([]rune("c "))
	e.handleNormal(".")
	if e.Value() != "c f ghi" {
		t.Fatalf("visual delete repeat: %q", e.Value())
	}
}
func scrollTestEditorWithEnding(lines, width int, wrap bool, ending string) Editor {
	var b strings.Builder
	for i := range lines {
		if i > 0 {
			b.WriteString(ending)
		}
		fmt.Fprintf(&b, "L%02d", i)
		if wrap {
			b.WriteString(strings.Repeat(" word", i%3*8) + " ")
		}
	}
	e := NewEditor("vim", b.String())
	e.SetSize(width, 10)
	return e
}
func scrollTestEditor(lines, width int, wrap bool) Editor {
	return scrollTestEditorWithEnding(lines, width, wrap, "\n")
}
func TestEditorScrollsOneRowPastMidpoint(t *testing.T) {
	// Regression: render reset the viewport and repositioned from the end once
	// the cursor passed the middle of the note, jumping a full screen.
	e := scrollTestEditor(60, 40, false)
	for range 9 {
		e.Handle(key('j', "j"))
	}
	for row := 10; row < 60; row++ {
		before := e.Area.ScrollYOffset()
		e.Handle(key('j', "j"))
		if got := e.Area.ScrollYOffset(); got != before+1 {
			t.Fatalf("j to row %d scrolled %d -> %d", row, before, got)
		}
	}
	for row := 58; row >= 0; row-- {
		before := e.Area.ScrollYOffset()
		e.Handle(key('k', "k"))
		if want := min(before, row); e.Area.ScrollYOffset() != want {
			t.Fatalf("k to row %d scrolled %d -> %d, want %d", row, before, e.Area.ScrollYOffset(), want)
		}
	}
}
func TestEditorKeepsScrollAfterEditAndWraps(t *testing.T) {
	e := scrollTestEditor(60, 30, true)
	for range 40 {
		e.Handle(key('j', "j"))
	}
	before := e.Area.ScrollYOffset()
	e.Handle(key('x', "x"))
	if after := e.Area.ScrollYOffset(); after < before || after > before+4 {
		t.Fatalf("edit scrolled %d -> %d", before, after)
	}
	for range 40 {
		e.Handle(key('k', "k"))
		if row := e.Area.Line(); !strings.Contains(ansi.Strip(e.Area.View()), fmt.Sprintf("L%02d", row)) {
			t.Fatalf("cursor row %d is off screen", row)
		}
	}
}
func TestEditorCRLFScrollsOneRowPastMidpoint(t *testing.T) {
	e := scrollTestEditorWithEnding(60, 40, false, "\r\n")
	if got := e.Area.LineCount(); got != 60 {
		t.Fatalf("CRLF display line count = %d, want 60", got)
	}
	if strings.Contains(e.Area.Value(), "\r") {
		t.Fatalf("CRLF display leaked CR into textarea: %q", e.Area.Value())
	}
	for range 9 {
		e.Handle(key('j', "j"))
	}
	for row := 10; row < 60; row++ {
		before := e.Area.ScrollYOffset()
		e.Handle(key('j', "j"))
		if got := e.Area.ScrollYOffset(); got != before+1 {
			t.Fatalf("CRLF j to row %d scrolled %d -> %d", row, before, got)
		}
		if gotRow := e.Area.Line(); gotRow != row || !strings.Contains(ansi.Strip(e.Area.View()), fmt.Sprintf("L%02d", row)) {
			t.Fatalf("CRLF row %d (display line %d) is off screen", row, gotRow)
		}
	}
	for row := 58; row >= 0; row-- {
		before := e.Area.ScrollYOffset()
		e.Handle(key('k', "k"))
		if want := min(before, row); e.Area.ScrollYOffset() != want {
			t.Fatalf("CRLF k to row %d scrolled %d -> %d, want %d", row, before, e.Area.ScrollYOffset(), want)
		}
		if gotRow := e.Area.Line(); gotRow != row || !strings.Contains(ansi.Strip(e.Area.View()), fmt.Sprintf("L%02d", row)) {
			t.Fatalf("CRLF row %d (display line %d) is off screen moving up", row, gotRow)
		}
	}
}
func TestEditorCRLFKeepsScrollAfterEditAndWraps(t *testing.T) {
	e := scrollTestEditorWithEnding(60, 30, true, "\r\n")
	for range 40 {
		e.Handle(key('j', "j"))
	}
	before := e.Area.ScrollYOffset()
	e.Handle(key('x', "x"))
	if after := e.Area.ScrollYOffset(); after < before || after > before+4 {
		t.Fatalf("CRLF edit scrolled %d -> %d", before, after)
	}
	e.Handle(key('A', "A"))
	e.Handle(key('!', "!"))
	e.Escape()
	if !strings.Contains(e.Value(), "!\r\nL41") {
		t.Fatalf("CRLF append split line ending: %q", e.Value())
	}
	for range 40 {
		e.Handle(key('k', "k"))
		if row := e.Area.Line(); !strings.Contains(ansi.Strip(e.Area.View()), fmt.Sprintf("L%02d", row)) {
			t.Fatalf("CRLF cursor row %d is off screen", row)
		}
	}
}
func TestEditorCRLFEditsNavigationAndUndo(t *testing.T) {
	orig := "# CRLF Title\r\n\r\nBody line\r\n"
	e := NewEditor("vim", orig)
	if e.Value() != orig {
		t.Fatalf("initial value changed: %q", e.Value())
	}
	// $ lands on the final visible character, not on CR.
	e.Handle(key('$', "$"))
	if e.Text[e.Pos] != 'e' {
		t.Fatalf("$ landed on %q at %d", e.Text[e.Pos], e.Pos)
	}
	posAtEnd := e.Pos
	e.Handle(key('l', "l"))
	if e.Pos != posAtEnd {
		t.Fatalf("l stepped onto CR: %d -> %d", posAtEnd, e.Pos)
	}
	// r refuses to overwrite CR.
	e.Handle(key('2', "2"))
	e.Handle(key('r', "r"))
	e.Handle(key('Z', "Z"))
	if e.Value() != orig {
		t.Fatalf("2r at line end modified CRLF: %q", e.Value())
	}
	// A inserts before CRLF, never between CR and LF.
	e.Handle(key('A', "A"))
	e.Handle(key('!', "!"))
	e.Escape()
	if want := "# CRLF Title!\r\n\r\nBody line\r\n"; e.Value() != want {
		t.Fatalf("A! = %q, want %q", e.Value(), want)
	}
	e.UndoEdit()
	if e.Value() != orig {
		t.Fatalf("undo A! = %q, want %q", e.Value(), orig)
	}
	e.RedoEdit()
	if want := "# CRLF Title!\r\n\r\nBody line\r\n"; e.Value() != want {
		t.Fatalf("redo A! = %q, want %q", e.Value(), want)
	}
	// x at $ deletes '!' and keeps CRLF intact.
	e.Handle(key('$', "$"))
	e.Handle(key('x', "x"))
	if e.Value() != orig {
		t.Fatalf("x at $ = %q, want %q", e.Value(), orig)
	}
	// x on an empty CRLF line is a no-op and never removes CR.
	e.Handle(key('j', "j"))
	e.Handle(key('x', "x"))
	if e.Value() != orig {
		t.Fatalf("x on empty CRLF line = %q, want %q", e.Value(), orig)
	}
	// o, O, Enter, and Paste use CRLF and undo cleanly.
	e.Handle(key('j', "j"))
	e.Handle(key('o', "o"))
	e.Handle(key('X', "X"))
	e.Handle(key(tea.KeyEnter, ""))
	e.Paste("Y\nZ\rW")
	e.Escape()
	if want := "# CRLF Title\r\n\r\nBody line\r\nX\r\nY\r\nZ\r\nW\r\n"; e.Value() != want {
		t.Fatalf("o/Enter/Paste = %q, want %q", e.Value(), want)
	}
	e.UndoEdit()
	if e.Value() != orig {
		t.Fatalf("undo o/Enter/Paste = %q, want %q", e.Value(), orig)
	}
	// O opens a CRLF line above and places the cursor on the new line.
	e.Handle(key('O', "O"))
	e.Handle(key('P', "P"))
	e.Escape()
	if want := "# CRLF Title\r\n\r\nP\r\nBody line\r\n"; e.Value() != want {
		t.Fatalf("O = %q, want %q", e.Value(), want)
	}
	e.UndoEdit()
	if e.Value() != orig {
		t.Fatalf("undo O = %q, want %q", e.Value(), orig)
	}
	// Backspace at col 0 and Delete at line end remove the full CRLF pair.
	e.Handle(key('i', "i"))
	e.Handle(key(tea.KeyBackspace, ""))
	e.Escape()
	if want := "# CRLF Title\r\nBody line\r\n"; e.Value() != want {
		t.Fatalf("backspace over CRLF = %q, want %q", e.Value(), want)
	}
	e.Handle(key('g', "g"))
	e.Handle(key('g', "g"))
	e.Handle(key('A', "A"))
	e.Handle(key(tea.KeyDelete, ""))
	e.Escape()
	if want := "# CRLF TitleBody line\r\n"; e.Value() != want {
		t.Fatalf("delete over CRLF = %q, want %q", e.Value(), want)
	}
	// cc, yy/p, and visual line change preserve CRLF.
	e = NewEditor("vim", "one\r\ntwo\r\n")
	e.handleNormal("c")
	e.handleNormal("c")
	e.Handle(key('N', "N"))
	e.Escape()
	if want := "N\r\ntwo\r\n"; e.Value() != want {
		t.Fatalf("cc on CRLF = %q, want %q", e.Value(), want)
	}
	e.handleNormal("y")
	e.handleNormal("y")
	e.handleNormal("p")
	if want := "N\r\nN\r\ntwo\r\n"; e.Value() != want {
		t.Fatalf("yy/p on CRLF = %q, want %q", e.Value(), want)
	}
	e.handleNormal("V")
	e.handleNormal("c")
	e.Handle(key('M', "M"))
	e.Escape()
	if want := "N\r\nM\r\ntwo\r\n"; e.Value() != want {
		t.Fatalf("Vc on CRLF = %q, want %q", e.Value(), want)
	}
	// Visual delete on an empty CRLF line deletes the whole CRLF pair.
	e = NewEditor("vim", "\r\nnext\r\n")
	e.handleNormal("v")
	e.handleNormal("d")
	if want := "next\r\n"; e.Value() != want {
		t.Fatalf("vd on empty CRLF line = %q, want %q", e.Value(), want)
	}
}
func TestEditorTraditionalCRLF(t *testing.T) {
	orig := "first\r\nsecond\r\n"
	e := NewEditor("traditional", orig)
	e.Handle(tea.KeyPressMsg{Code: tea.KeyEnd})
	e.Handle(key('!', "!"))
	if want := "first!\r\nsecond\r\n"; e.Value() != want {
		t.Fatalf("End + ! = %q, want %q", e.Value(), want)
	}
	// Right steps atomically across CRLF to the start of line 2.
	e.Handle(tea.KeyPressMsg{Code: tea.KeyRight})
	e.Handle(key('>', ">"))
	if want := "first!\r\n>second\r\n"; e.Value() != want {
		t.Fatalf("Right across CRLF = %q, want %q", e.Value(), want)
	}
	// Left steps back to col 0, then atomically across CRLF to end of line 1.
	e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft})
	e.Handle(tea.KeyPressMsg{Code: tea.KeyLeft})
	e.Handle(key('?', "?"))
	if want := "first!?\r\n>second\r\n"; e.Value() != want {
		t.Fatalf("Left across CRLF = %q, want %q", e.Value(), want)
	}
	// Shift+Right across CRLF selects the entire pair so Delete joins cleanly.
	e.Handle(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	e.Handle(tea.KeyPressMsg{Code: tea.KeyDelete})
	if want := "first!?>second\r\n"; e.Value() != want {
		t.Fatalf("Shift+Right + Delete across CRLF = %q, want %q", e.Value(), want)
	}
	e.Handle(key(tea.KeyEnter, ""))
	if want := "first!?\r\n>second\r\n"; e.Value() != want {
		t.Fatalf("Enter in traditional CRLF = %q, want %q", e.Value(), want)
	}
	e.Escape()
	e.UndoEdit()
	if e.Value() != orig {
		t.Fatalf("traditional undo = %q, want %q", e.Value(), orig)
	}
}
func TestEditorMixedLineEndingsPreserveUntouchedBytes(t *testing.T) {
	orig := "first\r\nsecond\nthird\r\n"
	e := NewEditor("vim", orig)
	// Edit line 1 (CRLF): untouched LF line 2 and CRLF line 3 remain intact.
	e.Handle(key('A', "A"))
	e.Handle(key('1', "1"))
	e.Escape()
	if want := "first1\r\nsecond\nthird\r\n"; e.Value() != want {
		t.Fatalf("mixed line 1 edit = %q, want %q", e.Value(), want)
	}
	// Edit line 2 (LF): untouched CRLF lines 1 and 3 remain intact.
	e.Handle(key('j', "j"))
	e.Handle(key('A', "A"))
	e.Handle(key('2', "2"))
	e.Escape()
	if want := "first1\r\nsecond2\nthird\r\n"; e.Value() != want {
		t.Fatalf("mixed line 2 edit = %q, want %q", e.Value(), want)
	}
	// Splitting line 2 keeps its LF ending; pasting CRLF on line 2 normalizes to LF.
	e.Handle(key('A', "A"))
	e.Paste("\r\nmid")
	e.Escape()
	if want := "first1\r\nsecond2\nmid\nthird\r\n"; e.Value() != want {
		t.Fatalf("mixed paste on LF line = %q, want %q", e.Value(), want)
	}
	// Editing line 3 (CRLF) with Enter uses CRLF while earlier lines stay untouched.
	e.Handle(key('j', "j"))
	e.Handle(key('A', "A"))
	e.Handle(key(tea.KeyEnter, ""))
	e.Handle(key('4', "4"))
	e.Escape()
	if want := "first1\r\nsecond2\nmid\nthird\r\n4\r\n"; e.Value() != want {
		t.Fatalf("mixed Enter on CRLF line = %q, want %q", e.Value(), want)
	}
	// Pure LF note normalizes pasted CRLF/CR to LF.
	lf := NewEditor("vim", "alpha\nbeta\n")
	lf.Handle(key('A', "A"))
	lf.Paste("\r\none\rtwo")
	lf.Escape()
	if want := "alpha\none\ntwo\nbeta\n"; lf.Value() != want {
		t.Fatalf("LF paste normalization = %q, want %q", lf.Value(), want)
	}
	// A standalone bare CR does not create a phantom display line and stays untouched.
	bare := NewEditor("vim", "bare\rtext\r\nnext\r\n")
	if got := bare.Area.LineCount(); got != 3 {
		t.Fatalf("bare CR display line count = %d, want 3", got)
	}
	bare.Handle(key('j', "j"))
	bare.Handle(key('A', "A"))
	bare.Handle(key('!', "!"))
	bare.Escape()
	if want := "bare\rtext\r\nnext!\r\n"; bare.Value() != want {
		t.Fatalf("bare CR note altered untouched line = %q, want %q", bare.Value(), want)
	}
	// Dot-repeat of cc across mixed endings preserves each line's own ending.
	mixedCC := NewEditor("vim", "one\r\ntwo\nthree\r\n")
	mixedCC.handleNormal("c")
	mixedCC.handleNormal("c")
	mixedCC.Handle(key('X', "X"))
	mixedCC.Escape()
	mixedCC.Handle(key('j', "j"))
	mixedCC.handleNormal(".")
	if want := "X\r\nX\nthree\r\n"; mixedCC.Value() != want {
		t.Fatalf("cc dot-repeat on mixed endings = %q, want %q", mixedCC.Value(), want)
	}
	// Dominant line ending governs new breaks on an unterminated final line.
	majorityLF := NewEditor("vim", "a\r\nb\nc\nd")
	majorityLF.Handle(key('G', "G"))
	majorityLF.Handle(key('o', "o"))
	majorityLF.Handle(key('e', "e"))
	majorityLF.Escape()
	if want := "a\r\nb\nc\nd\ne"; majorityLF.Value() != want {
		t.Fatalf("majority-LF unterminated o = %q, want %q", majorityLF.Value(), want)
	}
	majorityCRLF := NewEditor("vim", "a\nb\r\nc\r\nd")
	majorityCRLF.Handle(key('G', "G"))
	majorityCRLF.Handle(key('o', "o"))
	majorityCRLF.Handle(key('e', "e"))
	majorityCRLF.Escape()
	if want := "a\nb\r\nc\r\nd\r\ne"; majorityCRLF.Value() != want {
		t.Fatalf("majority-CRLF unterminated o = %q, want %q", majorityCRLF.Value(), want)
	}
}
func TestEditorCRLFMissingFinalNewline(t *testing.T) {
	orig := "# Title\r\nBody line"
	e := NewEditor("vim", orig)
	e.Handle(key('G', "G"))
	e.Handle(key('$', "$"))
	if e.Text[e.Pos] != 'e' {
		t.Fatalf("G $ on unterminated CRLF landed on %q", e.Text[e.Pos])
	}
	e.Handle(key('A', "A"))
	e.Handle(key('!', "!"))
	e.Escape()
	if want := "# Title\r\nBody line!"; e.Value() != want {
		t.Fatalf("A! on missing final newline = %q, want %q", e.Value(), want)
	}
	// o on unterminated final line uses document CRLF policy without adding a trailing break.
	e.Handle(key('o', "o"))
	e.Handle(key('T', "T"))
	e.Escape()
	if want := "# Title\r\nBody line!\r\nT"; e.Value() != want {
		t.Fatalf("o on missing final newline = %q, want %q", e.Value(), want)
	}
	// dd on unterminated final line removes the preceding full CRLF without leaving bare CR.
	e.handleNormal("d")
	e.handleNormal("d")
	if want := "# Title\r\nBody line!"; e.Value() != want {
		t.Fatalf("dd on unterminated final line = %q, want %q", e.Value(), want)
	}
	// yy + 2p on unterminated final line separates copies with CRLF and keeps no trailing break.
	e.handleNormal("y")
	e.handleNormal("y")
	e.handleNormal("2")
	e.handleNormal("p")
	if want := "# Title\r\nBody line!\r\nBody line!\r\nBody line!"; e.Value() != want {
		t.Fatalf("yy/2p on unterminated final line = %q, want %q", e.Value(), want)
	}
	e.UndoEdit()
	if want := "# Title\r\nBody line!"; e.Value() != want {
		t.Fatalf("undo yy/2p = %q, want %q", e.Value(), want)
	}
	// cc on unterminated final line does not add a trailing newline.
	e.handleNormal("c")
	e.handleNormal("c")
	e.Handle(key('Z', "Z"))
	e.Escape()
	if want := "# Title\r\nZ"; e.Value() != want {
		t.Fatalf("cc on unterminated final line = %q, want %q", e.Value(), want)
	}
	// Paste on unterminated final line uses the document's CRLF policy.
	e.Handle(key('A', "A"))
	e.Paste("\nend")
	e.Escape()
	if want := "# Title\r\nZ\r\nend"; e.Value() != want {
		t.Fatalf("paste on unterminated final line = %q, want %q", e.Value(), want)
	}
}
func TestEditorVisualCommands(t *testing.T) {
	for _, tc := range []struct {
		name, flavor, text, keys, want, mode string
		pos                                  int
		register                             string
		registerLine                         bool
	}{
		{"u lowercases", "vim", "Hello World\n", "v e u", "hello World\n", "NORMAL", 0, "", false},
		{"dot repeats case change", "vim", "HELLO WORLD\n", "v e u w .", "hello world\n", "NORMAL", 6, "", false},
		{"U uppercases lines", "vim", "ab\r\ncd\r\n", "V U", "AB\r\ncd\r\n", "NORMAL", 0, "", false},
		{"tilde toggles", "vim", "aBc\n", "v $ ~", "AbC\n", "NORMAL", 0, "", false},
		{"x deletes selection", "vim", "abcd\n", "l v l x", "ad\n", "NORMAL", 1, "bc", false},
		{"D deletes lines", "vim", "one\ntwo\nthree\n", "j v D", "one\nthree\n", "NORMAL", 4, "two\n", true},
		{"Y yanks lines", "vim", "one\r\ntwo\r\n", "l v Y", "one\r\ntwo\r\n", "NORMAL", 1, "one\r\n", true},
		{"C changes lines", "vim", "one\r\ntwo\r\n", "v C", "\r\ntwo\r\n", "INSERT", 0, "one\r\n", true},
		{"o swaps ends", "vim", "abcdef\n", "l v l l o d", "aef\n", "NORMAL", 1, "bcd", false},
		{"p replaces and keeps replaced text", "vim", "foo bar\n", "v e y w v e p", "foo foo\n", "NORMAL", 6, "bar", false},
		{"P keeps register", "vim", "foo bar\n", "v e y w v e P", "foo foo\n", "NORMAL", 6, "foo", false},
		{"linewise register over characters", "vim", "abc\r\nX\r\n", "j y y k l v p", "a\r\nX\r\nc\r\nX\r\n", "NORMAL", 3, "b", false},
		{"characters over lines", "vim", "one\ntwo\n", "v e y j V p", "one\none\n", "NORMAL", 4, "two\n", true},
		{"lines over unterminated last line", "vim", "one\ntwo", "y y j V p", "one\none", "NORMAL", 4, "two", true},
		{"r replaces all but line breaks", "vim", "ab\r\ncd\r\n", "V j r x", "xx\r\nxx\r\n", "NORMAL", 0, "", false},
		{"v toggles off", "vim", "abc\n", "v v", "abc\n", "NORMAL", 0, "", false},
		{"v switches to line mode", "vim", "abc\n", "v V", "abc\n", "VISUAL_LINE", 0, "", false},
		{"ignored keys keep selection", "vim", "abc\n", "v i A . ctrl+r a Z", "abc\n", "VISUAL", 0, "", false},
		{"traditional leaves to command mode", "traditional", "abc\n", "esc v l esc", "abc\n", "COMMAND", 1, "", false},
		{"traditional x", "traditional", "abc\n", "esc v l x", "c\n", "COMMAND", 0, "ab", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor(tc.flavor, tc.text)
			for _, k := range strings.Fields(tc.keys) {
				e.Handle(namedKey(k))
			}
			if e.Value() != tc.want || e.Mode != tc.mode || e.Pos != tc.pos {
				t.Fatalf("got %q mode %s pos %d, want %q mode %s pos %d", e.Value(), e.Mode, e.Pos, tc.want, tc.mode, tc.pos)
			}
			if tc.register != "" && (e.Register != tc.register || e.RegisterLine != tc.registerLine) {
				t.Fatalf("register %q linewise %t, want %q linewise %t", e.Register, e.RegisterLine, tc.register, tc.registerLine)
			}
			if tc.want != tc.text {
				// An insert records its undo step on Esc; dot-repeat adds a step.
				e.Escape()
				e.UndoEdit()
				if strings.Contains(tc.keys, ".") {
					e.UndoEdit()
				}
				if e.Value() != tc.text {
					t.Fatalf("undo restored %q, want %q", e.Value(), tc.text)
				}
			}
		})
	}
}

func TestLinewiseEditsPreserveUnterminatedEOF(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		for _, tc := range []struct{ keys, want string }{
			{"y y G 2 p", "one|two|last|one|one"},
			{"G V d", "one|two"},
			{"G y y A enter esc g g j j p", "one|two|last|last|"},
			{"j V d .", "one"},
		} {
			orig := "one" + nl + "two" + nl + "last"
			e := NewEditor("vim", orig)
			pressKeys(&e, tc.keys)
			if got, want := e.Value(), strings.ReplaceAll(tc.want, "|", nl); got != want {
				t.Errorf("%q %s: got %q, want %q", nl, tc.keys, got, want)
			}
		}
	}
}

func TestScrollKeepsWrappedRowAfterEdit(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		e := NewEditor("vim", strings.Repeat("abcdef ", 100)+nl+"last")
		e.SetSize(24, 5)
		pressKeys(&e, "1 5 0 |")
		before := e.Area.ScrollYOffset()
		pressKeys(&e, "x")
		if got := e.Area.ScrollYOffset(); before == 0 || got != before {
			t.Errorf("edit within wrapped line scrolled %d -> %d", before, got)
		}
	}
}

func TestScrollAcrossDisplayWindow(t *testing.T) {
	e := NewEditor("vim", strings.Repeat("row\r\n", 1100))
	e.SetSize(24, 5)
	e.jumpLine(256)
	top := e.displayFirst + e.Area.ScrollYOffset()
	e.Handle(namedKey("j"))
	if got := e.displayFirst + e.Area.ScrollYOffset(); got != top+1 {
		t.Fatalf("forward window transition: top %d -> %d", top, got)
	}
	e.Handle(namedKey("k"))
	if got := e.displayFirst + e.Area.ScrollYOffset(); got != top+1 {
		t.Fatalf("backward window transition: got top %d, want %d", got, top+1)
	}
}

func TestScrollBeyondTextareaLineLimit(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n"} {
		orig := strings.Repeat("row"+nl, 10001) + "last"
		e := NewEditor("vim", orig)
		pressKeys(&e, "G A ! esc")
		if e.Value() != orig+"!" || !strings.Contains(ansi.Strip(e.Area.View()), "last!") {
			t.Fatalf("last line: correct buffer %t, row %d, offset %d, viewport %q", e.Value() == orig+"!", e.Area.Line(), e.Area.ScrollYOffset(), ansi.Strip(e.Area.View()))
		}
		pressKeys(&e, "u g g")
		if e.Pos != 0 || e.Value() != orig || !strings.Contains(e.Area.View(), "row") {
			t.Fatal("undo or jump to first line failed")
		}
	}
}
