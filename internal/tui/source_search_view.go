//go:build !plan9

package tui

import (
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Repaint searches only need matches in the displayed frame. An editor-local
// cache keeps repeated redraws cheap when its full-note keyboard search cache
// has been invalidated by an edit or a settings change.
const searchPaintContextRunes = 4096

type searchPaintCacheKey struct {
	revision                 uint64
	query, caseMode          string
	word, literal            bool
	visibleStart, visibleEnd int
}

type searchPaintCacheEntry struct {
	key     searchPaintCacheKey
	matches []searchMatch
	err     error
	valid   bool
}

func (m *Model) searchHighlightRanges(frame editorProjection) []searchMatch {
	if input := m.noteSearchInput; m.Overlay == "find" && input != nil {
		if input.current >= 0 {
			return input.cache.matches[input.current : input.current+1]
		}
		return nil
	}
	if m.noteSearchHighlighted {
		if cache := m.noteSearchCache; cache.valid && cache.query == m.NoteSearch &&
			cache.word == m.NoteSearchWord && cache.literal == m.noteSearchLiteral &&
			cache.caseMode == m.Config.TUI.SearchCase && cache.revision == m.Editor.Revision() {
			if cache.err != nil {
				return nil
			}
			start, end, ok := visibleSearchSourceRange(frame)
			if !ok {
				return nil
			}
			return searchMatchesInRange(cache.matches, start.runeOffset, end.runeOffset)
		}
		matches, err := m.boundedSearchMatches(frame)
		if err != nil {
			return nil
		}
		return matches
	}
	return nil
}

func (m *Model) boundedSearchMatches(frame editorProjection) ([]searchMatch, error) {
	if m.Editor == nil || m.NoteSearch == "" {
		return nil, nil
	}
	visibleStart, visibleEnd, ok := visibleSearchSourceRange(frame)
	if !ok {
		return nil, nil
	}
	key := searchPaintCacheKey{
		revision: m.Editor.Revision(), query: m.NoteSearch,
		caseMode: m.Config.TUI.SearchCase, word: m.NoteSearchWord, literal: m.noteSearchLiteral,
		visibleStart: visibleStart.runeOffset, visibleEnd: visibleEnd.runeOffset,
	}
	if m.Editor.searchPaintCache.valid && m.Editor.searchPaintCache.key == key {
		entry := m.Editor.searchPaintCache
		return entry.matches, entry.err
	}

	start, end := searchPaintWindow(m.Editor.Text, visibleStart.runeOffset, visibleEnd.runeOffset)
	local := string(m.Editor.Text[start:end])
	baseByte := visibleStart.byteOffset - len(string(m.Editor.Text[start:visibleStart.runeOffset]))
	var matches []searchMatch
	var err error
	if m.noteSearchLiteral {
		matches, err = findLiteralSearchMatches(local, m.NoteSearch, m.Config.TUI.SearchCase)
	} else {
		matches, err = findVimPatternMatches(local, m.NoteSearch, m.Config.TUI.SearchCase, m.NoteSearchWord)
	}
	if err == nil {
		filtered := matches[:0]
		for _, match := range matches {
			match.Start += start
			match.End += start
			match.ByteStart += baseByte
			match.ByteEnd += baseByte
			if !searchMatchTouchesRange(match, visibleStart.runeOffset, visibleEnd.runeOffset) {
				continue
			}
			filtered = append(filtered, match)
		}
		matches = filtered
	}
	m.Editor.searchPaintCache = searchPaintCacheEntry{
		key: key, matches: matches, err: err, valid: true,
	}
	entry := m.Editor.searchPaintCache
	return entry.matches, entry.err
}

func visibleSearchSourceRange(frame editorProjection) (start, end sourcePosition, ok bool) {
	startRune := int(^uint(0) >> 1)
	for _, row := range frame.rows {
		if row.source.start.runeOffset == row.source.end.runeOffset {
			continue
		}
		if row.source.start.runeOffset < startRune {
			start = row.source.start
			startRune = row.source.start.runeOffset
		}
		if row.source.end.runeOffset > end.runeOffset {
			end = row.source.end
		}
	}
	return start, end, startRune != int(^uint(0)>>1) && start.runeOffset < end.runeOffset
}

func searchPaintWindow(text []rune, visibleStart, visibleEnd int) (start, end int) {
	visibleStart = max(0, min(visibleStart, len(text)))
	visibleEnd = max(visibleStart, min(visibleEnd, len(text)))
	start = max(0, visibleStart-searchPaintContextRunes)
	end = min(len(text), visibleEnd+searchPaintContextRunes)
	// Keep one adjacent rune for word boundaries and line anchors. This also
	// prevents a CRLF pair from being split when the fixed context lands on its
	// second or first byte/rune. Do not scan toward a distant newline: one long
	// unbroken line must remain bounded by the context window.
	if start > 0 {
		start--
	}
	if end < len(text) {
		end++
	}
	if start > 0 && text[start] == '\n' && text[start-1] == '\r' {
		start--
	}
	if end < len(text) && end > 0 && text[end-1] == '\r' && text[end] == '\n' {
		end++
	}
	return start, end
}

func searchMatchesInRange(matches []searchMatch, start, end int) []searchMatch {
	first := sort.Search(len(matches), func(i int) bool { return matches[i].End > start })
	last := first
	for last < len(matches) && searchMatchTouchesRange(matches[last], start, end) {
		last++
	}
	return matches[first:last]
}

func searchMatchTouchesRange(match searchMatch, start, end int) bool {
	if match.Start == match.End {
		return match.Start >= start && match.Start <= end
	}
	return match.End > start && match.Start < end
}

func (m *Model) searchView(view string, frame editorProjection, roleStyles *markdownRoleStyles) string {
	if !m.colored() {
		return view
	}
	if _, _, selected := m.Editor.selectionRange(); selected {
		return view
	}
	matches := m.searchHighlightRanges(frame)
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
