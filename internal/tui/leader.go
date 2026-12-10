//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/termtext"
)

type leaderPopupDue uint64

func vimLiteralText(k tea.KeyPressMsg) string {
	if k.Text != "" {
		return k.Text
	}
	if k.Mod&tea.ModCtrl != 0 {
		code := unicode.ToUpper(k.Code)
		if code >= '@' && code <= '_' {
			return string(code - '@')
		}
	}
	switch k.Code {
	case tea.KeyEsc:
		return "\x1b"
	case tea.KeyEnter:
		return "\n"
	case tea.KeyTab:
		return "\t"
	case tea.KeyBackspace:
		return "\x7f"
	}
	return ""
}

func (m *Model) actionContext() ActionContext {
	if m.Overlay != "" {
		return ContextDialog
	}
	switch m.Focus {
	case "tree":
		return ContextTree
	case "search":
		if m.SearchMode == "INPUT" {
			return ContextSearchInput
		}
		return ContextSearchNavigation
	}
	if m.Editor != nil {
		switch m.Editor.Mode {
		case "INSERT", "REPLACE":
			return ContextInsert
		case "ENTRY":
			return ContextEntry
		case "COMMAND":
			return ContextCommand
		case "VISUAL", "VISUAL_LINE", "VISUAL_BLOCK":
			return ContextVisual
		}
	}
	return ContextNormal
}

func (m *Model) leaderForKey(key string) bool {
	if key == "ctrl+g" {
		return true
	}
	if !((key == "space" && m.Config.TUI.Leader == "space") || (key == `\` && m.Config.TUI.Leader == "backslash")) {
		return false
	}
	switch m.actionContext() {
	case ContextTree, ContextSearchNavigation:
		return m.NavCount == 0 && m.NavPrefix == "" && !editorHasPendingGrammar(m.QueryVim, m.Focus == "search")
	case ContextNormal, ContextCommand:
		return !editorHasPendingGrammar(m.Editor, true)
	}
	return false
}

func editorHasPendingGrammar(e *Editor, focused bool) bool {
	return focused && e != nil && (e.Prefix != "" || e.Count != 0 || e.registers.selecting || e.registers.selected != 0)
}

func (m *Model) startLeader(key string) tea.Cmd {
	m.Leader, m.leaderKey, m.leaderPopup = true, key, false
	m.leaderGeneration++
	delay := m.Config.TUI.LeaderDelay
	if delay == "off" {
		return nil
	}
	wait, err := time.ParseDuration(delay)
	if err != nil {
		wait = 300 * time.Millisecond
	}
	if wait == 0 {
		m.leaderPopup = true
		return nil
	}
	generation := m.leaderGeneration
	return tea.Tick(wait, func(time.Time) tea.Msg { return leaderPopupDue(generation) })
}

func (m *Model) resolveLeaderKey(key string) tea.Cmd {
	m.Leader, m.leaderPopup = false, false
	if key == "esc" || key == "ctrl+c" {
		return nil
	}
	if m.leaderKey == "space" && key == "space" {
		m.openNotePalette()
		return nil
	}
	action, _ := ActionForSequence("ctrl+g "+key, m.actionContext(), m.Flavor)
	if action.LegacyID == "command" && m.Overlay == "command" {
		m.closeOverlay()
		return nil
	}
	if m.Overlay != "" && action.LegacyID != "help" && action.LegacyID != "command" {
		m.Message = "Close the dialog first"
		m.DialogMessage = m.Message
		if m.Settings != nil && m.hasOverlay("settings") {
			m.Settings.Error = m.Message
		}
		return nil
	}
	if action.Run != nil {
		return action.Run(m)
	}
	m.Message = "Unknown " + keyLabel(m.leaderKey) + " shortcut"
	return nil
}

func (m *Model) leaderFilePosition() string {
	if m.Focus != "editor" || m.Active == nil || m.Editor == nil {
		return ""
	}
	e := m.Editor
	line, col := e.lineCol(e.Pos)
	last, _ := e.lineCol(e.lastLine())
	line = min(line+1, last+1)
	modified := ""
	if m.Dirty {
		modified = " [Modified]"
	}
	return fmt.Sprintf("%q%s line %d of %d --%d%%-- col %d · %d words", termtext.Line(m.Active.ID), modified,
		line, last+1, line*100/(last+1), col+1, len(strings.Fields(e.Value())))
}

func (m *Model) resolveWindowKey(key string) tea.Cmd {
	m.windowPending = false
	key = strings.TrimPrefix(key, "ctrl+")
	target := ""
	switch key {
	case "w", "W":
		return m.cycle(key == "W")
	case "p":
		target = m.previousFocus
	case "h", "left", "backspace":
		if m.Focus == "tree" {
			target = "editor"
		}
	case "l", "right":
		if m.Focus == "editor" {
			target = "tree"
		}
	case "k", "up":
		if m.Focus != "search" {
			target = "search"
		}
	case "j", "down", "enter":
		if m.Focus == "search" {
			target = m.lastBodyFocus
			if target == "" {
				target = "editor"
			}
		}
	}
	if target != "" && target != m.Focus {
		return m.action(target)
	}
	return nil
}

func (m *Model) canStartWindowCommand() bool {
	switch m.actionContext() {
	case ContextTree, ContextSearchNavigation, ContextNormal, ContextVisual, ContextCommand:
		return !editorHasPendingGrammar(m.Editor, m.Focus == "editor") && !editorHasPendingGrammar(m.QueryVim, m.Focus == "search")
	}
	return false
}

func (m *Model) leaderFrame(content string) string {
	if !m.Leader || !m.leaderPopup || m.Height < 20 || m.Width < 80 {
		return content
	}
	var entries []string
	for _, action := range actionRegistry {
		if len(action.LeaderKeys) == 0 || m.Overlay != "" && action.ID != ActionHelpID && action.ID != ActionPaletteID {
			continue
		}
		entries = append(entries, strings.Join(action.LeaderKeys, "/")+" "+action.LegacyID)
	}
	width := min(60, m.Width-8)
	const columns = 3
	rows := make([]string, 0, (len(entries)+columns-1)/columns)
	for i := 0; i < len(entries); i += columns {
		var row strings.Builder
		for _, entry := range entries[i:min(i+columns, len(entries))] {
			row.WriteString(paletteCell(entry, (width-4)/columns))
		}
		rows = append(rows, row.String())
	}
	panel := m.panel(keyLabel(m.leaderKey)+" shortcuts", strings.Join(rows, "\n"), width, len(rows)+5, true)
	screen := strings.Split(content, "\n")
	panelLines := strings.Split(panel, "\n")
	start := m.Height - 3 - len(panelLines)
	left := m.Width - width - 2
	for i, row := range panelLines {
		y := start + i
		if y >= 0 && y < len(screen) {
			screen[y] = ansi.Cut(screen[y], 0, left) + row + ansi.Cut(screen[y], left+width, m.Width)
		}
	}
	return strings.Join(screen, "\n")
}
