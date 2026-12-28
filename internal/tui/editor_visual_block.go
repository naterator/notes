//go:build !plan9

package tui

import (
	"slices"
	"strings"
	"unicode/utf8"
)

type visualBlockEdit struct {
	start, end    int
	before, after int
	removed       int // original UTF-8 bytes replaced, for the aggregate size check
}

type visualBlockInput struct {
	remaining []visualBlockEdit
	caret     int
	baseBytes int
	sizeDelta int // padding added minus original bytes replaced across all rows
	startLen  int // rune length of the post-padding snapshot where typing begins
	editCount int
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
			return visualBlockEdit{start: pos, end: cell.source.end.runeOffset, before: column - cell.start, after: cell.end - column}, true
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
			edit.removed = runeBytes(e.Text[edit.start:edit.end])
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
	input := &visualBlockInput{remaining: edits[1:], baseBytes: len(before.Text), editCount: len(edits)}
	for _, edit := range edits {
		input.sizeDelta += edit.before + edit.after - edit.removed
	}
	first := edits[0]
	if first.before+first.after > 0 {
		// The first row is a provisional preview until Escape. touchRevision
		// keeps it out of revision/dirty accounting so a rejected block leaves
		// the note clean and no partial first row is autosaved mid-edit.
		e.Text = first.apply(e.Text, "", 0)
		e.displayCacheSet = false
	}
	e.Pos = first.start + first.before
	firstLine := e.logicalLineProjection(e.lineStart(e.Pos))
	input.caret = firstLine.sourceAt(left).runeOffset
	input.startLen = len(e.Text)
	e.blockInput = input
	e.beginInsertFrom(before)
	e.render()
}

func stringRuneBytes(text string) int {
	total := 0
	for _, r := range text {
		n := utf8.RuneLen(r)
		if n < 0 {
			n = 1
		}
		total += n
	}
	return total
}

func visualBlockFits(input *visualBlockInput, typedBytes int) bool {
	if input == nil || input.editCount <= 0 {
		return true
	}
	budget := maxEditable - input.baseBytes - input.sizeDelta
	return budget >= 0 && typedBytes <= budget/input.editCount
}

// visualBlockInsertFits predicts the aggregate UTF-8 size of the block repeat
// if the ordinary Insert operation appends text to the current staged region.
// It runs before Insert mutates the buffer so an oversized key or paste is
// rejected atomically without a partial first row. Line-breaking edits keep
// their existing single-buffer Insert behavior because Block repeat declines
// them when the block commits.
func (e *Editor) visualBlockInsertFits(text string) bool {
	input := e.blockInput
	if input == nil || e.Mode != "INSERT" || text == "" {
		return true
	}
	if strings.ContainsAny(text, "\r\n") {
		return true
	}
	start := e.insertStart.Pos
	added := len(e.Text) - input.startLen
	if start < 0 || added < 0 || start+added > len(e.Text) {
		return true
	}
	pos := e.clampPos(e.Pos)
	if pos < start || pos > start+added {
		return true
	}
	before, after := e.Text[start:pos], e.Text[pos:start+added]
	for _, r := range before {
		if r == '\r' || r == '\n' {
			return true
		}
	}
	for _, r := range after {
		if r == '\r' || r == '\n' {
			return true
		}
	}
	typedBytes := runeBytes(before) + stringRuneBytes(text) + runeBytes(after)
	if visualBlockFits(input, typedBytes) {
		return true
	}
	e.notice = noteLimitMessage
	return false
}

// visualBlockCompletionAllowed checks a completed candidate buffer before
// completeInsert mutates the editor. Candidates outside the staged block
// region keep their existing single-row behavior; a valid repeat whose
// aggregate would exceed the editor limit is rejected atomically.
func (e *Editor) visualBlockCompletionAllowed(candidate []rune) bool {
	input := e.blockInput
	if input == nil || e.Mode != "INSERT" {
		return true
	}
	original := []rune(e.insertStart.Text)
	start := e.insertStart.Pos
	added := len(candidate) - len(original)
	if added < 0 || start < 0 || start+added > len(candidate) ||
		!slices.Equal(candidate[:start], original[:start]) ||
		!slices.Equal(candidate[start+added:], original[start:]) {
		return true
	}
	typed := candidate[start : start+added]
	for _, r := range typed {
		if r == '\r' || r == '\n' {
			return true
		}
	}
	return visualBlockFits(input, runeBytes(typed))
}

func (e *Editor) restoreVisualBlockBase() {
	e.Text = []rune(e.insertBase.Text)
	e.Pos = e.insertBase.Pos
	e.insertStart = e.insertBase
	e.displayCacheSet = false
}

// commitBlockFirstRow keeps existing Insert semantics for a block edit that
// cannot be repeated (for example a line break or cursor movement outside the
// inserted region): the first-row edit stands as one ordinary undo step.
func (e *Editor) commitBlockFirstRow() int {
	if e.Value() == e.insertBase.Text {
		e.restoreVisualBlockBase()
		return e.insertBase.Pos
	}
	e.rev++
	e.displayCacheSet = false
	return -1
}

// finishVisualBlockInput repeats a single-line insertion at the same display
// column in the remaining rows. The aggregate UTF-8 size is checked before any
// row is committed; a rejected or empty block restores the original buffer,
// undo history and dirty state. The outer Insert undo uses the original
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
		return e.commitBlockFirstRow()
	}
	typed := string(e.Text[start : start+added])
	if typed == "" {
		e.restoreVisualBlockBase()
		return e.insertBase.Pos
	}
	if strings.ContainsAny(typed, "\r\n") {
		return e.commitBlockFirstRow()
	}
	if !visualBlockFits(input, stringRuneBytes(typed)) {
		e.notice = noteLimitMessage
		e.restoreVisualBlockBase()
		return e.insertBase.Pos
	}
	if len(input.remaining) > 0 {
		shift := len(e.Text) - len([]rune(e.insertBase.Text))
		typedRunes := []rune(typed)
		text := make([]rune, 0, len(e.Text))
		last := 0
		for _, edit := range input.remaining {
			from, to := edit.start+shift, edit.end+shift
			text = append(text, e.Text[last:from]...)
			text = append(text, []rune(strings.Repeat(" ", edit.before))...)
			text = append(text, typedRunes...)
			text = append(text, []rune(strings.Repeat(" ", edit.after))...)
			last = to
		}
		text = append(text, e.Text[last:]...)
		e.Text = text
	}
	if e.Value() == e.insertBase.Text {
		e.restoreVisualBlockBase()
		return e.insertBase.Pos
	}
	e.rev++
	e.displayCacheSet = false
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
