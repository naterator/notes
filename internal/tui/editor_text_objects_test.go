//go:build !plan9

package tui

import "testing"

func TestEditorVimCountedTextObjects(t *testing.T) {
	for _, tc := range []struct {
		name, text, keys, want, register string
		pos                              int
	}{
		{"2diw", "one two three four", "w 2 d i w", "one three four", "two ", 0},
		{"2ciw", "one two three four", "w 2 c i w X esc", "one Xthree four", "two ", 0},
		{"daw", "one two three", "w d a w", "one three", "two ", 0},
		{"2daw", "one two three four", "w 2 d a w", "one four", "two three ", 0},
		{"diW", "foo-bar baz", "d i W", " baz", "foo-bar", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			if tc.pos != 0 {
				e.Pos = tc.pos
				e.render()
			}
			pressKeys(&e, tc.keys)
			if e.Value() != tc.want || e.Register != tc.register {
				t.Fatalf("got value %q register %q, want value %q register %q", e.Value(), e.Register, tc.want, tc.register)
			}
		})
	}
}

func TestEditorVimTextObjectFamilies(t *testing.T) {
	for _, tc := range []struct {
		name, text, keys, want, register string
	}{
		{"inner sentence", "First sentence. Second? Third! tail", "d i s", " Second? Third! tail", "First sentence."},
		{"around sentence", "First sentence. Second? Third! tail", "d a s", "Second? Third! tail", "First sentence. "},
		{"inner paragraph", "one\ntwo\n\nthree\n", "d i p", "\nthree\n", "one\ntwo\n"},
		{"around paragraph", "one\ntwo\n\nthree\n", "d a p", "three\n", "one\ntwo\n\n"},
		{"inner quotes", `say "hello world" now`, "w d i \"", `say "" now`, "hello world"},
		{"around quotes", `say "hello world" now`, "w d a \"", "say  now", `"hello world"`},
		{"inner nested brackets", "a (b (c) d) e", "4 w d i (", "a (b () d) e", "c"},
		{"around brackets", "a [b] c", "w d a [", "a  c", "[b]"},
		{"unbalanced bracket is a no-op", "a (b c", "w d i (", "a (b c", ""},
		{"tab around word", "\tfoo\tbar", "w d a w", "\tbar", "foo\t"},
		{"wide CRLF bracket", "a (界)\r\nnext", "w d i (", "a ()\r\nnext", "界"},
		{"last word around object", "first last", "w d a w", "first", " last"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			pressKeys(&e, tc.keys)
			if e.Value() != tc.want || e.Register != tc.register {
				t.Fatalf("got value %q register %q, want value %q register %q", e.Value(), e.Register, tc.want, tc.register)
			}
		})
	}
}

func TestEditorVimTextObjectVisualForms(t *testing.T) {
	for _, tc := range []struct {
		name, text, keys, want, register string
	}{
		{"word", "one two three", "w v i w y", "one two three", "two"},
		{"around bracket delete", "a (b) c", "w v a ( d", "a  c", "(b)"},
		{"paragraph", "one\ntwo\n\nthree\n", "v i p y", "one\ntwo\n\nthree\n", "one\ntwo\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			pressKeys(&e, tc.keys)
			if e.Value() != tc.want || e.Register != tc.register || e.inVisual() {
				t.Fatalf("got value %q register %q mode %s, want value %q register %q normal", e.Value(), e.Register, e.Mode, tc.want, tc.register)
			}
		})
	}
}

func TestEditorVimMatchingBracketsAndWordMotions(t *testing.T) {
	for _, tc := range []struct {
		name, text, keys, want string
		pos                    int
	}{
		{"percent forward", "a (b) c", "%", "a (b) c", 2},
		{"percent backward", "a (b) c", "%", "a (b) c", 4},
		{"delete through percent", "a (b) c", "d %", "a  c", 2},
		{"delete backward percent", "a (b) c", "d %", "a  c", 4},
		{"delete percent CRLF", "a (b)\r\nx", "d %", "a \r\nx", 2},
		{"ge", "one foo-bar baz", "g e", "one foo-bar baz", 12},
		{"gE", "one foo-bar baz", "g E", "one foo-bar baz", 12},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			e.Pos = tc.pos
			e.render()
			pressKeys(&e, tc.keys)
			if e.Value() != tc.want {
				t.Fatalf("value = %q, want %q (pos=%d register=%q)", e.Value(), tc.want, e.Pos, e.Register)
			}
			if tc.name == "delete through percent" || tc.name == "delete backward percent" {
				if e.Register != "(b)" {
					t.Fatalf("percent register = %q, want %q", e.Register, "(b)")
				}
			} else if tc.name == "percent forward" && e.Pos != 4 {
				t.Fatalf("percent forward landed at %d, want 4", e.Pos)
			} else if tc.name == "percent backward" && e.Pos != 2 {
				t.Fatalf("percent backward landed at %d, want 2", e.Pos)
			}
		})
	}
}

func TestEditorVimCaseOperators(t *testing.T) {
	for _, tc := range []struct {
		name, text, keys, want string
	}{
		{"guw", "HELLO World", "g u w", "hello World"},
		{"gUw", "hello world", "g U w", "HELLO world"},
		{"g~w", "Hello world", "g ~ w", "hELLO world"},
		{"guu", "Hello WORLD\nnext", "g u u", "hello world\nnext"},
		{"gUU", "hello WORLD\nnext", "g U U", "HELLO WORLD\nnext"},
		{"g~~", "Hello WORLD\nnext", "g ~ ~", "hELLO world\nnext"},
		{"visual gu", "HELLO WORLD", "v e g u", "hello WORLD"},
		{"guiw", "HELLO WORLD", "g u i w", "hello WORLD"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			pressKeys(&e, tc.keys)
			if e.Value() != tc.want || e.Mode != "NORMAL" {
				t.Fatalf("got value %q mode %s, want value %q NORMAL", e.Value(), e.Mode, tc.want)
			}
			e.UndoEdit()
			if e.Value() != tc.text {
				t.Fatalf("case edit was not one undo step: %q, want %q", e.Value(), tc.text)
			}
		})
	}
}

func TestEditorVimGeCrossesLines(t *testing.T) {
	for _, tc := range []struct {
		name, text, keys string
		start, want      int
	}{
		{"previous line", "one two\nthree four", "g e", len([]rune("one two\n")), 6},
		{"blank line", "one two\n\nthree four", "g e", len([]rune("one two\n\n")), 8},
		{"CRLF previous line", "one two\r\nthree four", "g E", len([]rune("one two\r\n")), 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			e.Pos = tc.start
			e.render()
			pressKeys(&e, tc.keys)
			if e.Pos != tc.want {
				t.Fatalf("ge from %d landed at %d, want %d", tc.start, e.Pos, tc.want)
			}
		})
	}
}
