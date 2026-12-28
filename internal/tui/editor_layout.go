//go:build !plan9

package tui

import (
	"strings"
	"sync"

	"charm.land/bubbles/v2/textarea"
	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"
)

// In rendered Markdown mode an inactive compiled source row is laid out from
// its visible rendered text instead of its hidden source. The active source
// row, changed rows and rows the preview cannot safely render stay a single
// editable source line. Each rendered source row becomes one textarea logical
// row per wrapped visual row: the widget therefore wraps, scrolls and fills
// the viewport by visible content while every row remains a real row of text
// with its own source projection.

type layoutRowKind uint8

const (
	layoutSourceRow layoutRowKind = iota
	layoutRenderedRow
)

// editorLayoutRow is one textarea logical row in the compact window. Source
// rows wrap inside the textarea; rendered rows are pre-wrapped visual rows
// whose continuation arrows come from their layout entry.
type editorLayoutRow struct {
	kind        layoutRowKind
	sourceRow   int    // current source logical row index
	compiled    int    // compiled preview row index for rendered rows, else -1
	renderIndex int    // visual row offset within a rendered source row
	renderCount int    // visual rows for that rendered source row
	trailing    int    // authored trailing spaces preserved on the rendered rows
	fullText    string // complete plain visual row text for rendered rows
	text        string // textarea logical line text (a full-width row drops its last grapheme)
}

// renderedRowPlan is the cached visible decomposition of one rendered source
// row. Source text and compiled row identity guard reuse across cursor moves,
// edits and incremental preview updates.
type renderedRowPlan struct {
	sourceLine string
	compiled   int
	maxRows    int
	rows       []string
	textRows   []string
	trailing   int
	ok         bool
}

// compactLayoutDesired reports whether rendered rows at this styles selection
// may replace their source rows in the textarea layout. Highlighted and
// colorless (syntax-preserving) previews keep the source layout.
func (e *Editor) compactLayoutDesired(styles markdownStyles) bool {
	return !styles.preserveSyntax && !styles.highlighted && e.Mode != "VISUAL_BLOCK" && len(e.Text) <= markdownPreviewLimit
}

// syncCompactLayout updates the layout mode and rebuilds the textarea buffer
// when the mode changes or when a newly compiled preview makes an existing
// compact layout stale.
func (e *Editor) syncCompactLayout(compact bool) {
	if len(e.Text) > markdownPreviewLimit || e.Mode == "VISUAL_BLOCK" {
		compact = false
	}
	stale := compact && e.layoutCompact && e.layoutPreview != e.markdown
	if e.layoutCompact == compact && !stale {
		return
	}
	e.layoutCompact = compact
	e.render()
}

// compactRowPlan returns the wrapped visible rows of an unchanged compiled
// source row when it can replace its source in the compact layout. Rows that
// are not compiled or cannot be rendered at this width keep their source.
func (e *Editor) compactRowPlan(frame markdownFrame, sourceRow int, sourceLine string, width, maxRows int) renderedRowPlan {
	plan := renderedRowPlan{sourceLine: sourceLine, compiled: -1}
	if !e.layoutCompact || frame.preview == nil || width < 1 {
		return plan
	}
	if e.layoutPlanPreview != e.markdown || e.layoutPlanWidth != width {
		clear(e.layoutPlans)
		e.layoutPlanPreview, e.layoutPlanWidth = e.markdown, width
	}
	compiled, unchanged := frame.compiledRow(sourceRow)
	if !unchanged || frame.preview.tableWidths[compiled] > width {
		return plan
	}
	if cached, ok := e.layoutPlans[sourceRow]; ok && cached.sourceLine == sourceLine && cached.compiled == compiled && cached.maxRows == maxRows {
		return cached
	}
	plan.compiled, plan.maxRows = compiled, maxRows
	store := func() renderedRowPlan {
		if e.layoutPlans == nil {
			e.layoutPlans = make(map[int]renderedRowPlan)
		}
		if len(e.layoutPlans) >= 2048 {
			clear(e.layoutPlans)
		}
		e.layoutPlans[sourceRow] = plan
		return plan
	}
	line, ok := frame.preview.lineForView(compiled, width, false)
	if !ok {
		return store()
	}
	plain := ansi.Strip((markdownStyles{}).render(line))
	// Preserve authored trailing spaces on the visible rendered text. They
	// are part of the line's own visible width (including whitespace-only
	// continuation rows), never a reason to reserve the hidden source rows.
	if trailing := len(sourceLine) - len(strings.TrimRight(sourceLine, " ")); trailing > 0 {
		if renderedTrailing := len(plain) - len(strings.TrimRight(plain, " ")); trailing > renderedTrailing {
			plain += strings.Repeat(" ", trailing-renderedTrailing)
		}
	}
	// Bound the cost of wrapping an oversized visible paragraph: even perfect
	// packing cannot fit this text into the compact row budget.
	if maxRows > 0 && ansi.StringWidth(plain) > maxRows*width {
		return store()
	}
	rows, trailing := wrapRenderedRows(plain, width)
	if len(rows) == 0 || len(rows) > maxRows {
		return store()
	}
	plan.ok = true
	plan.rows = rows
	plan.trailing = trailing
	plan.textRows = make([]string, len(rows))
	for i, row := range rows {
		plan.textRows[i] = shortenFullWidthRow(row, width)
	}
	return store()
}

// wrapRenderedRows wraps the visible rendered text of one source row while
// keeping authored trailing spaces on the visible rows. ansi.Wrap drops
// trailing whitespace that does not fit on its last row; here extra spaces fill
// the last row and continue as whitespace-only visual rows instead.
func wrapRenderedRows(plain string, width int) ([]string, int) {
	trailing := len(plain) - len(strings.TrimRight(plain, " "))
	content := plain[:len(plain)-trailing]
	base := wrapMarkdown(content, width)
	if len(base) == 0 {
		return nil, 0
	}
	rows := append([]string(nil), base...)
	remaining := trailing
	last := len(rows) - 1
	room := max(0, width-ansi.StringWidth(rows[last]))
	if add := min(room, remaining); add > 0 {
		rows[last] += strings.Repeat(" ", add)
		remaining -= add
	}
	for remaining > 0 {
		chunk := min(width, remaining)
		rows = append(rows, strings.Repeat(" ", chunk))
		remaining -= chunk
	}
	return rows, trailing
}

// shortenFullWidthRow drops the final grapheme from a rendered visual row that
// fills the textarea width exactly. Bubbles appends a cursor-only row to a
// line that fills the width; inactive rendered rows have no cursor there, so
// keeping the line just under the limit gives it one row. Painting restores
// the full visual row from fullText.
func shortenFullWidthRow(text string, width int) string {
	if width < 1 || ansi.StringWidth(text) != width {
		return text
	}
	last := 0
	for clusters := graphemes.FromString(text); clusters.Next(); {
		last = clusters.Start()
	}
	return text[:last]
}

// layoutMeasurePool lends textareas to measure a source line's wrapped height
// with the widget's own wrapping rules instead of duplicating them.
var layoutMeasurePool = sync.Pool{New: func() any {
	area := textarea.New()
	area.ShowLineNumbers = false
	area.Prompt = ""
	area.CharLimit = 0
	area.MaxHeight = 0
	area.SetHeight(1)
	return &area
}}

// textareaLineHeight returns how many screen rows the textarea wraps one
// logical line into at width, including its trailing cursor row when the line
// fills the width exactly.
func textareaLineHeight(text string, width int) int {
	width = max(1, width)
	if ansi.StringWidth(text) < width {
		return 1
	}
	area := layoutMeasurePool.Get().(*textarea.Model)
	defer layoutMeasurePool.Put(area)
	area.SetWidth(width)
	area.SetValue(text)
	return max(1, area.LineInfo().Height)
}

// textareaLineRow returns the visual row offset of a rune column within one
// textarea logical line.
func textareaLineRow(text string, width, col int) int {
	area := layoutMeasurePool.Get().(*textarea.Model)
	defer layoutMeasurePool.Put(area)
	area.SetWidth(max(1, width))
	area.SetValue(text)
	area.SetCursorColumn(min(max(0, col), len([]rune(text))))
	return max(0, area.LineInfo().RowOffset)
}

func implicitLayout(lines []string, first, width int) ([]editorLayoutRow, []int) {
	rows := make([]editorLayoutRow, len(lines))
	heights := make([]int, len(lines))
	for i, line := range lines {
		rows[i] = editorLayoutRow{kind: layoutSourceRow, sourceRow: first + i, compiled: -1, text: line}
		heights[i] = textareaLineHeight(line, width)
	}
	return rows, heights
}

func layoutTotalHeight(heights []int) int {
	total := 0
	for _, height := range heights {
		total += max(1, height)
	}
	return total
}

func clampLayoutTop(top int, heights []int, height int) int {
	return min(max(top, 0), max(0, layoutTotalHeight(heights)-max(1, height)))
}

// layoutVisualRow maps a source rune offset to its visual row within a layout
// window. rows/heights describe a compact window; otherwise value holds the
// source window's display lines starting at first. colShift accounts for
// traditional selection markers inserted before the position.
func (e *Editor) layoutVisualRow(pos int, rows []editorLayoutRow, heights []int, first, width int, compact bool, value string, colShift int) (int, bool) {
	sourceRow, col := e.displayPosition(pos)
	col += colShift
	if compact {
		visual := 0
		for i := 0; i < len(rows) && i < len(heights); {
			row := rows[i].sourceRow
			j := i
			blockHeight := 0
			for j < len(rows) && j < len(heights) && rows[j].sourceRow == row {
				blockHeight += max(1, heights[j])
				j++
			}
			if row == sourceRow {
				within := 0
				if rows[i].kind == layoutSourceRow {
					within = textareaLineRow(rows[i].text, width, col)
				}
				return visual + min(max(0, within), max(0, blockHeight-1)), true
			}
			if row > sourceRow {
				return visual, false
			}
			visual += blockHeight
			i = j
		}
		return visual, false
	}
	lines := strings.Split(value, "\n")
	index := sourceRow - first
	if index < 0 || index >= len(lines) || index >= len(heights) {
		return 0, false
	}
	visual := 0
	for i := 0; i < index; i++ {
		visual += max(1, heights[i])
	}
	return visual + textareaLineRow(lines[index], width, col), true
}

// areaVisualCursorRow returns the textarea cursor's visual row from the top of
// its current layout window before a transition replaces that layout.
func (e *Editor) areaVisualCursorRow(compact bool, rows []editorLayoutRow, heights []int, value string, width int) int {
	row := max(0, e.Area.Line())
	visual := 0
	if compact && len(rows) == len(heights) {
		for i := 0; i < row && i < len(heights); i++ {
			visual += max(1, heights[i])
		}
	} else {
		lines := strings.Split(value, "\n")
		for i := 0; i < row && i < len(lines); i++ {
			visual += textareaLineHeight(lines[i], width)
		}
	}
	return visual + max(0, e.Area.LineInfo().RowOffset)
}

// buildCompactWindow builds a bounded window of layed-out textarea rows
// around the cursor's source row. Rows before the cursor get about half the
// row budget so the viewport can scroll up inside the window; the rest fills
// forward, then backward again near the end of the note. It returns the rows,
// the first source row in the window, and the textarea logical row of the
// cursor's source row.
func (e *Editor) buildCompactWindow(sourceLines []string, frame markdownFrame, cursorRow, width, height, forceFirst, forceLast int) (rows []editorLayoutRow, first, target int) {
	total := len(sourceLines)
	span := min(10000, max(64, 4*max(1, height)))
	beforeBudget := max(1, span/2)
	// A single rendered paragraph larger than the forward budget falls back to
	// its one editable source row instead of vanishing from every window.
	maxRendered := max(1, span-beforeBudget-1)
	start, end := cursorRow, cursorRow+1
	plans := make(map[int][]editorLayoutRow, 2*span)
	planFor := func(row int) []editorLayoutRow {
		if planned, ok := plans[row]; ok {
			return planned
		}
		source := sourceLines[row]
		var planned []editorLayoutRow
		if row != cursorRow && !(row >= forceFirst && row <= forceLast) {
			plan := e.compactRowPlan(frame, row, source, width, maxRendered)
			if plan.ok && len(plan.rows) <= maxRendered {
				planned = make([]editorLayoutRow, len(plan.rows))
				for i, full := range plan.rows {
					planned[i] = editorLayoutRow{kind: layoutRenderedRow, sourceRow: row, compiled: plan.compiled, renderIndex: i, renderCount: len(plan.rows), trailing: plan.trailing, fullText: full, text: plan.textRows[i]}
				}
			}
		}
		if planned == nil {
			planned = []editorLayoutRow{{kind: layoutSourceRow, sourceRow: row, compiled: -1, text: source}}
		}
		plans[row] = planned
		return planned
	}
	before := 1 // the cursor's source row is always one source row
	reserveForward := 0
	if cursorRow+1 < total {
		reserveForward = min(height, span)
	}
	for start > 0 && before < beforeBudget {
		count := len(planFor(start - 1))
		if before+count > span-reserveForward {
			break
		}
		before += count
		start--
	}
	totalLines := before
	for end < total && totalLines < span {
		count := len(planFor(end))
		if totalLines+count > span {
			if totalLines-before >= height {
				break
			}
			// Let a rendered row that straddles the forward budget join the
			// window by dropping rows farthest above the cursor, while
			// keeping a full viewport before it whenever one is available.
			for start < cursorRow && totalLines+count > span {
				removed := len(planFor(start))
				if before-removed < min(height, before) {
					break
				}
				before -= removed
				totalLines -= removed
				start++
			}
			if totalLines+count > span {
				break
			}
		}
		totalLines += count
		end++
	}
	for start > 0 && totalLines < span {
		count := len(planFor(start - 1))
		if totalLines+count > span {
			break
		}
		totalLines += count
		start--
	}
	rows = make([]editorLayoutRow, 0, totalLines)
	for row := start; row < end; row++ {
		if row == cursorRow {
			target = len(rows)
		}
		rows = append(rows, planFor(row)...)
	}
	// Keep cached plans bounded to the source rows in the current window.
	for row := range e.layoutPlans {
		if row < start || row >= end {
			delete(e.layoutPlans, row)
		}
	}
	return rows, start, target
}

// layoutWrapContinuations returns one flag per textarea viewport row for
// compact rendered rows that continue on the next visual row.
func (e *Editor) layoutWrapContinuations(area textarea.Model) []bool {
	if !e.compactWindow || len(e.layoutRows) == 0 || len(e.layoutRows) != len(e.layoutHeights) {
		return nil
	}
	height := area.Height()
	top := area.ScrollYOffset()
	flags := make([]bool, height)
	visual := 0
	for i, entry := range e.layoutRows {
		if visual >= top+height {
			break
		}
		if entry.kind == layoutRenderedRow && entry.renderIndex+1 < entry.renderCount && visual >= top && visual < top+height {
			flags[visual-top] = true
		}
		visual += max(1, e.layoutHeights[i])
	}
	return flags
}

// layoutSourceAnchor finds the source row and visual offset within that
// source row's layout block at a visual offset from the start of a window.
// Translating the viewport through this anchor keeps the same source line at
// the top when the active line expands or collapses.
func layoutSourceAnchor(top int, rows []editorLayoutRow, heights []int) (sourceRow, offset int) {
	top = max(0, top)
	total := 0
	for i := 0; i < len(rows) && i < len(heights); {
		row := rows[i].sourceRow
		j := i
		for j < len(rows) && j < len(heights) && rows[j].sourceRow == row {
			j++
		}
		blockHeight := 0
		for k := i; k < j; k++ {
			blockHeight += max(1, heights[k])
		}
		if top < total+blockHeight {
			return row, top - total
		}
		total += blockHeight
		i = j
	}
	if len(rows) > 0 {
		return rows[len(rows)-1].sourceRow, total
	}
	return 0, 0
}

// layoutAnchorAt translates the old window's visual top into a source row and
// visual offset within that source row's block, for either a compact window or
// the implicit one-source-row-per-logical-row window used outside compaction.
func layoutAnchorAt(compact bool, first int, value string, rows []editorLayoutRow, heights []int, top, width int) (int, int) {
	if compact && len(rows) > 0 && len(rows) == len(heights) {
		return layoutSourceAnchor(top, rows, heights)
	}
	lines := strings.Split(value, "\n")
	implicit := make([]editorLayoutRow, len(lines))
	implicitHeights := make([]int, len(lines))
	for i, line := range lines {
		implicit[i] = editorLayoutRow{sourceRow: first + i}
		implicitHeights[i] = textareaLineHeight(line, width)
	}
	return layoutSourceAnchor(top, implicit, implicitHeights)
}

// layoutOffsetForSource converts a source row anchor back into a visual offset
// within a layout window. An anchor before the window clamps to its top; one
// past it clamps to its total height.
func layoutOffsetForSource(sourceRow, offset int, rows []editorLayoutRow, heights []int) int {
	total := 0
	for i := 0; i < len(rows); {
		row := rows[i].sourceRow
		blockStart, blockHeight := total, 0
		for i < len(rows) && rows[i].sourceRow == row {
			blockHeight += max(1, heights[i])
			i++
		}
		if row == sourceRow {
			return blockStart + min(max(0, offset), max(0, blockHeight-1))
		}
		if row > sourceRow {
			return blockStart
		}
		total += blockHeight
	}
	return total
}
