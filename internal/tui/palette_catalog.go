//go:build !plan9

package tui

import (
	"strings"
)

const (
	paletteNavigate = iota
	paletteNotes
	paletteNotebook
	paletteSession
	paletteResults
	paletteTree
	paletteSearch
	paletteEntry
	paletteMovement
	paletteEditing
	paletteSelection
	paletteDialog
	paletteSettings
)

var commandGroups = [...]string{
	"Navigate", "Notes", "Notebook", "Session", "Results", "Tag tree", "Search",
	"Text entry", "Movement", "Editing", "Selection", "Dialog", "Settings",
}

func commandGroup(action string) int {
	switch action {
	case "search", "tree", "editor":
		return paletteNavigate
	case "new", "journal", "tags", "find", "save", "markdown", "goto-line", "line-number":
		return paletteNotes
	case "sync", "refresh", "warnings":
		return paletteNotebook
	default:
		return paletteSession
	}
}

func (m *Model) paletteOrigin() string {
	if m.Overlay == "command" && len(m.OverlayStack) > 0 {
		return m.OverlayStack[len(m.OverlayStack)-1].Overlay
	}
	return m.Overlay
}

func (m *Model) paletteCommands() []commandItem {
	if origin := m.paletteOrigin(); origin != "" && origin != "command" {
		return m.dialogPaletteCommands(origin)
	}
	insert := m.Focus == "editor" && m.Editor != nil && (m.Editor.Mode == "INSERT" || m.Editor.Mode == "ENTRY")
	searchInput := m.Focus == "search" && m.SearchMode == "INPUT"
	replacing := m.Focus == "editor" && m.Editor != nil && m.Editor.AwaitingChar() ||
		m.Focus == "search" && !searchInput && m.QueryVim != nil && m.QueryVim.AwaitingChar()
	items := m.appPaletteCommands(insert || searchInput || replacing)
	if insert {
		items = append(items,
			commandItem{label: "Insert a tab", keys: "tab", keyHint: "Tab", group: paletteEntry},
			commandItem{label: "Return to command mode", keys: "esc", keyHint: "Esc / Ctrl+C", group: paletteEntry})
	} else {
		if m.Focus == "editor" && m.Editor != nil && m.Editor.Flavor == "vim" && m.Editor.Mode == "NORMAL" {
			items = append(items, commandItem{label: "Jump forward", keys: "tab", keyHint: "Tab", group: paletteMovement})
		} else {
			items = append(items, commandItem{label: "Focus next pane", keys: "tab", keyHint: "Tab", group: paletteNavigate})
		}
		items = append(items, commandItem{label: "Focus previous pane", keys: "shift+tab", keyHint: "Shift+Tab", group: paletteNavigate})
	}
	if insert || searchInput {
		items = append(items, commandItem{label: "Quote the next key", keys: "ctrl+v", keyHint: "Ctrl+V", group: paletteEntry})
	}

	switch m.Focus {
	case "search":
		items = append(items, m.searchPaletteCommands(searchInput)...)
	case "tree":
		items = append(items, m.treePaletteCommands()...)
	case "editor":
		if m.Editor != nil {
			items = append(items, m.editorPaletteCommands()...)
			if !insert {
				label := "Cancel pending command"
				if m.Editor.inVisual() {
					label = "Leave Visual mode"
				}
				items = append(items, commandItem{label: label, keys: "esc", keyHint: "Esc / Ctrl+C", group: paletteEditing})
			}
		}
	}
	items = append(items, m.paletteContentItems()...)
	// Keep registry and context-command source order as the final stable tie
	// break. Content rows carry their own recency/order metadata.
	for i := range items {
		if items[i].kind == paletteCommandItem {
			items[i].order = i
		}
	}
	return items
}

func (m *Model) appPaletteCommands(literal bool) []commandItem {
	var items []commandItem
	for _, action := range actionRegistry {
		if len(action.Commands) == 0 && action.ID != ActionOpenNoteID || !action.Available(m) {
			continue
		}
		item := commandItem{action: action.LegacyID, label: action.Label, aliases: action.Commands, group: commandGroup(action.LegacyID), detail: action.Description, kind: paletteCommandItem}
		item.suggested = action.Footer[m.actionContext()]
		if item.suggested > 0 {
			item.section = "Suggested"
		}
		var keys []string
		for _, shortcut := range action.Keys {
			if shortcut.Scope == "command" || shortcut.Flavor != "" && shortcut.Flavor != m.Flavor {
				continue
			}
			switch shortcut.Scope {
			case "navigation":
				if literal {
					continue
				}
			case "traditional entry":
				if m.Focus != "editor" || m.Editor == nil || m.Flavor != "traditional" {
					continue
				}
			case "search/command":
				if m.Focus != "search" && (m.Focus != "editor" || m.Editor == nil || m.Editor.inVisual() || literal) {
					continue
				}
			}
			keys = append(keys, keyLabel(shortcut.Keys))
		}
		item.keyHint = strings.Join(keys, " / ")
		items = append(items, item)
	}
	if m.Editor != nil && m.Active != nil {
		items = append(items,
			commandItem{action: "goto-line", label: "Go to last line", aliases: []string{"$"}, group: paletteNotes},
			commandItem{action: "line-number", label: "Go to line number", commandHint: ":LINE", group: paletteNotes},
			commandItem{action: "markdown-rendered", label: "Show rendered Markdown", group: paletteNotes},
			commandItem{action: "markdown-highlighted", label: "Show highlighted Markdown source", group: paletteNotes},
			commandItem{action: "markdown-source", label: "Show plain Markdown source", group: paletteNotes})
	}
	return items
}

func listPaletteCommands(group int, listMode bool) []commandItem {
	items := []commandItem{
		{label: "Select next row", keys: "down", keyHint: "↓", group: group},
		{label: "Select previous row", keys: "up", keyHint: "↑", group: group},
	}
	if listMode {
		items[0].keyHint += " / j"
		items[1].keyHint += " / k"
		items = append(items,
			commandItem{label: "Select first row", keys: "g g", keyHint: "gg", group: group},
			commandItem{label: "Select last row", keys: "G", keyHint: "G", group: group},
			commandItem{label: "Page down", keys: "ctrl+f", keyHint: "Ctrl+F", group: group},
			commandItem{label: "Page up", keys: "ctrl+b", keyHint: "Ctrl+B", group: group},
			commandItem{label: "Half page down", keys: "ctrl+d", keyHint: "Ctrl+D", group: group},
			commandItem{label: "Half page up", keys: "ctrl+u", keyHint: "Ctrl+U", group: group})
	}
	return items
}

func (m *Model) searchPaletteCommands(input bool) []commandItem {
	items := listPaletteCommands(paletteResults, !input)
	items = append(items, commandItem{label: "Open selected result", keys: "enter", keyHint: "Enter", group: paletteResults})
	if input {
		items = append(items, commandItem{label: "Enter search navigation", keys: "esc", keyHint: "Esc / Ctrl+C", group: paletteSearch})
		return append(items, inputPaletteCommands()...)
	}
	items = append(items, commandItem{label: "Cancel pending command", keys: "esc", keyHint: "Esc / Ctrl+C", group: paletteSearch})
	return append(items, m.queryPaletteCommands()...)
}

func (m *Model) treePaletteCommands() []commandItem {
	items := listPaletteCommands(paletteTree, true)
	if m.Selected >= 0 && m.Selected < len(m.Rows) {
		row := m.Rows[m.Selected]
		open, collapse := "Open selected note", "Select parent tag"
		if row.Root {
			open, collapse = "Expand selected tag", "Collapse selected tag"
		}
		items = append(items,
			commandItem{label: open, keys: "enter", keyHint: "Enter / → / l", group: paletteTree},
			commandItem{label: collapse, keys: "left", keyHint: "← / h", group: paletteTree})
	}
	return append(items, commandItem{label: "Show all notes", keys: "esc", keyHint: "Esc", group: paletteTree})
}
