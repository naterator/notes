//go:build !plan9

package tui

import (
	"math"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/lucasb-eyer/go-colorful"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	gfm "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Bound synchronous parsing while typing. Large notes still use the existing
// windowed source editor.
const (
	markdownPreviewLimit  = 256 << 10
	maxMarkdownTableWidth = 256
)

var markdownParser = goldmark.New(goldmark.WithExtensions(extension.GFM)).Parser()

type markdownFormat uint16

const (
	mdHeading markdownFormat = 1 << iota
	mdStrong
	mdEmphasis
	mdLink
	mdCode
	mdStrike
	mdMarker
	mdDecoded
)

type markdownSpan struct {
	text               string
	format             markdownFormat
	byteStart, byteEnd int
	generated          bool
}

type markdownLine []markdownSpan

type markdownRows struct {
	lines       map[int]markdownLine
	tableWidths map[int]int
}

type markdownPreview struct {
	revision uint64
	markdownRows
}

type markdownSource struct {
	data   []byte
	starts []int
	markdownRows
}

func compileMarkdown(data []byte) markdownRows {
	source := markdownSource{data: data, starts: []int{0}, markdownRows: markdownRows{
		lines: make(map[int]markdownLine), tableWidths: make(map[int]int),
	}}
	for i, b := range data {
		if b == '\n' {
			source.starts = append(source.starts, i+1)
		}
	}
	doc := markdownParser.Parse(text.NewReader(data))
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.Paragraph, *ast.TextBlock, *ast.Heading:
			source.prose(n)
			return ast.WalkSkipChildren, nil
		case *ast.CodeBlock, *ast.FencedCodeBlock:
			source.code(n)
		case *ast.ThematicBreak:
			if row := source.row(n.Pos()); row >= 0 {
				source.lines[row] = markdownLine{source.rowSpan(row, "────", mdMarker)}
			}
		case *gfm.Table:
			source.table(n)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return source.markdownRows
}

func (s markdownSource) row(pos int) int {
	return sort.Search(len(s.starts), func(i int) bool { return s.starts[i] > pos }) - 1
}

func (s markdownSource) rawLine(row int) string {
	end := len(s.data)
	if row+1 < len(s.starts) {
		end = s.starts[row+1]
	}
	raw := string(s.data[s.starts[row]:end])
	if strings.HasSuffix(raw, "\n") {
		return strings.TrimSuffix(strings.TrimSuffix(raw, "\n"), "\r")
	}
	return raw
}

func (s markdownSource) span(start, end int, value string, format markdownFormat) markdownSpan {
	return markdownSpan{text: value, format: format, byteStart: start, byteEnd: end, generated: value != string(s.data[start:end])}
}

func (s markdownSource) rowSpan(row int, value string, format markdownFormat) markdownSpan {
	start := s.starts[row]
	return s.span(start, start+len(s.rawLine(row)), value, format)
}

func (s markdownSource) prose(block ast.Node) {
	segments := block.Lines()
	if segments.Len() == 0 {
		return
	}
	var format markdownFormat
	if block.Kind() == ast.KindHeading {
		format = mdHeading
	}
	rows := make(map[int]markdownLine, segments.Len())
	for i := 0; i < segments.Len(); i++ {
		segment := segments.At(i)
		row := s.row(segment.Start)
		// Preserve indentation and ordered numbering from the source prefix.
		// The parsed block tells us when a prefix is actual Markdown.
		prefix := string(s.data[s.starts[row]:segment.Start])
		original := prefix
		if strings.Contains(prefix, ">") {
			prefix = strings.ReplaceAll(prefix, ">", "│")
		}
		if format == mdHeading {
			prefix = strings.TrimRight(strings.TrimRight(strings.TrimRight(prefix, " \t"), "#"), " \t")
			if prefix != "" {
				prefix += " "
			}
		}
		if item, ok := block.Parent().(*ast.ListItem); ok && i == 0 && item.FirstChild() == block && s.row(item.Pos()) == row {
			list := item.Parent().(*ast.List)
			if !list.IsOrdered() {
				prefix = strings.TrimRight(prefix, " \t")
				prefix = strings.TrimSuffix(prefix, string(list.Marker)) + "• "
			}
		}
		if prefix != "" || original != prefix {
			var prefixFormat markdownFormat
			if prefix != original || strings.TrimSpace(prefix) != "" {
				prefixFormat = mdMarker
			}
			rows[row] = markdownLine{s.span(s.starts[row], segment.Start, prefix, prefixFormat)}
		} else {
			rows[row] = nil
		}
	}
	if !s.inline(block, format, rows) {
		return
	}
	for row, line := range rows {
		for _, span := range line {
			if span.format != 0 {
				s.lines[row] = line
				break
			}
		}
	}
	// Setext underlines occupy a source row of their own.
	if format == mdHeading {
		row := s.row(segments.At(segments.Len() - 1).Start)
		first := segments.At(0).Start
		prefix := string(s.data[s.starts[s.row(first)]:first])
		if !strings.Contains(prefix, "#") && row+1 < len(s.starts) {
			underline := strings.TrimSpace(s.rawLine(row + 1))
			if underline != "" && (strings.Trim(underline, "=") == "" || strings.Trim(underline, "-") == "") {
				s.lines[row+1] = markdownLine{s.rowSpan(row+1, "─", mdMarker)}
			}
		}
	}
}

func (s markdownSource) inline(block ast.Node, initial markdownFormat, rows map[int]markdownLine) bool {
	// The stack mirrors only styling changes, with each child inheriting its
	// parent's styles (for example, emphasis inside a link).
	formats := []markdownFormat{initial}
	ok := true
	_ = ast.Walk(block, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if node == block {
			return ast.WalkContinue, nil
		}
		if !entering {
			formats = formats[:len(formats)-1]
			return ast.WalkContinue, nil
		}
		format := formats[len(formats)-1]
		var value string
		start, end := node.Pos(), node.Pos()
		switch n := node.(type) {
		case *ast.Emphasis:
			if n.Level == 2 {
				format |= mdStrong
			} else {
				format |= mdEmphasis
			}
		case *gfm.Strikethrough:
			format |= mdStrike
		case *ast.Link, *ast.Image:
			format |= mdLink
			if !n.HasChildren() {
				ok = false // Keep the original destination for an empty label.
			}
		case *ast.CodeSpan:
			format |= mdCode
		case *ast.AutoLink:
			value = string(n.Label(s.data))
			format |= mdLink
			row := s.row(start)
			if row >= 0 {
				lineEnd := s.starts[row] + len(s.rawLine(row))
				if offset := strings.Index(string(s.data[start:lineEnd]), value); offset >= 0 {
					start += offset
					end = start + len(value)
				}
			}
		case *gfm.TaskCheckBox:
			value = "☐ "
			if n.IsChecked {
				value = "☑ "
			}
			format |= mdMarker
			if row := s.row(start); row >= 0 {
				lineEnd := s.starts[row] + len(s.rawLine(row))
				end = min(start+3, lineEnd)
				if end < lineEnd && (s.data[end] == ' ' || s.data[end] == '\t') {
					end++
				}
			}
		case *ast.Text:
			value = strings.TrimSuffix(strings.TrimSuffix(string(n.Segment.Value(s.data)), "\n"), "\r")
			start, end = n.Segment.Start, n.Segment.Stop
			for end > start && (s.data[end-1] == '\r' || s.data[end-1] == '\n') {
				end--
			}
			if !n.IsRaw() {
				decoded := string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations([]byte(value)))))
				if value != decoded {
					format |= mdDecoded
					value = decoded
				}
			}
		default:
			ok = false // Preserve source for inline HTML and unknown extensions.
		}
		if !ok {
			return ast.WalkStop, nil
		}
		if value != "" {
			row := s.row(node.Pos())
			if line, exists := rows[row]; exists {
				rows[row] = append(line, s.span(start, end, value, format))
			}
		}
		formats = append(formats, format)
		return ast.WalkContinue, nil
	})
	return ok
}

func (s markdownSource) code(block ast.Node) {
	lines := block.Lines()
	for i := 0; i < lines.Len(); i++ {
		row := s.row(lines.At(i).Start)
		s.lines[row] = markdownLine{s.rowSpan(row, s.rawLine(row), mdCode)}
	}
	if block.Kind() != ast.KindFencedCodeBlock {
		return
	}
	open := s.row(block.Pos())
	if open < 0 {
		return
	}
	s.lines[open] = markdownLine{s.rowSpan(open, s.rawLine(open), mdMarker)}
	closing := open + 1
	if lines.Len() > 0 {
		closing = s.row(lines.At(lines.Len()-1).Start) + 1
	}
	fence := strings.TrimLeft(string(s.data[block.Pos():s.starts[open]+len(s.rawLine(open))]), " \t")
	if fence == "" || !strings.ContainsRune("`~", rune(fence[0])) || closing >= len(s.starts) {
		return
	}
	char := string(fence[0])
	openCount := len(fence) - len(strings.TrimLeft(fence, char))
	last := strings.TrimSpace(s.rawLine(closing))
	if len(last) >= openCount && strings.Trim(last, char) == "" {
		s.lines[closing] = markdownLine{s.rowSpan(closing, s.rawLine(closing), mdMarker)}
	}
}

func (s markdownSource) table(table *gfm.Table) {
	type tableRow struct {
		row   int
		cells []markdownLine
	}
	widths := make([]int, len(table.Alignments))
	if len(widths) == 0 || 3*(len(widths)-1) > maxMarkdownTableWidth {
		return
	}
	var rows []tableRow
	for child := table.FirstChild(); child != nil; child = child.NextSibling() {
		row := s.row(child.Pos())
		if row < 0 {
			return
		}
		format := markdownFormat(0)
		if child.Kind() == gfm.KindTableHeader {
			format = mdStrong
		}
		cells := make([]markdownLine, len(widths))
		for i, cell := 0, child.FirstChild(); i < len(cells) && cell != nil; i, cell = i+1, cell.NextSibling() {
			parts := map[int]markdownLine{row: nil}
			if !s.inline(cell, format, parts) {
				return
			}
			cells[i] = parts[row]
			for j := range cells[i] {
				// Table widths are measured relative to the cell, so use
				// fixed spaces for tabs within a cell.
				if strings.ContainsRune(cells[i][j].text, '\t') {
					cells[i][j].text = strings.ReplaceAll(cells[i][j].text, "\t", "    ")
					cells[i][j].generated = true
				}
			}
			widths[i] = max(widths[i], markdownWidth(cells[i]))
		}
		rows = append(rows, tableRow{row, cells})
	}
	if len(rows) == 0 {
		return
	}
	total := 3 * (len(widths) - 1)
	for _, width := range widths {
		total += width
	}
	// Avoid multiplying one wide cell by every row in a sparse table.
	if total > maxMarkdownTableWidth || total*len(rows) > markdownPreviewLimit {
		return
	}
	rule := make([]string, len(widths))
	for i, width := range widths {
		rule[i] = strings.Repeat("─", width)
	}
	headerRule := rows[0].row + 1
	s.lines[headerRule] = markdownLine{s.rowSpan(headerRule, strings.Join(rule, "─┼─"), mdMarker)}
	s.tableWidths[headerRule] = total
	for _, row := range rows {
		var line markdownLine
		for i, cell := range row.cells {
			if i > 0 {
				line = append(line, markdownSpan{text: " │ ", format: mdMarker, generated: true})
			}
			gap := widths[i] - markdownWidth(cell)
			left := 0
			switch table.Alignments[i] {
			case gfm.AlignRight:
				left = gap
			case gfm.AlignCenter:
				left = gap / 2
			}
			line = append(line, markdownSpan{text: strings.Repeat(" ", left), generated: true})
			line = append(line, cell...)
			line = append(line, markdownSpan{text: strings.Repeat(" ", gap-left), generated: true})
		}
		s.lines[row.row] = line
		s.tableWidths[row.row] = total
	}
}

func markdownWidth(line markdownLine) int {
	return ansi.StringWidth((markdownStyles{}).render(line))
}

type markdownStyles struct {
	text, accent, code, muted lipgloss.Style
}

func (m *Model) markdownFormatting() bool {
	return m.Config.TUI.MarkdownFormatting != m.invertMarkdownFormatting
}

func (m *Model) markdownStyles() markdownStyles {
	p, bg := m.palette(), m.canvasBackground()
	return markdownStyles{
		text: m.textStyle(p.Text, bg), accent: m.textStyle(p.Accent, bg),
		code: m.textStyle(markdownCodeForeground(p.Key, p.Accent, bg), bg), muted: m.textStyle(p.Muted, bg),
	}
}

// markdownCodeForeground keeps the code-color workaround local to the
// Markdown renderer. Palette.Key is also used by the footer and key hints,
// so filling it in or adjusting it globally would change unrelated parts of
// the interface. An explicit key color is kept when it meets the contrast
// gate; otherwise only the Markdown copy is adjusted for the active canvas.
func markdownCodeForeground(key, accent, canvas string) string {
	foreground := key
	if foreground == "" {
		foreground = accent
	}
	return markdownEnsureContrast(foreground, canvas, 4.5)
}

func markdownParseColor(value string) (colorful.Color, bool) {
	parsed, err := colorful.Hex(value)
	return parsed, err == nil
}

func markdownLuminance(value colorful.Color) float64 {
	channel := func(c float64) float64 {
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(value.R) + 0.7152*channel(value.G) + 0.0722*channel(value.B)
}

func markdownContrast(a, b colorful.Color) float64 {
	x, y := markdownLuminance(a), markdownLuminance(b)
	if x < y {
		x, y = y, x
	}
	return (x + 0.05) / (y + 0.05)
}

func markdownProfileColor(value colorful.Color, profile colorprofile.Profile) colorful.Color {
	if profile == colorprofile.TrueColor {
		return value
	}
	converted, ok := colorful.MakeColor(profile.Convert(value))
	if !ok {
		return value
	}
	return converted
}

// markdownMinimumContrast includes the two fixed-color profiles that can
// represent the Notes palettes. A color that is readable in truecolor but
// collapses below the threshold after xterm-256 quantization is not a useful
// fallback on a real terminal.
func markdownMinimumContrast(foreground, canvas colorful.Color) float64 {
	minimum := markdownContrast(foreground, canvas)
	minimum = min(minimum, markdownContrast(
		markdownProfileColor(foreground, colorprofile.ANSI256),
		markdownProfileColor(canvas, colorprofile.ANSI256),
	))
	return minimum
}

func markdownMix(a, b colorful.Color, amount float64) colorful.Color {
	return a.BlendRgb(b, amount).Clamped()
}

// markdownEnsureContrast is deliberately renderer-local. Phase 1 moves this
// logic into the theme package with the complete Markdown role derivation;
// phase 0 only needs a readable inline-code fallback for schemes without Key.
func markdownEnsureContrast(foreground, canvas string, minimum float64) string {
	fg, fgOK := markdownParseColor(foreground)
	bg, bgOK := markdownParseColor(canvas)
	if !fgOK || !bgOK || markdownMinimumContrast(fg, bg) >= minimum {
		return foreground
	}

	black, white := colorful.Color{}, colorful.Color{R: 1, G: 1, B: 1}
	order := [2]colorful.Color{black, white}
	if markdownLuminance(bg) < 0.5 {
		order = [2]colorful.Color{white, black}
	}
	for _, target := range order {
		for step := 1; step <= 24; step++ {
			candidate := markdownMix(fg, target, float64(step)/24)
			if markdownMinimumContrast(candidate, bg) >= minimum {
				return candidate.Hex()
			}
		}
	}

	if markdownMinimumContrast(white, bg) >= markdownMinimumContrast(black, bg) {
		return white.Hex()
	}
	return black.Hex()
}

func (s markdownStyles) render(line markdownLine) string {
	var out strings.Builder
	column := 0
	for _, span := range line {
		style := s.text
		format := span.format
		switch {
		case format&mdCode != 0:
			style = s.code
		case format&(mdHeading|mdLink) != 0:
			style = s.accent
		case format&mdMarker != 0:
			style = s.muted
		}
		style = style.Bold(format&(mdHeading|mdStrong) != 0).
			Italic(format&mdEmphasis != 0).Underline(format&mdLink != 0).
			Strikethrough(format&mdStrike != 0)
		safe := strings.Map(func(r rune) rune {
			if r == '\t' {
				return r
			}
			return displayRune(r)
		}, span.text)
		for _, part := range strings.SplitAfter(safe, "\t") {
			tab := strings.HasSuffix(part, "\t")
			part = strings.TrimSuffix(part, "\t")
			out.WriteString(style.Render(part))
			column += ansi.StringWidth(part)
			if tab {
				spaces := 4 - column%4
				out.WriteString(style.Render(strings.Repeat(" ", spaces)))
				column += spaces
			}
		}
	}
	return out.String()
}

// Wrap text to fit the source line's existing rows. Recut styled content for
// each row so wrapping does not carry an ANSI style into neighboring panes.
func wrapMarkdown(styled string, width int) []string {
	plain := ansi.Strip(styled)
	if ansi.StringWidth(plain) <= width {
		return []string{styled}
	}
	lines := strings.Split(ansi.Wrap(plain, width, ""), "\n")
	column := 0
	for i, line := range lines {
		start := strings.Index(plain, line)
		if start < 0 {
			return nil
		}
		column += ansi.StringWidth(plain[:start])
		end := column + ansi.StringWidth(line)
		lines[i] = ansi.Cut(styled, column, end)
		if ansi.Strip(lines[i]) != line {
			return nil
		}
		plain = plain[start+len(line):]
		column = end
	}
	return lines
}

func (e *Editor) markdownView(styles markdownStyles) string {
	view := e.view()
	if _, _, selected := e.selectionRange(); selected || len(e.Text) > markdownPreviewLimit {
		return view
	}
	if e.markdown == nil || e.markdown.revision != e.rev {
		raw := e.Value()
		e.markdown = &markdownPreview{revision: e.rev}
		if len(raw) <= markdownPreviewLimit && strings.ContainsAny(raw, "#*_~`[<>|-+.&\\") {
			e.markdown.markdownRows = compileMarkdown([]byte(raw))
		}
	}
	if len(e.markdown.lines) == 0 {
		return view
	}
	rows := strings.Split(view, "\n")
	area, width := e.Area, e.Area.Width()
	blank := styles.text.Render(strings.Repeat(" ", width))
	for y := 0; y < len(rows); {
		position := area.PositionAt(0, y)
		end := y + 1
		for end < len(rows) && area.PositionAt(0, end).Row == position.Row {
			end++
		}
		sourceRow := e.displayFirst + position.Row
		line, ok := e.markdown.lines[sourceRow]
		// Keep the active row and retain source for a clipped leading wrap,
		// where the beginning of the formatted line is outside the viewport.
		if ok && position.Row != area.Line() && position.Col == 0 && e.markdown.tableWidths[sourceRow] <= width {
			formatted := wrapMarkdown(styles.render(line), width)
			if len(formatted) > 0 && len(formatted) <= end-y {
				for i := y; i < end; i++ {
					rows[i] = blank
				}
				copy(rows[y:end], formatted)
			}
		}
		y = end
	}
	return strings.Join(rows, "\n")
}
