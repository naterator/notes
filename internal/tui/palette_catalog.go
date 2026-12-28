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
	case "search", "tree", "editor", "ex":
		return paletteNavigate
	case "new", "duplicate", "journal", "tags", "find", "save", "markdown", "goto-line", "line-number", "sort-tree":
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
	replacing := m.Focus == "editor" && m.Editor != nil && m.Editor.AwaitingChar()
	items := m.appPaletteCommands(insert || replacing)
	if insert {
		items = append(items,
			commandItem{label: "Insert a tab", keys: "tab", keyHint: "Tab", group: paletteEntry},
			commandItem{label: "Return to command mode", keys: "esc", keyHint: "Esc / Ctrl+C", group: paletteEntry})
	} else {
		items = append(items, commandItem{label: "Focus next pane", keys: "tab", keyHint: "Tab", group: paletteNavigate})
		items = append(items, commandItem{label: "Focus previous pane", keys: "shift+tab", keyHint: "Shift+Tab", group: paletteNavigate})
	}
	if insert {
		items = append(items, commandItem{label: "Quote the next key", keys: "ctrl+v", keyHint: "Ctrl+V", group: paletteEntry})
	}

	switch m.Focus {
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
		include := len(action.Commands) > 0 || action.ID == ActionSortTreeID || action.ID == ActionExID
		if !include || !action.Available(m) {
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
			case "tree":
				if m.Focus != "tree" || literal {
					continue
				}
			case "editor":
				if m.Focus != "editor" || m.Editor == nil || m.Editor.inVisual() || literal {
					continue
				}
			case "traditional entry":
				if m.Focus != "editor" || m.Editor == nil || m.Flavor != "traditional" {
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

func (m *Model) treePaletteCommands() []commandItem {
	items := listPaletteCommands(paletteTree, true)
	if m.Selected >= 0 && m.Selected < len(m.Rows) {
		row := m.Rows[m.Selected]
		if row.Root {
			items = append(items,
				commandItem{label: "Open notes list for this group", keys: "enter", keyHint: "Enter / o", group: paletteTree},
				commandItem{label: "Expand group inline", keys: "right", keyHint: "→ / l", group: paletteTree},
				commandItem{label: "Collapse group inline", keys: "left", keyHint: "← / h", group: paletteTree})
		} else {
			items = append(items,
				commandItem{label: "Open selected note", keys: "enter", keyHint: "Enter / o / → / l", group: paletteTree},
				commandItem{label: "Select parent tag", keys: "left", keyHint: "← / h", group: paletteTree})
		}
	}
	return append(items, commandItem{label: "Show all notes", keys: "esc", keyHint: "Esc", group: paletteTree})
}
