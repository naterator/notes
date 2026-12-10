//go:build !plan9

package tui

import (
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *Model) searchHighlightRanges() []searchMatch {
	if input := m.noteSearchInput; m.Overlay == "find" && input != nil {
		if input.current >= 0 {
			return input.cache.matches[input.current : input.current+1]
		}
		return nil
	}
	if m.noteSearchHighlighted {
		m.collectSearchMatches(&m.noteSearchCache, m.NoteSearch, m.NoteSearchWord, m.noteSearchLiteral)
		return m.noteSearchCache.matches
	}
	return nil
}

func (m *Model) searchView(view string, frame editorProjection, roleStyles *markdownRoleStyles) string {
	if !m.colored() {
		return view
	}
	if _, _, selected := m.Editor.selectionRange(); selected {
		return view
	}
	matches := m.searchHighlightRanges()
	if len(matches) == 0 {
		return view
	}
	current := m.Editor.Pos
	if input := m.noteSearchInput; m.Overlay == "find" && input != nil && input.current >= 0 {
		current = input.cache.matches[input.current].Start
	} else if landed := m.noteSearchLanding; landed.valid && landed.pos == current && landed.revision == m.Editor.Revision() {
		current = landed.start
	}
	return paintSearchRows(view, frame, matches, current, roleStyles.colors[roleSearch], roleStyles.colors[roleCurSearch].Bold(true))
}

type searchCellSpan struct {
	start, end int
	current    bool
}

func projectedSearchSpans(row textProjection, matches []searchMatch, active int) []searchCellSpan {
	index := sort.Search(len(matches), func(i int) bool { return matches[i].End > row.source.start.runeOffset })
	var spans []searchCellSpan
	for _, cell := range row.cells {
		if cell.synthetic || cell.start == cell.end {
			continue
		}
		for index < len(matches) && matches[index].End <= cell.source.start.runeOffset {
			index++
		}
		if index >= len(matches) || matches[index].Start >= cell.source.end.runeOffset {
			continue
		}
		match := matches[index]
		current := active >= match.Start && active < match.End
		if n := len(spans); n > 0 && current == spans[n-1].current && spans[n-1].end == cell.start {
			spans[n-1].end = cell.end
		} else {
			spans = append(spans, searchCellSpan{cell.start, cell.end, current})
		}
	}
	return spans
}

func paintSearchRows(view string, frame editorProjection, matches []searchMatch, active int, normal, current lipgloss.Style) string {
	lines := strings.Split(view, "\n")
	for y, row := range frame.rows {
		spans := projectedSearchSpans(row, matches, active)
		if len(spans) == 0 {
			continue
		}
		line := lines[y]
		var out strings.Builder
		previous := 0
		for _, span := range spans {
			out.WriteString(ansi.Cut(line, previous, span.start))
			style := normal
			if span.current {
				style = current
			}
			out.WriteString(style.Render(ansi.Strip(ansi.Cut(line, span.start, span.end))))
			previous = span.end
		}
		out.WriteString(ansi.Cut(line, previous, ansi.StringWidth(line)))
		lines[y] = out.String()
	}
	return strings.Join(lines, "\n")
}
