//go:build !plan9

package tui

import "testing"

func TestFindEditorNumberAtOrAfterCursor(t *testing.T) {
	for _, test := range []struct {
		name       string
		text       string
		pos        int
		start, end int
		base       int
		signed     bool
		prefix     string
	}{
		{name: "number after punctuation", text: "item 009", pos: 0, start: 5, end: 8, base: editorDecimalBase, signed: true},
		{name: "cursor in decimal", text: "item -009", pos: 7, start: 5, end: 9, base: editorDecimalBase, signed: true},
		{name: "hex prefix", text: "0x0f", pos: 1, start: 0, end: 4, base: editorHexBase, prefix: "0x"},
		{name: "binary prefix", text: "bits 0b0011", pos: 6, start: 5, end: 11, base: editorBinaryBase, prefix: "0b"},
		{name: "unsigned sign stays outside", text: "-0x0f", pos: 0, start: 1, end: 5, base: editorHexBase, prefix: "0x"},
		{name: "crlf line boundary", text: "one 1\r\ntwo 2", pos: 7, start: 11, end: 12, base: editorDecimalBase, signed: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			number, ok := findEditorNumber([]rune(test.text), test.pos)
			if !ok {
				t.Fatal("number not found")
			}
			if number.start != test.start || number.end != test.end || number.base != test.base || number.signed != test.signed || number.prefix != test.prefix {
				t.Fatalf("number = %#v, want [%d,%d] base %d signed=%t prefix=%q", number, test.start, test.end, test.base, test.signed, test.prefix)
			}
		})
	}
}

func TestFormatEditorNumberPreservesBasesSignsAndWidths(t *testing.T) {
	for _, test := range []struct {
		name, text, want string
		delta            int
	}{
		{name: "decimal padded", text: "009", delta: 1, want: "010"},
		{name: "decimal negative", text: "-9", delta: 1, want: "-8"},
		{name: "decimal positive sign", text: "+9", delta: 1, want: "+10"},
		{name: "hex lower", text: "0x0f", delta: 1, want: "0x10"},
		{name: "hex upper", text: "0x0A", delta: 1, want: "0x0B"},
		{name: "binary padded", text: "0b0011", delta: 1, want: "0b0100"},
		{name: "binary underflow wraps", text: "0b00", delta: -1, want: "0b1111111111111111111111111111111111111111111111111111111111111111"},
	} {
		t.Run(test.name, func(t *testing.T) {
			runes := []rune(test.text)
			number, ok := findEditorNumber(runes, 0)
			if !ok {
				t.Fatal("number not found")
			}
			got, ok := formatEditorNumber(runes, number, test.delta)
			if !ok || got != test.want {
				t.Fatalf("formatted = %q/%t, want %q", got, ok, test.want)
			}
		})
	}
}

func TestEditorChangeNumberKeepsCRLFAndCursorOnLastDigit(t *testing.T) {
	e := NewEditor("vim", "item 009\r\nnext 0x0f\r\n")
	e.Pos = 0
	if !e.changeNumber(1) {
		t.Fatal("decimal number did not change")
	}
	if got := e.Value(); got != "item 010\r\nnext 0x0f\r\n" {
		t.Fatalf("value = %q", got)
	}
	if e.Pos != len([]rune("item 01")) {
		t.Fatalf("cursor = %d, want last decimal digit", e.Pos)
	}

	e.Pos = len([]rune("item 010\r\nnext "))
	if !e.changeNumber(1) || e.Value() != "item 010\r\nnext 0x10\r\n" {
		t.Fatalf("hex change value = %q", e.Value())
	}
	if e.Pos != len([]rune("item 010\r\nnext 0x1")) {
		t.Fatalf("hex cursor = %d, want last digit", e.Pos)
	}
}

func TestEditorJoinLinesNoSpacePreservesFollowingIndent(t *testing.T) {
	for _, test := range []struct {
		name, text, want string
		count            int
	}{
		{name: "plain", text: "one\ntwo\n", want: "onetwo\n", count: 1},
		{name: "indent", text: "one\r\n  two\r\n", want: "one  two\r\n", count: 1},
		{name: "blank", text: "one\n\ntwo\n", want: "one\ntwo\n", count: 1},
		{name: "count", text: "one\ntwo\nthree\n", want: "onetwo\nthree\n", count: 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := NewEditor("vim", test.text)
			if !e.joinLinesNoSpace(test.count) {
				t.Fatal("join did not change text")
			}
			if got := e.Value(); got != test.want {
				t.Fatalf("value = %q, want %q", got, test.want)
			}
		})
	}
}

func TestEditorNumberAndJoinUndoAsOneSnapshot(t *testing.T) {
	for _, test := range []struct {
		name, text, want string
		action           func(*Editor) bool
	}{
		{name: "number", text: "item 1", want: "item 2", action: func(e *Editor) bool { return e.changeNumber(1) }},
		{name: "gJ", text: "one\ntwo", want: "onetwo", action: func(e *Editor) bool { return e.joinLinesNoSpace(1) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := NewEditor("vim", test.text)
			before := e.snapshot()
			if !test.action(&e) {
				t.Fatal("action did not change text")
			}
			e.pushUndo(before)
			if e.Value() != test.want {
				t.Fatalf("value = %q, want %q", e.Value(), test.want)
			}
			e.UndoEdit()
			if e.Value() != test.text {
				t.Fatalf("undo = %q, want %q", e.Value(), test.text)
			}
		})
	}
}
