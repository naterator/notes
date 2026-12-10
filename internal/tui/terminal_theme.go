//go:build !plan9

package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/theme"
)

const terminalThemeWait = 150 * time.Millisecond

type terminalThemeDeadline struct{}

type terminalThemeState struct {
	active, pending, light bool
}

func (m *Model) enableTerminalThemeProbe() {
	m.terminalTheme.active = m.colored()
	m.terminalTheme.pending = m.terminalTheme.active && m.schemeName() == theme.Default
}

func (m *Model) terminalThemeCommands() tea.Cmd {
	if !m.terminalTheme.active {
		return nil
	}
	reports := tea.Raw(ansi.SetModeLightDark)
	if !m.terminalTheme.pending {
		return reports
	}
	return tea.Sequence(reports, tea.RequestBackgroundColor, tea.Tick(terminalThemeWait, func(time.Time) tea.Msg {
		return terminalThemeDeadline{}
	}))
}

func (m *Model) terminalSchemeChanged(light bool) tea.Cmd {
	m.terminalTheme.light = light
	m.terminalTheme.pending = false
	return m.queryTerminalTheme()
}

func (m *Model) queryTerminalTheme() tea.Cmd {
	if m.terminalTheme.active && m.schemeName() == theme.Default {
		return tea.RequestBackgroundColor
	}
	return nil
}
