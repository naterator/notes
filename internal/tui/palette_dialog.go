//go:build !plan9

package tui

// dialogPaletteCommands describes the keys that remain meaningful while a
// dialog is open.  Palette commands are deliberately represented as key
// sequences (rather than action names): after the palette closes,
// runPaletteCommand replays these through handleKey, so the dialog keeps the
// same validation and transition behaviour as a physical key press.
//
// The command palette itself is intentionally not represented here.  This
// catalog is used for the palette opened on top of a dialog, and the palette's
// own movement/filter controls are supplied by commandPaletteKey.
func (m *Model) dialogPaletteCommands(overlay string) []commandItem {
	items := []commandItem{
		// Ctrl+G H is handled before handleOverlay, so it works consistently
		// for text-entry dialogs as well as navigation dialogs.  Ctrl+G P is
		// the palette opener and is intentionally omitted from its catalog.
		dialogPaletteItem("Open help", "ctrl+g h", dialogHelpKeyHint(m, overlay), paletteDialog),
	}

	switch overlay {
	case "choose":
		items = append(items,
			dialogPaletteItem("Choose Vim keys", "up", "↑ / k", paletteDialog),
			dialogPaletteItem("Choose traditional keys", "down", "↓ / j", paletteDialog),
			dialogPaletteItem("Choose the selected mode", "enter", "Enter", paletteDialog),
			dialogPaletteItem("Quit without choosing", "esc", "Esc / Ctrl+C", paletteDialog),
		)

	case "help":
		items = append(items, dialogScrollPaletteCommands(paletteDialog)...)
		items = append(items,
			dialogPaletteItem("Close help", "esc", "Esc / Enter / ?", paletteDialog),
		)

	case "warnings":
		items = append(items, dialogScrollPaletteCommands(paletteDialog)...)
		items = append(items,
			dialogPaletteItem("Close warnings", "esc", "Esc / Enter", paletteDialog),
		)

	case "conflict":
		items = append(items,
			dialogPaletteItem("Reload the note from disk", "r", "r", paletteDialog),
			dialogPaletteItem("Save a recovery draft outside Git", "c", "c", paletteDialog),
			dialogPaletteItem("Save a recovery draft and exit", "ctrl+x", "Ctrl+X", paletteDialog),
			dialogPaletteItem("Keep editing", "esc", "Esc / Ctrl+C", paletteDialog),
		)

	case "save-error":
		items = append(items,
			dialogPaletteItem("Retry saving the note", "r", "r", paletteDialog),
			dialogPaletteItem("Save a recovery draft and exit", "ctrl+x", "Ctrl+X", paletteDialog),
			dialogPaletteItem("Keep editing", "esc", "Esc / Ctrl+C", paletteDialog),
		)

	case "new":
		items = append(items,
			dialogPaletteItem("Next field", "tab", "Tab", paletteEntry),
			dialogPaletteItem("Previous field", "shift+tab", "Shift+Tab", paletteEntry),
			dialogPaletteItem(newNoteEnterLabel(m.Field), "enter", "Enter", paletteEntry),
			dialogPaletteItem("Cancel new note", "esc", "Esc / Ctrl+C", paletteDialog),
		)
		items = append(items, dialogInputPaletteCommands()...)

	case "tags":
		items = append(items,
			dialogPaletteItem("Apply tag changes", "enter", "Enter", paletteEntry),
			dialogPaletteItem("Cancel tag changes", "esc", "Esc / Ctrl+C", paletteDialog),
		)
		items = append(items, dialogInputPaletteCommands()...)

	case "duplicate":
		items = append(items,
			dialogPaletteItem("Create the duplicate", "enter", "Enter", paletteEntry),
			dialogPaletteItem("Cancel duplicate", "esc", "Esc / Ctrl+C", paletteDialog),
		)
		items = append(items, dialogInputPaletteCommands()...)

	case "confirm-tags":
		items = append(items,
			dialogPaletteItem("Confirm tag removals", "enter", "Enter", paletteDialog),
			dialogPaletteItem("Keep the existing tags", "esc", "Esc / Ctrl+C", paletteDialog),
		)

	case "find":
		items = append(items,
			dialogPaletteItem("Search the active note", "enter", "Enter", paletteEntry),
			dialogPaletteItem("Cancel search", "esc", "Esc / Ctrl+C", paletteDialog),
		)
		items = append(items, dialogInputPaletteCommands()...)

	case "settings":
		items = append(items, m.settingsDialogPaletteCommands()...)
	}

	return items
}

func dialogHelpKeyHint(m *Model, overlay string) string {
	if overlay == "choose" || overlay == "warnings" || overlay == "conflict" ||
		overlay == "save-error" || overlay == "confirm-tags" {
		return "Ctrl+G H / ?"
	}
	if overlay == "settings" && m.Settings != nil && m.Settings.View != "value" && m.Settings.Focus != "filter" {
		return "Ctrl+G H / ?"
	}
	return "Ctrl+G H"
}

func dialogPaletteItem(label, keys, keyHint string, group int) commandItem {
	return commandItem{label: label, keys: keys, keyHint: keyHint, group: group}
}

func newNoteEnterLabel(field int) string {
	if field >= 2 {
		return "Create note"
	}
	return "Advance to next field"
}

func dialogScrollPaletteCommands(group int) []commandItem {
	return []commandItem{
		dialogPaletteItem("Scroll down", "down", "↓ / j", group),
		dialogPaletteItem("Scroll up", "up", "↑ / k", group),
		dialogPaletteItem("Page down", "ctrl+f", "Ctrl+F", group),
		dialogPaletteItem("Page up", "ctrl+b", "Ctrl+B", group),
		dialogPaletteItem("Jump to the beginning", "g", "g", group),
		dialogPaletteItem("Jump to the end", "G", "G", group),
	}
}

func (m *Model) settingsDialogPaletteCommands() []commandItem {
	s := m.Settings
	if s == nil {
		return nil
	}

	// While saving, settingsKey deliberately consumes every key except help
	// to prevent a second mutation from racing the write.  The help command
	// above is still available, but listing cancel here would be misleading.
	if s.Saving {
		return nil
	}

	items := []commandItem{}
	if s.Loading {
		return append(items,
			dialogPaletteItem("Cancel loading settings", "esc", "Esc / Ctrl+C", paletteSettings),
		)
	}

	if s.View == "error" || s.View == "stale" {
		return append(items,
			dialogPaletteItem("Reload settings", "r", "R / Enter", paletteSettings),
			dialogPaletteItem("Cancel settings", "esc", "Esc / Ctrl+C", paletteSettings),
		)
	}

	if s.View == "render" {
		items = append(items,
			dialogPaletteItem("Scroll down", "down", "↓ / j", paletteSettings),
			dialogPaletteItem("Scroll up", "up", "↑ / k", paletteSettings),
			dialogPaletteItem("Page down", "ctrl+f", "Ctrl+F / PgDn", paletteSettings),
			dialogPaletteItem("Page up", "ctrl+b", "Ctrl+B / PgUp", paletteSettings),
			dialogPaletteItem("Jump to the beginning", "g", "g / Home", paletteSettings),
			dialogPaletteItem("Jump to the end", "G", "G / End", paletteSettings),
		)
		return append(items,
			dialogPaletteItem("Return to settings", "esc", "Esc / Ctrl+C", paletteSettings),
		)
	}

	if s.View == "reset" {
		return append(items,
			dialogPaletteItem("Confirm reset", "enter", "Enter / Ctrl+S", paletteSettings),
			dialogPaletteItem("Cancel reset", "esc", "Esc / Ctrl+C", paletteSettings),
		)
	}

	if s.View == "value" {
		items = append(items,
			dialogPaletteItem("Save setting", "enter", "Enter / Ctrl+S", paletteSettings),
			dialogPaletteItem("Cancel setting edit", "esc", "Esc / Ctrl+C", paletteSettings),
		)
		return append(items, dialogInputPaletteCommands()...)
	}

	// Home and picker share focus switching and arrow movement.  Ctrl+P is
	// intentionally shown as Previous rather than as the palette opener: the
	// global key handler preserves that Settings behaviour. Vim list motions
	// are active while the list owns focus.
	items = append(items,
		dialogPaletteItem("Focus the other settings area", "tab", "Tab / Shift+Tab", paletteSettings),
		dialogPaletteItem("Cancel settings", "esc", "Esc / Ctrl+C", paletteSettings),
	)
	if s.Focus == "list" {
		items = append(items,
			dialogPaletteItem("Select the previous setting", "up", "↑ / Ctrl+P / k", paletteSettings),
			dialogPaletteItem("Select the next setting", "down", "↓ / Ctrl+N / j", paletteSettings),
			dialogPaletteItem("Select the first setting", "g g", "g g / Home", paletteSettings),
			dialogPaletteItem("Select the last setting", "G", "G / End", paletteSettings),
		)
	} else {
		// Arrow movement remains active while the filter owns focus; the
		// Vim list motions are deliberately list-only in settingsKey.
		items = append(items,
			dialogPaletteItem("Select the previous setting", "up", "↑ / Ctrl+P", paletteSettings),
			dialogPaletteItem("Select the next setting", "down", "↓ / Ctrl+N", paletteSettings),
		)
	}
	row, ok := s.selected()
	if s.View == "home" && ok && row.Key != "@render" {
		items = append(items, dialogPaletteItem("Reset the selected setting", "ctrl+r", "Ctrl+R", paletteSettings))
	}
	if ok {
		label, hint := "Edit selected setting", "Enter"
		if s.View == "picker" {
			label, hint = "Save selected preference", "Enter / Ctrl+S"
		} else if row.Key == "@render" {
			label = "View effective configuration"
		}
		items = append(items, dialogPaletteItem(label, "enter", hint, paletteSettings))
	}
	if s.Focus == "filter" {
		items = append(items, dialogInputPaletteCommands()...)
	}
	return items
}

func dialogInputPaletteCommands() []commandItem {
	return append(inputPaletteCommands(), dialogPaletteItem("Paste clipboard text", "ctrl+v", "Ctrl+V", paletteEntry))
}
