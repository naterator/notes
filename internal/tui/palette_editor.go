//go:build !plan9

package tui

import "strings"

// This file is the contextual part of the command palette.  The application
// bindings (focus changes, saving, syncing, and dialogs) live in
// palette_catalog.go.  Editor keys are intentionally catalogued here instead
// of being inferred from the binding table: most Vim commands are a sequence
// whose second key is a motion or a character supplied by the user.

// editorPaletteCommands returns the finite keys handled by the active note
// editor.  Commands which need an arbitrary character (r, f, t, and their
// operator forms) stop at the pending prefix; the user can type that character
// after the palette closes.
func (m *Model) editorPaletteCommands() []commandItem {
	if m.Editor == nil {
		return nil
	}
	return editorPaletteCommandsFor(m.Editor, false)
}

// queryPaletteCommands returns the editor commands which are meaningful while
// the Vim search query is in navigation mode.  The result-list keys are
// catalogued by searchPaletteCommands; they must not be duplicated here.  A
// nil query editor is normal during the first frame of a search, so expose the
// command that initializes it without dereferencing the pointer.
func (m *Model) queryPaletteCommands() []commandItem {
	if m.QueryVim == nil {
		return filterQueryPaletteItems(editorNormalPaletteCommands(true))
	}
	return filterQueryPaletteItems(editorPaletteCommandsFor(m.QueryVim, true))
}

func filterQueryPaletteItems(items []commandItem) []commandItem {
	// Search navigation owns these keys before QueryVim sees them.  They are
	// already listed as result movement by searchPaletteCommands.
	filtered := items[:0]
	for _, item := range items {
		switch item.keys {
		case "j", "k", "up", "down", "g", "g g", "g v", "G", "ctrl+f", "ctrl+b", "ctrl+d", "ctrl+u", "enter", "o", "O":
			continue
		}
		item.keyHint = strings.TrimSuffix(item.keyHint, " / Enter")
		filtered = append(filtered, item)
	}
	return filtered
}

// inputPaletteCommands is the finite part of the Bubbles textinput key map.
// It is kept independent of Editor because search fields and command/dialog
// prompts use textinput directly.  Esc, Ctrl+C, Tab, Ctrl+V, and Ctrl+P are
// deliberately omitted: the model owns those keys for cancellation, focus
// cycling, literal quoting/paste policy, and the palette trigger itself.
func inputPaletteCommands() []commandItem {
	return []commandItem{
		paletteEditorItem("Move one character left", "left", "← / Ctrl+B", paletteMovement),
		paletteEditorItem("Move one character right", "right", "→ / Ctrl+F", paletteMovement),
		paletteEditorItem("Move one word left", "ctrl+left", "Ctrl+← / Alt+← / Alt+B", paletteMovement),
		paletteEditorItem("Move one word right", "ctrl+right", "Ctrl+→ / Alt+→ / Alt+F", paletteMovement),
		paletteEditorItem("Move to line start", "home", "Home / Ctrl+A", paletteMovement),
		paletteEditorItem("Move to line end", "end", "End / Ctrl+E", paletteMovement),

		paletteEditorItem("Delete previous character", "backspace", "Backspace / Shift+Backspace / Ctrl+H", paletteEditing),
		paletteEditorItem("Delete next character", "delete", "Delete / Ctrl+D", paletteEditing),
		paletteEditorItem("Delete previous word", "ctrl+w", "Ctrl+W / Alt+Backspace / Ctrl+Backspace", paletteEditing),
		paletteEditorItem("Delete next word", "ctrl+delete", "Ctrl+Delete / Alt+Delete / Alt+D", paletteEditing),
		paletteEditorItem("Delete to line end", "ctrl+k", "Ctrl+K", paletteEditing),
		paletteEditorItem("Delete to line start", "ctrl+u", "Ctrl+U", paletteEditing),
	}
}

func paletteEditorItem(label, keys, keyHint string, group int) commandItem {
	return commandItem{label: label, keys: keys, keyHint: keyHint, group: group}
}

func editorPaletteCommandsFor(e *Editor, query bool) []commandItem {
	if e == nil {
		return nil
	}
	if e.Mode == "INSERT" {
		return editorInsertPaletteCommands(e)
	}
	if e.Mode == "ENTRY" {
		return editorEntryPaletteCommands()
	}
	if e.AwaitingChar() {
		return pendingCharacterPaletteCommands(e.Prefix)
	}
	if e.Prefix != "" {
		return pendingPrefixPaletteCommands(e.Prefix, query)
	}
	if e.inVisual() {
		return editorVisualPaletteCommands(e.Mode == "VISUAL_LINE")
	}
	items := editorNormalPaletteCommands(query)
	if e.Flavor == "traditional" && !query {
		for i, item := range items {
			switch item.keys {
			case "i":
				items[i].label, items[i].keyHint = "Return to text entry", "i / Enter"
			case "+":
				items[i].keyHint = "+"
			}
		}
	}
	return items
}

func pendingCharacterPaletteCommands(prefix string) []commandItem {
	label := "Type the pending character"
	switch prefix {
	case "r":
		label = "Type the replacement character"
	case "f", "F", "t", "T":
		label = "Type the character to find"
	default:
		if len(prefix) == 2 && isOperator(prefix[:1]) {
			label = "Type the character for the operator motion"
		}
	}
	// There is no finite key to replay for an arbitrary character.  Keeping
	// keys empty closes the palette while retaining the pending Editor prefix,
	// after which the user can type the requested character normally.
	return []commandItem{{label: label, keyHint: "Any character", group: paletteEntry}}
}

func pendingPrefixPaletteCommands(prefix string, query bool) []commandItem {
	if prefix == "g" {
		return []commandItem{
			paletteEditorItem("Move to the first line", "g", "g", paletteMovement),
			paletteEditorItem("Reselect the last Visual selection", "v", "v", paletteSelection),
		}
	}
	for _, operator := range paletteOperators {
		switch prefix {
		case operator.key:
			return operatorPaletteCommands(operator, query, true)
		case operator.key + "g":
			return []commandItem{paletteEditorItem(operator.label+" through first line", "g", "g", paletteEditing)}
		}
	}
	return nil
}

func editorInsertPaletteCommands(e *Editor) []commandItem {
	items := []commandItem{
		paletteEditorItem("Move one character left", "left", "← / Left", paletteMovement),
		paletteEditorItem("Move one character right", "right", "→ / Right", paletteMovement),
		paletteEditorItem("Move one line up", "up", "↑ / Up", paletteMovement),
		paletteEditorItem("Move one line down", "down", "↓ / Down", paletteMovement),
		paletteEditorItem("Move to line start", "home", "Home", paletteMovement),
		paletteEditorItem("Move to line end", "end", "End", paletteMovement),
		paletteEditorItem("Insert a line break", "enter", "Enter", paletteEntry),
		paletteEditorItem("Delete previous character", "backspace", "Backspace", paletteEditing),
		paletteEditorItem("Delete next character", "delete", "Delete", paletteEditing),
	}
	if e.Flavor == "vim" {
		items = append(items,
			paletteEditorItem("Delete previous word", "ctrl+w", "Ctrl+W", paletteEditing),
			paletteEditorItem("Delete back to the indent", "ctrl+u", "Ctrl+U", paletteEditing))
	}
	return items
}

func editorEntryPaletteCommands() []commandItem {
	items := []commandItem{
		paletteEditorItem("Move one character left", "left", "← / Left", paletteMovement),
		paletteEditorItem("Move one character right", "right", "→ / Right", paletteMovement),
		paletteEditorItem("Move one line up", "up", "↑ / Up", paletteMovement),
		paletteEditorItem("Move one line down", "down", "↓ / Down", paletteMovement),
		paletteEditorItem("Move to line start", "home", "Home / Ctrl+A", paletteMovement),
		paletteEditorItem("Move to line end", "end", "End / Ctrl+E", paletteMovement),
		paletteEditorItem("Insert a line break", "enter", "Enter", paletteEntry),
		paletteEditorItem("Delete previous character", "backspace", "Backspace", paletteEditing),
		paletteEditorItem("Delete next character", "delete", "Delete", paletteEditing),
		paletteEditorItem("Select one character left", "shift+left", "Shift+← / Shift+Left", paletteSelection),
		paletteEditorItem("Select one character right", "shift+right", "Shift+→ / Shift+Right", paletteSelection),
		paletteEditorItem("Select one line up", "shift+up", "Shift+↑ / Shift+Up", paletteSelection),
		paletteEditorItem("Select one line down", "shift+down", "Shift+↓ / Shift+Down", paletteSelection),
		paletteEditorItem("Select to line start", "shift+home", "Shift+Home", paletteSelection),
		paletteEditorItem("Select to line end", "shift+end", "Shift+End", paletteSelection),
		paletteEditorItem("Cut the current line", "ctrl+k", "Ctrl+K", paletteEditing),
		paletteEditorItem("Paste the cut line", "ctrl+u", "Ctrl+U", paletteEditing),
		paletteEditorItem("Move to line start", "ctrl+a", "Ctrl+A", paletteMovement),
		paletteEditorItem("Move to line end", "ctrl+e", "Ctrl+E", paletteMovement),
	}
	return items
}

func editorMotionPaletteCommands() []commandItem {
	return []commandItem{
		// Vim motions.  The first key is the actual key replayed by the
		// palette; keyHint documents equivalent physical keys where useful.
		paletteEditorItem("Move left", "h", "h / ←", paletteMovement),
		paletteEditorItem("Move right", "l", "l / →", paletteMovement),
		paletteEditorItem("Move up", "k", "k / ↑", paletteMovement),
		paletteEditorItem("Move down", "j", "j / ↓", paletteMovement),
		paletteEditorItem("Move to next word", "w", "w", paletteMovement),
		paletteEditorItem("Move to previous word", "b", "b", paletteMovement),
		paletteEditorItem("Move to end of word", "e", "e", paletteMovement),
		paletteEditorItem("Move to next WORD", "W", "W", paletteMovement),
		paletteEditorItem("Move to previous WORD", "B", "B", paletteMovement),
		paletteEditorItem("Move to end of WORD", "E", "E", paletteMovement),
		paletteEditorItem("Move to line start", "0", "0", paletteMovement),
		paletteEditorItem("Move to first non-blank character", "^", "^", paletteMovement),
		paletteEditorItem("Move to line end", "$", "$", paletteMovement),
		paletteEditorItem("Move to next paragraph", "}", "}", paletteMovement),
		paletteEditorItem("Move to previous paragraph", "{", "{", paletteMovement),
		paletteEditorItem("Move to next line", "+", "+ / Enter", paletteMovement),
		paletteEditorItem("Move to previous line", "-", "-", paletteMovement),
		paletteEditorItem("Move to first non-blank line position", "_", "_", paletteMovement),
		paletteEditorItem("Move to column", "|", "|", paletteMovement),
		paletteEditorItem("Page down", "ctrl+f", "Ctrl+F", paletteMovement),
		paletteEditorItem("Page up", "ctrl+b", "Ctrl+B", paletteMovement),
		paletteEditorItem("Half page down", "ctrl+d", "Ctrl+D", paletteMovement),
		paletteEditorItem("Half page up", "ctrl+u", "Ctrl+U", paletteMovement),
		paletteEditorItem("Jump to the newer location", "ctrl+i", "Ctrl+I", paletteMovement),
		paletteEditorItem("Move to first line", "g g", "gg", paletteMovement),
		paletteEditorItem("Move to last line", "G", "G", paletteMovement),
		paletteEditorItem("Start a g command", "g", "g …", paletteMovement),
		paletteEditorItem("Start character find forward (then type it)", "f", "f{char}", paletteSearch),
		paletteEditorItem("Start character find backward (then type it)", "F", "F{char}", paletteSearch),
		paletteEditorItem("Start till-character forward (then type it)", "t", "t{char}", paletteSearch),
		paletteEditorItem("Start till-character backward (then type it)", "T", "T{char}", paletteSearch),
		paletteEditorItem("Repeat the last character find", ";", ";", paletteSearch),
		paletteEditorItem("Repeat the last character find backward", ",", ",", paletteSearch),
	}
}

func editorNormalPaletteCommands(query bool) []commandItem {
	items := append(editorMotionPaletteCommands(),

		paletteEditorItem("Reselect the last Visual selection", "g v", "gv", paletteSelection),

		paletteEditorItem("Enter insert mode", "i", "i", paletteEntry),
		paletteEditorItem("Append after the cursor", "a", "a", paletteEntry),
		paletteEditorItem("Insert at the first non-blank character", "I", "I", paletteEntry),
		paletteEditorItem("Append at the end of the line", "A", "A", paletteEntry),
		paletteEditorItem("Open a new line below", "o", "o", paletteEntry),
		paletteEditorItem("Open a new line above", "O", "O", paletteEntry),
		paletteEditorItem("Delete character", "x", "x", paletteEditing),
		paletteEditorItem("Delete character before cursor", "X", "X", paletteEditing),
		paletteEditorItem("Change character", "s", "s", paletteEditing),
		paletteEditorItem("Change line", "S", "S", paletteEditing),
		paletteEditorItem("Replace character (then type it)", "r", "r{char}", paletteEditing),
		paletteEditorItem("Toggle character case", "~", "~", paletteEditing),
		paletteEditorItem("Join lines", "J", "J", paletteEditing),
		paletteEditorItem("Delete to line end", "D", "D", paletteEditing),
		paletteEditorItem("Change to line end", "C", "C", paletteEditing),
		paletteEditorItem("Yank line", "Y", "Y", paletteEditing),
		paletteEditorItem("Put after cursor", "p", "p", paletteEditing),
		paletteEditorItem("Put before cursor", "P", "P", paletteEditing),
		paletteEditorItem("Undo", "u", "u", paletteEditing),
		paletteEditorItem("Redo", "ctrl+r", "Ctrl+R", paletteEditing),
		paletteEditorItem("Repeat the last change", ".", ".", paletteEditing),
		paletteEditorItem("Start characterwise Visual mode", "v", "v", paletteSelection),
		paletteEditorItem("Start linewise Visual mode", "V", "V", paletteSelection),
	)

	for _, operator := range paletteOperators {
		items = append(items,
			paletteEditorItem(operator.label+" with a motion", operator.key, operator.key+"{motion}", paletteEditing))
		items = append(items, operatorPaletteCommands(operator, query, false)...)
	}
	if !query {
		items = append(items,
			paletteEditorItem("Next in-note match", "n", "n", paletteSearch),
			paletteEditorItem("Previous in-note match", "N", "N", paletteSearch),
			paletteEditorItem("Search word forward", "*", "*", paletteSearch),
			paletteEditorItem("Search word backward", "#", "#", paletteSearch),
		)
	}
	return items
}

func editorVisualPaletteCommands(linewise bool) []commandItem {
	items := append(editorMotionPaletteCommands(),
		paletteEditorItem("Delete selection", "x", "x / d", paletteSelection),
		paletteEditorItem("Change selection", "s", "s / c", paletteSelection),
		paletteEditorItem("Yank selection", "y", "y", paletteSelection),
		paletteEditorItem("Delete selected lines", "D", "D / X", paletteSelection),
		paletteEditorItem("Change selected lines", "C", "C / S / R", paletteSelection),
		paletteEditorItem("Yank selected lines", "Y", "Y", paletteSelection),
		paletteEditorItem("Put after selection", "p", "p", paletteSelection),
		paletteEditorItem("Put before selection", "P", "P", paletteSelection),
		paletteEditorItem("Lowercase selection", "u", "u", paletteSelection),
		paletteEditorItem("Uppercase selection", "U", "U", paletteSelection),
		paletteEditorItem("Toggle selection case", "~", "~", paletteSelection),
		paletteEditorItem("Join selected lines", "J", "J", paletteSelection),
		paletteEditorItem("Indent selection right", ">", ">", paletteSelection),
		paletteEditorItem("Indent selection left", "<", "<", paletteSelection),
		paletteEditorItem("Replace selection (then type a character)", "r", "r{char}", paletteSelection),
		paletteEditorItem("Move to the other selection end", "o", "o / O", paletteSelection),
	)
	if linewise {
		return append(items,
			paletteEditorItem("Switch to characterwise Visual mode", "v", "v", paletteSelection),
			paletteEditorItem("Leave Visual mode", "V", "V", paletteSelection))
	}
	return append(items,
		paletteEditorItem("Leave Visual mode", "v", "v", paletteSelection),
		paletteEditorItem("Switch to linewise Visual mode", "V", "V", paletteSelection))
}
