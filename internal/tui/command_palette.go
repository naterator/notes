//go:build !plan9

package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/termtext"
)

type commandItem struct {
	action, label, keys, keyHint, commandHint, completion string
	aliases                                               []string
	group, rank, line                                     int
}

func (item commandItem) vimHint() string {
	if len(item.aliases) > 0 {
		return ":" + strings.Join(item.aliases, " / :")
	}
	return item.commandHint
}

func primaryHint(hint string) string {
	primary, _, _ := strings.Cut(hint, " / ")
	return primary
}

func (m *Model) matchingCommands(items []commandItem, filter string) []commandItem {
	raw := strings.TrimSpace(filter)
	pattern, explicitVim := strings.CutPrefix(raw, ":")
	query := strings.ToLower(strings.TrimSpace(pattern))
	if m.paletteOrigin() == "" && m.Active != nil {
		if line, err := strconv.Atoi(query); err == nil {
			line = max(1, line)
			return []commandItem{{action: "goto-line", label: fmt.Sprintf("Go to line %d", line), commandHint: ":" + strconv.Itoa(line), line: line}}
		}
	}
	if query == "" {
		slices.SortStableFunc(items, func(a, b commandItem) int { return a.group - b.group })
		return items
	}

	matches := make([]commandItem, 0, len(items))
	for _, item := range items {
		item.rank = 3
		for _, alias := range item.aliases {
			if alias == query && (explicitVim || raw == query) {
				item.completion, item.rank = alias, 0
				break
			}
			if item.rank == 3 && strings.HasPrefix(alias, query) {
				item.completion, item.rank = alias, 2
			}
		}
		if item.rank > 1 && item.keys != "" &&
			(raw == item.keys || raw == strings.ReplaceAll(item.keys, " ", "")) {
			item.rank = 1
		}
		searchText := strings.ToLower(strings.Join([]string{
			item.label, item.action, commandGroups[item.group], item.keyHint, item.vimHint(), item.keys,
		}, " "))
		if item.rank < 3 || strings.Contains(searchText, query) {
			matches = append(matches, item)
		}
	}
	slices.SortStableFunc(matches, func(a, b commandItem) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return a.group - b.group
	})
	return matches
}

func (m *Model) updateCommandFilter(msg tea.Msg) tea.Cmd {
	before := m.CommandPrompt.Value()
	prompt, cmd := m.CommandPrompt.Update(msg)
	m.CommandPrompt = prompt
	if m.CommandPrompt.Value() != before {
		m.CommandSelection = 0
		m.DialogMessage = ""
	}
	return cmd
}

func (m *Model) commandPaletteHeight() int {
	return max(8, m.Height-2)
}

func (m *Model) commandPaletteWidth() int {
	return min(m.Width-4, 84) * 2 / 3
}

func (m *Model) commandPaletteKey(k tea.KeyPressMsg) tea.Cmd {
	items := m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value())
	if len(items) > 0 {
		m.CommandSelection = min(m.CommandSelection, len(items)-1)
	}
	switch keyName(k) {
	case "up", "ctrl+k":
		if len(items) > 0 {
			m.CommandSelection = (m.CommandSelection + len(items) - 1) % len(items)
		}
	case "down", "ctrl+j":
		if len(items) > 0 {
			m.CommandSelection = (m.CommandSelection + 1) % len(items)
		}
	case "pgup", "ctrl+u":
		m.CommandSelection = max(0, m.CommandSelection-max(1, m.commandPaletteHeight()-7))
	case "pgdown", "ctrl+d":
		if len(items) > 0 {
			m.CommandSelection = min(len(items)-1, m.CommandSelection+max(1, m.commandPaletteHeight()-7))
		}
	case "tab":
		if len(items) == 1 && items[0].completion != "" {
			m.CommandPrompt.SetValue(items[0].completion)
			m.CommandPrompt.CursorEnd()
		}
	case "enter":
		if len(items) == 0 {
			m.DialogMessage = "Unknown command: " + termtext.Line(m.CommandPrompt.Value())
			return nil
		}
		return m.runPaletteCommand(items[m.CommandSelection])
	default:
		return m.updateCommandFilter(k)
	}
	return nil
}

func (m *Model) runPaletteCommand(item commandItem) tea.Cmd {
	if item.action == "line-number" {
		m.CommandPrompt.SetValue(":")
		m.CommandPrompt.CursorEnd()
		m.CommandSelection = 0
		m.DialogMessage = "Type a line number, then press Enter"
		return nil
	}
	origin := m.paletteOrigin()
	m.closeOverlay()
	if m.Overlay != origin {
		return nil
	}
	if item.action == "goto-line" {
		m.gotoLine(item.line)
		return nil
	}
	if item.action != "" {
		return m.action(item.action)
	}

	// Run the same bindings as a physical key press in the restored context.
	var commands []tea.Cmd
	for _, name := range strings.Fields(item.keys) {
		_, cmd := m.handleKey(pressForKeyName(name))
		commands = append(commands, cmd)
	}
	return tea.Batch(commands...)
}

func (m *Model) commandPaletteView() string {
	width, height := m.commandPaletteWidth(), m.commandPaletteHeight()
	inner := width - 4
	prompt := m.CommandPrompt
	prompt.Prompt = "› "
	prompt.Placeholder = "Find a command"
	filter := m.block(inputView(&prompt, inner), inner, 1, m.panelBackground())
	catalog := m.paletteCommands()
	keyWidth, commandWidth := commandPaletteColumns(catalog)
	items := m.matchingCommands(catalog, prompt.Value())
	rows := []string{}
	selectedRow, lastGroup := 0, -1
	labelWidth := inner - keyWidth - commandWidth - 2
	var details []string
	background := m.fieldBackground()
	accent := m.textStyle(m.palette().Accent, background)
	text := m.textStyle(m.palette().Text, background)
	muted := m.textStyle(m.palette().Muted, background)
	for i, item := range items {
		if strings.TrimSpace(prompt.Value()) == "" && lastGroup != item.group {
			lastGroup = item.group
			rows = append(rows, accent.Bold(true).Render("  "+commandGroups[item.group]))
		}
		mark := "  "
		selected := i == min(m.CommandSelection, len(items)-1)
		if selected {
			mark = "› "
			selectedRow = len(rows)
		}
		label := paletteCell(mark+item.label, labelWidth)
		keys := paletteCell(primaryHint(item.keyHint), keyWidth)
		command := paletteCell(primaryHint(item.vimHint()), commandWidth)
		hints := keys + " " + command
		if selected {
			rows = append(rows, m.selectedStyle().Width(inner).Render(label+" "+hints))
			details = paletteDetails(item, label, keys, command, inner)
		} else {
			rows = append(rows, text.Render(label)+" "+muted.Render(hints))
		}
	}
	if len(rows) == 0 {
		rows = append(rows, "No matching commands")
	}
	if m.DialogMessage != "" {
		details = []string{termtext.Line(m.DialogMessage)}
	}
	visible := max(1, height-7-len(details))
	start := min(max(0, selectedRow-visible/2), max(0, len(rows)-visible))
	bodyLines := []string{filter, ""}
	bodyLines = append(bodyLines, rows[start:min(len(rows), start+visible)]...)
	for len(bodyLines)+len(details) < height-5 {
		bodyLines = append(bodyLines, "")
	}
	for _, detail := range details {
		bodyLines = append(bodyLines, muted.Render(detail))
	}
	bodyLines = append(bodyLines, "↑/↓ Move · Enter Run · Esc Close", "")
	if m.colored() {
		text = text.Bold(true)
	}
	content := "\n" + text.Render("Command palette") + "\n\n" + strings.Join(bodyLines, "\n")
	return m.paddedBlock(content, width, height, background)
}

func paletteCell(value string, width int) string {
	value = clipText(value, width)
	return value + strings.Repeat(" ", max(0, width-lipgloss.Width(value)))
}

func paletteDetails(item commandItem, label, keys, command string, width int) []string {
	var parts []string
	if strings.TrimSpace(strings.TrimPrefix(label, "› ")) != item.label {
		parts = append(parts, item.label)
	}
	if strings.TrimSpace(keys) != item.keyHint {
		parts = append(parts, item.keyHint)
	}
	if strings.TrimSpace(command) != item.vimHint() {
		parts = append(parts, item.vimHint())
	}
	if len(parts) == 0 {
		return nil
	}
	return strings.Split(ansi.Wrap(strings.Join(parts, " · "), width, ""), "\n")
}

func commandPaletteColumns(items []commandItem) (int, int) {
	var keyboard, vim int
	for _, item := range items {
		keyboard = max(keyboard, lipgloss.Width(primaryHint(item.keyHint)))
		vim = max(vim, lipgloss.Width(primaryHint(item.vimHint())))
	}
	return min(10, keyboard), min(9, vim)
}
