//go:build !plan9

package tui

import (
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type markdownCompiled struct {
	editor  *Editor
	preview *markdownPreview
}

type markdownFrame struct {
	preview      *markdownPreview
	prefixRows   int
	oldSuffixRow int
	newSuffixRow int
}

// Reuse complete, unchanged source lines until the next parse finishes. Keep
// the changed lines in live source layout and never render text from an old
// revision over an edited line.
func (e *Editor) markdownForView() markdownFrame {
	frame := markdownFrame{preview: e.markdown, newSuffixRow: -1}
	if frame.preview == nil || len(frame.preview.lines) == 0 {
		return frame
	}
	if frame.preview.revision == e.rev {
		frame.prefixRows = len(frame.preview.starts)
		return frame
	}
	raw := e.Value()
	if len(raw) > markdownPreviewLimit {
		return frame
	}
	old := frame.preview.source
	if old == raw {
		frame.prefixRows = len(frame.preview.starts)
		return frame
	}
	prefix := 0
	for prefix < min(len(old), len(raw)) && old[prefix] == raw[prefix] {
		prefix++
	}
	frame.prefixRows = strings.Count(raw[:prefix], "\n")

	oldStart, newStart := len(old), len(raw)
	for oldStart > prefix && newStart > prefix && old[oldStart-1] == raw[newStart-1] {
		oldStart--
		newStart--
	}
	if (oldStart > 0 && old[oldStart-1] != '\n') || (newStart > 0 && raw[newStart-1] != '\n') {
		newline := strings.IndexByte(raw[newStart:], '\n')
		if newline < 0 {
			return frame
		}
		oldStart += newline + 1
		newStart += newline + 1
	}
	frame.oldSuffixRow = sort.SearchInts(frame.preview.starts, oldStart)
	frame.newSuffixRow = strings.Count(raw[:newStart], "\n")
	return frame
}

func (f markdownFrame) compiledRow(row int) (int, bool) {
	if f.preview == nil {
		return 0, false
	}
	if row < f.prefixRows {
		return row, true
	}
	if f.newSuffixRow >= 0 && row >= f.newSuffixRow {
		return f.oldSuffixRow + row - f.newSuffixRow, true
	}
	return 0, false
}

func buildMarkdownPreview(raw string, revision uint64) *markdownPreview {
	return buildMarkdownPreviewWithSyntax(raw, revision, nil)
}

func buildMarkdownPreviewWithSyntax(raw string, revision uint64, syntax *markdownSyntaxCache) *markdownPreview {
	preview := &markdownPreview{revision: revision, source: raw, syntax: syntax != nil}
	if len(raw) <= markdownPreviewLimit && strings.ContainsAny(raw, "#*_~`[<>|=-+.&\\") {
		preview.markdownRows = compileMarkdownWithSyntax([]byte(raw), syntax)
	}
	return preview
}

func (m *Model) queueMarkdownCompile() tea.Cmd {
	e := m.Editor
	highlight := m.markdownCodeHighlighting()
	if !m.deferMarkdown || m.markdownCompiling || e == nil || !m.markdownFormatting() || len(e.Text) > markdownPreviewLimit ||
		e.markdown != nil && e.markdown.revision == e.rev && (!highlight || e.markdown.syntax) {
		return nil
	}
	m.markdownCompiling = true
	raw, revision := e.Value(), e.rev
	var cache *markdownSyntaxCache
	if highlight {
		if m.markdownSyntaxCache == nil {
			m.markdownSyntaxCache = defaultMarkdownSyntaxCache()
		}
		cache = m.markdownSyntaxCache
	}
	return func() tea.Msg {
		return markdownCompiled{editor: e, preview: buildMarkdownPreviewWithSyntax(raw, revision, cache)}
	}
}
