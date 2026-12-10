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
	preview := &markdownPreview{revision: revision, source: raw}
	if len(raw) <= markdownPreviewLimit && strings.ContainsAny(raw, "#*_~`[<>|=-+.&\\") {
		preview.markdownRows = compileMarkdown([]byte(raw))
	}
	return preview
}

func (m *Model) queueMarkdownCompile() tea.Cmd {
	e := m.Editor
	if !m.deferMarkdown || m.markdownCompiling || e == nil || !m.markdownFormatting() || len(e.Text) > markdownPreviewLimit ||
		e.markdown != nil && e.markdown.revision == e.rev {
		return nil
	}
	m.markdownCompiling = true
	raw, revision := e.Value(), e.rev
	return func() tea.Msg {
		return markdownCompiled{editor: e, preview: buildMarkdownPreview(raw, revision)}
	}
}
