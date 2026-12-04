//go:build !plan9

package tui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/naterator/notes/internal/termtext"
)

type commandItem struct {
	action, label, hint, completion string
	group, rank, line               int
}

var commandGroups = [...]string{"Navigate", "Notes", "Notebook", "Session"}

func commandGroup(action string) int {
	switch action {
	case "search", "tree", "editor":
		return 0
	case "new", "journal", "tags", "find", "save":
		return 1
	case "sync", "refresh", "warnings":
		return 2
	default:
		return 3
	}
}

func matchingCommands(filter string) []commandItem {
	query := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(filter), ":")))
	if query == "$" {
		return []commandItem{{action: "goto-line", label: "Go to last line", hint: ":$"}}
	}
	if line, err := strconv.Atoi(query); err == nil {
		line = max(1, line)
		return []commandItem{{action: "goto-line", label: fmt.Sprintf("Go to line %d", line), hint: ":" + strconv.Itoa(line), line: line}}
	}

	// An exact Vim alias takes precedence over matches in labels or hints.
	exact := actionForCommand(query)
	var items []commandItem
	for _, binding := range bindings {
		if len(binding.Commands) == 0 {
			continue
		}
		group := commandGroup(binding.Action)
		hint := ":" + strings.Join(binding.Commands, "  :")
		if !slices.Contains(binding.Commands, binding.Sequence) {
			hint = strings.ToUpper(binding.Sequence) + "  " + hint
		}
		item := commandItem{action: binding.Action, label: binding.Description, group: group, hint: hint, rank: 2}
		for _, alias := range binding.Commands {
			if strings.HasPrefix(alias, query) {
				item.completion = alias
				item.rank = 1
				break
			}
		}
		if binding.Action == exact {
			item.completion, item.rank = query, 0
		}
		searchText := strings.ToLower(strings.Join([]string{binding.Description, binding.Action, commandGroups[group], hint}, " "))
		if query == "" || item.rank < 2 || strings.Contains(searchText, query) {
			items = append(items, item)
		}
	}
	slices.SortStableFunc(items, func(a, b commandItem) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		return a.group - b.group
	})
	return items
}

func (m *Model) updateCommandFilter(msg tea.Msg) tea.Cmd {
	before := m.Prompt.Value()
	prompt, cmd := m.Prompt.Update(msg)
	m.Prompt = prompt
	if m.Prompt.Value() != before {
		m.CommandSelection = 0
		m.DialogMessage = ""
	}
	return cmd
}

func (m *Model) commandPaletteHeight() int {
	return min(m.Height-4, 20)
}

func (m *Model) commandPaletteKey(k tea.KeyPressMsg) tea.Cmd {
	items := matchingCommands(m.Prompt.Value())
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
		m.CommandSelection = max(0, m.CommandSelection-max(1, m.commandPaletteHeight()-6))
	case "pgdown", "ctrl+d":
		if len(items) > 0 {
			m.CommandSelection = min(len(items)-1, m.CommandSelection+max(1, m.commandPaletteHeight()-6))
		}
	case "tab":
		if len(items) == 1 && items[0].completion != "" {
			m.Prompt.SetValue(items[0].completion)
		}
	case "enter":
		if len(items) == 0 {
			m.DialogMessage = "Unknown command: " + termtext.Line(m.Prompt.Value())
			return nil
		}
		item := items[m.CommandSelection]
		m.closeOverlay()
		if item.action == "goto-line" {
			m.gotoLine(item.line)
			return nil
		}
		return m.action(item.action)
	default:
		return m.updateCommandFilter(k)
	}
	return nil
}

func (m *Model) commandPaletteView() string {
	width, height := min(m.Width-4, 66), m.commandPaletteHeight()
	inner := width - 4
	prompt := m.Prompt
	prompt.Prompt = "› "
	prompt.Placeholder = "Find a command"
	filter := m.block(inputView(&prompt, inner), inner, 1, m.panelBackground())
	items := matchingCommands(prompt.Value())
	rows := []string{}
	selectedRow, lastGroup := 0, -1
	for i, item := range items {
		if strings.TrimSpace(prompt.Value()) == "" && lastGroup != item.group {
			lastGroup = item.group
			rows = append(rows, m.textStyle(m.palette().Accent, m.fieldBackground()).Bold(true).Render("  "+commandGroups[item.group]))
		}
		mark := "  "
		selected := i == min(m.CommandSelection, len(items)-1)
		if selected {
			mark = "› "
			selectedRow = len(rows)
		}
		hint := clipText(item.hint, inner/2)
		label := clipText(mark+item.label, inner-lipgloss.Width(hint)-2)
		prefix := label + strings.Repeat(" ", inner-lipgloss.Width(label)-lipgloss.Width(hint))
		if selected {
			rows = append(rows, m.selectedStyle().Width(inner).Render(prefix+hint))
			continue
		}
		rows = append(rows, prefix+m.textStyle(m.palette().Muted, m.fieldBackground()).Render(hint))
	}
	if len(rows) == 0 {
		rows = append(rows, "No matching commands")
	}
	visible := height - 6
	if m.DialogMessage != "" {
		visible--
	}
	start := min(max(0, selectedRow-visible/2), max(0, len(rows)-visible))
	body := filter + "\n\n" + strings.Join(rows[start:min(len(rows), start+visible)], "\n")
	if m.DialogMessage != "" {
		body += "\n" + termtext.Line(m.DialogMessage)
	}
	body += "\n↑/↓ Move · Enter Run · Esc Close"
	return m.panel("Command palette", body, width, height, true)
}
