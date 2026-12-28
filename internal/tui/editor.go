//go:build !plan9

package tui

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/newline"
	"github.com/naterator/notes/internal/termtext"
)

type editorSnapshot struct {
	Text string
	Pos  int
}

// A full-text snapshot is useful for predictable undo, but retaining the
// historical 200 snapshots can consume hundreds of MiB for a note near the
// editor limit. Keep each history stack bounded by bytes as well as entries.
const editorUndoBudget = 8 << 20

const noteLimitMessage = "note exceeds 2 MiB editor limit"

type Editor struct {
	Area                textarea.Model
	Text                []rune
	Pos                 int
	Flavor, Mode        string
	SingleLine          bool // reject line breaks when used for a search field
	newline             string
	displayFirst        int // logical row at the start of the textarea
	displayCache        string
	displayCacheRev     uint64
	displayCacheSet     bool
	layoutCompact       bool // compact inactive rendered Markdown rows in the textarea layout
	layoutPreview       *markdownPreview
	compactWindow       bool              // the current textarea window uses the compact layout
	layoutRows          []editorLayoutRow // textarea logical rows in the compact window
	layoutHeights       []int             // per layout row: wrapped height at layoutWidth
	layoutWidth         int
	layoutPlans         map[int]renderedRowPlan
	layoutPlanPreview   *markdownPreview
	layoutPlanWidth     int
	resizeAnchor        bool
	resizeTop           int
	resizeWidth         int
	markdown            *markdownPreview
	markdownSyntaxCache *markdownSyntaxCache
	searchPaintCache    searchPaintCacheEntry
	rev                 uint64
	Prefix              string
	Count               int
	PendingCount        int
	Register            string
	RegisterLine        bool
	registers           editorRegisters
	CutBuffer           string
	VisualStart         int
	SelectionStart      int
	Selecting           bool
	Undo, Redo          []editorSnapshot
	undoBytes           int
	redoBytes           int
	insertBase          editorSnapshot
	insertStart         editorSnapshot
	replaceHistory      []replaceStep
	replaceMoved        bool
	completion          KeywordCompletion
	blockInput          *visualBlockInput
	notice              string
	blockColumn         int
	blockColumnSet      bool
	pendingChangeMotion string
	pendingChangeCount  int
	pendingChangeLine   bool
	repeatChangeMotion  string
	repeatChangeCount   int
	repeatChangeLine    bool
	repeatChangeText    string
	lastEdit            string
	lastCount           int
	lastFind            string // last f/F/t/T motion, for ; and ,
	lastVisual          visualMark
	jumps               JumpState
	changeAtEnd         bool
}

// visualMark remembers the last selection for gv by line and column, so it
// survives edits the way Vim's marks do and means the same in LF and CRLF.
type visualMark struct {
	startLine, startCol, endLine, endCol int
	mode                                 string
	set                                  bool
}

// singleLineSearch flattens line breaks so single-line editor buffers can
// never gain a hidden newline from a paste or replace operation.
func singleLineSearch(s string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
}

func NewEditor(flavor, content string) Editor {
	a := textarea.New()
	a.ShowLineNumbers = false
	// The TUI enforces the note-size limit; the display widget must not truncate
	// a note at the default character or viewport height limits.
	a.CharLimit = 0
	a.MaxHeight = 0
	a.Prompt = ""
	a.SetWidth(60)
	a.SetHeight(15)
	e := Editor{Area: a, Text: []rune(content), Flavor: flavor, Mode: "NORMAL", newline: newline.Detect(content)}
	if flavor == "traditional" {
		e.Mode = "ENTRY"
	}
	e.render()
	if flavor == "traditional" {
		e.insertBase = e.snapshot()
		e.insertStart = e.insertBase
	}
	return e
}
func trailingNewline(s string) string {
	if strings.HasSuffix(s, "\r\n") {
		return "\r\n"
	}
	if strings.HasSuffix(s, "\n") {
		return "\n"
	}
	return ""
}

func normalizeNewlines(s, nl string) string {
	if !strings.ContainsAny(s, "\r\n") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\r':
			if i+1 < len(s) && s[i+1] == '\n' {
				i++
			}
			b.WriteString(nl)
		case '\n':
			b.WriteString(nl)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

func (e *Editor) isCRLF(p int) bool {
	return p >= 0 && p+1 < len(e.Text) && e.Text[p] == '\r' && e.Text[p+1] == '\n'
}

func (e *Editor) isCRLFSecond(p int) bool {
	return p > 0 && p < len(e.Text) && e.Text[p-1] == '\r' && e.Text[p] == '\n'
}

// boundPos limits p to the buffer. clampPos also moves a position inside a
// CRLF pair back to its CR, so a cursor or range edge never splits the pair.
func (e *Editor) boundPos(p int) int {
	return max(0, min(p, len(e.Text)))
}

func (e *Editor) clampPos(p int) int {
	p = e.boundPos(p)
	if e.isCRLFSecond(p) {
		return p - 1
	}
	return p
}

func (e *Editor) stepForward(p int) int {
	p = e.clampPos(p)
	if p >= len(e.Text) {
		return len(e.Text)
	}
	if e.isCRLF(p) {
		return p + 2
	}
	return p + 1
}

func (e *Editor) stepBackward(p int) int {
	p = e.clampPos(p)
	if p <= 0 {
		return 0
	}
	if e.isCRLF(p - 2) {
		return p - 2
	}
	return p - 1
}

func (e *Editor) lineBreakLenAt(end int) int {
	if e.isCRLF(end) {
		return 2
	}
	if end >= 0 && end < len(e.Text) && e.Text[end] == '\n' {
		return 1
	}
	return 0
}

func (e *Editor) lineEndingAt(p int) string {
	end := e.lineEnd(p)
	if n := e.lineBreakLenAt(end); n > 0 {
		return string(e.Text[end : end+n])
	}
	return ""
}

func (e *Editor) prevBreakStart(p int) int {
	if e.isCRLF(p - 2) {
		return p - 2
	}
	if p >= 1 && e.Text[p-1] == '\n' {
		return p - 1
	}
	return p
}

// newlineFor returns the line ending for new breaks at p: the current line's
// existing ending when terminated, otherwise the note's policy from
// newline.Detect. A note with only bare CRs (classic Mac) shows them as ␍ and
// gets LF for new lines.
func (e *Editor) newlineFor(p int) string {
	if ending := e.lineEndingAt(p); ending != "" {
		return ending
	}
	if e.newline != "" {
		return e.newline
	}
	return newline.LF
}

func (e *Editor) insertPos() int {
	if e.Flavor == "traditional" && e.Selecting {
		if a, _, ok := e.selectionRange(); ok {
			return a
		}
	}
	return e.clampPos(e.Pos)
}

// Paste inserts external text while normalizing its line breaks to the
// editor's line-ending policy at the insertion point. It reports whether the
// buffer changed, so callers need not compare whole notes on every key.
func (e *Editor) Paste(s string) bool {
	e.completion.Cancel()
	if strings.ContainsAny(s, "\r\n") {
		s = normalizeNewlines(s, e.newlineFor(e.insertPos()))
	}
	if e.Mode == "REPLACE" {
		return e.replaceInput(s)
	}
	changed := s != ""
	if e.Flavor == "traditional" && e.Selecting {
		if a, b, ok := e.selectionRange(); ok {
			changed = string(e.Text[a:b]) != s
		}
	}
	if s == "" && !changed {
		return false
	}
	if !e.insert(s) {
		return false
	}
	return changed
}

func (e *Editor) Value() string { return string(e.Text) }

func runeBytes(text []rune) int {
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

// Revision increases whenever an edit, undo or redo replaces buffer text. The
// model compares it to decide whether a key dirtied the note without copying
// the whole note before and after every key.
func (e *Editor) Revision() uint64         { return e.rev }
func (e *Editor) snapshot() editorSnapshot { return editorSnapshot{e.Value(), e.Pos} }

// takeNotice returns and clears a pending editor message. The Model surfaces
// it on the next key, paste or Escape so rejected edits remain visible.
func (e *Editor) takeNotice() string {
	notice := e.notice
	e.notice = ""
	return notice
}

func snapshotBytes(s editorSnapshot) int { return len(s.Text) }

func (e *Editor) appendUndo(s editorSnapshot) {
	size := snapshotBytes(s)
	if size > editorUndoBudget {
		for i := range e.Undo {
			e.Undo[i] = editorSnapshot{}
		}
		e.Undo = nil
		e.undoBytes = 0
		return
	}
	e.Undo = append(e.Undo, s)
	e.undoBytes += size
	for len(e.Undo) > 200 || e.undoBytes > editorUndoBudget {
		e.undoBytes -= snapshotBytes(e.Undo[0])
		e.Undo[0] = editorSnapshot{}
		e.Undo = e.Undo[1:]
	}
}

func (e *Editor) appendRedo(s editorSnapshot) {
	size := snapshotBytes(s)
	if size > editorUndoBudget {
		for i := range e.Redo {
			e.Redo[i] = editorSnapshot{}
		}
		e.Redo = nil
		e.redoBytes = 0
		return
	}
	e.Redo = append(e.Redo, s)
	e.redoBytes += size
	for len(e.Redo) > 200 || e.redoBytes > editorUndoBudget {
		e.redoBytes -= snapshotBytes(e.Redo[0])
		e.Redo[0] = editorSnapshot{}
		e.Redo = e.Redo[1:]
	}
}

func (e *Editor) clearRedo() {
	for i := range e.Redo {
		e.Redo[i] = editorSnapshot{}
	}
	e.Redo = nil
	e.redoBytes = 0
}

func (e *Editor) pushUndo(s editorSnapshot) {
	if s.Text != e.Value() {
		e.appendUndo(s)
		e.clearRedo()
		e.recordChange(s)
	}
}

// touchRevision advances revision for ordinary edits. A Visual Block Insert is
// staged on the first row until Escape, so its provisional edits keep the
// revision (and therefore dirty/autosave/sync state) unchanged while still
// invalidating the rendered display cache.
func (e *Editor) touchRevision() {
	if e.blockInput != nil && e.Mode == "INSERT" {
		e.displayCacheSet = false
		return
	}
	e.rev++
}
func (e *Editor) replaceText(s string, pos int) {
	e.completion.Cancel()
	if e.SingleLine {
		s = singleLineSearch(s)
	}
	runeLen := utf8.RuneCountInString(s)
	if cap(e.Text) < runeLen {
		e.Text = make([]rune, runeLen)
	} else {
		e.Text = e.Text[:runeLen]
	}
	runeIndex := 0
	for _, r := range s {
		// Decode into the compact rune slice while reusing its backing array
		// across undo and redo.
		e.Text[runeIndex] = r
		runeIndex++
	}
	e.rev++
	e.Selecting = false
	e.Pos = e.clampPos(pos)
	e.render()
}
func (e *Editor) SetSize(w, h int) {
	// Capture the old viewport origin and width before the widget reflows and
	// clamps its scroll offset: the anchor below must be read at the old width.
	e.resizeAnchor = true
	e.resizeTop, e.resizeWidth = e.Area.ScrollYOffset(), e.Area.Width()
	e.Area.SetWidth(w)
	e.Area.SetHeight(h)
	e.render()
}

func (e *Editor) displayRowAt(pos int) int {
	row, _ := e.displayPosition(pos)
	return row
}

// compactSelectionPosition maps a source row and display column to the
// textarea logical row and column used by visual selection drawing.
func (e *Editor) compactSelectionPosition(sourceRow, col int) (int, int, bool) {
	if col == 0 {
		for i, entry := range e.layoutRows {
			if entry.sourceRow == sourceRow {
				return i, 0, true
			}
		}
		return 0, 0, false
	}
	for i, entry := range e.layoutRows {
		if entry.kind == layoutSourceRow && entry.sourceRow == sourceRow {
			return i, col, true
		}
	}
	for i, entry := range e.layoutRows {
		if entry.sourceRow == sourceRow {
			return i, 0, true
		}
	}
	return 0, 0, false
}

// selectionAnchor returns the fixed end of an active selection: the cursor or
// mouse click position where the user began selecting.
func (e *Editor) selectionAnchor() (int, bool) {
	if e.Flavor == "traditional" && e.Selecting && e.Mode == "ENTRY" {
		return e.clampPos(e.SelectionStart), true
	}
	if e.Mode == "VISUAL" || e.Mode == "VISUAL_LINE" {
		return e.clampPos(e.VisualStart), true
	}
	return 0, false
}

func (e *Editor) selectionRange() (int, int, bool) {
	if e.Flavor == "traditional" && e.Selecting && e.Mode == "ENTRY" {
		a, b := e.clampPos(e.SelectionStart), e.clampPos(e.Pos)
		if a > b {
			a, b = b, a
		}
		return a, b, a != b
	}
	if e.Mode != "VISUAL" && e.Mode != "VISUAL_LINE" {
		return 0, 0, false
	}
	a, b := e.clampPos(e.VisualStart), e.clampPos(e.Pos)
	if a > b {
		a, b = b, a
	}
	if e.Mode == "VISUAL_LINE" {
		return e.lineStart(a), e.nextLine(b), true
	}
	return a, e.stepForward(b), true
}
func (e *Editor) render() {
	// Bubbles sanitizes tabs, turns every CR into LF and drops other control
	// characters and U+FFFD. Keep the original runes in Text and change only the
	// display model: expand tabs, omit CRLF carriage returns and show other
	// dropped runes as one-cell placeholders (displayRune). Textarea rows and
	// columns then match Text, and cursor-only moves hit the unchanged-display
	// fast path. Traditional entry selections use display-only markers.
	e.Pos = e.clampPos(e.Pos)
	displayRow, displayCol := 0, 0
	targetRow, targetCol := 0, 0
	selectA, selectB, selected := e.selectionRange()
	bracketed := selected && !e.inVisual()
	display := ""
	if !bracketed && e.blockInput == nil && e.displayCacheSet && e.displayCacheRev == e.rev {
		display = e.displayCache
		targetRow, targetCol = e.displayPosition(e.Pos)
		displayRow = strings.Count(display, "\n")
	} else {
		var b strings.Builder
		cellCol, chunkStart := 0, 0
		for i, r := range e.Text {
			if bracketed && i == selectA {
				b.WriteRune('⟦')
				displayCol++
			}
			if bracketed && i == selectB {
				b.WriteRune('⟧')
				displayCol++
			}
			if i == e.Pos {
				targetRow, targetCol = displayRow, displayCol
			}
			if e.isCRLF(i) {
				continue
			}
			switch r {
			case '\t':
				cellCol += ansi.StringWidth(b.String()[chunkStart:])
				n := 4 - cellCol%4
				b.WriteString(strings.Repeat(" ", n))
				displayCol += n
				cellCol += n
				chunkStart = b.Len()
			case '\n':
				b.WriteRune(r)
				displayRow++
				displayCol = 0
				cellCol, chunkStart = 0, b.Len()
			default:
				b.WriteRune(displayRune(r))
				displayCol++
			}
		}
		if bracketed && selectA == len(e.Text) {
			b.WriteRune('⟦')
			displayCol++
		}
		if bracketed && selectB == len(e.Text) {
			b.WriteRune('⟧')
			displayCol++
		}
		if e.Pos == len(e.Text) {
			targetRow, targetCol = displayRow, displayCol
		}
		display = b.String()
		if !bracketed && e.blockInput == nil {
			e.displayCache = display
			e.displayCacheRev = e.rev
			e.displayCacheSet = true
		}
	}
	cursorRow := targetRow
	resizeAnchor := e.resizeAnchor
	oldTop, height := e.Area.ScrollYOffset(), e.Area.Height()
	oldWindowWidth := e.Area.Width()
	if resizeAnchor {
		oldTop, oldWindowWidth = e.resizeTop, e.resizeWidth
		e.resizeAnchor = false
	}
	top := oldTop
	width := e.Area.Width()
	compact := e.layoutCompact && e.Mode != "VISUAL_BLOCK" && len(e.Text) <= markdownPreviewLimit
	forceFirst, forceLast := 1, 0 // empty source-row range
	if selected {
		// Selected source rows show literal source, including the rows that
		// carry traditional selection markers. Unselected rows stay compact so
		// starting or extending a selection does not move unrelated text.
		forceFirst = e.displayRowAt(selectA)
		last := selectB
		if selectB > selectA {
			last = e.stepBackward(selectB)
		}
		forceLast = e.displayRowAt(e.clampPos(last))
		if bracketed && selectB < len(e.Text) && e.lineStart(selectB) == selectB {
			if row := e.displayRowAt(selectB); row > forceLast {
				forceLast = row
			}
		}
	}
	oldFirst, oldValue, oldCompact := e.displayFirst, e.Area.Value(), e.compactWindow
	oldRows, oldHeights, oldWidth := e.layoutRows, e.layoutHeights, e.layoutWidth

	// When a compact/source layout toggle moves the cursor's row (selection
	// begins or ends, or the view mode changes), pin that source position to
	// the screen row it occupied before the toggle so pointer and drag events
	// keep addressing the same text.
	pinPos, pinCandidate := 0, false
	if !resizeAnchor && oldCompact != compact {
		if anchor, ok := e.selectionAnchor(); ok && !compact {
			pinPos, pinCandidate = anchor, true
		} else {
			pinPos, pinCandidate = e.clampPos(e.Pos), true
		}
	}
	oldScreenRow := -1
	if pinCandidate {
		oldScreenRow = e.areaVisualCursorRow(oldCompact, oldRows, oldHeights, oldValue, oldWindowWidth) - oldTop
		pinCandidate = oldScreenRow >= 0 && oldScreenRow < height
	}

	var (
		rows          []editorLayoutRow
		heights       []int
		layoutDisplay string
		first         int
		windowShift   int
		reload        bool
		newTop        = top
	)
	if compact {
		// Build a window of textarea logical rows: one editable source row for
		// the cursor and source fallbacks, and one row per wrapped visible row
		// for inactive rendered Markdown. The widget then wraps, scrolls and
		// fills the viewport by visible rows instead of hidden source rows.
		sourceLines := strings.Split(display, "\n")
		frame := e.markdownForView()
		var targetLayout int
		rows, first, targetLayout = e.buildCompactWindow(sourceLines, frame, cursorRow, width, height, forceFirst, forceLast)
		targetRow = targetLayout
		windowShift = first - oldFirst
		lines := make([]string, len(rows))
		for i := range rows {
			lines[i] = rows[i].text
		}
		layoutDisplay = strings.Join(lines, "\n")
		heights = make([]int, len(rows))
		for i, row := range rows {
			if oldCompact && width == oldWidth {
				if oldIndex := i + windowShift; oldIndex >= 0 && oldIndex < len(oldRows) && oldIndex < len(oldHeights) &&
					oldRows[oldIndex].kind == row.kind && oldRows[oldIndex].sourceRow == row.sourceRow &&
					oldRows[oldIndex].renderIndex == row.renderIndex && oldRows[oldIndex].text == row.text {
					heights[i] = oldHeights[oldIndex]
					continue
				}
			}
			if row.kind == layoutRenderedRow && row.text == row.fullText {
				heights[i] = 1 // rendered rows are shortened below width, so they never wrap
			} else {
				heights[i] = textareaLineHeight(row.text, width)
			}
		}
		reload = !oldCompact || windowShift != 0 || oldValue != layoutDisplay
		if reload {
			anchorRow, anchorOffset := layoutAnchorAt(oldCompact, oldFirst, oldValue, oldRows, oldHeights, top, oldWindowWidth)
			newTop = layoutOffsetForSource(anchorRow, anchorOffset, rows, heights)
		}
		if pinCandidate {
			if row, ok := e.layoutVisualRow(pinPos, rows, heights, first, width, true, "", 0); ok {
				newTop = clampLayoutTop(row-oldScreenRow, heights, height)
			}
		}
	} else {
		display, first = displayWindow(display, displayRow+1, targetRow, height)
		targetRow -= first
		layoutDisplay = display
		windowShift = first - oldFirst
		reload = windowShift != 0 || oldValue != layoutDisplay
		var implicit []editorLayoutRow
		var implicitHeights []int
		if (reload && oldCompact) || pinCandidate {
			implicit, implicitHeights = implicitLayout(strings.Split(display, "\n"), first, width)
		}
		if reload {
			if oldCompact {
				anchorRow, anchorOffset := layoutAnchorAt(true, oldFirst, oldValue, oldRows, oldHeights, top, oldWindowWidth)
				newTop = layoutOffsetForSource(anchorRow, anchorOffset, implicit, implicitHeights)
			} else if windowShift > 0 {
				newTop = max(0, top-e.wrappedPrefixHeight(windowShift))
			}
		}
		if pinCandidate {
			shift := 0
			if bracketed {
				if selectA <= pinPos {
					shift++
				}
				if selectB <= pinPos {
					shift++
				}
			}
			if row, ok := e.layoutVisualRow(pinPos, implicit, implicitHeights, first, width, false, display, shift); ok {
				newTop = clampLayoutTop(row-oldScreenRow, implicitHeights, height)
			}
		}
	}
	e.displayFirst = first
	e.compactWindow = compact
	if compact {
		e.layoutRows, e.layoutHeights, e.layoutWidth = rows, heights, width
	} else {
		e.layoutRows, e.layoutHeights = nil, nil
	}
	e.layoutPreview = e.markdown
	if reload {
		e.Area.SetValue(layoutDisplay)
		e.Area.View()
		if !compact && !oldCompact && windowShift < 0 {
			newTop += e.wrappedPrefixHeight(-windowShift)
		}
		e.Area.MoveToBegin()
		// Keep intermediate line-edge moves from scrolling past a soft wrap.
		// Restore the real height after placing the cursor.
		e.Area.SetHeight(height + len(layoutDisplay) + 1)
	}
	top = newTop
	rowStart := 0
	for e.Area.Line() > targetRow {
		e.Area.CursorStart()
		e.Area.CursorUp()
	}
	for e.Area.Line() < targetRow {
		if reload {
			rowStart += e.Area.LineInfo().Height
		}
		e.Area.CursorEnd()
		e.Area.CursorDown()
	}
	e.Area.SetCursorColumn(targetCol)
	if reload {
		row := rowStart + e.Area.LineInfo().RowOffset
		// Keep the previous top exactly, including within a wrapped line.
		e.Area.SetHeight(max(1, min(height, row-top+1)))
	}
	e.Area.SetHeight(height)
}

func (e *Editor) view() string {
	if !e.inVisual() || e.Mode == "VISUAL_BLOCK" {
		return e.Area.View()
	}
	start, end, _ := e.selectionRange()
	area := e.Area
	display := area.Value()
	lines := strings.Split(display, "\n")
	startRow, startCol := e.displayPosition(start)
	endRow, endCol := e.displayPosition(end)
	if e.compactWindow {
		var startOK, endOK bool
		startRow, startCol, startOK = e.compactSelectionPosition(startRow, startCol)
		endRow, endCol, endOK = e.compactSelectionPosition(endRow, endCol)
		if !startOK || !endOK {
			return area.View()
		}
	} else {
		startRow -= e.displayFirst
		endRow -= e.displayFirst
	}
	x1, y1 := selectionCell(area, lines, len(display)+1, startRow, startCol)
	x2, y2 := selectionCell(area, lines, len(display)+1, endRow, endCol)
	// The widget's selection API also moves its cursor. Apply it only to the
	// render copy so the real cursor and viewport still follow the Vim head.
	area.SetVirtualCursor(false)
	area.BeginSelection(x1, y1)
	area.ExtendSelection(x2, y2)
	area.EndSelection()
	return area.View()
}

func selectionCell(area textarea.Model, lines []string, rowLimit, row, col int) (x, y int) {
	top := area.ScrollYOffset()
	if row < 0 {
		return 0, -top - 1
	}
	if row >= len(lines) {
		return 0, rowLimit - top
	}
	// Find the wrapped row without moving the cursor or changing its viewport.
	y = sort.Search(rowLimit, func(i int) bool {
		p := area.PositionAt(0, i-top)
		return p.Row > row || p.Row == row && p.Col > col
	}) - 1 - top
	p := area.PositionAt(0, y)
	line := []rune(lines[row])
	// PositionAt works in grapheme cells, including joined emoji.
	return ansi.StringWidth(string(line[p.Col:col])), y
}

// displayPosition maps a source rune offset into the sanitized display. It is
// used on cursor-only motions so render can reuse the cached full display
// string instead of rebuilding a near-limit note.
func (e *Editor) displayPosition(pos int) (row, col int) {
	pos = e.clampPos(pos)
	start := e.lineStart(pos)
	for _, r := range e.Text[:start] {
		if r == '\n' {
			row++
		}
	}
	cellCol, chunkStart := 0, start
	col = pos - start
	for i := start; i < pos; i++ {
		if e.Text[i] != '\t' {
			continue
		}
		text := strings.Map(displayRune, string(e.Text[chunkStart:i]))
		cellCol += ansi.StringWidth(text)
		spaces := 4 - cellCol%4
		col += spaces - 1
		cellCol += spaces
		chunkStart = i + 1
	}
	return row, col
}

// displayWindow bounds the display widget's input while keeping the complete
// buffer editable. Bubbles truncates at 10,000 logical lines regardless of
// MaxHeight. Overlapping windows leave room to scroll in either direction.
func displayWindow(display string, rows, target, height int) (string, int) {
	// Keep the textarea input bounded even for a very tall logical note. A
	// smaller overlap than the widget's 10,000-line ceiling also keeps reloads
	// from walking hundreds of memoized rows just to place the cursor.
	span := min(10000, max(64, 4*height))
	if rows <= span {
		return display, 0
	}
	stride := span / 4
	first := min(max(0, target/stride*stride-stride), rows-span)
	for range first {
		_, display, _ = strings.Cut(display, "\n")
	}
	if first+span < rows {
		rest := display
		for range span {
			_, rest, _ = strings.Cut(rest, "\n")
		}
		display = display[:len(display)-len(rest)-1]
	}
	return display, first
}

// wrappedPrefixHeight translates the viewport offset between overlapping
// windows. It moves the widget cursor, so call it only while reloading.
func (e *Editor) wrappedPrefixHeight(rows int) int {
	e.Area.MoveToBegin()
	rows = min(rows, e.Area.LineCount())
	height := 0
	for i := range rows {
		height += e.Area.LineInfo().Height
		if i+1 < rows {
			e.Area.CursorEnd()
			e.Area.CursorDown()
		}
	}
	return height
}

// displayRune returns a printable, single-cell stand-in for a rune the
// textarea sanitizer would drop or treat as a line break, and r otherwise.
// C0 controls, including a bare CR, use the Unicode control pictures (␛, ␌,
// ␍); DEL uses ␡; C1 controls and U+FFFD use ␦. Tab and LF are handled by
// the caller.
func displayRune(r rune) rune {
	if r == utf8.RuneError {
		return '␦'
	}
	return termtext.Visible(r)
}
func (e *Editor) beginInsert() {
	e.beginInsertFrom(e.snapshot())
}
func (e *Editor) beginInsertFrom(base editorSnapshot) {
	e.insertBase = base
	e.insertStart = e.snapshot()
	e.Mode = "INSERT"
	if e.Flavor == "traditional" {
		e.Mode = "ENTRY"
	}
}
func (e *Editor) Escape() {
	e.completion.Cancel()
	e.Selecting = false
	if e.Mode == "REPLACE" {
		e.finishReplace()
	}
	if e.Mode == "INSERT" || e.Mode == "ENTRY" {
		blockCaret := e.finishVisualBlockInput()
		before := []rune(e.insertStart.Text)
		after := e.Text
		at := e.insertStart.Pos
		recordable := false
		if at <= len(before) && at <= len(after) && string(before[:at]) == string(after[:at]) {
			suffix := before[at:]
			if len(after) >= at+len(suffix) && string(after[len(after)-len(suffix):]) == string(suffix) {
				recordable = true
				inserted := string(after[at : len(after)-len(suffix)])
				if e.pendingChangeMotion != "" {
					e.repeatChangeMotion = e.pendingChangeMotion
					e.repeatChangeCount = e.pendingChangeCount
					e.repeatChangeLine = e.pendingChangeLine
					e.repeatChangeText = inserted
					e.lastEdit = "change"
				} else {
					e.lastEdit = "insert:" + inserted
				}
			}
		}
		if !recordable && e.insertBase.Text != e.Value() {
			e.lastEdit = ""
		}
		e.pendingChangeMotion = ""
		e.pendingChangeCount = 0
		e.pendingChangeLine = false
		e.pushUndo(e.insertBase)
		if e.Flavor == "vim" {
			e.jumps.RecordInsert(e.jumpPosition())
		}
		e.Mode = "NORMAL"
		if e.Flavor == "traditional" {
			e.Mode = "COMMAND"
		} else if e.Pos > e.lineStart(e.Pos) {
			e.Pos = e.stepBackward(e.Pos)
		}
		if blockCaret >= 0 {
			e.Pos = blockCaret
		}
	} else if e.inVisual() {
		e.leaveVisual()
	}
	e.Prefix = ""
	e.Count = 0
	e.PendingCount = 0
	e.registers.selected, e.registers.selecting = 0, false
	e.render()
}
func (e *Editor) insert(s string) bool {
	if e.SingleLine {
		s = singleLineSearch(s)
	}
	if e.blockInput != nil && e.Mode == "INSERT" && !e.visualBlockInsertFits(s) {
		return false
	}
	pos := e.clampPos(e.Pos)
	a, b := pos, pos
	selected := false
	if e.Flavor == "traditional" && e.Selecting {
		if start, end, ok := e.selectionRange(); ok {
			a, b, pos, selected = start, end, start, true
		}
	}
	r := []rune(s)
	oldLen := len(e.Text)
	removed := b - a
	newLen := oldLen - removed + len(r)
	if runeBytes(e.Text)-runeBytes(e.Text[a:b])+runeBytes(r) > maxEditable {
		return false
	}
	changed := true
	if selected && removed == len(r) {
		changed = false
		for i := range r {
			if e.Text[a+i] != r[i] {
				changed = true
				break
			}
		}
	}
	if newLen > oldLen {
		e.Text = append(e.Text, make([]rune, newLen-oldLen)...)
		copy(e.Text[b+len(r)-removed:], e.Text[b:oldLen])
	} else {
		copy(e.Text[a+len(r):], e.Text[b:oldLen])
		e.Text = e.Text[:newLen]
	}
	copy(e.Text[a:a+len(r)], r)
	e.Selecting = false
	e.Pos = pos + len(r)
	if changed {
		e.touchRevision()
	}
	e.render()
	return true
}
func (e *Editor) insertWithUndo(s string) {
	before := e.snapshot()
	if !e.insert(s) {
		return
	}
	e.pushUndo(before)
	e.lastEdit = "insert:" + s
}
func (e *Editor) backspace() {
	if e.Flavor == "traditional" && e.Selecting {
		if a, b, ok := e.selectionRange(); ok {
			e.deleteRange(a, b)
			return
		}
		e.Selecting = false
	}
	e.Pos = e.clampPos(e.Pos)
	if e.Pos > 0 {
		e.deleteRange(e.stepBackward(e.Pos), e.Pos)
	}
}
func (e *Editor) deleteRange(a, b int) {
	e.Selecting = false
	if a < 0 {
		a = 0
	}
	if b > len(e.Text) {
		b = len(e.Text)
	}
	if b < a {
		a, b = b, a
	}
	e.Text = append(e.Text[:a], e.Text[b:]...)
	e.touchRevision()
	e.Pos = e.clampPos(a)
	e.render()
}

// deleteOperatorRange also removes the preceding break when deleting whole
// lines through an unterminated EOF. The register keeps the selected text.
func (e *Editor) deleteOperatorRange(a, b int, linewise bool) {
	if linewise && b == len(e.Text) && a > 0 && a < b && e.Text[b-1] != '\n' {
		a = e.prevBreakStart(a)
	}
	e.deleteRange(a, b)
	if linewise {
		e.Pos = e.firstNonblank(e.lineStart(min(e.Pos, e.lastLine())))
		e.render()
	}
}

func (e *Editor) lineStart(p int) int {
	p = e.boundPos(p)
	for p > 0 && e.Text[p-1] != '\n' {
		p--
	}
	return p
}
func (e *Editor) lineEnd(p int) int {
	p = e.boundPos(p)
	if e.isCRLFSecond(p) {
		return p - 1
	}
	for p < len(e.Text) && e.Text[p] != '\n' {
		p++
	}
	if p > 0 && p < len(e.Text) && e.Text[p-1] == '\r' {
		p--
	}
	return p
}
func (e *Editor) nextLine(p int) int {
	end := e.lineEnd(p)
	return end + e.lineBreakLenAt(end)
}
func (e *Editor) prevLine(p int) int {
	start := e.lineStart(p)
	if start == 0 {
		return 0
	}
	return e.lineStart(start - 1)
}
func wordClass(r rune) int {
	switch {
	case unicode.IsSpace(r):
		return 0
	case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_':
		return 1
	default:
		return 2
	}
}

// bigWordClass treats every non-blank run as one WORD, for W, B and E.
func bigWordClass(r rune) int {
	if unicode.IsSpace(r) {
		return 0
	}
	return 1
}

func (e *Editor) nextWord(p int, class func(rune) int) int {
	if p == len(e.Text) {
		return p
	}
	kind := class(e.Text[p])
	for p < len(e.Text) && class(e.Text[p]) == kind {
		p++
	}
	for p < len(e.Text) && unicode.IsSpace(e.Text[p]) {
		p++
	}
	return p
}

func (e *Editor) prevWord(p int, class func(rune) int) int {
	if p == 0 {
		return 0
	}
	p--
	for p > 0 && unicode.IsSpace(e.Text[p]) {
		p--
	}
	kind := class(e.Text[p])
	for p > 0 && class(e.Text[p-1]) == kind {
		p--
	}
	return p
}

func (e *Editor) endWord(p int, class func(rune) int) int {
	for p < len(e.Text) && unicode.IsSpace(e.Text[p]) {
		p++
	}
	if p == len(e.Text) {
		return p
	}
	kind := class(e.Text[p])
	for p+1 < len(e.Text) && class(e.Text[p+1]) == kind {
		p++
	}
	return p
}

// prevEndWord implements ge and gE. It first leaves the word under the
// cursor, then skips whitespace and lands on the final rune of the previous
// word. At a line boundary it steps to the previous line, preserving blank
// lines as Vim does.
func (e *Editor) prevEndWord(p int, class func(rune) int) int {
	p = e.clampPos(p)
	start, end := e.lineStart(p), e.lineEnd(p)
	if p >= end {
		q := end
		for q > start && class(e.Text[e.stepBackward(q)]) == 0 {
			q = e.stepBackward(q)
		}
		if q > start {
			return e.stepBackward(q)
		}
	}
	q := p
	if p < end && p > start && class(e.Text[p]) != 0 {
		kind := class(e.Text[p])
		for q > start && class(e.Text[e.stepBackward(q)]) == kind {
			q = e.stepBackward(q)
		}
	}
	for q > start && class(e.Text[e.stepBackward(q)]) == 0 {
		q = e.stepBackward(q)
	}
	if q <= start {
		if start > 0 {
			previous := e.prevLine(start)
			previousEnd := e.lineEnd(previous)
			if previousEnd == previous {
				return previous
			}
			q = previousEnd
			for q > previous && class(e.Text[e.stepBackward(q)]) == 0 {
				q = e.stepBackward(q)
			}
			if q > previous {
				return e.stepBackward(q)
			}
			return previous
		}
		return start
	}
	return e.stepBackward(q)
}

// innerWordRangeAt returns the Vim inner-word object at p using class for the
// Vim "word" or "WORD" definition. Notes keeps source offsets as runes, so
// this range is naturally Unicode-safe. Bound the scan to the current line:
// CRLF's carriage return is outside lineEnd and is never included.
func (e *Editor) innerWordRangeAt(p int, class func(rune) int) (a, b int, ok bool) {
	p = e.clampPos(p)
	start, end := e.lineStart(p), e.lineEnd(p)
	if p < start || p >= end {
		return 0, 0, false
	}
	kind := class(e.Text[p])
	a, b = p, e.stepForward(p)
	for a > start && class(e.Text[e.stepBackward(a)]) == kind {
		a = e.stepBackward(a)
	}
	for b < end && class(e.Text[b]) == kind {
		b = e.stepForward(b)
	}
	return a, b, a < b
}

// innerWordRange returns the standard Vim iw object at the cursor.
func (e *Editor) innerWordRange() (a, b int, ok bool) {
	return e.innerWordRangeAt(e.Pos, wordClass)
}

// wordObjectRange implements iw/aw and their WORD variants. A count on an
// inner object consumes the intervening whitespace and stops at the start of
// the final word, matching Vim's 2diw/2ciw behavior. An around object also
// consumes one trailing whitespace run, or a leading run at end of line.
func (e *Editor) wordObjectRange(p int, class func(rune) int, around bool, count int) (a, b int, ok bool) {
	a, b, ok = e.innerWordRangeAt(p, class)
	if !ok {
		return 0, 0, false
	}
	count = max(1, count)
	end := e.lineEnd(p)
	for i := 1; i < count; i++ {
		q := b
		for q < end && class(e.Text[q]) == 0 {
			q = e.stepForward(q)
		}
		if q >= end {
			b = end
			break
		}
		if around {
			_, next, found := e.innerWordRangeAt(q, class)
			if !found {
				break
			}
			b = next
		} else {
			b = q
		}
	}
	if !around {
		return a, b, a < b
	}
	q := b
	for q < end && class(e.Text[q]) == 0 {
		q = e.stepForward(q)
	}
	if q > b {
		b = q
		return a, b, a < b
	}
	start := e.lineStart(p)
	q = a
	for q > start {
		prev := e.stepBackward(q)
		if class(e.Text[prev]) != 0 {
			break
		}
		q = prev
	}
	a = q
	return a, b, a < b
}

func textObjectKey(prefix, key string) string {
	if prefix != "i" && prefix != "a" {
		return ""
	}
	if key == "b" {
		return prefix + "("
	}
	if key == "B" {
		return prefix + "{"
	}
	switch key {
	case "w", "W", "s", "p", "'", "\"", "`", "(", "[", "{", "<", ")", "]", "}", ">":
		return prefix + key
	}
	return ""
}

func isTextObjectMotion(motion string) bool {
	if len(motion) != 2 || (motion[0] != 'i' && motion[0] != 'a') {
		return false
	}
	return textObjectKey(motion[:1], motion[1:]) != ""
}

func (e *Editor) quoteObjectRange(p int, quote rune, around bool) (a, b int, ok bool) {
	start, end := e.lineStart(p), e.lineEnd(p)
	bestA, bestB := -1, -1
	for i := start; i < end; i = e.stepForward(i) {
		if e.Text[i] != quote || e.escaped(i, start) {
			continue
		}
		for j := e.stepForward(i); j < end; j = e.stepForward(j) {
			if e.Text[j] != quote || e.escaped(j, start) {
				continue
			}
			if p >= i && p <= j && (bestA < 0 || j-i < bestB-bestA) {
				bestA, bestB = i, j
			}
			break
		}
	}
	if bestA < 0 {
		return 0, 0, false
	}
	a, b = e.stepForward(bestA), bestB
	if around {
		a, b = bestA, e.stepForward(bestB)
	}
	return a, b, a < b
}

func (e *Editor) escaped(p, start int) bool {
	backslashes := 0
	for p > start {
		p = e.stepBackward(p)
		if e.Text[p] != '\\' {
			break
		}
		backslashes++
	}
	return backslashes%2 == 1
}

func bracketPairForObject(object string) (open, close rune, ok bool) {
	key := object[1:]
	switch key {
	case "(", ")", "b":
		return '(', ')', true
	case "[", "]":
		return '[', ']', true
	case "{", "}", "B":
		return '{', '}', true
	case "<", ">":
		return '<', '>', true
	default:
		return 0, 0, false
	}
}

func (e *Editor) bracketObjectRange(p int, open, close rune, around bool, count int) (a, b int, ok bool) {
	type pair struct{ a, b int }
	var stack []int
	var pairs []pair
	for i, r := range e.Text {
		switch r {
		case open:
			stack = append(stack, i)
		case close:
			if len(stack) == 0 {
				continue
			}
			a := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if p >= a && p <= i {
				pairs = append(pairs, pair{a, i})
			}
		}
	}
	if len(pairs) == 0 {
		return 0, 0, false
	}
	// The nearest pair is the innermost object. A count walks outward through
	// nested pairs, as in Vim's 2i( form.
	best := 0
	for i := 1; i < len(pairs); i++ {
		if pairs[i].b-pairs[i].a < pairs[best].b-pairs[best].a {
			best = i
		}
	}
	chosen := pairs[best]
	for level := 1; level < max(1, count); level++ {
		outer := -1
		for i, candidate := range pairs {
			if candidate.a < chosen.a && candidate.b > chosen.b &&
				(outer < 0 || candidate.b-candidate.a < pairs[outer].b-pairs[outer].a) {
				outer = i
			}
		}
		if outer < 0 {
			break
		}
		chosen = pairs[outer]
	}
	a, b = e.stepForward(chosen.a), chosen.b
	if around {
		a, b = chosen.a, e.stepForward(chosen.b)
	}
	return a, b, a < b
}

func (e *Editor) sentenceObjectRange(p int, around bool, count int) (a, b int, ok bool) {
	start, end := e.lineStart(p), e.lineEnd(p)
	if p < start || p >= end {
		return 0, 0, false
	}
	type sentence struct{ a, b int }
	var sentences []sentence
	s := start
	for i := start; i < end; i = e.stepForward(i) {
		r := e.Text[i]
		if r != '.' && r != '?' && r != '!' {
			continue
		}
		n := e.stepForward(i)
		if n < end && !unicode.IsSpace(e.Text[n]) {
			continue
		}
		sentences = append(sentences, sentence{s, n})
		s = n
		for s < end && unicode.IsSpace(e.Text[s]) {
			s = e.stepForward(s)
		}
	}
	if s < end {
		sentences = append(sentences, sentence{s, end})
	}
	chosen := -1
	for i, sentence := range sentences {
		if p >= sentence.a && p < sentence.b {
			chosen = i
			break
		}
	}
	if chosen < 0 {
		return 0, 0, false
	}
	last := min(len(sentences)-1, chosen+max(1, count)-1)
	a, b = sentences[chosen].a, sentences[last].b
	if around {
		q := b
		for q < end && unicode.IsSpace(e.Text[q]) {
			q = e.stepForward(q)
		}
		if q > b {
			b = q
		} else {
			for a > start && unicode.IsSpace(e.Text[e.stepBackward(a)]) {
				a = e.stepBackward(a)
			}
		}
	}
	return a, b, a < b
}

func (e *Editor) paragraphObjectRange(p int, around bool, count int) (a, b int, linewise, ok bool) {
	start := e.lineStart(p)
	for start > 0 {
		prev := e.prevLine(start)
		if e.emptyLine(prev) {
			break
		}
		start = prev
	}
	end := e.nextLine(start)
	for end < len(e.Text) && !e.emptyLine(end) {
		end = e.nextLine(end)
	}
	for n := 1; n < max(1, count) && end < len(e.Text); n++ {
		blank := end
		if !e.emptyLine(blank) {
			break
		}
		next := e.nextLine(blank)
		if next >= len(e.Text) || e.emptyLine(next) {
			break
		}
		end = next
		for end < len(e.Text) && !e.emptyLine(end) {
			end = e.nextLine(end)
		}
	}
	if around {
		if end < len(e.Text) && e.emptyLine(end) {
			end = e.nextLine(end)
		} else if start > 0 {
			start = e.prevLine(start)
		}
	}
	return start, end, true, start < end
}

func (e *Editor) textObjectRange(object string, count int) (a, b int, linewise, ok bool) {
	if !isTextObjectMotion(object) {
		return 0, 0, false, false
	}
	prefix, key := object[:1], object[1:]
	around := prefix == "a"
	switch key {
	case "w":
		a, b, ok = e.wordObjectRange(e.Pos, wordClass, around, count)
	case "W":
		a, b, ok = e.wordObjectRange(e.Pos, bigWordClass, around, count)
	case "s":
		a, b, ok = e.sentenceObjectRange(e.Pos, around, count)
	case "p":
		return e.paragraphObjectRange(e.Pos, around, count)
	case "'", "\"", "`":
		a, b, ok = e.quoteObjectRange(e.Pos, []rune(key)[0], around)
	default:
		open, close, found := bracketPairForObject(object)
		if !found {
			return 0, 0, false, false
		}
		a, b, ok = e.bracketObjectRange(e.Pos, open, close, around, count)
	}
	return a, b, false, ok
}

func (e *Editor) selectTextObject(object string, count int) bool {
	a, b, linewise, ok := e.textObjectRange(object, count)
	if !ok || a >= b {
		return false
	}
	e.VisualStart = a
	e.Pos = e.stepBackward(b)
	if linewise {
		e.Mode = "VISUAL_LINE"
	} else {
		e.Mode = "VISUAL"
	}
	e.render()
	return true
}

func matchingBracket(r rune) (open, close rune, opening bool, ok bool) {
	switch r {
	case '(', ')':
		return '(', ')', r == '(', true
	case '[', ']':
		return '[', ']', r == '[', true
	case '{', '}':
		return '{', '}', r == '{', true
	case '<', '>':
		return '<', '>', r == '<', true
	default:
		return 0, 0, false, false
	}
}

// matchingBracketPos resolves % on a delimiter, respecting nested delimiters
// of the same kind and preserving the original rune offset.
func (e *Editor) matchingBracketPos(p int) (int, bool) {
	p = e.clampPos(p)
	if p >= len(e.Text) {
		return p, false
	}
	open, close, opening, ok := matchingBracket(e.Text[p])
	if !ok {
		return p, false
	}
	if opening {
		depth := 1
		for q := e.stepForward(p); q < len(e.Text); q = e.stepForward(q) {
			switch e.Text[q] {
			case open:
				depth++
			case close:
				depth--
				if depth == 0 {
					return q, true
				}
			}
		}
		return p, false
	}
	depth := 1
	for q := e.stepBackward(p); q < len(e.Text); q = e.stepBackward(q) {
		switch e.Text[q] {
		case close:
			depth++
		case open:
			depth--
			if depth == 0 {
				return q, true
			}
		}
		if q == 0 {
			break
		}
	}
	return p, false
}

// wordMotionClass returns the class function for a word motion key.
func wordMotionClass(key string) func(rune) int {
	if key == "W" || key == "B" || key == "E" {
		return bigWordClass
	}
	return wordClass
}

func (e *Editor) emptyLine(p int) bool { return p >= len(e.Text) || e.lineEnd(p) == e.lineStart(p) }

// paragraphForward implements }: the next empty line after the current
// paragraph, or the end of the last line when no empty line follows.
func (e *Editor) paragraphForward(pos int, operator bool) int {
	l := e.lineStart(pos)
	for l < len(e.Text) && e.emptyLine(l) {
		l = e.nextLine(l)
	}
	for l < len(e.Text) && !e.emptyLine(l) {
		l = e.nextLine(l)
	}
	if l < len(e.Text) {
		return l
	}
	last := e.lastLine()
	end := e.lineEnd(last)
	if e.Flavor == "vim" && e.Mode != "INSERT" && e.Mode != "REPLACE" && !operator && end > last {
		end--
	}
	return end
}

// paragraphBackward implements {: the empty line before the current
// paragraph, or the start of the note.
func (e *Editor) paragraphBackward(pos int) int {
	l := e.lineStart(pos)
	for l > 0 && e.emptyLine(l) {
		l = e.prevLine(l)
	}
	for l > 0 && !e.emptyLine(l) {
		l = e.prevLine(l)
	}
	return l
}

// findChar implements f, F, t and T within the cursor's line. kind is the
// command letter, and repeat is set for ; and , so a repeated t or T skips
// the character it stopped in front of. It reports false when the line has
// fewer than count matches.
func (e *Editor) findChar(kind byte, ch rune, count int, from int, repeat bool) (int, bool) {
	start, end := e.lineStart(from), e.lineEnd(from)
	forward := kind == 'f' || kind == 't'
	step := 1
	if !forward {
		step = -1
	}
	p := from + step
	if repeat && (kind == 't' || kind == 'T') {
		p += step
	}
	for ; p >= start && p < end; p += step {
		if e.Text[p] == ch {
			count--
			if count == 0 {
				switch kind {
				case 't':
					return p - 1, true
				case 'T':
					return p + 1, true
				}
				return p, true
			}
		}
	}
	return from, false
}

// findMotion resolves "f"+char style motions and ; or , against the last one.
// It returns the find kind, the target and whether the character was found.
func (e *Editor) findMotion(motion string, count int, from int) (byte, int, bool) {
	repeat := motion == ";" || motion == ","
	if repeat {
		if e.lastFind == "" {
			return 0, from, false
		}
		last := e.lastFind
		if motion == "," {
			flip := map[byte]byte{'f': 'F', 'F': 'f', 't': 'T', 'T': 't'}
			last = string(flip[last[0]]) + last[1:]
		}
		motion = last
	}
	if !isFindMotion(motion) {
		return 0, from, false
	}
	ch, _ := utf8.DecodeRuneInString(motion[1:])
	target, ok := e.findChar(motion[0], ch, max(1, count), from, repeat)
	return motion[0], target, ok
}

func isFindMotion(motion string) bool {
	return len(motion) > 1 && strings.ContainsRune("fFtT", rune(motion[0]))
}

func (e *Editor) firstNonblank(start int) int {
	end := e.lineEnd(start)
	for start < end && (e.Text[start] == ' ' || e.Text[start] == '\t') {
		start++
	}
	return start
}

func (e *Editor) lastLine() int {
	end := len(e.Text)
	if end > 0 && e.Text[end-1] == '\n' {
		end--
	}
	return e.lineStart(end)
}

func (e *Editor) jumpLine(line int) {
	last := e.lastLine()
	pos := last
	if line > 0 {
		pos = 0
		for i := 1; i < line && pos < last; i++ {
			pos = e.nextLine(pos)
		}
	}
	e.Pos = e.firstNonblank(pos)
	e.render()
}

// motion calculates a position without changing the buffer or repainting it.
// Operators may use a line end as an exclusive range, even in Vim mode.
func (e *Editor) motion(key string, count int, operator bool) int {
	pos := e.Pos
	last := e.lastLine()
	vim := e.Flavor == "vim" && e.Mode != "INSERT" && e.Mode != "REPLACE"
	if key == "ge" || key == "gE" {
		for i := 0; i < count; i++ {
			pos = e.prevEndWord(pos, wordMotionClass(key[1:]))
		}
		return pos
	}
	if key == "%" {
		if target, ok := e.matchingBracketPos(pos); ok {
			return target
		}
		return pos
	}
	switch key {
	case "ctrl+f", "ctrl+b", "ctrl+d", "ctrl+u":
		page := max(1, e.Area.Height()-1)
		if key == "ctrl+d" || key == "ctrl+u" {
			page = max(1, page/2)
		}
		count = min(count*page, len(e.Text)+1)
		if key == "ctrl+f" || key == "ctrl+d" {
			key = "j"
		} else {
			key = "k"
		}
	case "$":
		for i := 1; i < count && pos < last; i++ {
			pos = e.nextLine(pos)
		}
		start := e.lineStart(pos)
		pos = e.lineEnd(pos)
		if vim && !operator && start < pos {
			pos--
		}
		return pos
	case "_":
		for i := 1; i < count && e.lineStart(pos) < last; i++ {
			pos = e.nextLine(pos)
		}
		return e.firstNonblank(e.lineStart(pos))
	case "|":
		// Columns count characters; a tab is one column.
		start, end := e.lineStart(pos), e.lineEnd(pos)
		if vim && !operator && end > start {
			end--
		}
		return min(start+count-1, end)
	}
	if isFindMotion(key) || key == ";" || key == "," {
		_, target, _ := e.findMotion(key, count, pos)
		return target
	}
	for i := 0; i < count; i++ {
		before := pos
		switch key {
		case "space":
			end := e.lineEnd(pos)
			if pos < end && (operator || pos < end-1) {
				pos = e.stepForward(pos)
			} else if e.lineStart(pos) < last {
				pos = e.nextLine(pos)
			}
		case "backspace", "ctrl+h":
			if start := e.lineStart(pos); pos > start {
				pos = e.stepBackward(pos)
			} else if start > 0 {
				previous := e.prevLine(start)
				pos = max(previous, e.lineEnd(previous)-1)
			}
		case "h", "left":
			if pos > 0 && (!vim || pos > e.lineStart(pos)) {
				pos = e.stepBackward(pos)
			}
		case "l", "right":
			if vim {
				if end := e.lineEnd(pos); pos < end-1 || operator && pos < end {
					pos = e.stepForward(pos)
				}
			} else if pos < len(e.Text) {
				pos = e.stepForward(pos)
			}
		case "j", "down", "k", "up", "ctrl+p":
			start := e.lineStart(pos)
			to := e.prevLine(pos)
			if key == "j" || key == "down" {
				if e.lineEnd(pos) == len(e.Text) || vim && start >= last {
					return pos
				}
				to = e.nextLine(pos)
			} else if start == 0 {
				return pos
			}
			end := e.lineEnd(to)
			if vim && to < end {
				end--
			}
			pos = min(to+pos-start, end)
		case "w", "W":
			pos = e.nextWord(pos, wordMotionClass(key))
			if vim && !operator && pos == len(e.Text) {
				pos = max(last, e.lineEnd(last)-1)
			}
		case "b", "B":
			pos = e.prevWord(pos, wordMotionClass(key))
		case "e", "E":
			pos = e.endWord(min(pos+1, len(e.Text)), wordMotionClass(key))
			if vim && !operator && pos == len(e.Text) {
				pos = max(last, e.lineEnd(last)-1)
			}
		case "0":
			pos = e.lineStart(pos)
		case "^":
			pos = e.firstNonblank(e.lineStart(pos))
		case "}":
			pos = e.paragraphForward(pos, operator)
		case "{":
			pos = e.paragraphBackward(pos)
		case "+", "enter":
			if e.lineStart(pos) < last {
				pos = e.firstNonblank(e.nextLine(pos))
			}
		case "-":
			if start := e.lineStart(pos); start > 0 {
				pos = e.firstNonblank(e.prevLine(start))
			}
		}
		if pos == before {
			break
		}
	}
	return pos
}

func (e *Editor) move(key string, count int) {
	e.Pos = e.motion(key, max(1, count), false)
	e.render()
}
func (e *Editor) UndoEdit() {
	if len(e.Undo) == 0 {
		return
	}
	s := e.Undo[len(e.Undo)-1]
	e.Undo[len(e.Undo)-1] = editorSnapshot{}
	e.Undo = e.Undo[:len(e.Undo)-1]
	e.undoBytes -= snapshotBytes(s)
	before := e.snapshot()
	e.appendRedo(before)
	e.replaceText(s.Text, s.Pos)
	e.translateJumpPositions(before.Text)
}

// undoEntry keeps Traditional entry mode active while undoing the current
// typing group. Once that group is empty, it falls back to the previous
// command-level edit. Resetting the entry base makes the next group undoable
// independently without leaving the entry field.
func (e *Editor) undoEntry() bool {
	if e.Value() != e.insertBase.Text {
		e.replaceText(e.insertBase.Text, e.insertBase.Pos)
		base := e.snapshot()
		e.insertBase, e.insertStart = base, base
		return true
	}
	if len(e.Undo) == 0 {
		return false
	}
	e.UndoEdit()
	base := e.snapshot()
	e.insertBase, e.insertStart = base, base
	return true
}

func (e *Editor) RedoEdit() {
	if len(e.Redo) == 0 {
		return
	}
	s := e.Redo[len(e.Redo)-1]
	e.Redo[len(e.Redo)-1] = editorSnapshot{}
	e.Redo = e.Redo[:len(e.Redo)-1]
	e.redoBytes -= snapshotBytes(s)
	before := e.snapshot()
	e.appendUndo(before)
	e.replaceText(s.Text, s.Pos)
	e.translateJumpPositions(before.Text)
}

// lineStartAt returns the start of 1-based line n, or the last line.
func (e *Editor) lineStartAt(n int) int {
	last := e.lastLine()
	pos := 0
	for i := 1; i < n && pos < last; i++ {
		pos = e.nextLine(pos)
	}
	return pos
}

// linesCovering widens [a, b) to whole lines. An exclusive end at the start
// of a line leaves that line out, as Vim does for motions such as }.
func (e *Editor) linesCovering(a, b int) (int, int) {
	lastChar := a
	if b > a {
		lastChar = e.stepBackward(b)
	}
	return e.lineStart(a), e.nextLine(e.lineStart(lastChar))
}

// operatorRange returns the text an operator covers with motion. ok is false
// for an unknown motion or a character search that found nothing.
func (e *Editor) operatorRange(op, motion string, count int) (a, b int, linewise, ok bool) {
	switch motion {
	case "+", "enter":
		motion = "j"
	case "-":
		motion = "k"
	case "ctrl+p":
		motion = "k"
	case "_":
		motion = op
	}
	a = e.Pos
	switch motion {
	case "H", "M", "L":
		target := e.lineStart(e.screenMotionPosition(motion, count))
		start := e.lineStart(a)
		return min(start, target), e.nextLine(max(start, target)), true, true
	case op, "j", "k", "G", "gg":
		a = e.lineStart(e.Pos)
		switch motion {
		case "k":
			b = e.nextLine(e.Pos)
			for i := 0; i < count && a > 0; i++ {
				a = e.prevLine(a)
			}
		case "G":
			b = len(e.Text)
		case "gg":
			target := e.lineStartAt(count)
			a, b = min(a, target), e.nextLine(max(a, target))
		default:
			lines := count
			if motion == "j" {
				lines++
			}
			b = a
			for i := 0; i < lines && b < len(e.Text); i++ {
				b = e.nextLine(b)
			}
		}
		return a, b, true, true
	case "h", "l", "space", "backspace", "ctrl+h", "w", "W", "b", "B", "e", "E", "ge", "gE", "0", "^", "$", "{", "}", "|", "%":
		b = e.motion(motion, count, true)
		if (motion == "e" || motion == "E") && b < len(e.Text) {
			b++
		}
		if motion == "%" && b != a {
			target := b
			if target < a {
				a, b = target, e.stepForward(a)
			} else {
				b = e.stepForward(target)
			}
		}
		if (motion == "w" || motion == "W") && a < len(e.Text) && !unicode.IsSpace(e.Text[a]) {
			if count == 1 && op == "c" {
				b = min(e.endWord(a, wordMotionClass(motion))+1, len(e.Text))
			} else {
				lastWord := e.motion(motion, count-1, true)
				b = min(b, e.lineEnd(lastWord))
			}
		}
	case "iw", "aw", "iW", "aW", "is", "as", "ip", "ap", `i"`, `a"`, "i'", "a'", "i`", "a`", "i(", "a(", "i[", "a[", "i{", "a{", "i<", "a<":
		return e.textObjectRange(motion, count)
	default:
		kind, target, found := e.findMotion(motion, count, e.Pos)
		if !found {
			return 0, 0, false, false
		}
		b = target
		if kind == 'f' || kind == 't' {
			b = target + 1 // forward searches include the target
		}
	}
	if a > b {
		a, b = b, a
	}
	return a, b, false, true
}

func (e *Editor) operation(op, motion string, count int) {
	before := e.snapshot()
	a, b, linewise, ok := e.operatorRange(op, motion, count)
	if !ok {
		return
	}
	if op == ">" || op == "<" {
		if !linewise {
			a, b = e.linesCovering(a, b)
		}
		e.shiftLines(a, b, op == ">", 1)
		e.Pos = e.firstNonblank(e.lineStart(a))
		e.render()
		e.pushUndo(before)
		e.lastEdit, e.lastCount = op+motion, count
		return
	}
	if a == b {
		if op == "c" {
			e.pendingChangeMotion = motion
			e.pendingChangeCount = count
			e.beginInsertFrom(before)
		}
		return
	}
	registered := string(e.Text[a:b])
	e.recordRegister(registered, linewise, op == "y")
	if op == "d" || op == "c" {
		if op == "d" {
			e.deleteOperatorRange(a, b, linewise)
			// Vim keeps the normal cursor on the preceding character when an
			// inner object removed the rest of a non-empty line.
			if motion == "iw" && e.Pos >= e.lineEnd(e.Pos) {
				lineStart, lineEnd := e.lineStart(e.Pos), e.lineEnd(e.Pos)
				if lineEnd > lineStart {
					e.Pos = e.stepBackward(lineEnd)
					e.render()
				}
			}
		} else {
			e.deleteRange(a, b)
		}
		e.lastEdit = op + motion
		e.lastCount = count
		if op == "c" {
			if linewise {
				if suffix := trailingNewline(registered); suffix != "" {
					e.insert(suffix)
					e.Pos = a
					e.render()
				}
			}
			e.pendingChangeMotion = motion
			e.pendingChangeCount = count
			e.beginInsertFrom(before)
		} else {
			e.pushUndo(before)
		}
	}
}

// caseOperation applies gu, gU or g~ using the same motion and text-object
// ranges as delete/change. It keeps the edit atomic so u and . see one step.
func (e *Editor) caseOperation(op, motion string, count int) {
	before := e.snapshot()
	a, b, _, ok := e.operatorRange(op, motion, count)
	if !ok || a == b {
		return
	}
	if !e.applyCase(op, a, b) {
		return
	}
	e.Pos = e.clampPos(a)
	e.render()
	e.pushUndo(before)
	e.lastEdit = "g" + op + motion
	e.lastCount = count
}

// shiftWidth is one indent level for >, < and their Visual forms. Two spaces
// nest a Markdown list item under "- ".
const shiftWidth = "  "

// shiftLines indents (right) or unindents each non-empty line in the
// line-aligned range [a, b) by times levels. Unindenting removes a leading tab
// or up to len(shiftWidth) spaces per level. It reports whether text changed.
func (e *Editor) shiftLines(a, b int, right bool, times int) bool {
	times = max(1, times)
	if right {
		// Count the affected non-empty lines before allocating the output. A
		// counted Visual shift (and its dot-repeat) must be rejected atomically
		// when its aggregate growth would exceed the editor byte budget.
		nonEmpty := 0
		for p := a; p < b && p < len(e.Text); {
			start, next := p, e.nextLine(p)
			if e.lineEnd(p) > start {
				nonEmpty++
			}
			if next == p {
				break
			}
			p = next
		}
		available := maxEditable - runeBytes(e.Text)
		if times > maxEditable/len(shiftWidth) {
			return false
		}
		growthPerLine := len(shiftWidth) * times
		if nonEmpty > 0 && (available < 0 || growthPerLine > available/nonEmpty) {
			return false
		}
	}
	var out []rune
	changed := false
	for p := a; p < b && p < len(e.Text); {
		start, end, next := p, e.lineEnd(p), e.nextLine(p)
		line := e.Text[start:next]
		switch {
		case right && end > start:
			out = append(out, []rune(strings.Repeat(shiftWidth, times))...)
			changed = true
		case !right:
			cut := 0
			for range times {
				if cut < len(line) && line[cut] == '\t' {
					cut++
					continue
				}
				for n := 0; n < len(shiftWidth) && cut < len(line) && line[cut] == ' '; n++ {
					cut++
				}
			}
			line = line[cut:]
			changed = changed || cut > 0
		}
		out = append(out, line...)
		if next == p {
			break
		}
		p = next
	}
	if !changed {
		return false
	}
	b = min(b, len(e.Text))
	e.Text = append(append(append([]rune{}, e.Text[:a]...), out...), e.Text[b:]...)
	e.rev++
	return true
}

// joinLines implements J: join count lines (at least two) at the cursor. Each
// join removes the line break and the next line's indent and adds one space,
// except after trailing whitespace, before ")" or with an empty line.
func (e *Editor) joinLines(count int) bool {
	changed := false
	for i := 1; i < max(2, count); i++ {
		end := e.lineEnd(e.Pos)
		n := e.lineBreakLenAt(end)
		if n == 0 || end+n >= len(e.Text) {
			break // no following line; a final newline is not one
		}
		q := end + n
		for q < len(e.Text) && (e.Text[q] == ' ' || e.Text[q] == '\t') {
			q++
		}
		sep := " "
		if end == e.lineStart(end) || e.Text[end-1] == ' ' || e.Text[end-1] == '\t' || q == e.lineEnd(q) || e.Text[q] == ')' {
			sep = ""
		}
		e.Text = append(append(append([]rune{}, e.Text[:end]...), []rune(sep)...), e.Text[q:]...)
		e.rev++
		e.Pos = end
		changed = true
	}
	if end := e.lineEnd(e.Pos); e.Pos == end && end > e.lineStart(end) {
		e.Pos = e.stepBackward(end)
	}
	return changed
}

func (e *Editor) repeatSelectionRange(count int, linewise bool) (int, int) {
	if !linewise {
		a := e.clampPos(e.Pos)
		b := a
		for i := 0; i < count && b < len(e.Text); i++ {
			b = e.stepForward(b)
		}
		return a, b
	}
	a := e.lineStart(e.Pos)
	b := a
	for i := 0; i < count; i++ {
		b = e.nextLine(b)
	}
	return a, b
}
func (e *Editor) handleNormal(k string) bool {
	if !e.AwaitingChar() && len(k) == 1 && (k[0] >= '1' && k[0] <= '9' || k[0] == '0' && e.Count > 0) {
		e.Count = min(e.Count*10+int(k[0]-'0'), 1_000_000)
		return false
	}
	hadCount := e.Count > 0
	count := e.Count
	if count == 0 {
		count = 1
	}
	e.Count = 0
	if e.Prefix != "" {
		prefix := e.Prefix
		e.Prefix = ""
		if prefix == "z" {
			if e.PendingCount > 0 && (k == "z" || k == "t" || k == "b") {
				e.jumpScrollLine(e.PendingCount)
			}
			e.PendingCount = 0
			e.handleScrollMotion("z"+k, count)
			return false
		}
		if prefix == "g" {
			switch k {
			case "g":
				e.jumpLine(max(1, e.PendingCount))
			case "v":
				if !e.inVisual() {
					e.reselectVisual()
				}
			case "e", "E":
				e.move("g"+k, max(1, e.PendingCount))
			case "J":
				before := e.snapshot()
				lines := max(2, e.PendingCount)
				e.PendingCount = 0
				if e.inVisual() {
					a, b, _ := e.selectionRange()
					a, b = e.linesCovering(a, b)
					lines = max(2, e.selectionLength(a, b, true))
					e.leaveVisual()
					e.Pos = a
				}
				changed := e.joinLinesNoSpace(lines)
				if changed {
					e.pushUndo(before)
					e.lastEdit, e.lastCount = "gJ", lines
				}
				e.render()
				return changed
			case "u", "U", "~":
				if e.inVisual() {
					e.PendingCount = 0
					return e.visualCase(k)
				}
				e.Prefix = "g" + k
				e.PendingCount = max(1, e.PendingCount)
				return false
			}
			e.PendingCount = 0
			return false
		}
		if isOperator(prefix) {
			total := min(count*max(1, e.PendingCount), len(e.Text)+1)
			if k == "g" || k == "f" || k == "F" || k == "t" || k == "T" || k == "i" || k == "a" {
				// gg and character searches take one more key.
				e.Prefix, e.PendingCount = prefix+k, total
				return false
			}
			e.operation(prefix, k, total)
			e.PendingCount = 0
			return true
		}
		if len(prefix) == 2 && isOperator(prefix[:1]) {
			op, sub := prefix[:1], prefix[1:]
			total := min(count*max(1, e.PendingCount), len(e.Text)+1)
			e.PendingCount = 0
			if sub == "g" {
				if k == "g" {
					e.operation(op, "gg", total)
					return true
				}
				if k == "e" || k == "E" {
					e.operation(op, "g"+k, total)
					return true
				}
				return false
			}
			if sub == "i" {
				object := textObjectKey(sub, k)
				if object != "" {
					e.operation(op, object, total)
				}
				return object != ""
			}
			if sub == "a" {
				object := textObjectKey(sub, k)
				if object != "" {
					e.operation(op, object, total)
				}
				return object != ""
			}
			if ch, ok := findKeyRune(k); ok {
				e.lastFind = sub + string(ch)
				e.operation(op, e.lastFind, total)
				return true
			}
			return false
		}
		if len(prefix) == 2 && prefix[0] == 'g' && strings.ContainsRune("uU~", rune(prefix[1])) {
			op := string(prefix[1])
			total := min(count*max(1, e.PendingCount), len(e.Text)+1)
			e.PendingCount = 0
			if e.inVisual() && (k == "u" || k == "U" || k == "~") {
				return e.visualCase(k)
			}
			if k == "i" || k == "a" {
				e.Prefix = prefix + k
				e.PendingCount = total
				return false
			}
			if k == op {
				e.caseOperation(op, op, total)
				return true
			}
			e.caseOperation(op, k, total)
			return true
		}
		if len(prefix) == 3 && prefix[0] == 'g' && strings.ContainsRune("uU~", rune(prefix[1])) && (prefix[2] == 'i' || prefix[2] == 'a') {
			op := string(prefix[1])
			total := min(count*max(1, e.PendingCount), len(e.Text)+1)
			e.PendingCount = 0
			object := textObjectKey(prefix[2:], k)
			if object != "" {
				e.caseOperation(op, object, total)
			}
			return object != ""
		}
		if prefix == "i" || prefix == "a" {
			object := textObjectKey(prefix, k)
			total := max(1, count*max(1, e.PendingCount))
			e.PendingCount = 0
			if object != "" && e.inVisual() {
				e.selectTextObject(object, total)
			}
			return object != ""
		}
		if prefix == "f" || prefix == "F" || prefix == "t" || prefix == "T" {
			n := max(1, e.PendingCount)
			e.PendingCount = 0
			if ch, ok := findKeyRune(k); ok {
				e.lastFind = prefix + string(ch)
				e.move(e.lastFind, n)
			}
			return false
		}
		if prefix == "r" && k == "space" {
			k = " "
		}
		if prefix == "r" && e.inVisual() {
			e.PendingCount = 0
			if replacement := []rune(k); len(replacement) == 1 {
				return e.visualReplace(replacement[0])
			}
			return false
		}
		if replacement := []rune(k); prefix == "r" && len(replacement) == 1 {
			end := e.Pos + max(1, e.PendingCount)
			if end <= e.lineEnd(e.Pos) {
				before := e.snapshot()
				changed := false
				for pos := e.Pos; pos < end; pos++ {
					if e.Text[pos] != replacement[0] {
						e.Text[pos] = replacement[0]
						changed = true
					}
				}
				e.Pos = end - 1
				if changed {
					e.rev++
					e.pushUndo(before)
					e.lastEdit = "r" + k
					e.lastCount = max(1, e.PendingCount)
				}
				e.render()
			}
		}
		e.PendingCount = 0
		return false
	}
	if e.handleScrollMotion(k, count) {
		return false
	}
	if k == "z" {
		e.Prefix, e.PendingCount = "z", 0
		if hadCount {
			e.PendingCount = count
		}
		return false
	}
	if e.inVisual() {
		if handled, changed := e.handleVisual(k, count); handled {
			return changed
		}
	}
	switch k {
	case "g", "d", "c", "y", ">", "<", "f", "F", "t", "T":
		e.Prefix = k
		e.PendingCount = count
	case "h", "j", "k", "l", "left", "right", "up", "down", "space", "backspace", "ctrl+h", "ctrl+p", "w", "b", "e", "W", "B", "E", "0", "^", "$", "{", "}", "+", "-", "_", "|", "%", "enter", ";", ",", "ctrl+f", "ctrl+b", "ctrl+d", "ctrl+u":
		e.move(k, count)
	case "X":
		e.operation("d", "h", count)
	case "s":
		e.operation("c", "l", count)
	case "S":
		e.operation("c", "c", count)
	case "~":
		if start, end := e.Pos, e.lineEnd(e.Pos); start < end {
			before := e.snapshot()
			stop := min(end, start+count)
			e.applyCase("~", start, stop)
			e.Pos = stop
			if e.Pos == end && end > e.lineStart(end) {
				e.Pos = e.stepBackward(end)
			}
			e.render()
			e.pushUndo(before)
			e.lastEdit, e.lastCount = "~", count
		}
	case "J":
		before := e.snapshot()
		if e.joinLines(count) {
			e.pushUndo(before)
			e.lastEdit, e.lastCount = "J", count
		}
		e.render()
	case "ctrl+a", "ctrl+x":
		if e.Flavor == "vim" {
			before := e.snapshot()
			delta := count
			if k == "ctrl+x" {
				delta = -delta
			}
			if e.changeNumber(delta) {
				e.render()
				e.pushUndo(before)
				e.lastEdit, e.lastCount = k, count
				return true
			}
		}
	case "G":
		line := 0
		if hadCount {
			line = count
		}
		e.jumpLine(line)
	case "r":
		e.Prefix, e.PendingCount = k, count
	case "R":
		e.beginReplace()
	case "D":
		e.operation("d", "$", count)
	case "C":
		e.operation("c", "$", count)
	case "Y":
		e.operation("y", "y", count)
	case "i":
		e.beginInsert()
	case "a":
		if e.Pos < e.lineEnd(e.Pos) {
			e.Pos++
		}
		e.beginInsert()
	case "I":
		e.Pos = e.firstNonblank(e.lineStart(e.Pos))
		e.beginInsert()
	case "A":
		e.Pos = e.lineEnd(e.Pos)
		e.beginInsert()
	case "o":
		before := e.snapshot()
		nl := e.newlineFor(e.Pos)
		e.Pos = e.lineEnd(e.Pos)
		e.insert(nl)
		e.beginInsertFrom(before)
	case "O":
		before := e.snapshot()
		nl := e.newlineFor(e.Pos)
		start := e.lineStart(e.Pos)
		e.Pos = start
		e.insert(nl)
		e.Pos = start
		e.render()
		e.beginInsertFrom(before)
	case "x":
		before := e.snapshot()
		if end := e.lineEnd(e.Pos); e.Pos < end {
			to := min(end, e.Pos+count)
			e.recordRegister(string(e.Text[e.Pos:to]), false, false)
			e.deleteRange(e.Pos, to)
			if e.Pos > e.lineStart(e.Pos) && e.Pos == e.lineEnd(e.Pos) {
				e.Pos--
				e.render()
			}
			e.pushUndo(before)
			e.lastEdit, e.lastCount = "x", count
		}
	case "p", "P":
		register := e.registerForPut()
		if register.text != "" {
			before := e.snapshot()
			text := register.text
			// Limit repeat counts to the maximum editor size.
			count = min(count, max(1, maxEditable/len(text)))
			nl := e.newlineFor(e.Pos)
			prepended := false
			if register.linewise {
				if k == "p" {
					e.Pos = e.nextLine(e.Pos)
				} else {
					e.Pos = e.lineStart(e.Pos)
				}
				if !strings.HasSuffix(text, "\n") {
					if e.Pos < len(e.Text) || e.Pos > 0 && e.Text[e.Pos-1] == '\n' {
						text = strings.Repeat(text+nl, count)
					} else if count > 1 {
						text = strings.Repeat(text+nl, count-1) + text
					}
				} else {
					text = strings.Repeat(text, count)
				}
				if e.Pos == len(e.Text) && e.Pos > 0 && e.Text[e.Pos-1] != '\n' {
					text = nl + strings.TrimSuffix(text, trailingNewline(text))
					prepended = true
				}
			} else {
				if k == "p" && e.Pos < e.lineEnd(e.Pos) {
					e.Pos++
				}
				text = strings.Repeat(text, count)
			}
			start := e.Pos
			e.insert(text)
			if register.linewise {
				if prepended {
					start += len([]rune(nl))
				}
				e.Pos = e.firstNonblank(start)
			} else if e.Pos > start {
				e.Pos = e.stepBackward(e.Pos)
			}
			e.render()
			e.pushUndo(before)
			e.lastEdit, e.lastCount = k, count
		}
	case "u":
		e.UndoEdit()
	case "ctrl+r":
		e.RedoEdit()
	case "v":
		e.VisualStart = e.Pos
		e.Mode = "VISUAL"
		e.render()
	case "V":
		e.VisualStart = e.Pos
		e.Mode = "VISUAL_LINE"
		e.render()
	case ".":
		if e.lastEdit != "" {
			last := e.lastEdit
			if last == "change" {
				motion, n, inserted := e.repeatChangeMotion, e.repeatChangeCount, e.repeatChangeText
				if motion == "visual" {
					before := e.snapshot()
					a, b := e.repeatSelectionRange(n, e.repeatChangeLine)
					suffix := ""
					if e.repeatChangeLine {
						suffix = trailingNewline(string(e.Text[a:b]))
					}
					e.deleteRange(a, b)
					if suffix != "" {
						e.insert(suffix)
						e.Pos = a
					}
					e.pendingChangeMotion = "visual"
					e.pendingChangeCount = n
					e.pendingChangeLine = e.repeatChangeLine
					e.beginInsertFrom(before)
				} else {
					e.operation("c", motion, n)
				}
				if e.Mode == "INSERT" || e.Mode == "ENTRY" {
					e.insert(normalizeNewlines(inserted, e.newlineFor(e.Pos)))
					e.Escape()
				}
			} else if op, ok := strings.CutPrefix(last, "visual-case:"); ok {
				before := e.snapshot()
				a, b := e.repeatSelectionRange(e.repeatChangeCount, e.repeatChangeLine)
				e.applyCase(op, a, b)
				e.Pos = a
				e.render()
				e.pushUndo(before)
			} else if rep, ok := strings.CutPrefix(last, "visual-r:"); ok {
				before := e.snapshot()
				a, b := e.repeatSelectionRange(e.repeatChangeCount, e.repeatChangeLine)
				e.applyReplace([]rune(rep)[0], a, b)
				e.Pos = a
				e.render()
				e.pushUndo(before)
			} else if op, ok := strings.CutPrefix(last, "visual-shift:"); ok {
				before := e.snapshot()
				a, b := e.repeatSelectionRange(e.repeatChangeCount, true)
				e.shiftLines(a, b, op == ">", max(1, e.lastCount))
				e.Pos = e.firstNonblank(a)
				e.render()
				e.pushUndo(before)
			} else if last == "visual-delete" {
				before := e.snapshot()
				a, b := e.repeatSelectionRange(e.repeatChangeCount, e.repeatChangeLine)
				if a < b {
					e.recordRegister(string(e.Text[a:b]), e.repeatChangeLine, false)
					e.deleteOperatorRange(a, b, e.repeatChangeLine)
					e.pushUndo(before)
				}
			} else if strings.HasPrefix(last, "insert:") {
				e.insertWithUndo(normalizeNewlines(strings.TrimPrefix(last, "insert:"), e.newlineFor(e.Pos)))
			} else if input, ok := strings.CutPrefix(last, "replace:"); ok {
				e.beginReplace()
				e.Paste(input)
				e.Escape()
			} else {
				if !hadCount {
					count = max(1, e.lastCount)
				}
				switch {
				case len(last) > 1 && isOperator(last[:1]):
					// Operators replay their recorded motion, which may be more than
					// one key (gg, f, t) or a ; or , relative to the last search.
					e.operation(last[:1], last[1:], min(count, len(e.Text)+1))
				case len(last) > 2 && last[0] == 'g' && strings.ContainsRune("uU~", rune(last[1])):
					e.caseOperation(string(last[1]), last[2:], min(count, len(e.Text)+1))
				case len(last) > 1 && last[0] == 'r':
					e.Count = count
					e.handleNormal("r")
					e.handleNormal(last[1:])
				case last == "gJ":
					e.Count = count
					e.handleNormal("g")
					e.handleNormal("J")
				default:
					e.Count = count
					e.handleNormal(last)
				}
			}
		}
	}
	return false
}
func (e *Editor) inVisual() bool {
	return e.Mode == "VISUAL" || e.Mode == "VISUAL_LINE" || e.Mode == "VISUAL_BLOCK"
}

func isOperator(k string) bool { return k == "d" || k == "c" || k == "y" || k == ">" || k == "<" }

// AwaitingChar reports whether the next key is a literal character for r, f,
// F, t or T (also after an operator), so the model must pass it through
// instead of treating it as a command such as / or :.
func (e *Editor) AwaitingChar() bool {
	p := e.Prefix
	if len(p) == 2 && isOperator(p[:1]) {
		p = p[1:]
	}
	return p == "r" || p == "f" || p == "F" || p == "t" || p == "T" || p == "m" || p == "`" || p == "'"
}

// findKeyRune returns the character a key types after f, t or r.
func findKeyRune(k string) (rune, bool) {
	switch k {
	case "space":
		return ' ', true
	case "tab":
		return '\t', true
	}
	if r := []rune(k); len(r) == 1 {
		return r[0], true
	}
	return 0, false
}

// lineCol returns p's 0-based line and column.
func (e *Editor) lineCol(p int) (int, int) {
	start := e.lineStart(p)
	line := 0
	for _, r := range e.Text[:start] {
		if r == '\n' {
			line++
		}
	}
	return line, p - start
}

// posAt returns the position of line and column, clamped to the note.
func (e *Editor) posAt(line, col int) int {
	start := e.lineStartAt(line + 1)
	end := e.lineEnd(start)
	if end > start {
		end = e.stepBackward(end)
	}
	return min(start+col, end)
}

// reselectVisual implements gv.
func (e *Editor) reselectVisual() {
	v := e.lastVisual
	if !v.set {
		return
	}
	e.VisualStart = e.posAt(v.startLine, v.startCol)
	e.Pos = e.posAt(v.endLine, v.endCol)
	e.Mode = v.mode
	e.render()
}

// leaveVisual remembers the selection for gv and returns to the flavor's
// command mode: Normal for Vim and Command for Traditional.
func (e *Editor) leaveVisual() {
	sl, sc := e.lineCol(e.clampPos(e.VisualStart))
	el, ec := e.lineCol(e.clampPos(e.Pos))
	e.lastVisual = visualMark{sl, sc, el, ec, e.Mode, true}
	e.blockColumnSet = false
	e.Mode = "NORMAL"
	if e.Flavor == "traditional" {
		e.Mode = "COMMAND"
	}
}

// selectionLength counts a selection in the units that dot-repeat uses: lines
// for a linewise selection, otherwise characters with a CRLF counted once.
func (e *Editor) selectionLength(a, b int, linewise bool) int {
	n := 0
	step := e.stepForward
	if linewise {
		step = e.nextLine
	}
	for p := a; p < b; p = step(p) {
		n++
	}
	return n
}

// handleVisual applies the Visual-mode meaning of k to the selection. Motions
// and counts are not handled here, so they move the cursor as in Normal mode.
// Any other key is ignored: before, Normal-mode commands such as u, x or p
// edited the buffer with the selection still active, and its anchor then
// pointed into the old text.
func (e *Editor) handleVisual(k string, count int) (handled, changed bool) {
	switch k {
	case "x":
		k = "d"
	case "s":
		k = "c"
	case "X", "D":
		e.Mode, k = "VISUAL_LINE", "d"
	case "Y":
		e.Mode, k = "VISUAL_LINE", "y"
	case "C", "S", "R":
		e.Mode, k = "VISUAL_LINE", "c"
	}
	switch k {
	case "y", "d", "c":
		return true, e.visualOperator(k)
	case "u", "U", "~":
		return true, e.visualCase(k)
	case "p", "P":
		return true, e.visualPut(k, count)
	case "J":
		a, b, _ := e.selectionRange()
		a, b = e.linesCovering(a, b)
		lines := e.selectionLength(a, b, true)
		before := e.snapshot()
		e.leaveVisual()
		e.Pos = a
		changed := e.joinLines(max(2, lines))
		e.render()
		e.pushUndo(before)
		if changed {
			e.lastEdit, e.lastCount = "J", max(2, lines)
		}
		return true, changed
	case ">", "<":
		a, b, _ := e.selectionRange()
		a, b = e.linesCovering(a, b)
		before := e.snapshot()
		e.repeatChangeCount, e.repeatChangeLine = e.selectionLength(a, b, true), true
		e.leaveVisual()
		changed := e.shiftLines(a, b, k == ">", count)
		e.Pos = e.firstNonblank(a)
		e.render()
		e.pushUndo(before)
		e.lastEdit, e.lastCount = "visual-shift:"+k, count
		return true, changed
	case "r":
		e.Prefix = k
		return true, false
	case "o", "O":
		e.VisualStart, e.Pos = e.clampPos(e.Pos), e.clampPos(e.VisualStart)
		e.render()
		return true, false
	case "i", "a":
		e.Prefix = k
		e.PendingCount = count
		return true, false
	case "v", "V":
		mode := "VISUAL"
		if k == "V" {
			mode = "VISUAL_LINE"
		}
		if e.Mode == mode {
			e.leaveVisual()
		} else {
			e.Mode = mode
		}
		e.render()
		return true, false
	case "g", "G", "h", "j", "k", "l", "left", "right", "up", "down", "space", "backspace", "ctrl+h", "ctrl+p", "w", "b", "e", "W", "B", "E", "0", "^", "$", "%",
		"{", "}", "+", "-", "_", "|", "enter", "f", "F", "t", "T", ";", ",", "ctrl+f", "ctrl+b", "ctrl+d", "ctrl+u":
		return false, false
	}
	return true, false
}

func (e *Editor) visualOperator(k string) bool {
	a, b, _ := e.selectionRange()
	linewise := e.Mode == "VISUAL_LINE"
	length := e.selectionLength(a, b, linewise)
	registered := string(e.Text[a:b])
	e.recordRegister(registered, linewise, k == "y")
	before := e.snapshot()
	e.leaveVisual()
	if k == "d" {
		e.deleteOperatorRange(a, b, linewise)
		e.repeatChangeCount = length
		e.repeatChangeLine = linewise
		e.lastEdit = "visual-delete"
		e.pushUndo(before)
	}
	if k == "c" {
		e.deleteRange(a, b)
		if linewise {
			if suffix := trailingNewline(registered); suffix != "" {
				e.insert(suffix)
				e.Pos = a
			}
		}
		e.pendingChangeMotion = "visual"
		e.pendingChangeCount = length
		e.pendingChangeLine = linewise
		e.beginInsertFrom(before)
	}
	e.render()
	return k != "y"
}

// applyCase lowercases (u), uppercases (U) or toggles (~) the case of each
// rune in [a, b). It reports whether any rune changed.
func (e *Editor) applyCase(op string, a, b int) bool {
	changed := false
	for i := a; i < b && i < len(e.Text); i++ {
		r := e.Text[i]
		switch {
		case op == "u":
			r = unicode.ToLower(r)
		case op == "U":
			r = unicode.ToUpper(r)
		case unicode.IsUpper(r):
			r = unicode.ToLower(r)
		case unicode.IsLower(r):
			r = unicode.ToUpper(r)
		}
		if r != e.Text[i] {
			e.Text[i] = r
			changed = true
		}
	}
	if changed {
		e.rev++
	}
	return changed
}

// applyReplace replaces each rune in [a, b) with r, leaving line breaks
// (LF and both runes of a CRLF) in place. It reports whether any rune changed.
func (e *Editor) applyReplace(r rune, a, b int) bool {
	changed := false
	for i := a; i < b && i < len(e.Text); i++ {
		if e.Text[i] == '\n' || e.isCRLF(i) {
			continue
		}
		if e.Text[i] != r {
			e.Text[i] = r
			changed = true
		}
	}
	if changed {
		e.rev++
	}
	return changed
}

func (e *Editor) visualCase(op string) bool {
	a, b, _ := e.selectionRange()
	linewise := e.Mode == "VISUAL_LINE"
	before := e.snapshot()
	e.repeatChangeCount, e.repeatChangeLine = e.selectionLength(a, b, linewise), linewise
	e.leaveVisual()
	changed := e.applyCase(op, a, b)
	e.Pos = a
	e.render()
	e.pushUndo(before)
	e.lastEdit = "visual-case:" + op
	return changed
}

func (e *Editor) visualReplace(r rune) bool {
	a, b, _ := e.selectionRange()
	linewise := e.Mode == "VISUAL_LINE"
	before := e.snapshot()
	e.repeatChangeCount, e.repeatChangeLine = e.selectionLength(a, b, linewise), linewise
	e.leaveVisual()
	changed := e.applyReplace(r, a, b)
	e.Pos = a
	e.render()
	e.pushUndo(before)
	e.lastEdit = "visual-r:" + string(r)
	return changed
}

// visualPut replaces the selection with the register. A linewise register
// pasted over a characterwise selection goes on its own lines, and
// characterwise text pasted over whole lines becomes its own line, as in Vim.
// p leaves the replaced text in the register; P keeps the register.
func (e *Editor) visualPut(k string, count int) bool {
	register := e.registerForPut()
	if register.text == "" {
		return false
	}
	a, b, _ := e.selectionRange()
	linewise := e.Mode == "VISUAL_LINE"
	before := e.snapshot()
	reg, regLine := register.text, register.linewise
	replaced := string(e.Text[a:b])
	nl := e.newlineFor(a)
	count = min(max(1, count), max(1, maxEditable/len(reg)))
	e.leaveVisual()
	e.deleteRange(a, b)
	if regLine && trailingNewline(reg) == "" {
		reg += nl
	}
	text := strings.Repeat(reg, count)
	cursor := a
	switch {
	case regLine && linewise:
		// Keep a missing final newline when the replaced lines ended the note.
		if trailingNewline(replaced) == "" {
			text = strings.TrimSuffix(text, trailingNewline(text))
		}
	case regLine:
		text = nl + text
		cursor = a + len([]rune(nl))
	case linewise:
		text += trailingNewline(replaced)
	}
	e.Pos = a
	e.insert(text)
	switch {
	case regLine:
		e.Pos = e.firstNonblank(cursor)
	case linewise:
		e.Pos = a
	default:
		e.Pos = e.stepBackward(e.Pos)
	}
	e.render()
	e.pushUndo(before)
	if k == "p" {
		selected := e.registers.selected
		e.registers.selected = 0
		e.recordRegister(replaced, linewise, false)
		e.registers.selected = selected
	}
	e.lastEdit = ""
	return true
}

// insertDeleteStart returns where Insert-mode Ctrl+W (previous word) or
// Ctrl+U (back to the indent, then to the line start) deletes from. At the
// start of a line both delete the line break, joining it to the line above.
func (e *Editor) insertDeleteStart(key string) int {
	p := e.clampPos(e.Pos)
	start := e.lineStart(p)
	if p == start {
		return e.stepBackward(p)
	}
	if key == "ctrl+u" {
		if indent := e.firstNonblank(start); p > indent {
			return indent
		}
		return start
	}
	for p > start && (e.Text[p-1] == ' ' || e.Text[p-1] == '\t') {
		p--
	}
	if p > start {
		kind := wordClass(e.Text[p-1])
		for p > start && wordClass(e.Text[p-1]) == kind {
			p--
		}
	}
	return p
}

// SearchWord returns the keyword under or after the cursor on its line, as
// Vim's * and # use it, with its start. Without a keyword it falls back to the
// next run of other non-blank characters.
func (e *Editor) SearchWord() (string, int) {
	start, end := e.lineStart(e.Pos), e.lineEnd(e.Pos)
	p := e.clampPos(e.Pos)
	for p < end && wordClass(e.Text[p]) != 1 {
		p++
	}
	class := 1
	if p == end {
		p = e.clampPos(e.Pos)
		for p < end && unicode.IsSpace(e.Text[p]) {
			p++
		}
		if p == end {
			return "", e.Pos
		}
		class = wordClass(e.Text[p])
	}
	a, b := p, p
	for a > start && wordClass(e.Text[a-1]) == class {
		a--
	}
	for b < end && wordClass(e.Text[b]) == class {
		b++
	}
	return string(e.Text[a:b]), a
}

func (e *Editor) Handle(k tea.KeyPressMsg) bool {
	key := keyName(k)
	if key == "ctrl+_" && e.Flavor == "traditional" && e.Mode == "ENTRY" {
		return e.undoEntry()
	}
	if e.Flavor == "vim" && e.Mode == "INSERT" && (key == "ctrl+n" || key == "ctrl+p") {
		return e.completeInsert(key)
	}
	e.completion.Cancel()
	if key == "esc" {
		e.Escape()
		return false
	}
	if e.Mode == "REPLACE" {
		return e.handleReplace(key, k.Text)
	}
	if handled, changed := e.visualBlockKey(key); handled {
		return changed
	}
	if e.handleJumpKey(key) {
		return false
	}
	if e.Mode == "INSERT" || e.Mode == "ENTRY" {
		if e.Flavor == "traditional" {
			motion := ""
			switch key {
			case "shift+left", "shift+right", "shift+up", "shift+down":
				motion = strings.TrimPrefix(key, "shift+")
			case "shift+home":
				motion = "0"
			case "shift+end":
				motion = "$"
			}
			if motion != "" {
				if !e.Selecting {
					e.SelectionStart = e.Pos
					e.Selecting = true
				}
				e.move(motion, 1)
				return false
			}
			if key == "left" || key == "right" || key == "up" || key == "down" || key == "home" || key == "end" || key == "ctrl+a" || key == "ctrl+e" {
				e.Selecting = false
			}
		}
		switch key {
		case "tab":
			e.insert("\t")
			return true
		case "enter":
			e.insert(e.newlineFor(e.insertPos()))
			return true
		case "backspace":
			e.backspace()
			return true
		case "delete":
			if e.Flavor == "traditional" && e.Selecting {
				if a, b, ok := e.selectionRange(); ok {
					e.deleteRange(a, b)
				}
			} else if e.Pos < len(e.Text) {
				e.deleteRange(e.Pos, e.stepForward(e.Pos))
			}
			return true
		case "home":
			e.move("0", 1)
			return false
		case "end":
			e.move("$", 1)
			return false
		}
		if key == "ctrl+w" || e.Flavor == "vim" && key == "ctrl+u" {
			if a := e.insertDeleteStart(key); a < e.Pos {
				e.deleteRange(a, e.Pos)
				return true
			}
			return false
		}
		if e.Flavor == "traditional" {
			switch key {
			case "ctrl+a":
				e.move("0", 1)
				return false
			case "ctrl+e":
				e.move("$", 1)
				return false
			case "ctrl+o":
				return false
			case "ctrl+k":
				start, end := e.lineStart(e.Pos), e.nextLine(e.Pos)
				e.CutBuffer = string(e.Text[start:end])
				e.deleteRange(start, end)
				return true
			case "ctrl+u":
				if e.CutBuffer != "" {
					e.insert(e.CutBuffer)
				}
				return true
			}
		}
		if len(k.Text) > 0 {
			e.Paste(k.Text)
			return true
		}
		if key == "left" || key == "right" || key == "up" || key == "down" {
			e.move(key, 1)
		}
		return false
	}
	if e.Flavor == "traditional" && e.Mode == "COMMAND" {
		if key == "i" || key == "enter" {
			e.beginInsert()
			return false
		}
	}
	if e.Flavor == "vim" {
		if e.registerKey(key) {
			return false
		}
		defer e.finishRegisterCommand()
		if e.Prefix == "g" && key == "g" || e.Prefix == "" && (key == "G" || key == "%" || key == "{" || key == "}" || key == "H" || key == "M" || key == "L" || key == "|") {
			from := e.jumpPosition()
			defer e.recordJumpFrom(from)
		}
	}
	return e.handleNormal(key)
}

func (e *Editor) completeInsert(key string) bool {
	direction := CompletionForward
	if key == "ctrl+p" {
		direction = CompletionBackward
	}
	edit, ok := e.completion.Complete(e.Text, e.Pos, direction)
	if !ok {
		return false
	}
	text, pos, ok := edit.Apply(e.Text)
	if !ok || runeBytes(text) > maxEditable {
		e.completion.Cancel()
		return false
	}
	if e.blockInput != nil && e.Mode == "INSERT" && !e.visualBlockCompletionAllowed(text) {
		e.notice = noteLimitMessage
		e.completion.Cancel()
		return false
	}
	e.Text, e.Pos = text, pos
	e.touchRevision()
	e.render()
	return true
}

// SetFlavor changes keys without replacing the buffer or its undo history.
func (e *Editor) SetFlavor(flavor string) {
	if e.Flavor == flavor {
		return
	}
	pos := e.Pos
	e.Escape()
	e.Pos = e.clampPos(pos)
	e.Flavor = flavor
	e.Mode = "NORMAL"
	if flavor == "traditional" {
		e.Mode = "COMMAND"
	}
	e.lastEdit = ""
	e.pendingChangeMotion = ""
	e.render()
}
