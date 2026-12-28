//go:build !plan9

package tui

import (
	"bytes"
	"net/url"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/pkg/notebook"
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

type markdownFormat uint32

const (
	mdHeading markdownFormat = 1 << iota
	mdStrong
	mdEmphasis
	mdLink
	mdCode
	mdStrike
	mdMarker
	mdDecoded
	mdURL
	mdImage
	mdTag
	mdListMarker
	mdTaskOpen
	mdTaskDone
	mdTaskDoneText
	mdQuoteBar
	mdQuoteText
	mdRule
	mdCodeBlock
	mdCodeFence
	mdCodeLanguage
	mdFrontMatterKey
	mdFrontMatterValue
	mdHeadingMarker
)

type markdownSpan struct {
	text               string
	format             markdownFormat
	level              uint8
	byteStart, byteEnd int
	generated          bool
	syntax             markdownSyntaxRole
}

type markdownLine []markdownSpan

type markdownRows struct {
	lines       map[int]markdownLine
	tableWidths map[int]int
	starts      []int
}

type markdownPreview struct {
	revision uint64
	source   string
	syntax   bool
	markdownRows
}

type markdownSource struct {
	data   []byte
	tags   []notebook.TagSpan
	syntax *markdownSyntaxCache
	markdownRows
}

func compileMarkdown(data []byte) markdownRows {
	return compileMarkdownWithSyntax(data, nil)
}

func compileMarkdownWithSyntax(data []byte, syntax *markdownSyntaxCache) markdownRows {
	source := markdownSource{data: data, syntax: syntax, markdownRows: markdownRows{
		lines: make(map[int]markdownLine), tableWidths: make(map[int]int), starts: []int{0},
	}}
	for i, b := range data {
		if b == '\n' {
			source.starts = append(source.starts, i+1)
		}
	}
	markdown, end := notebook.MaskFrontMatter(data)
	if end > 0 {
		source.frontMatter(end)
	}
	reader := text.NewReader(markdown)
	if end == 0 && bytes.HasPrefix(markdown, []byte{0xef, 0xbb, 0xbf}) {
		reader.Advance(3)
	}
	doc := markdownParser.Parse(reader)
	if bytes.IndexByte(data, '#') >= 0 {
		source.tags = notebook.TagSpansInDocument(data, doc)
	}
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
				source.lines[row] = markdownLine{source.rowSpan(row, "────", mdRule)}
			}
		case *gfm.Table:
			source.table(n)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return source.markdownRows
}

func (s markdownSource) frontMatter(end int) {
	for row, start := range s.starts {
		if start >= end {
			break
		}
		raw := s.rawLine(row)
		if key, value, ok := strings.Cut(raw, ":"); ok && strings.TrimSpace(key) != "" {
			cut := start + len(key) + 1
			s.lines[row] = markdownLine{
				s.span(start, cut, key+":", mdFrontMatterKey),
				s.span(cut, start+len(raw), value, mdFrontMatterValue),
			}
		} else {
			s.lines[row] = markdownLine{s.rowSpan(row, raw, mdMarker)}
		}
	}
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

func (s markdownSource) rowStart(row int) int {
	start := s.starts[row]
	if row == 0 && bytes.HasPrefix(s.data, []byte{0xef, 0xbb, 0xbf}) {
		return start + 3
	}
	return start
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
	var level uint8
	if heading, ok := block.(*ast.Heading); ok {
		format, level = mdHeading, uint8(heading.Level)
	}
	for parent := block.Parent(); parent != nil; parent = parent.Parent() {
		if parent.Kind() == ast.KindBlockquote {
			format |= mdQuoteText
			break
		}
	}
	task, isTask := block.FirstChild().(*gfm.TaskCheckBox)
	if isTask && task.IsChecked {
		format |= mdTaskDoneText
	}
	rows := make(map[int]markdownLine, segments.Len())
	var atxRow = -1
	for i := 0; i < segments.Len(); i++ {
		segment := segments.At(i)
		row := s.row(segment.Start)
		// Preserve indentation and ordered numbering from the source prefix.
		// The parsed block tells us when a prefix is actual Markdown.
		lineStart := s.rowStart(row)
		prefix := string(s.data[lineStart:segment.Start])
		original := prefix
		var prefixFormat markdownFormat
		if strings.Contains(prefix, ">") {
			prefix = strings.ReplaceAll(prefix, ">", "▌")
			prefixFormat = mdQuoteBar
		}
		if format&mdHeading != 0 {
			if marker := strings.IndexByte(prefix, '#'); marker >= 0 {
				atxRow = row
				prefixFormat = mdHeadingMarker
				if level == 1 {
					// The leading space and trailing badge space together
					// occupy the same columns as the opening syntax.
					prefix = prefix[:marker] + prefix[marker+1:]
					prefixFormat = mdHeading
				}
			}
		}
		if item, ok := block.Parent().(*ast.ListItem); ok && i == 0 && item.FirstChild() == block && s.row(item.Pos()) == row {
			list := item.Parent().(*ast.List)
			if !list.IsOrdered() {
				prefix = strings.TrimRight(prefix, " \t")
				prefix = strings.TrimSuffix(prefix, string(list.Marker))
				if !isTask {
					prefix += "• "
				}
			}
			if prefixFormat == 0 {
				prefixFormat = mdListMarker
			}
		}
		if prefix != "" || original != prefix {
			if prefixFormat == 0 && (prefix != original || strings.TrimSpace(prefix) != "") {
				prefixFormat = mdMarker
			}
			rows[row] = markdownLine{s.span(lineStart, segment.Start, prefix, prefixFormat)}
		} else {
			rows[row] = nil
		}
	}
	if !s.inline(block, format, rows) {
		return
	}
	for row, line := range rows {
		if row == atxRow && len(line) > 0 {
			line = s.finishATX(row, line, level)
		}
		for i := range line {
			line[i].level = level
		}
		for _, span := range line {
			if span.format != 0 {
				s.lines[row] = line
				break
			}
		}
	}
	// Setext underlines occupy a source row of their own.
	if format&mdHeading != 0 {
		row := s.row(segments.At(segments.Len() - 1).Start)
		first := segments.At(0).Start
		prefix := string(s.data[s.starts[s.row(first)]:first])
		if !strings.Contains(prefix, "#") && row+1 < len(s.starts) {
			underline := strings.TrimSpace(s.rawLine(row + 1))
			if underline != "" && (strings.Trim(underline, "=") == "" || strings.Trim(underline, "-") == "") {
				rule := "─"
				if level == 1 {
					rule = "═"
				}
				span := s.rowSpan(row+1, rule, mdHeading|mdRule)
				span.level = level
				s.lines[row+1] = markdownLine{span}
			}
		}
	}
}

func (s markdownSource) finishATX(row int, line markdownLine, level uint8) markdownLine {
	// Keep inline syntax in headings so entering the source row does not
	// move later text on the line. Content spans still carry their roles.
	start, end := s.rowStart(row), s.starts[row]+len(s.rawLine(row))
	last := start
	out := make(markdownLine, 0, len(line)+2)
	for i, span := range line {
		if span.byteStart < last || span.byteEnd > end || span.byteStart >= span.byteEnd {
			continue
		}
		if span.byteStart > last {
			out = append(out, s.span(last, span.byteStart, string(s.data[last:span.byteStart]), mdMarker))
		}
		if i > 0 && span.generated {
			original := string(s.data[span.byteStart:span.byteEnd])
			if ansi.StringWidth(original) != ansi.StringWidth(span.text) {
				span.text, span.generated = original, false
			}
		}
		out = append(out, span)
		last = span.byteEnd
	}
	if level == 1 {
		out = append(out, s.span(last, last, " ", mdHeading))
	}
	if last >= end {
		return out
	}
	tail := string(s.data[last:end])
	markers := strings.TrimSpace(tail)
	if strings.Trim(markers, "#") == "" {
		out = append(out, s.span(last, end, tail, mdHeadingMarker))
	} else {
		out = append(out, s.span(last, end, tail, mdMarker))
	}
	return out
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
			format := formats[len(formats)-1]
			switch n := node.(type) {
			case *ast.Link:
				s.inlineLinkHint(rows, n, format)
			case *ast.CodeSpan:
				if last, ok := n.LastChild().(*ast.Text); ok {
					s.inlineCodeCloser(rows, n.Pos(), last.Segment.Stop, format)
				}
			}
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
		case *ast.Link:
			format |= mdLink
			if !n.HasChildren() {
				ok = false // Keep the original destination for an empty label.
			}
		case *ast.Image:
			format |= mdImage
			if start >= 0 && start+2 <= len(s.data) && string(s.data[start:start+2]) == "![" {
				value, end = "▣ ", start+2
			}
		case *ast.CodeSpan:
			format |= mdCode
			count := s.backticks(start)
			if count > 0 {
				value, end = strings.Repeat(" ", count), start+count
			}
		case *ast.AutoLink:
			value = string(n.Label(s.data))
			format |= mdURL
			row := s.row(start)
			if row >= 0 {
				lineEnd := s.starts[row] + len(s.rawLine(row))
				if offset := strings.Index(string(s.data[start:lineEnd]), value); offset >= 0 {
					start += offset
					end = start + len(value)
				}
			}
		case *gfm.TaskCheckBox:
			value, format = "☐ ", mdTaskOpen
			if n.IsChecked {
				value, format = "☑ ", mdTaskDone
			}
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
				decoded := decodeMarkdownInline([]byte(value))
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
				span := s.span(start, end, value, format)
				if format&mdCode == 0 && (strings.ContainsRune(value, '#') || s.tagOverlaps(start, end)) {
					line = s.tagSpans(line, span)
				} else {
					line = append(line, span)
				}
				rows[row] = line
			}
		}
		formats = append(formats, format)
		return ast.WalkContinue, nil
	})
	return ok
}

func (s markdownSource) backticks(start int) int {
	end := start
	for end >= 0 && end < len(s.data) && s.data[end] == '`' {
		end++
	}
	return end - start
}

func (s markdownSource) inlineCodeCloser(rows map[int]markdownLine, open, start int, format markdownFormat) {
	count := s.backticks(open)
	if count == 0 {
		return
	}
	end := start
	for end < len(s.data) && (s.data[end] == ' ' || s.data[end] == '\t') {
		end++
	}
	if s.backticks(end) != count {
		return
	}
	row := s.row(end)
	if line, exists := rows[row]; exists {
		rows[row] = append(line, s.span(end, end+count, strings.Repeat(" ", count), format))
	}
}

func (s markdownSource) inlineLinkHint(rows map[int]markdownLine, link *ast.Link, format markdownFormat) {
	if len(link.Title) > 0 || len(link.Destination) == 0 {
		return
	}
	row := s.row(link.Pos())
	line, ok := rows[row]
	if !ok || len(line) == 0 || link.Pos() < s.starts[row] {
		return
	}
	start := line[len(line)-1].byteEnd
	from := s.starts[row]
	raw := s.rawLine(row)
	if start <= link.Pos() || start >= from+len(raw) {
		return
	}
	// Only actual closing markup can occur between the last rendered label
	// span and the start of this destination; a later link is independent.
	closingLabel := start - from
	for closingLabel < len(raw) && strings.ContainsRune("*_~`", rune(raw[closingLabel])) {
		closingLabel++
	}
	if !strings.HasPrefix(raw[closingLabel:], "](") {
		return
	}
	_, closing := inlineDestination(raw, closingLabel+2)
	if closing < 0 {
		return
	}
	var hint string
	destination := string(link.Destination)
	u, err := url.Parse(destination)
	if err != nil {
		return
	}
	if host := u.Hostname(); host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		hint = " ↗ " + host
	} else if u.Host == "" && u.Scheme == "" {
		hint = " → " + destination
	}
	freed := ansi.StringWidth(raw[closingLabel:closing+1]) + 1
	if hint != "" && ansi.StringWidth(hint) <= freed {
		// The hint has its own readable, dim role; retain a finished task's
		// strikethrough over all its content.
		rows[row] = append(line, s.span(from+closingLabel, from+closing+1, hint, mdURL|format&mdTaskDoneText))
	}
}

func decodeMarkdownInline(source []byte) string {
	return string(util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(source))))
}

func (s markdownSource) tagOverlaps(start, end int) bool {
	if start >= end || len(s.tags) == 0 {
		return false
	}
	found := sort.Search(len(s.tags), func(i int) bool { return s.tags[i].End > start })
	return found < len(s.tags) && s.tags[found].Start < end
}

func (s markdownSource) tagSpans(line markdownLine, span markdownSpan) markdownLine {
	start := span.byteStart
	if start >= span.byteEnd || len(s.tags) == 0 {
		return append(line, span)
	}
	var tags []notebook.TagSpan
	found := sort.Search(len(s.tags), func(i int) bool { return s.tags[i].End > start })
	for i := found; i < len(s.tags); i++ {
		tag := s.tags[i]
		if tag.Start >= span.byteEnd {
			break
		}
		if tag.Start < start {
			tag.Start = start
		}
		if tag.End > span.byteEnd {
			tag.End = span.byteEnd
		}
		tags = append(tags, tag)
	}
	if len(tags) == 0 {
		return append(line, span)
	}
	text := func(from, to int) markdownSpan {
		value := string(s.data[from:to])
		if span.format&mdDecoded != 0 {
			value = decodeMarkdownInline(s.data[from:to])
		}
		return s.span(from, to, value, span.format)
	}
	for _, tag := range tags {
		if start < tag.Start {
			line = append(line, text(start, tag.Start))
		}
		line = append(line, s.span(tag.Start, tag.End, string(s.data[tag.Start:tag.End]), span.format|mdTag))
		start = tag.End
	}
	if start < span.byteEnd {
		line = append(line, text(start, span.byteEnd))
	}
	return line
}

func (s markdownSource) code(block ast.Node) {
	lines := block.Lines()
	for i := 0; i < lines.Len(); i++ {
		row := s.row(lines.At(i).Start)
		s.lines[row] = markdownLine{s.rowSpan(row, s.rawLine(row), mdCodeBlock)}
	}
	if block.Kind() != ast.KindFencedCodeBlock {
		return
	}
	open := s.row(block.Pos())
	if open < 0 {
		return
	}
	s.lines[open] = markdownLine{s.rowSpan(open, s.rawLine(open), mdCodeFence)}
	if fenced, ok := block.(*ast.FencedCodeBlock); ok && fenced.Info != nil {
		start, end := fenced.Info.Segment.Start, fenced.Info.Segment.Stop
		rowEnd := s.starts[open] + len(s.rawLine(open))
		if start >= s.starts[open] && end <= rowEnd {
			s.lines[open] = markdownLine{
				s.span(s.starts[open], start, string(s.data[s.starts[open]:start]), mdCodeFence),
				s.span(start, end, string(s.data[start:end]), mdCodeLanguage),
				s.span(end, rowEnd, string(s.data[end:rowEnd]), mdCodeFence),
			}
			if s.syntax != nil {
				s.highlightFence(string(s.data[start:end]), lines)
			}
		}
	}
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
		s.lines[closing] = markdownLine{s.rowSpan(closing, s.rawLine(closing), mdCodeFence)}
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
	s.lines[headerRule] = markdownLine{s.rowSpan(headerRule, strings.Join(rule, "─┼─"), mdRule)}
	s.tableWidths[headerRule] = total
	for _, row := range rows {
		var line markdownLine
		for i, cell := range row.cells {
			if i > 0 {
				line = append(line, markdownSpan{text: " │ ", format: mdRule, generated: true})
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
	text             lipgloss.Style
	roles            *markdownRoleStyles
	preserveSyntax   bool
	highlighted      bool
	activeSyntax     bool
	codeHighlighting bool
}

func (m *Model) markdownFormatting() bool {
	return m.markdownViewMode() != "source"
}

func (m *Model) markdownViewMode() string {
	if m.markdownViewOverride != "" {
		return m.markdownViewOverride
	}
	return m.Config.TUI.EffectiveMarkdownView()
}

func (m *Model) setMarkdownView(mode string) {
	m.markdownViewOverride = mode
	m.Message = "Markdown view: " + mode
	m.syncEditorLayout()
}

// editorLayoutCompact reports whether the editor should lay out inactive
// rendered Markdown rows by their visible text. Only the colored rendered view
// compacts; source, highlighted and syntax-preserving previews keep source
// rows, as do visual block editing and notes above the preview limit.
func (m *Model) editorLayoutCompact() bool {
	e := m.Editor
	if e == nil || !m.markdownFormatting() || m.markdownViewMode() != "rendered" || !m.colored() ||
		e.Mode == "VISUAL_BLOCK" || len(e.Text) > markdownPreviewLimit {
		return false
	}
	return true
}

// syncEditorLayout keeps the textarea layout mode in step with view mode,
// colors, focus modes and a newly compiled preview during state transitions.
func (m *Model) syncEditorLayout() {
	if m.Editor != nil {
		m.Editor.syncCompactLayout(m.editorLayoutCompact())
	}
}

func (m *Model) markdownStyles() markdownStyles {
	colored := m.colored()
	roles := m.markdownRoleCache.roles(m.palette(), m.schemeName(), m.canvasBackground(), colored)
	return markdownStyles{text: roles.colors[roleText], roles: roles, preserveSyntax: !colored, highlighted: m.markdownViewMode() == "highlighted", activeSyntax: m.realCursor || colored, codeHighlighting: m.markdownCodeHighlighting()}
}

func (m *Model) markdownCodeHighlighting() bool {
	return m.Config.TUI.CodeHighlighting && m.colored()
}

func (s markdownStyles) render(line markdownLine) string {
	var out strings.Builder
	column := 0
	for _, span := range line {
		style := s.text
		format := span.format
		if s.roles != nil {
			if !s.codeHighlighting {
				span.syntax = markdownSyntaxText
			}
			style = s.roles.colors[markdownRoleFor(span)]
		}
		style = style.Bold(format&(mdHeading|mdStrong|mdLink|mdTaskOpen|mdTaskDone) != 0).
			Italic(format&(mdEmphasis|mdQuoteText) != 0).Underline(format&(mdLink|mdURL) != 0).
			Strikethrough(format&(mdStrike|mdTaskDoneText) != 0)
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
	return e.renderMarkdown(styles, true)
}

func (e *Editor) renderMarkdown(styles markdownStyles, compileInline bool) string {
	if len(e.Text) > markdownPreviewLimit {
		return e.view()
	}
	if compileInline && (e.markdown == nil || e.markdown.revision != e.rev || styles.codeHighlighting && !e.markdown.syntax) {
		var syntax *markdownSyntaxCache
		if styles.codeHighlighting {
			if e.markdownSyntaxCache == nil {
				e.markdownSyntaxCache = defaultMarkdownSyntaxCache()
			}
			syntax = e.markdownSyntaxCache
		}
		e.markdown = buildMarkdownPreviewWithSyntax(e.Value(), e.rev, syntax)
	}
	// Keep the textarea's layout in sync with the rendering mode before
	// reading its rows: rendered colored previews compact inactive rows, while
	// highlighted and syntax-preserving previews use the full source layout.
	e.syncCompactLayout(e.compactLayoutDesired(styles))
	if _, _, selected := e.selectionRange(); selected && !e.compactWindow {
		return e.view()
	}
	view := e.view()
	frame := e.markdownForView()
	if frame.preview == nil || len(frame.preview.lines) == 0 {
		return view
	}
	rows := strings.Split(view, "\n")
	area, width := e.Area, e.Area.Width()
	var virtual *tea.Cursor
	if styles.activeSyntax && area.VirtualCursor() && area.Focused() {
		geometry := area
		virtual = cursorWidgetCursor(&geometry, true)
	}
	blank := styles.text.Render(strings.Repeat(" ", width))
	if e.compactWindow {
		return e.renderCompactMarkdown(rows, frame, styles, width, virtual, blank)
	}
	for y := 0; y < len(rows); {
		position := area.PositionAt(0, y)
		end := y + 1
		for end < len(rows) && area.PositionAt(0, end).Row == position.Row {
			end++
		}
		row := e.displayFirst + position.Row
		sourceRow, unchanged := frame.compiledRow(row)
		if !unchanged {
			if position.Row == area.Line() && styles.activeSyntax {
				if prefix, ok := frame.unchangedListOrQuotePrefix(row); ok {
					paintMarkdownSourceRows(rows[y:end], area, y, styles.render(markdownLine{prefix}), nil, virtual)
				}
			}
			y = end
			continue
		}
		if (styles.highlighted && position.Row != area.Line()) || (position.Row == area.Line() && styles.activeSyntax) {
			if line, ok := frame.preview.highlightedLine(sourceRow); ok {
				var band *lipgloss.Style
				if styles.roles != nil && len(line) > 0 && line[0].format&mdCodeBlock != 0 {
					band = &styles.roles.colors[roleCodeBlock]
				}
				paintMarkdownSourceRows(rows[y:end], area, y, styles.render(line), band, virtual)
			}
			y = end
			continue
		}
		line, ok := frame.preview.lineForView(sourceRow, width, styles.preserveSyntax)
		// Preview overlays that are not compact (highlighted, syntax-preserving
		// or clipped leading wraps) retain the source row budget here.
		if ok && position.Row != area.Line() && position.Col == 0 && frame.preview.tableWidths[sourceRow] <= width {
			formatted := wrapMarkdown(styles.render(line), width)
			if len(formatted) > 0 && len(formatted) <= end-y {
				for i := y; i < end; i++ {
					rows[i] = blank
				}
				copy(rows[y:end], formatted)
				if styles.roles != nil && len(line) > 0 && line[0].format&mdCodeBlock != 0 {
					fill := styles.roles.colors[roleCodeBlock]
					for i := y; i < y+len(formatted); i++ {
						rows[i] += fill.Render(strings.Repeat(" ", max(0, width-ansi.StringWidth(rows[i]))))
					}
				}
			}
		}
		y = end
	}
	return strings.Join(rows, "\n")
}

// renderCompactMarkdown paints the compact textarea window: every inactive
// rendered source row occupies one textarea logical row per visible wrapped
// row, so it is repainted in place; source rows keep syntax highlighting and
// their own wrapping. Rows fall back to source when the preview cannot render
// them safely at this width.
func (e *Editor) renderCompactMarkdown(rows []string, frame markdownFrame, styles markdownStyles, width int, virtual *tea.Cursor, blank string) string {
	area := e.Area
	_, _, selected := e.selectionRange()
	type formattedRow struct {
		rows []string
		band *lipgloss.Style
		ok   bool
	}
	// One styled wrap per source row per frame, shared by all of its visual
	// rows instead of re-wrapping the paragraph on each continuation row.
	formatted := make(map[int]formattedRow)
	formattedFor := func(compiled, trailing int) formattedRow {
		if cached, ok := formatted[compiled]; ok {
			return cached
		}
		entry := formattedRow{}
		if line, ok := frame.preview.lineForView(compiled, width, false); ok {
			entry.rows = styledRenderedRows(styles.render(line), trailing, width, styles.text)
			entry.ok = len(entry.rows) > 0
			if styles.roles != nil && len(line) > 0 && line[0].format&mdCodeBlock != 0 {
				entry.band = &styles.roles.colors[roleCodeBlock]
			}
		}
		formatted[compiled] = entry
		return entry
	}
	for y := 0; y < len(rows); {
		position := area.PositionAt(0, y)
		end := y + 1
		for end < len(rows) && area.PositionAt(0, end).Row == position.Row {
			end++
		}
		if position.Row < 0 || position.Row >= len(e.layoutRows) {
			y = end
			continue
		}
		entry := e.layoutRows[position.Row]
		if entry.kind == layoutRenderedRow {
			wrap := formattedFor(entry.compiled, entry.trailing)
			if wrap.ok && entry.renderIndex < len(wrap.rows) {
				paintCompactRenderedRow(rows, y, width, wrap.rows[entry.renderIndex], styles, wrap.band)
			} else if entry.fullText != "" {
				paintCompactRenderedRow(rows, y, width, styles.text.Render(entry.fullText), styles, wrap.band)
			}
			for i := y + 1; i < end; i++ {
				rows[i] = blank
			}
			y = end
			continue
		}
		if selected {
			// Selected source rows keep the view's literal source and selection
			// styling; rendered rows outside the selection are painted above.
			y = end
			continue
		}
		sourceRow := entry.sourceRow
		previewRow, unchanged := frame.compiledRow(sourceRow)
		if !unchanged {
			if position.Row == area.Line() && styles.activeSyntax {
				if prefix, ok := frame.unchangedListOrQuotePrefix(sourceRow); ok {
					paintMarkdownSourceRows(rows[y:end], area, y, styles.render(markdownLine{prefix}), nil, virtual)
				}
			}
			y = end
			continue
		}
		if position.Row == area.Line() && styles.activeSyntax {
			if line, ok := frame.preview.highlightedLine(previewRow); ok {
				var band *lipgloss.Style
				if styles.roles != nil && len(line) > 0 && line[0].format&mdCodeBlock != 0 {
					band = &styles.roles.colors[roleCodeBlock]
				}
				paintMarkdownSourceRows(rows[y:end], area, y, styles.render(line), band, virtual)
			}
			y = end
			continue
		}
		// Inactive source rows in a compact window are deliberate fallbacks:
		// edited rows, wide tables, oversized paragraphs or rows the preview
		// cannot safely render. Keep their source layout.
		y = end
	}
	return strings.Join(rows, "\n")
}

func paintCompactRenderedRow(rows []string, y, width int, styled string, styles markdownStyles, band *lipgloss.Style) {
	if y < 0 || y >= len(rows) {
		return
	}
	row := styled
	pad := max(0, width-ansi.StringWidth(ansi.Strip(row)))
	if pad > 0 {
		if band != nil {
			row += band.Render(strings.Repeat(" ", pad))
		} else {
			row += styles.text.Render(strings.Repeat(" ", pad))
		}
	}
	rows[y] = row
}

// styledRenderedRows wraps a styled rendered line to the same visible rows as
// wrapRenderedRows, preserving authored trailing spaces as styled whitespace
// rows instead of letting ansi.Wrap trim them.
func styledRenderedRows(styled string, trailing, width int, text lipgloss.Style) []string {
	plain := ansi.Strip(styled)
	renderedTrailing := len(plain) - len(strings.TrimRight(plain, " "))
	contentWidth := ansi.StringWidth(plain) - renderedTrailing
	rows := wrapMarkdown(ansi.Cut(styled, 0, contentWidth), width)
	if len(rows) == 0 || len(rows) != len(wrapMarkdown(strings.TrimRight(plain, " "), width)) {
		return nil
	}
	rows = append([]string(nil), rows...)
	remaining := max(0, trailing)
	last := len(rows) - 1
	room := max(0, width-ansi.StringWidth(ansi.Strip(rows[last])))
	if add := min(room, remaining); add > 0 {
		rows[last] += text.Render(strings.Repeat(" ", add))
		remaining -= add
	}
	for remaining > 0 {
		chunk := min(width, remaining)
		rows = append(rows, text.Render(strings.Repeat(" ", chunk)))
		remaining -= chunk
	}
	return rows
}

func (p *markdownPreview) lineForView(row, width int, preserveSyntax bool) (markdownLine, bool) {
	line, ok := p.lines[row]
	if !ok {
		return nil, false
	}
	if len(line) == 1 && line[0].format&mdRule != 0 && p.tableWidths[row] == 0 && (!preserveSyntax || line[0].format&mdHeading == 0) {
		rule := line[0]
		if rule.text == "═" {
			rule.text = strings.Repeat("═", width)
		} else {
			rule.text = strings.Repeat("─", width)
		}
		return markdownLine{rule}, true
	}
	if !preserveSyntax || p.tableWidths[row] > 0 {
		return line, true
	}
	start, end := p.sourceLine(row)
	return preserveMarkdownSyntax(line, p.source, start, end), true
}

func (p *markdownPreview) sourceLine(row int) (start, end int) {
	start, end = p.starts[row], len(p.source)
	if row+1 < len(p.starts) {
		end = p.starts[row+1]
	}
	if end > start && p.source[end-1] == '\n' {
		end--
		if end > start && p.source[end-1] == '\r' {
			end--
		}
	}
	return start, end
}

func (p *markdownPreview) highlightedLine(row int) (markdownLine, bool) {
	line, ok := p.lines[row]
	if !ok {
		return nil, false
	}
	start, end := p.sourceLine(row)
	var out markdownLine
	appendMarker := func(from, to int) {
		if from < to {
			out = append(out, markdownSpan{text: p.source[from:to], format: mdMarker, byteStart: from, byteEnd: to})
		}
	}
	for _, span := range line {
		if span.byteStart < start || span.byteEnd > end || span.byteStart >= span.byteEnd {
			continue
		}
		appendMarker(start, span.byteStart)
		if span.generated && span.level == 1 && span.format == mdHeading {
			span.format = mdHeadingMarker
		}
		span.text, span.generated = p.source[span.byteStart:span.byteEnd], false
		out = append(out, span)
		start = span.byteEnd
	}
	appendMarker(start, end)
	return out, true
}

func paintMarkdownSourceRows(rows []string, area textarea.Model, firstY int, styled string, band *lipgloss.Style, virtual *tea.Cursor) {
	plain := []rune(ansi.Strip(styled))
	for i := range rows {
		start := area.PositionAt(0, firstY+i)
		next := area.PositionAt(0, firstY+i+1)
		from, to := min(start.Col, len(plain)), len(plain)
		if next.Row == start.Row {
			to = min(next.Col, len(plain))
		}
		keepCursor := virtual != nil && virtual.Y == firstY+i
		if from >= to {
			if band != nil && !keepCursor {
				rows[i] = band.Render(strings.Repeat(" ", area.Width()))
			}
			continue
		}
		column := ansi.StringWidth(string(plain[:from]))
		width := ansi.StringWidth(string(plain[from:to]))
		tail := ansi.Cut(rows[i], width, ansi.StringWidth(rows[i]))
		if band != nil {
			tail = band.Render(strings.Repeat(" ", max(0, area.Width()-width)))
		}
		painted := ansi.Cut(styled, column, column+width) + tail
		if keepCursor {
			// Keep the textarea's virtual cursor and its entire grapheme.
			cursorColumn := virtual.X
			cursorRune := min(max(from, area.Column()), to)
			_, cursorWidth := ansi.FirstGraphemeCluster(string(plain[cursorRune:to]), ansi.GraphemeWidth)
			cursorEnd := cursorColumn + max(1, cursorWidth)
			painted = ansi.Cut(painted, 0, cursorColumn) + ansi.Cut(rows[i], cursorColumn, cursorEnd) +
				ansi.Cut(painted, cursorEnd, max(cursorEnd, ansi.StringWidth(painted)))
		}
		rows[i] = painted
	}
}

// Colorless previews only substitute characters that carry their own
// structure. Other formatting needs its source delimiters to stay legible.
func preserveMarkdownSyntax(line markdownLine, source string, start, end int) markdownLine {
	var out markdownLine
	appendSource := func(from, to int) {
		if from < to {
			out = append(out, markdownSpan{text: source[from:to], byteStart: from, byteEnd: to})
		}
	}
	for _, span := range line {
		if !span.generated || span.format&(mdListMarker|mdTaskOpen|mdTaskDone|mdQuoteBar) == 0 {
			continue
		}
		if span.byteStart < start || span.byteEnd > end {
			continue
		}
		appendSource(start, span.byteStart)
		if span.format&mdQuoteBar != 0 {
			span.text = strings.ReplaceAll(span.text, "▌", "│")
		}
		out = append(out, span)
		start = span.byteEnd
	}
	appendSource(start, end)
	return out
}
