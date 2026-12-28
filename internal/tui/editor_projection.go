//go:build !plan9

package tui

import (
	"strings"

	"charm.land/bubbles/v2/textarea"
	"github.com/charmbracelet/x/ansi"
)

type editorProjection struct {
	rows     []textProjection
	editor   *Editor
	revision uint64
}

func (p editorProjection) sourceAt(x, y int) (sourcePosition, bool) {
	if p.editor == nil || p.editor.Revision() != p.revision || y < 0 || y >= len(p.rows) {
		return sourcePosition{}, false
	}
	return p.rows[y].sourceAt(x), true
}

// sourceAtWithoutMarkers ignores inline ⟦/⟧ selection markers in the pointer
// column mapping, keeping drag coordinates steady while markers appear.
func (p editorProjection) sourceAtWithoutMarkers(x, y int) (sourcePosition, bool) {
	if p.editor == nil || p.editor.Revision() != p.revision || y < 0 || y >= len(p.rows) {
		return sourcePosition{}, false
	}
	return p.rows[y].sourceAtWithoutMarkers(x), true
}

func (p editorProjection) cellAt(runeOffset int) (x, y int, ok bool) {
	if p.editor == nil || p.editor.Revision() != p.revision {
		return 0, 0, false
	}
	for y, row := range p.rows {
		if runeOffset >= row.source.start.runeOffset && runeOffset < row.source.end.runeOffset {
			return row.columnAt(runeOffset), y, true
		}
	}
	for y, row := range p.rows {
		if runeOffset == row.source.end.runeOffset {
			return row.width, y, true
		}
	}
	return 0, 0, false
}

// projectVisibleRows pairs the text used by the frame with its source ranges.
// It follows the same wrapped source-row budget as markdownView. The cursor
// row, visual selection, and any rendered line that did not fit all retain
// their source layout.
func (e *Editor) projectVisibleRows(content string, styles *markdownStyles) editorProjection {
	rows := strings.Split(content, "\n")
	frame := editorProjection{rows: make([]textProjection, len(rows)), editor: e, revision: e.rev}
	if e.compactWindow {
		return e.projectCompactRows(rows, styles, frame)
	}
	area := e.Area
	visibleFirst := area.PositionAt(0, 0).Row
	sourceStart := 0
	for range e.displayFirst + visibleFirst {
		sourceStart = e.nextLine(sourceStart)
	}
	absolute := sourcePosition{len(string(e.Text[:sourceStart])), sourceStart}
	display := strings.Split(area.Value(), "\n")
	selectionStart, selectionEnd, selected := e.selectionRange()
	var markdown markdownFrame
	if styles != nil && !styles.highlighted && !selected && len(e.Text) <= markdownPreviewLimit {
		markdown = e.markdownForView()
	}
	for y := 0; y < len(rows); {
		pos := area.PositionAt(0, y)
		end := y + 1
		for end < len(rows) && area.PositionAt(0, end).Row == pos.Row {
			end++
		}
		sourceEnd := e.lineEnd(absolute.runeOffset)
		raw := string(e.Text[absolute.runeOffset:sourceEnd])
		boundary := sourcePosition{absolute.byteOffset + len(raw), sourceEnd}
		fallback := true
		if row, unchanged := markdown.compiledRow(e.displayFirst + pos.Row); unchanged && pos.Row != area.Line() && pos.Col == 0 {
			if line, exists := markdown.preview.lineForView(row, area.Width(), styles.preserveSyntax); exists {
				projected := projectCompiledLine(line, raw, absolute, markdown.preview.starts[row]).wrap(area.Width())
				if projectionMatchesFrame(projected, rows[y:end]) {
					copy(frame.rows[y:end], projected)
					for i := y + len(projected); i < end; i++ {
						frame.rows[i].source = sourceRange{boundary, boundary}
					}
					fallback = false
				}
			}
		}
		if fallback {
			logical := projectText([]projectionPiece{{text: raw, source: sourceRange{absolute, boundary}}})
			if selected && !e.inVisual() {
				logical = projectBracketedRow(raw, absolute, boundary, selectionStart, selectionEnd)
			}
			projectSourceRows(frame.rows[y:end], area, y, logical, boundary, display[pos.Row])
		}
		breakSize := e.lineBreakLenAt(sourceEnd)
		absolute = sourcePosition{boundary.byteOffset + breakSize, sourceEnd + breakSize}
		y = end
	}
	return frame
}

// appendTrailingProjection adds synthetic visible trailing-space cells mapped
// to the end of the source row so the projection wraps to the same rows as the
// compact layout.
func appendTrailingProjection(p textProjection, count int, end sourcePosition) textProjection {
	if count <= 0 {
		return p
	}
	p.text += strings.Repeat(" ", count)
	for range count {
		p.cells = append(p.cells, cellRange{p.width, p.width + 1, sourceRange{end, end}, true, false})
		p.width++
	}
	return p
}

// wrapProjectedRendered wraps a rendered projection with the same visible row
// split as wrapRenderedRows, including whitespace-only trailing-space rows.
func wrapProjectedRendered(p textProjection, width int) []textProjection {
	rows, _ := wrapRenderedRows(p.text, width)
	if len(rows) == 0 {
		return nil
	}
	remaining, offset := p.text, 0
	wrapped := make([]textProjection, 0, len(rows))
	for _, row := range rows {
		at := strings.Index(remaining, row)
		if at < 0 {
			return nil
		}
		start := offset + ansi.StringWidth(remaining[:at])
		rowWidth := ansi.StringWidth(row)
		end := start + rowWidth
		wrapped = append(wrapped, p.slice(start, end, row))
		remaining, offset = remaining[at+len(row):], end
	}
	return wrapped
}

// projectCompactRows maps the compact layout window back to source ranges.
// Rendered entries are pre-wrapped visual rows, so their stored preview row
// and visual index select the exact wrapped projection; source entries keep
// the existing display-column projection.
func (e *Editor) projectCompactRows(rows []string, styles *markdownStyles, frame editorProjection) editorProjection {
	area := e.Area
	width := area.Width()
	display := strings.Split(area.Value(), "\n")
	selectionStart, selectionEnd, selected := e.selectionRange()
	var markdown markdownFrame
	if styles != nil && !styles.highlighted && len(e.Text) <= markdownPreviewLimit {
		markdown = e.markdownForView()
	}
	if len(e.layoutRows) == 0 {
		return frame
	}
	lastSource := e.layoutRows[len(e.layoutRows)-1].sourceRow
	if lastSource < e.displayFirst {
		return frame
	}
	sourceStart := 0
	for range e.displayFirst {
		sourceStart = e.nextLine(sourceStart)
	}
	wrappedProjectionCache := make(map[struct{ sourceRow, compiled int }][]textProjection)
	ranges := make([]sourceRange, lastSource-e.displayFirst+1)
	absolute := sourcePosition{byteOffset: len(string(e.Text[:sourceStart])), runeOffset: sourceStart}
	for i := range ranges {
		end := e.lineEnd(absolute.runeOffset)
		rawLen := len(string(e.Text[absolute.runeOffset:end]))
		boundary := sourcePosition{absolute.byteOffset + rawLen, end}
		ranges[i] = sourceRange{absolute, boundary}
		breakSize := e.lineBreakLenAt(end)
		absolute = sourcePosition{boundary.byteOffset + breakSize, end + breakSize}
	}
	for y := 0; y < len(rows); {
		pos := area.PositionAt(0, y)
		end := y + 1
		for end < len(rows) && area.PositionAt(0, end).Row == pos.Row {
			end++
		}
		if pos.Row < 0 || pos.Row >= len(e.layoutRows) {
			y = end
			continue
		}
		entry := e.layoutRows[pos.Row]
		if entry.sourceRow < e.displayFirst || entry.sourceRow-e.displayFirst >= len(ranges) {
			y = end
			continue
		}
		rng := ranges[entry.sourceRow-e.displayFirst]
		raw := string(e.Text[rng.start.runeOffset:rng.end.runeOffset])
		if entry.kind == layoutRenderedRow {
			mapped := false
			if markdown.preview != nil && entry.compiled >= 0 {
				// One wrapped projection per source row per frame, reused by
				// every visual row of that rendered source row.
				key := struct{ sourceRow, compiled int }{entry.sourceRow, entry.compiled}
				projected, ok := wrappedProjectionCache[key]
				if !ok {
					projected = nil
					if line, exists := markdown.preview.lineForView(entry.compiled, width, false); exists {
						base := projectCompiledLine(line, raw, rng.start, markdown.preview.starts[entry.compiled])
						renderedTrailing := len(base.text) - len(strings.TrimRight(base.text, " "))
						base = appendTrailingProjection(base, entry.trailing-renderedTrailing, rng.end)
						projected = wrapProjectedRendered(base, width)
					}
					wrappedProjectionCache[key] = projected
				}
				if entry.renderIndex < len(projected) {
					frame.rows[y] = projected[entry.renderIndex]
					for i := y + 1; i < end; i++ {
						frame.rows[i].source = sourceRange{rng.end, rng.end}
					}
					mapped = true
				}
			}
			if !mapped {
				frame.rows[y] = projectText([]projectionPiece{{text: entry.fullText, source: rng, synthetic: true}})
				for i := y + 1; i < end; i++ {
					frame.rows[i].source = sourceRange{rng.end, rng.end}
				}
			}
			y = end
			continue
		}
		logical := projectText([]projectionPiece{{text: raw, source: rng}})
		if selected && !e.inVisual() {
			logical = projectBracketedRow(raw, rng.start, rng.end, selectionStart, selectionEnd)
		}
		projectSourceRows(frame.rows[y:end], area, y, logical, rng.end, display[pos.Row])
		y = end
	}
	return frame
}

func projectionMatchesFrame(projected []textProjection, visible []string) bool {
	if len(projected) == 0 || len(projected) > len(visible) {
		return false
	}
	for i, row := range visible {
		want := ""
		if i < len(projected) {
			want = projected[i].text
		}
		if strings.TrimRight(ansi.Strip(row), " ") != strings.TrimRight(want, " ") {
			return false
		}
	}
	return true
}

func projectBracketedRow(raw string, start, end sourcePosition, left, right int) textProjection {
	pieces := make([]projectionPiece, 0, 5)
	previous := start
	source := []rune(raw)
	for _, marker := range []struct {
		at   int
		text string
	}{{left, "⟦"}, {right, "⟧"}} {
		if marker.at < start.runeOffset || marker.at > end.runeOffset {
			continue
		}
		part := string(source[previous.runeOffset-start.runeOffset : marker.at-start.runeOffset])
		boundary := sourcePosition{previous.byteOffset + len(part), marker.at}
		pieces = append(pieces,
			projectionPiece{text: part, source: sourceRange{previous, boundary}},
			projectionPiece{text: marker.text, source: sourceRange{boundary, boundary}, synthetic: true, marker: true},
		)
		previous = boundary
	}
	pieces = append(pieces, projectionPiece{text: string(source[previous.runeOffset-start.runeOffset:]), source: sourceRange{previous, end}})
	return projectText(pieces)
}

func projectSourceRows(rows []textProjection, area textarea.Model, firstY int, logical textProjection, end sourcePosition, display string) {
	shown := []rune(display)
	for i := range rows {
		from := min(len(shown), area.PositionAt(0, firstY+i).Col)
		to := len(shown)
		if i+1 < len(rows) {
			to = min(len(shown), area.PositionAt(0, firstY+i+1).Col)
		}
		if from >= to {
			rows[i].source = sourceRange{end, end}
			continue
		}
		segment := string(shown[from:to])
		column := min(logical.width, ansi.StringWidth(string(shown[:from])))
		rows[i] = logical.slice(column, min(logical.width, column+ansi.StringWidth(segment)), segment)
	}
}
