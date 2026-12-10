//go:build !plan9

package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/termtext"
)

func (m *Model) shortcutOverlayRows() (shortcutHelpDocument, []string, int, int) {
	width := min(m.Width-4, 192)
	doc := filterShortcutHelp(m.shortcutHelpDocument(), m.help.Query)
	content := strings.Split(m.renderShortcutHelp(doc, m.Width, width-4), "\n")
	if len(content) >= 2 {
		content = content[2:]
	}
	return doc, content, width, max(1, m.Height-12)
}

func (m *Model) shortcutOverlayView() string {
	doc, lines, width, window := m.shortcutOverlayRows()
	help := &m.help
	help.Offset = clampHelpOffset(help.Offset, len(lines), window)
	filter := "/ filter"
	if help.Filtering || help.Query != "" {
		filter = "/" + termtext.Line(help.Query)
	}
	if help.Filtering && m.realCursor {
		m.dialogCursor = tea.NewCursor(min(width-3, 2+ansi.StringWidth(filter)), 4)
	}
	body := []string{termtext.Line(doc.Legend), filter, ""}
	body = append(body, lines[help.Offset:min(len(lines), help.Offset+window)]...)
	body = append(body, "", termtext.Line(doc.Footer))
	return m.panel("Keyboard shortcuts", strings.Join(body, "\n"), width, len(body)+4, true)
}

func (m *Model) shortcutOverlayKey(k tea.KeyPressMsg) tea.Cmd {
	key := keyName(k)
	if (key == "esc" || key == "ctrl+c") && m.help.Query != "" {
		m.help = shortcutHelpState{}
		return nil
	}
	_, lines, _, window := m.shortcutOverlayRows()
	state, event := m.help.update(key, termtext.Line(k.Text), len(lines), window)
	m.help = state
	if event == shortcutHelpClose {
		m.closeOverlay()
	}
	return nil
}
