//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// pressKeys presses "d t (" into key presses, using namedKey for each field.
func pressKeys(e *Editor, keys string) {
	for _, k := range strings.Fields(keys) {
		e.Handle(namedKey(k))
	}
}

func TestEditorVimKeys(t *testing.T) {
	const anyPos = -1
	for _, tc := range []struct {
		name, text, keys, want string
		pos                    int
		mode                   string
	}{
		// f, F, t, T and their repeats.
		{"f", "a,b,c\n", "f ,", "a,b,c\n", 1, ""},
		{"count f", "a,b,c\n", "2 f ,", "a,b,c\n", 3, ""},
		{"; repeats", "a,b,c\n", "f , ;", "a,b,c\n", 3, ""},
		{", reverses", "a,b,c\n", "f , ; ,", "a,b,c\n", 1, ""},
		{"t stops before", "ab,c\n", "t ,", "ab,c\n", 1, ""},
		{"; after t skips adjacent", "a,b,c\n", "t , ;", "a,b,c\n", 2, ""},
		{"F", "a,b,c\n", "$ F ,", "a,b,c\n", 3, ""},
		{"T", "a,b,c\n", "$ T ,", "a,b,c\n", 4, ""},
		{"missing char stays", "abc\n", "f z", "abc\n", 0, ""},
		{"f space", "ab cd\n", "f space", "ab cd\n", 2, ""},
		{"f digit is a character", "a1b1\n", "f 1", "a1b1\n", 1, ""},
		{"f stays on line", "ab\r\nc,\r\n", "f ,", "ab\r\nc,\r\n", 0, ""},
		{"dt", "foo(bar)\n", "d t (", "(bar)\n", 0, ""},
		{"df", "a, b, c\n", "d f ,", " b, c\n", 0, ""},
		{"d count f", "a,b,c,d\n", "d 2 f ,", "c,d\n", 0, ""},
		{"dF", "abc,def\n", "$ d F ,", "abcf\n", 3, ""},
		{"dT", "abc,def\n", "$ d T ,", "abc,f\n", 4, ""},
		{"d;", "a,b,c,d\n", "f , d ;", "ac,d\n", 1, ""},
		{"dot repeats df", "a,b,c,d\n", "d f , .", "c,d\n", 0, ""},
		{"cf", "a, b\n", "c f , X esc", "X b\n", 0, ""},
		{"df missing is a no-op", "abc\n", "d f z x", "bc\n", 0, ""},
		// WORD motions.
		{"w stops at punctuation", "foo-bar baz\n", "w", "foo-bar baz\n", 3, ""},
		{"W", "foo-bar baz\n", "W", "foo-bar baz\n", 8, ""},
		{"E", "foo-bar baz\n", "E", "foo-bar baz\n", 6, ""},
		{"B", "foo-bar baz\n", "$ B B", "foo-bar baz\n", 0, ""},
		{"dW", "foo-bar baz\n", "d W", "baz\n", 0, ""},
		// Paragraphs.
		{"}", "a\nb\n\nc\nd\n", "}", "a\nb\n\nc\nd\n", 4, ""},
		{"} at last paragraph", "a\nb\n\nc\nd\n", "} }", "a\nb\n\nc\nd\n", 7, ""},
		{"{", "a\nb\n\nc\nd\n", "G {", "a\nb\n\nc\nd\n", 4, ""},
		{"{ to start", "a\nb\n\nc\nd\n", "G { {", "a\nb\n\nc\nd\n", 0, ""},
		{"} CRLF", "a\r\nb\r\n\r\nc\r\n", "}", "a\r\nb\r\n\r\nc\r\n", 6, ""},
		{"d}", "a\nb\n\nc\n", "d }", "\nc\n", 0, ""},
		// Line motions.
		{"+", "a\n  b\nc\n", "+", "a\n  b\nc\n", 4, ""},
		{"enter", "a\n  b\nc\n", "enter", "a\n  b\nc\n", 4, ""},
		{"-", "a\n  b\nc\n", "j j -", "a\n  b\nc\n", 4, ""},
		{"count _", "a\n  b\nc\n", "2 _", "a\n  b\nc\n", 4, ""},
		{"d+", "a\nb\nc\n", "d +", "c\n", 0, ""},
		{"d-", "a\nb\nc\n", "j d -", "c\n", 0, ""},
		{"|", "abcdef\n", "4 |", "abcdef\n", 3, ""},
		{"| past end", "abcdef\n", "1 0 |", "abcdef\n", 5, ""},
		{"d|", "abcdef\n", "$ d 2 |", "af\n", 1, ""},
		// gg after an operator.
		{"dgg", "a\nb\nc\nd\n", "j j d g g", "d\n", 0, ""},
		{"d count gg", "a\nb\nc\nd\n", "j d 4 g g", "a\n", 0, ""},
		{"cgg", "a\nb\nc\n", "j c g g X esc", "X\nc\n", 0, ""},
		{"ygg", "a\nb\nc\n", "j y g g G P", "a\nb\na\nb\nc\n", anyPos, ""},
		// Small edits.
		{"X", "abc\n", "$ X", "ac\n", 1, ""},
		{"X at line start", "abc\n", "X", "abc\n", 0, ""},
		{"count X", "abc\n", "$ 5 X", "c\n", 0, ""},
		{"s", "abc\n", "s X esc", "Xbc\n", 0, ""},
		{"count s", "abc\n", "2 s X esc", "Xc\n", 0, ""},
		{"S", "abc\ndef\n", "S X esc", "X\ndef\n", 0, ""},
		{"~", "abC\n", "~ ~ ~", "ABc\n", 2, ""},
		{"count ~", "abC\n", "3 ~", "ABc\n", 2, ""},
		{"~ repeat", "abc\n", "~ .", "ABc\n", 2, ""},
		// J.
		{"J", "a\n  b\nc\n", "J", "a b\nc\n", 1, ""},
		{"count J", "a\n  b\nc\n", "3 J", "a b c\n", 3, ""},
		{"J after trailing space", "a \nb\n", "J", "a b\n", 2, ""},
		{"J before )", "f(\n)\n", "J", "f()\n", 2, ""},
		{"J empty line", "a\n\nb\n", "J", "a\nb\n", 0, ""},
		{"J last line", "a\n", "J", "a\n", 0, ""},
		{"J CRLF", "a\r\nb\r\n", "J", "a b\r\n", 1, ""},
		{"J repeat", "a\nb\nc\n", "J .", "a b c\n", 3, ""},
		// Indent.
		{">>", "a\n- b\n", "> >", "  a\n- b\n", 2, ""},
		{"count >>", "a\nb\nc\n", "2 > >", "  a\n  b\nc\n", 2, ""},
		{">j CRLF", "a\r\nb\r\n", "> j", "  a\r\n  b\r\n", 2, ""},
		{"> skips empty lines", "a\n\nb\n", "> G", "  a\n\n  b\n", 2, ""},
		{">} stops before blank", "a\nb\n\nc\n", "> }", "  a\n  b\n\nc\n", 2, ""},
		{"<<", "    a\n", "< <", "  a\n", 2, ""},
		{"<< tab", "\ta\n", "< <", "a\n", 0, ""},
		{"<< partial", " a\n", "< <", "a\n", 0, ""},
		{">> repeat", "a\n", "> > .", "    a\n", 4, ""},
		{">gg", "a\nb\n", "j > g g", "  a\n  b\n", 2, ""},
		// Visual J, >, < and gv.
		{"V J", "a\nb\nc\n", "V j j J", "a b c\n", 3, "NORMAL"},
		{"v J joins two", "a\nb\nc\n", "v J", "a b\nc\n", 1, "NORMAL"},
		{"V >", "a\nb\nc\n", "V j >", "  a\n  b\nc\n", 2, "NORMAL"},
		{"V count >", "a\nb\n", "V 2 >", "    a\nb\n", 4, "NORMAL"},
		{"V > repeat", "a\nb\nc\n", "V j > .", "    a\n    b\nc\n", 4, "NORMAL"},
		{"V <", "  a\n  b\n", "V j <", "a\nb\n", 0, "NORMAL"},
		{"gv", "abc def\n", "v e esc w g v d", " def\n", 0, "NORMAL"},
		{"gv after >", "a\nb\n", "V j > g v >", "    a\n    b\n", 4, "NORMAL"},
		{"gv restores mode", "abc\n", "V esc g v", "abc\n", 0, "VISUAL_LINE"},
		// Insert-mode Ctrl+W and Ctrl+U.
		{"ctrl+w", "foo bar\n", "A ctrl+w esc", "foo \n", 3, ""},
		{"ctrl+w twice", "foo bar\n", "A ctrl+w ctrl+w esc", "\n", 0, ""},
		{"ctrl+w punctuation", "a.b\n", "A ctrl+w esc", "a.\n", 1, ""},
		{"ctrl+w joins lines", "a\nb\n", "j I ctrl+w esc", "ab\n", 0, ""},
		{"ctrl+u keeps indent", "  foo bar\n", "A ctrl+u esc", "  \n", 1, ""},
		{"ctrl+u then indent", "  foo bar\n", "A ctrl+u ctrl+u esc", "\n", 0, ""},
		{"ctrl+u CRLF join", "a\r\nb\r\n", "j I ctrl+u esc", "ab\r\n", 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			pressKeys(&e, tc.keys)
			mode := tc.mode
			if mode == "" {
				mode = "NORMAL"
			}
			if e.Value() != tc.want || e.Mode != mode || tc.pos != anyPos && e.Pos != tc.pos {
				t.Fatalf("got %q mode %s pos %d, want %q mode %s pos %d", e.Value(), e.Mode, e.Pos, tc.want, mode, tc.pos)
			}
			if e.Prefix != "" || e.AwaitingChar() {
				t.Fatalf("left a pending prefix %q", e.Prefix)
			}
		})
	}
}

func TestEditorVimKeysUndoInOneStep(t *testing.T) {
	for _, keys := range []string{"d f ,", "J", "3 J", "> >", "V j >", "~", "$ X", "d }", "j d g g"} {
		e := NewEditor("vim", "a,b\nc d\n\ne\n")
		pressKeys(&e, keys)
		if e.Value() == "a,b\nc d\n\ne\n" {
			t.Fatalf("%s: no change", keys)
		}
		e.UndoEdit()
		if e.Value() != "a,b\nc d\n\ne\n" {
			t.Fatalf("%s: undo restored %q", keys, e.Value())
		}
	}
}

func TestEditorAwaitingChar(t *testing.T) {
	for _, keys := range []string{"r", "f", "F", "t", "T", "d f", "c t", "2 y F", "> T"} {
		e := NewEditor("vim", "abc\n")
		pressKeys(&e, keys)
		if !e.AwaitingChar() {
			t.Fatalf("%s: not awaiting a character (prefix %q)", keys, e.Prefix)
		}
	}
	for _, keys := range []string{"d", "g", "d g", ">"} {
		e := NewEditor("vim", "abc\n")
		pressKeys(&e, keys)
		if e.AwaitingChar() {
			t.Fatalf("%s: awaiting a character (prefix %q)", keys, e.Prefix)
		}
	}
}

func TestEditorSearchWord(t *testing.T) {
	for _, tc := range []struct {
		text  string
		pos   int
		word  string
		start int
	}{
		{"alpha beta\n", 2, "alpha", 0},
		{"alpha beta\n", 5, "beta", 6},
		{"  (x_y) z\n", 0, "x_y", 3},
		{"a -- b\n", 1, "b", 5},
		{"-- \n", 0, "--", 0},
		{"   \n", 0, "", 0},
	} {
		e := NewEditor("vim", tc.text)
		e.Pos = tc.pos
		if word, start := e.SearchWord(); word != tc.word || start != tc.start {
			t.Errorf("%q at %d: got %q at %d, want %q at %d", tc.text, tc.pos, word, start, tc.word, tc.start)
		}
	}
}

func TestTUIStarHashAndGotoLine(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	m.Editor.replaceText("alpha beta alphabet alpha\n", 0)
	press(m, '*', "*", 0)
	if m.Editor.Pos != 20 || !m.NoteSearchWord || m.NoteSearch != "alpha" {
		t.Fatalf("* landed at %d (search %q whole %t), want 20", m.Editor.Pos, m.NoteSearch, m.NoteSearchWord)
	}
	press(m, 'n', "n", 0)
	if m.Editor.Pos != 0 {
		t.Fatalf("n after * landed at %d, want 0 (skipping alphabet)", m.Editor.Pos)
	}
	m.Editor.Pos = 2
	press(m, '#', "#", 0)
	if m.Editor.Pos != 20 {
		t.Fatalf("# from inside the first word landed at %d, want 20", m.Editor.Pos)
	}
	// / searches substrings again.
	press(m, '/', "/", 0)
	for _, r := range "alpha" {
		press(m, r, string(r), 0)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.NoteSearchWord || m.Editor.Pos != 0 {
		t.Fatalf("/ after * kept whole-word search or landed at %d", m.Editor.Pos)
	}
	press(m, 'n', "n", 0)
	if m.Editor.Pos != 11 {
		t.Fatalf("n after / landed at %d, want 11 (inside alphabet)", m.Editor.Pos)
	}

	m.Editor.replaceText("one\ntwo\n  three\nfour\n", 0)
	for _, tc := range []struct {
		command string
		pos     int
	}{{"3", 10}, {"$", 16}, {"0", 0}, {"99", 16}} {
		press(m, ':', ":", 0)
		for _, r := range tc.command {
			press(m, r, string(r), 0)
		}
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "" || m.Focus != "editor" || m.Editor.Pos != tc.pos {
			t.Fatalf(":%s: overlay %q focus %s pos %d, want pos %d", tc.command, m.Overlay, m.Focus, m.Editor.Pos, tc.pos)
		}
	}
}

func TestTUIFindCharacterPassesCommandKeys(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	m.Editor.replaceText("a/b?c:d*e\n", 0)
	for _, tc := range []struct {
		find rune
		pos  int
	}{{'/', 1}, {'?', 3}, {':', 5}, {'*', 7}} {
		m.Editor.Pos = 0
		press(m, 'f', "f", 0)
		press(m, tc.find, string(tc.find), 0)
		if m.Overlay != "" || m.Editor.Pos != tc.pos {
			t.Fatalf("f%c: overlay %q pos %d, want pos %d", tc.find, m.Overlay, m.Editor.Pos, tc.pos)
		}
	}
	m.Editor.Pos = 0
	press(m, 'd', "d", 0)
	press(m, 't', "t", 0)
	press(m, ':', ":", 0)
	if m.Overlay != "" || m.Editor.Value() != ":d*e\n" || !m.Dirty {
		t.Fatalf("dt: overlay %q value %q dirty %t", m.Overlay, m.Editor.Value(), m.Dirty)
	}
}
