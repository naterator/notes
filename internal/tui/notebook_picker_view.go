//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/termtext"
)

const paletteDateWidth = 10

func formatNoteDate(modified time.Time) string {
	if modified.IsZero() {
		return "-"
	}
	return modified.Local().Format("2006-01-02")
}

func paletteDateCell(modified time.Time, width int) string {
	return paletteRightCell(formatNoteDate(modified), width)
}

func pickerOrderLabel(order string) string {
	switch order {
	case notebookOrderBest:
		return "Best match"
	case notebookOrderModified:
		return "Newest"
	default:
		return "A–Z"
	}
}

// pickerLogo builds the palette header logo. The native image includes its
// own margins; the text badge needs right padding. Fitting is decided later
// against the panel's actual header cells, never a blanket terminal size.
func (m *Model) pickerLogo(level float64) (lines []string, totalWidth int) {
	logo, padding := m.nativeLogo(), 0
	if logo == "" {
		logo, padding = "\n"+m.textLogo(level), logoRightPadding
	}
	return strings.Split(logo, "\n"), lipgloss.Width(logo) + padding
}

// paletteLogoLayout places the palette header logo in the existing top-right
// header rows only when it fits beside at least 32 columns of title, query,
// scope and status content. Standard command palettes need their full header
// rows (height >= 12) and neither palette adds rows for the logo.
func (m *Model) paletteLogoLayout(inner, height int) (lines []string, width int, ok bool) {
	if height < 12 || inner < 44 {
		return nil, 0, false
	}
	lines, width = m.pickerLogo(1)
	if len(lines) == 0 || len(lines) > 4 || inner-width < 32 {
		return nil, 0, false
	}
	if p := &m.picker; p.active && p.kind == pickerNotebook && !p.dialog && p.mode == 0 {
		// The scoped header's title and removable chip must stay fully visible
		// beside the logo, or its click target would hide under the mark.
		need := lipgloss.Width("Notes")
		if chip := m.pickerScopeChip(); chip != "" {
			need += 2 + lipgloss.Width(chip)
		}
		if inner-width < need {
			return nil, 0, false
		}
	}
	return lines, width, true
}

func wrapPickerDetail(text string, width, maxLines int) []string {
	if strings.TrimSpace(text) == "" || maxLines <= 0 || width <= 0 {
		return nil
	}
	lines := strings.Split(ansi.Wrap(text, width, ""), "\n")
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[len(lines)-1] = clipText(lines[len(lines)-1]+"…", width)
	}
	return lines
}

// pickerDetailLine is one wrapped detail row. excerpt marks rows that came
// from the highlighted note's cached matching snippet so literal query terms
// can be emphasized without touching title, path or dialog rows.
type pickerDetailLine struct {
	text    string
	excerpt bool
}

func pickerDetailLines(lines []string, excerpt bool) []pickerDetailLine {
	out := make([]pickerDetailLine, len(lines))
	for i, line := range lines {
		out[i] = pickerDetailLine{text: line, excerpt: excerpt}
	}
	return out
}

func (m *Model) notebookPickerDetails(items []commandItem, selected, inner int, showDateCol, titleClipped bool) []pickerDetailLine {
	if m.DialogMessage != "" {
		return pickerDetailLines(wrapPickerDetail(termtext.Line(m.DialogMessage), inner, 3), false)
	}
	if selected < 0 || selected >= len(items) || items[selected].notebook == nil {
		return nil
	}
	match := items[selected].notebook
	note := match.Note
	var out []pickerDetailLine
	if titleClipped {
		out = append(out, pickerDetailLines(wrapPickerDetail(termtext.Line(note.Title), inner, 2), false)...)
	}
	meta := termtext.Line(note.ID)
	if !showDateCol {
		meta += " · Modified " + formatNoteDate(note.ModifiedAt)
	}
	out = append(out, pickerDetailLines(wrapPickerDetail(meta, inner, 2), false)...)
	snippet := strings.TrimSpace(termtext.Line(match.Snippet))
	if snippet != "" && snippet != filepathSlash(note.ID) {
		out = append(out, pickerDetailLines(wrapPickerDetail(snippet, inner, 2), true)...)
	}
	return out
}

// pickerExcerptTerms returns the folded current query terms when the selected
// excerpt may be highlighted: color is enabled, results are settled for the
// current query (not pending or stale), and the query has at least one term.
// Empty queries and in-flight or stale replies return nil.
func (m *Model) pickerExcerptTerms() []notebookTerm {
	p := &m.picker
	if !m.colored() || !p.active || p.pending || p.stale || !p.matched || p.matchedQuery != p.query {
		return nil
	}
	terms := notebookTerms(p.query)
	if len(terms) == 0 {
		return nil
	}
	return terms
}

type pickerExcerptSpan struct {
	start, end int // rune offsets in the sanitized excerpt line
}

// notebookExcerptSpans finds literal, case-insensitive occurrences of folded
// terms in a folded excerpt line and returns non-overlapping rune ranges.
// Folding is rune-by-rune, so rune offsets stay aligned with the original line
// for wide and non-ASCII characters. Adjacent matches merge, and the longest
// term wins when several start at the same rune.
func notebookExcerptSpans(folded []rune, terms []notebookTerm) []pickerExcerptSpan {
	if len(folded) == 0 || len(terms) == 0 {
		return nil
	}
	termRunes := make([][]rune, 0, len(terms))
	for _, term := range terms {
		if runes := []rune(term.text); len(runes) > 0 {
			termRunes = append(termRunes, runes)
		}
	}
	var spans []pickerExcerptSpan
	for pos := 0; pos < len(folded) && len(termRunes) > 0; {
		longest := 0
		for _, runes := range termRunes {
			if len(runes) <= longest || len(runes) > len(folded)-pos {
				continue
			}
			matched := true
			for i, r := range runes {
				if folded[pos+i] != r {
					matched = false
					break
				}
			}
			if matched {
				longest = len(runes)
			}
		}
		if longest == 0 {
			pos++
			continue
		}
		if n := len(spans); n > 0 && spans[n-1].end == pos {
			spans[n-1].end = pos + longest
		} else {
			spans = append(spans, pickerExcerptSpan{start: pos, end: pos + longest})
		}
		pos += longest
	}
	return spans
}

// notebookHighlightExcerpt renders one already clipped and sanitized excerpt
// line with literal term matches in match and all other text in muted. It
// returns false when nothing matches so the caller keeps the original muted
// rendering untouched. Original bytes are sliced through rune byte offsets,
// preserving non-ASCII text, wide characters and sanitized placeholders.
func notebookHighlightExcerpt(line string, terms []notebookTerm, muted, match lipgloss.Style) (string, bool) {
	folded := foldedRunes(line)
	spans := notebookExcerptSpans(folded, terms)
	if len(spans) == 0 {
		return "", false
	}
	offsets := make([]int, 0, len(folded)+1)
	for i := range line {
		offsets = append(offsets, i)
	}
	offsets = append(offsets, len(line))
	var out strings.Builder
	previous := 0
	for _, span := range spans {
		if span.start > previous {
			out.WriteString(muted.Render(line[offsets[previous]:offsets[span.start]]))
		}
		out.WriteString(match.Render(line[offsets[span.start]:offsets[span.end]]))
		previous = span.end
	}
	if previous < len(folded) {
		out.WriteString(muted.Render(line[offsets[previous]:]))
	}
	return out.String(), true
}

func (m *Model) notebookPickerStatus(promptLeft int, matchCount int) string {
	p := &m.picker
	scopeText := "in all notes"
	switch p.scope {
	case "", allGroupKey:
	case untaggedGroupKey:
		scopeText = "in Untagged"
	default:
		scopeText = "in #" + strings.TrimPrefix(p.scope, "tag:")
	}
	ordinal := "0 matches"
	if matchCount > 0 && m.CommandSelection >= 0 && m.CommandSelection < matchCount {
		ordinal = fmt.Sprintf("%d of %d", m.CommandSelection+1, matchCount)
	} else if matchCount > 0 {
		ordinal = fmt.Sprintf("0 of %d", matchCount)
	}
	status := ordinal + " " + scopeText
	if len(notebookTerms(p.query)) > 0 && p.total != matchCount {
		status += fmt.Sprintf(" · %d total", p.total)
	}
	switch {
	case p.err != nil:
		status = "Search failed: " + termtext.Line(p.err.Error())
	case p.pending:
		status = pickerPendingNotice + " · " + status
	}
	return status
}

// notebookPickerView renders the wide, date-aligned note picker used for
// all-notes, tag-scoped and startup searches.
func (m *Model) notebookPickerView() string {
	p := &m.picker
	width, height := m.palettePanelWidth(), m.commandPaletteHeight()
	inner := width - 4
	background := m.fieldBackground()
	logoLines, logoWidth, showLogo := m.paletteLogoLayout(inner, height)
	m.logoOnScreen = showLogo && m.nativeLogo() != ""
	topWidth := inner
	if showLogo {
		topWidth = inner - logoWidth
	}
	text := m.textStyle(m.palette().Text, background)
	muted := m.textStyle(m.palette().Muted, background)
	accent := m.textStyle(m.palette().Accent, background)
	if m.colored() {
		text = text.Bold(true)
	}
	prompt := m.CommandPrompt
	prompt.Prompt = "› "
	prompt.Placeholder = m.palettePlaceholder()
	prompt.SetVirtualCursor(!m.realCursor)
	m.styleInput(&prompt, background)
	queryLine := inputView(&prompt, topWidth)

	items := m.notebookNoteItems()
	selectedIndex := -1
	if len(items) > 0 && m.CommandSelection >= 0 && m.CommandSelection < len(items) {
		selectedIndex = m.CommandSelection
	}
	showDateCol := inner >= 37
	titleWidth := inner - 2
	if showDateCol {
		titleWidth = inner - 2 - 1 - paletteDateWidth
	}
	titleClipped := selectedIndex >= 0 && lipgloss.Width(termtext.Line(items[selectedIndex].label)) > titleWidth

	// Header: title and scope chip, with the logo occupying the top-right rows.
	header := text.Render("Notes")
	m.picker.scopeHit = pickerScopeHit{}
	if chip := m.pickerScopeChip(); chip != "" {
		notesWidth := lipgloss.Width("Notes")
		chipStart := 2 + notesWidth + 2
		avail := topWidth - notesWidth - 2
		display := chip
		if lipgloss.Width(display) > avail {
			const suffix = " ×]"
			display = clipText(strings.TrimSuffix(chip, suffix), avail-lipgloss.Width(suffix)) + suffix
		}
		header += "  " + accent.Render(display)
		chipWidth := lipgloss.Width(display)
		// The × and its closing bracket are the clickable remove target,
		// measured from the displayed chip rather than the untruncated tag.
		m.picker.scopeHit = pickerScopeHit{valid: true, row: 1, start: chipStart + chipWidth - 2, end: chipStart + chipWidth}
	}
	header = clipText(header, topWidth)

	// Status row: selected ordinal, scope, pending state, active order and
	// scan warnings stay together on the left so the logo rows never clip
	// them. A long scope is shortened before the order/scan suffix.
	statusBase := m.notebookPickerStatus(topWidth, len(items))
	statusSuffix := " · " + pickerOrderLabel(p.order)
	if len(m.ScanIssues) > 0 {
		statusSuffix += " · " + scanSummary(len(m.ScanIssues))
	}
	statusMuted := muted
	if p.err != nil {
		statusMuted = m.textStyle(m.palette().Warning, background)
	}
	statusAvail := max(0, topWidth-lipgloss.Width(statusSuffix))
	statusLine := statusMuted.Render(clipText(clipText(statusBase, statusAvail)+statusSuffix, topWidth))
	listStart := 4
	headingLine := ""
	if showDateCol {
		// Right-align the heading over the same paletteDateWidth cells used by
		// each date, after the logo's rows.
		headingLine = strings.Repeat(" ", max(0, inner-paletteDateWidth)) + muted.Render(paletteRightCell("Modified", paletteDateWidth))
		listStart = 5
	}

	details := m.notebookPickerDetails(items, selectedIndex, inner, showDateCol, titleClipped)
	detailCap := max(0, height-3-listStart-1)
	if len(details) > detailCap {
		details = details[:detailCap]
	}
	listCapacity := max(1, height-3-len(details)-listStart)
	start := 0
	if selectedIndex >= 0 {
		start = min(max(0, selectedIndex-listCapacity/2), max(0, len(items)-listCapacity))
	}
	end := min(len(items), start+listCapacity)

	lines := make([]string, height)
	lines[0] = ""
	lines[1] = header
	lines[2] = queryLine
	lines[3] = statusLine
	if showDateCol {
		lines[4] = headingLine
	}
	m.paletteMouseRows = make(map[int]int)

	if len(items) == 0 {
		message := "No matching notes"
		switch {
		case p.err != nil:
			message = "Search failed"
		case p.pending:
			message = pickerPendingNotice
		case strings.TrimSpace(p.query) == "" && p.scope == allGroupKey && len(m.Notes) == 0:
			if listCapacity >= 2 && listStart+1 < height-2 {
				lines[listStart] = text.Render("No notes yet")
				lines[listStart+1] = muted.Render(clipText("Press Enter to create a new note", inner))
				message = ""
			} else {
				message = "No notes yet · Enter creates one"
			}
		}
		if message != "" && listStart < height-2 {
			lines[listStart] = muted.Render(clipText(message, inner))
		}
	} else {
		for i := start; i < end; i++ {
			item := items[i]
			if item.notebook == nil {
				continue
			}
			note := item.notebook.Note
			mark := "  "
			selected := i == selectedIndex
			if selected {
				mark = "› "
			}
			title := clipText(termtext.Line(note.Title), titleWidth)
			var row string
			if showDateCol {
				titleCell := title + strings.Repeat(" ", max(0, titleWidth-lipgloss.Width(title)))
				date := paletteDateCell(note.ModifiedAt, paletteDateWidth)
				if selected {
					row = mark + titleCell + " " + date
				} else {
					row = mark + text.Render(titleCell) + " " + muted.Render(date)
				}
			} else {
				if selected {
					row = mark + title
				} else {
					row = mark + text.Render(title)
				}
			}
			lineIndex := listStart + (i - start)
			if lineIndex >= height-2 {
				break
			}
			if selected {
				row = m.selectedStyle().Width(inner).Render(row)
			}
			lines[lineIndex] = row
			m.paletteMouseRows[lineIndex] = i
		}
	}

	detailStart := height - 3 - len(details)
	excerptTerms := m.pickerExcerptTerms()
	matchStyle := accent.Bold(true)
	for i, detail := range details {
		lineIndex := detailStart + i
		if lineIndex >= listStart && lineIndex < height-2 {
			line := clipText(detail.text, inner)
			if detail.excerpt && len(excerptTerms) > 0 {
				if styled, ok := notebookHighlightExcerpt(line, excerptTerms, muted, matchStyle); ok {
					lines[lineIndex] = styled
					continue
				}
			}
			lines[lineIndex] = muted.Render(line)
		}
	}
	footer := pickerFooterText()
	if p.pending {
		footer = strings.Replace(footer, "Enter open", "Enter wait", 1)
	}
	lines[height-2] = muted.Render(clipText(footer, inner))
	lines[height-1] = ""

	if showLogo {
		for i := 0; i < len(logoLines) && i < len(lines); i++ {
			base := clipText(lines[i], topWidth)
			if pad := topWidth - lipgloss.Width(ansi.Strip(base)); pad > 0 {
				base += strings.Repeat(" ", pad)
			}
			lines[i] = base + logoLines[i]
		}
	}
	return m.paddedBlock(strings.Join(lines, "\n"), width, height, background)
}

// pickerFooterText is shared by tests describing the active picker keys.
func pickerFooterText() string {
	return "↑↓ select    Enter open    Ctrl+R sort    Ctrl+T reveal    Esc back"
}
