//go:build !plan9

package tui

import (
	"slices"
	"strings"
)

type visualBlockEdit struct {
	start, end    int
	before, after int
}

type visualBlockInput struct {
	remaining []visualBlockEdit
	caret     int
}

func (e *Editor) logicalLineProjection(start int) textProjection {
	end := e.lineEnd(start)
	raw := string(e.Text[start:end])
	return projectText([]projectionPiece{{text: raw, source: sourceRange{
		start: sourcePosition{runeOffset: start}, end: sourcePosition{byteOffset: len(raw), runeOffset: end},
	}}})
}

func (e *Editor) visualBlockBounds() (top, bottom, left, right int) {
	anchor, head := e.lineStart(e.VisualStart), e.lineStart(e.Pos)
	a := e.logicalLineProjection(anchor)
	b := e.logicalLineProjection(head)
	top, bottom = min(anchor, head), max(anchor, head)
	headColumn, headEnd := b.columnAt(e.Pos), b.columnAt(e.stepForward(e.Pos))
	if e.blockColumnSet && e.blockColumn >= b.width {
		headColumn, headEnd = e.blockColumn, e.blockColumn+1
	}
	left = min(a.columnAt(e.VisualStart), headColumn)
	right = max(a.columnAt(e.stepForward(e.VisualStart)), headEnd)
	right = max(left+1, right)
	return
}

func (e *Editor) visualBlockRanges(frame editorProjection) []searchMatch {
	if len(frame.rows) == 0 {
		return nil
	}
	top, bottom, left, right := e.visualBlockBounds()
	top = max(top, e.lineStart(frame.rows[0].source.start.runeOffset))
	bottom = min(bottom, e.lineStart(frame.rows[len(frame.rows)-1].source.end.runeOffset))
	var ranges []searchMatch
	for start := top; start <= bottom; {
		line := e.logicalLineProjection(start)
		a, b := -1, -1
		for _, cell := range line.cells {
			if cell.end <= left || cell.start >= right {
				continue
			}
			if a < 0 {
				a = cell.source.start.runeOffset
			}
			b = cell.source.end.runeOffset
		}
		if a >= 0 && b > a {
			ranges = append(ranges, searchMatch{Start: a, End: b})
		}
		if start == bottom {
			break
		}
		start = e.nextLine(start)
	}
	return ranges
}

func (e *Editor) blockEditAt(start, column int, pad bool) (visualBlockEdit, bool) {
	line := e.logicalLineProjection(start)
	if column >= line.width {
		end := line.source.end.runeOffset
		if column > line.width && !pad {
			return visualBlockEdit{}, false
		}
		return visualBlockEdit{start: end, end: end, before: column - line.width}, true
	}
	for _, cell := range line.cells {
		if column >= cell.end {
			continue
		}
		pos := cell.source.start.runeOffset
		if column > cell.start && e.Text[pos] == '\t' {
			return visualBlockEdit{pos, cell.source.end.runeOffset, column - cell.start, cell.end - column}, true
		}
		return visualBlockEdit{start: pos, end: pos}, true
	}
	return visualBlockEdit{}, false
}

func (edit visualBlockEdit) apply(text []rune, typed string, shift int) []rune {
	replacement := strings.Repeat(" ", edit.before) + typed + strings.Repeat(" ", edit.after)
	return slices.Replace(text, edit.start+shift, edit.end+shift, []rune(replacement)...)
}

func (e *Editor) beginVisualBlockInput(appendAfter bool) {
	top, bottom, left, right := e.visualBlockBounds()
	column := left
	if appendAfter {
		column = right
	}
	var edits []visualBlockEdit
	for row := top; row <= bottom; {
		if edit, ok := e.blockEditAt(row, column, appendAfter); ok {
			edits = append(edits, edit)
		}
		if row == bottom {
			break
		}
		row = e.nextLine(row)
	}
	before := e.snapshot()
	e.leaveVisual()
	if len(edits) == 0 {
		e.render()
		return
	}
	first := edits[0]
	if first.before+first.after > 0 {
		e.Text = first.apply(e.Text, "", 0)
		e.rev++
	}
	e.Pos = first.start + first.before
	firstLine := e.logicalLineProjection(e.lineStart(e.Pos))
	e.blockInput = &visualBlockInput{remaining: edits[1:], caret: firstLine.sourceAt(left).runeOffset}
	e.beginInsertFrom(before)
	e.render()
}

// finishVisualBlockInput repeats a single-line insertion at the same display
// column in the remaining rows. The outer Insert undo uses the original
// snapshot, including any tabs or padding touched to begin the edit.
func (e *Editor) finishVisualBlockInput() int {
	input := e.blockInput
	e.blockInput = nil
	if input == nil {
		return -1
	}
	original := []rune(e.insertStart.Text)
	start := e.insertStart.Pos
	added := len(e.Text) - len(original)
	if added < 0 || start+added > len(e.Text) || !slices.Equal(e.Text[:start], original[:start]) ||
		!slices.Equal(e.Text[start+added:], original[start:]) {
		return -1
	}
	typed := string(e.Text[start : start+added])
	if typed == "" {
		e.replaceText(e.insertBase.Text, e.insertBase.Pos)
		return e.Pos
	}
	if strings.ContainsAny(typed, "\r\n") {
		return -1
	}
	if len(input.remaining) > 0 {
		shift := len(e.Text) - len([]rune(e.insertBase.Text))
		text := make([]rune, 0, len(e.Text))
		last := 0
		for _, edit := range input.remaining {
			from, to := edit.start+shift, edit.end+shift
			text = append(text, e.Text[last:from]...)
			text = append(text, []rune(strings.Repeat(" ", edit.before)+typed+strings.Repeat(" ", edit.after))...)
			last = to
		}
		text = append(text, e.Text[last:]...)
		if runeBytes(text) <= maxEditable {
			e.Text = text
			e.rev++
		}
	}
	return input.caret
}

func (e *Editor) visualBlockKey(key string) (handled, changed bool) {
	if e.Flavor != "vim" || e.Mode == "INSERT" || e.Mode == "REPLACE" {
		return false, false
	}
	if (key == "ctrl+v" || key == "ctrl+q") && e.Prefix == "" {
		if e.Mode == "VISUAL_BLOCK" {
			e.leaveVisual()
		} else {
			if !e.inVisual() {
				e.VisualStart = e.Pos
			}
			e.Mode = "VISUAL_BLOCK"
			e.blockColumnSet = false
		}
		e.Count = 0
		e.render()
		return true, false
	}
	if e.Mode != "VISUAL_BLOCK" || e.Prefix != "" {
		return false, false
	}
	switch key {
	case "I", "A":
		revision := e.rev
		e.beginVisualBlockInput(key == "A")
		return true, e.rev != revision
	case "j", "down", "k", "up":
		row := e.lineStart(e.Pos)
		if !e.blockColumnSet {
			e.blockColumn = e.logicalLineProjection(row).columnAt(e.Pos)
			e.blockColumnSet = true
		}
		step := e.nextLine
		if key == "k" || key == "up" {
			step = e.prevLine
		}
		count, last := max(1, e.Count), e.lastLine()
		for range count {
			next := step(row)
			if next == row || next > last {
				break
			}
			row = next
		}
		line := e.logicalLineProjection(row)
		e.Pos = line.sourceAt(e.blockColumn).runeOffset
		if e.Pos == line.source.end.runeOffset && e.Pos > row {
			e.Pos = e.stepBackward(e.Pos)
		}
		e.Count = 0
		e.render()
		return true, false
	}
	if len(key) != 1 || key[0] < '0' || key[0] > '9' || key == "0" && e.Count == 0 {
		e.blockColumnSet = false
	}
	return false, false
}
