//go:build !plan9

package tui

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTextProjectionConcealedAndSyntheticRanges(t *testing.T) {
	const raw = "**bold** tail [site](https://x.example)"
	pos := func(byteOffset int) sourcePosition {
		return sourcePosition{byteOffset, utf8.RuneCountInString(raw[:byteOffset])}
	}
	piece := func(source string, text string, synthetic bool, offset int) projectionPiece {
		at := offset + strings.Index(raw[offset:], source)
		return projectionPiece{text: text, source: sourceRange{pos(at), pos(at + len(source))}, synthetic: synthetic}
	}
	destination := strings.Index(raw, "](https")
	p := projectText([]projectionPiece{
		piece("**", "", true, 0),
		piece("bold", "bold", false, 2),
		piece("**", "", true, 6),
		piece(" tail ", " tail ", false, 8),
		piece("[", "", true, 8),
		piece("site", "site", false, 8),
		piece("](https://x.example)", " ↗ x.example", true, destination),
	})
	const expected = "bold tail site ↗ x.example"
	if p.text != expected {
		t.Fatalf("projected text = %q, want %q", p.text, expected)
	}
	if got := p.sourceAt(5); got != pos(strings.Index(raw, "tail")) {
		t.Fatalf("tail maps to %v, want source offset %d", got, strings.Index(raw, "tail"))
	}
	if got := p.sourceAt(18); got != pos(destination) || p.columnAt(destination+5) != 14 {
		t.Fatalf("host hint maps to %v and source maps to column %d", got, p.columnAt(destination+5))
	}
	wrapped := p.wrap(12)
	if len(wrapped) < 2 {
		t.Fatalf("expected host hint to wrap, rows = %v", wrapped)
	}
	for _, row := range wrapped {
		if at := strings.Index(row.text, "x.example"); at >= 0 && row.sourceAt(0).byteOffset != destination {
			t.Fatalf("wrapped host maps to %v, want source offset %d", row.sourceAt(0), destination)
		}
	}
}

func TestTextProjectionWideTabAndCRLFAreAtomic(t *testing.T) {
	const raw = "界\te\u0301\r\n"
	p := projectText([]projectionPiece{{text: raw, source: sourceRange{sourcePosition{}, sourcePosition{len(raw), utf8.RuneCountInString(raw)}}}})
	if p.text != "界  e\u0301" || p.width != 5 {
		t.Fatalf("projected text = %q (%d cells)", p.text, p.width)
	}
	if p.sourceAt(1) != (sourcePosition{0, 0}) || p.sourceAt(3) != (sourcePosition{3, 1}) || p.columnAt(1) != 2 || p.columnAt(2) != 4 {
		t.Fatal("wide character or tab changed its source or cell range")
	}
	if last := p.cells[len(p.cells)-1]; last.start != last.end || last.source.start.runeOffset != 4 || last.source.end.runeOffset != 6 || p.columnAt(5) != 5 {
		t.Fatalf("CRLF mapping = %+v", last)
	}
}

func TestCompiledMarkdownProjectionUsesGoldmarkOffsets(t *testing.T) {
	const raw = "界\r\n**bold** tail [link](https://example.org)\r\n"
	rows := compileMarkdown([]byte(raw))
	const lineStart = len("界\r\n")
	line, _, _ := strings.Cut(raw[lineStart:], "\r\n")
	p := projectCompiledLine(rows.lines[1], line, sourcePosition{lineStart, 3}, lineStart)
	if p.text != "bold tail link ↗ example.org" {
		t.Fatalf("compiled projection = %q", p.text)
	}
	if got := p.sourceAt(5); got.byteOffset != strings.Index(raw, "tail") || got.runeOffset != 12 {
		t.Fatalf("tail mapped to %+v", got)
	}
	if got := p.columnAt(3 + strings.Index(line, "https://")); got != len("bold tail link") {
		t.Fatalf("hidden destination mapped to column %d, want %d", got, len("bold tail link"))
	}
}

func TestActualMarkdownFrameProjectsConcealedText(t *testing.T) {
	const raw = "start\r\n**bold** tail\r\n[link](https://example.org)\r\n"
	e := NewEditor("vim", raw)
	e.SetSize(40, 8)
	styles := markdownStyles{}
	frame := e.projectVisibleRows(e.markdownView(styles), &styles)
	if got, ok := frame.sourceAt(5, 1); !ok || got.byteOffset != strings.Index(raw, "tail") {
		t.Fatalf("rendered cell maps to %+v, ok=%t", got, ok)
	}
	linkStart := strings.Index(raw, "https://")
	if x, y, ok := frame.cellAt(linkStart); !ok || x != 4 || y != 2 {
		t.Fatalf("concealed destination maps to %d,%d, ok=%t", x, y, ok)
	}
	e.replaceText("unrelated buffer revision", 0)
	if _, ok := frame.sourceAt(5, 1); ok {
		t.Fatal("old frame accepted an input event for a new buffer revision")
	}
}

func TestActualSourceFrameWideTabAndCRLF(t *testing.T) {
	const raw = "界\tname\r\nnext\r\n"
	e := NewEditor("vim", raw)
	e.SetSize(30, 6)
	frame := e.projectVisibleRows(e.view(), nil)
	if got, ok := frame.sourceAt(3, 0); !ok || got != (sourcePosition{3, 1}) {
		t.Fatalf("tab expansion maps to %+v, ok=%t", got, ok)
	}
	if x, y, ok := frame.cellAt(2); !ok || x != 4 || y != 0 {
		t.Fatalf("first character after the tab maps to %d,%d, ok=%t", x, y, ok)
	}
	if got, ok := frame.sourceAt(0, 1); !ok || got != (sourcePosition{10, 8}) {
		t.Fatalf("first character after CRLF maps to %+v, ok=%t", got, ok)
	}
}
