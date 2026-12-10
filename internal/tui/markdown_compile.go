//go:build !plan9

package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

type markdownCompiled struct {
	editor  *Editor
	preview *markdownPreview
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
