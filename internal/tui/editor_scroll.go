//go:build !plan9

package tui

import (
	"strings"

	"charm.land/bubbles/v2/textarea"
	"github.com/charmbracelet/x/ansi"
)

func (e *Editor) jumpScrollLine(line int) {
	from := e.jumpPosition()
	column := e.logicalLineProjection(e.lineStart(e.Pos)).columnAt(e.Pos)
	start := e.lineStartAt(line)
	target := e.logicalLineProjection(start)
	e.Pos = target.sourceAt(min(column, max(0, target.width-1))).runeOffset
	e.render()
	e.recordJumpFrom(from)
}

// handleScrollMotion implements the viewport-only Vim motions that are
// independent of the editor command grammar. The normal-mode dispatcher can
// call it before its ordinary movement switch; it returns true when key is
// one of zz, zt, zb, Ctrl-E, Ctrl-Y, H, M or L.
//
// The textarea owns soft wrapping and the viewport. The helper therefore uses
// PositionAt/CursorUp/CursorDown rather than treating a logical source line as
// one screen row. It restores the editor cursor through render after changing
// a viewport so CRLF's hidden carriage return never becomes a cursor position.
func (e *Editor) handleScrollMotion(key string, count int) bool {
	count = max(1, count)
	switch key {
	case "zz", "zt", "zb":
		e.scrollRelativeToCursor(key)
	case "ctrl+e", "ctrl+y":
		e.scrollBy(key, count)
	case "H", "M", "L":
		e.moveToScreenRow(key, count)
	default:
		return false
	}
	return true
}

// areaCursorRow returns the cursor's screen-row offset from the current
// textarea viewport. PositionAt reports the start column of every soft-wrapped
// row, which lets us find the row containing the cursor without duplicating
// Bubbles' wrapping algorithm here.
func (e *Editor) areaCursorRow() int {
	row, col := e.Area.Line(), e.Area.Column()
	for y := 0; y < e.Area.Height(); y++ {
		start := e.Area.PositionAt(0, y)
		if start.Row != row || col < start.Col {
			continue
		}
		next := e.Area.PositionAt(0, y+1)
		if next.Row != row || col < next.Col {
			return y
		}
	}
	return max(0, e.Area.Height()-1)
}

func (e *Editor) maxAreaScroll() int {
	e.Area.MoveToEnd()
	return e.Area.ScrollYOffset()
}

// setAreaScroll moves the textarea viewport to a visual row. Bubbles v2 does
// not expose the textarea viewport setter; moving a temporary cursor to the
// bottom of the requested window is the supported public-API equivalent.
func (e *Editor) setAreaScroll(target, maximum int) {
	target = max(0, min(target, maximum))
	if target == 0 {
		e.Area.MoveToBegin()
		return
	}
	if target == maximum {
		e.Area.MoveToEnd()
		return
	}
	e.Area.MoveToBegin()
	for range target + max(0, e.Area.Height()-1) {
		e.Area.CursorDown()
	}
}

func (e *Editor) scrollRelativeToCursor(key string) {
	top := e.Area.ScrollYOffset()
	row := e.areaCursorRow()
	maximum := e.maxAreaScroll()
	height := max(1, e.Area.Height())
	targetRow := 0
	switch key {
	case "zz":
		targetRow = (height - 1) / 2
	case "zb":
		targetRow = height - 1
	}
	target := top + row - targetRow
	e.setAreaScroll(target, maximum)
	e.render()
}

func (e *Editor) scrollBy(key string, count int) {
	top := e.Area.ScrollYOffset()
	row := e.areaCursorRow()
	maximum := e.maxAreaScroll()
	height := max(1, e.Area.Height())
	target := top
	if key == "ctrl+e" {
		target += count
	} else {
		target -= count
	}
	target = max(0, min(target, maximum))
	e.setAreaScroll(target, maximum)
	if cursorRow := top + row - target; cursorRow < 0 || cursorRow >= height {
		row := max(0, min(cursorRow, height-1))
		e.Pos = e.sourcePosition(e.Area.PositionAt(0, row))
	}
	e.render()
}

func (e *Editor) moveToScreenRow(key string, count int) {
	e.Pos = e.screenMotionPosition(key, count)
	e.render()
}

func (e *Editor) screenMotionPosition(key string, count int) int {
	height := max(1, e.Area.Height())
	target := 0
	switch key {
	case "H":
		target = count - 1
	case "M":
		target = (height - 1) / 2
	case "L":
		target = height - count
	}
	target = max(0, min(target, height-1))
	position := e.Area.PositionAt(0, target)
	pos := e.sourcePosition(position)
	// H/M/L are linewise motions in Vim: a logical line's first nonblank is
	// used when the selected screen row begins that line. A continuation row
	// keeps its wrapped column instead. In a compact window every rendered
	// visual row is its own textarea row with Col 0, so only the first visual
	// row of that rendered source row is linewise.
	firstVisualRow := position.Col == 0
	if e.compactWindow && position.Row >= 0 && position.Row < len(e.layoutRows) {
		if entry := e.layoutRows[position.Row]; entry.kind == layoutRenderedRow {
			firstVisualRow = entry.renderIndex == 0
		}
	}
	if firstVisualRow {
		pos = e.firstNonblank(e.lineStart(pos))
	}
	return e.clampPos(pos)
}

// sourcePosition converts a textarea Position (whose row is relative to the
// current display window and whose column counts sanitized display runes) to
// an original source-rune position. Tabs and control placeholders may add
// display runes; CRLF's carriage return adds none.
func (e *Editor) sourcePosition(position textarea.Position) int {
	row := max(0, position.Row)
	col := max(0, position.Col)
	if e.compactWindow && row < len(e.layoutRows) {
		entry := e.layoutRows[row]
		if entry.kind == layoutRenderedRow {
			if pos, ok := e.renderedSourcePosition(entry, col); ok {
				return e.clampPos(pos)
			}
			return e.clampPos(e.lineStartAt(entry.sourceRow + 1))
		}
		return e.sourceLinePosition(entry.sourceRow, col)
	}
	return e.sourceLinePosition(e.displayFirst+row, col)
}

func (e *Editor) sourceLinePosition(line, col int) int {
	start := e.lineStartAt(line + 1)
	end := e.lineEnd(start)
	mapping := e.displayRuneMap(start, end)
	if col >= len(mapping) {
		return end
	}
	return mapping[col]
}

// renderedSourcePosition maps a cell in a compact rendered visual row to its
// source rune offset. entry.sourceRow is the current source row for e.Text;
// entry.compiled is the (possibly stale preview) row index for preview starts
// and line lookup. Motions such as H/M/L and pointer fallbacks use this before
// the newly entered row expands back to full source.
func (e *Editor) renderedSourcePosition(entry editorLayoutRow, col int) (int, bool) {
	frame := e.markdownForView()
	if frame.preview == nil || entry.compiled < 0 || entry.compiled >= len(frame.preview.starts) {
		return 0, false
	}
	start := e.lineStartAt(entry.sourceRow + 1)
	end := e.lineEnd(start)
	line, ok := frame.preview.lineForView(entry.compiled, e.Area.Width(), false)
	if !ok {
		return start, true
	}
	raw := string(e.Text[start:end])
	absolute := sourcePosition{byteOffset: len(string(e.Text[:start])), runeOffset: start}
	boundary := sourcePosition{byteOffset: absolute.byteOffset + len(raw), runeOffset: end}
	width := e.Area.Width()
	base := projectCompiledLine(line, raw, absolute, frame.preview.starts[entry.compiled])
	renderedTrailing := len(base.text) - len(strings.TrimRight(base.text, " "))
	base = appendTrailingProjection(base, entry.trailing-renderedTrailing, boundary)
	wrapped := wrapProjectedRendered(base, width)
	if entry.renderIndex >= len(wrapped) {
		return start, true
	}
	row := wrapped[entry.renderIndex]
	plain := []rune(row.text)
	col = min(max(0, col), len(plain))
	return row.sourceAt(ansi.StringWidth(string(plain[:col]))).runeOffset, true
}

func (e *Editor) displayRuneMap(start, end int) []int {
	line := make([]int, 0, end-start)
	cellCol, chunkStart := 0, start
	for i := start; i < end; i++ {
		r := e.Text[i]
		if r == '\t' {
			cellCol += ansi.StringWidth(strings.Map(displayRune, string(e.Text[chunkStart:i])))
			spaces := 4 - cellCol%4
			for range spaces {
				line = append(line, i)
			}
			cellCol += spaces
			chunkStart = i + 1
			continue
		}
		line = append(line, i)
	}
	return line
}
