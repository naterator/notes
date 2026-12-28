//go:build !plan9

package tui

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/clipperhouse/uax29/v2/graphemes"
)

type sourcePosition struct{ byteOffset, runeOffset int }

type sourceRange struct{ start, end sourcePosition }

type cellRange struct {
	start, end int
	source     sourceRange
	synthetic  bool
	marker     bool // inline ⟦/⟧ selection marker cell
}

// A text piece is either source text, whose UTF-8 offsets follow the input,
// or a replacement owned by a source range. An empty replacement is a
// concealed span and still participates in source-to-cell lookup.
type projectionPiece struct {
	text      string
	source    sourceRange
	synthetic bool
	marker    bool
}

type textProjection struct {
	text   string
	cells  []cellRange
	width  int
	source sourceRange
}

func projectText(pieces []projectionPiece) textProjection {
	var value strings.Builder
	var projected textProjection
	if len(pieces) > 0 {
		projected.source = sourceRange{pieces[0].source.start, pieces[len(pieces)-1].source.end}
	}
	for _, piece := range pieces {
		if piece.synthetic {
			start := projected.width
			for clusters := graphemes.FromString(piece.text); clusters.Next(); {
				shown, columns := displayCluster(clusters.Value(), projected.width)
				projected.width += columns
				value.WriteString(shown)
			}
			projected.cells = append(projected.cells, cellRange{start, projected.width, piece.source, true, piece.marker})
			continue
		}
		start := piece.source.start
		for clusters := graphemes.FromString(piece.text); clusters.Next(); {
			cluster := clusters.Value()
			end := sourcePosition{start.byteOffset + len(cluster), start.runeOffset + utf8.RuneCountInString(cluster)}
			shown, columns := displayCluster(cluster, projected.width)
			value.WriteString(shown)
			projected.cells = append(projected.cells, cellRange{projected.width, projected.width + columns, sourceRange{start, end}, false, false})
			projected.width += columns
			start = end
		}
	}
	projected.text = value.String()
	return projected
}

func displayCluster(cluster string, column int) (string, int) {
	if cluster == "\t" {
		spaces := 4 - column%4
		return strings.Repeat(" ", spaces), spaces
	}
	if cluster == "\r\n" || cluster == "\n" {
		return "", 0
	}
	cluster = strings.Map(displayRune, cluster)
	return cluster, ansi.StringWidth(cluster)
}

// sourceAt maps a click or selection boundary back to the exact input
// range. A synthetic cell maps to the start of the source range it replaced.
func (p textProjection) sourceAt(column int) sourcePosition {
	column = max(0, column)
	for _, span := range p.cells {
		if column < span.end {
			return span.source.start
		}
	}
	if len(p.cells) > 0 {
		return p.cells[len(p.cells)-1].source.end
	}
	return p.source.end
}

// sourceAtWithoutMarkers maps a pointer column as if inline selection markers
// were not inserted: marker cells are removed from the column count so text
// dragged under a fixed pointer stays on the same source characters.
func (p textProjection) sourceAtWithoutMarkers(column int) sourcePosition {
	column = max(0, column)
	width := 0
	last := p.source.end
	found := false
	for _, span := range p.cells {
		if span.marker {
			continue
		}
		next := width + span.end - span.start
		if column < next {
			return span.source.start
		}
		width = next
		last = span.source.end
		found = true
	}
	if found {
		return last
	}
	return p.source.end
}

// projectCompiledLine inserts zero-width entries for source delimiters
// between Goldmark spans. The same projected columns can therefore be used
// for source selections and search ranges even when the rendered line is
// shorter than its source.
func projectCompiledLine(line markdownLine, raw string, start sourcePosition, compiledStart int) textProjection {
	pieces := make([]projectionPiece, 0, len(line)*2+1)
	byteCursor, runeCursor := 0, start.runeOffset
	position := func(relative int) sourcePosition {
		runeCursor += utf8.RuneCountInString(raw[byteCursor:relative])
		byteCursor = relative
		return sourcePosition{start.byteOffset + relative, runeCursor}
	}
	previous := 0
	for _, span := range line {
		lo, hi := span.byteStart-compiledStart, span.byteEnd-compiledStart
		if span.generated && span.byteStart == 0 && span.byteEnd == 0 {
			lo, hi = previous, previous
		}
		lo = min(len(raw), max(previous, lo))
		hi = min(len(raw), max(lo, hi))
		if lo > previous {
			pieces = append(pieces, projectionPiece{source: sourceRange{position(previous), position(lo)}, synthetic: true})
		}
		pieces = append(pieces, projectionPiece{
			text: span.text, source: sourceRange{position(lo), position(hi)}, synthetic: span.generated || raw[lo:hi] != span.text,
		})
		previous = hi
	}
	if previous < len(raw) {
		pieces = append(pieces, projectionPiece{source: sourceRange{position(previous), position(len(raw))}, synthetic: true})
	}
	return projectText(pieces)
}

func (p textProjection) columnAt(runeOffset int) int {
	for _, span := range p.cells {
		if runeOffset < span.source.end.runeOffset {
			return span.start
		}
	}
	return p.width
}

func (p textProjection) wrap(width int) []textProjection {
	if p.width <= width {
		return []textProjection{p}
	}
	rows := strings.Split(ansi.Wrap(p.text, width, ""), "\n")
	remaining, offset := p.text, 0
	wrapped := make([]textProjection, 0, len(rows))
	for _, row := range rows {
		at := strings.Index(remaining, row)
		if at < 0 {
			return nil // leave this logical line in its source layout
		}
		start := offset + ansi.StringWidth(remaining[:at])
		rowWidth := ansi.StringWidth(row)
		end := start + rowWidth
		wrapped = append(wrapped, p.slice(start, end, row))
		remaining, offset = remaining[at+len(row):], end
	}
	return wrapped
}

func (p textProjection) slice(start, end int, display string) textProjection {
	row := textProjection{text: display, width: end - start, source: p.source}
	first := sort.Search(len(p.cells), func(i int) bool { return p.cells[i].end >= start })
	for _, cell := range p.cells[first:] {
		if cell.start > end || cell.start == end && cell.end > end {
			break
		}
		if cell.end < start || cell.end == start && cell.start != cell.end {
			continue
		}
		cell.start, cell.end = max(start, cell.start)-start, min(end, cell.end)-start
		row.cells = append(row.cells, cell)
	}
	if len(row.cells) > 0 {
		row.source = sourceRange{row.cells[0].source.start, row.cells[len(row.cells)-1].source.end}
	}
	return row
}
