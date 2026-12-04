//go:build !plan9

package tui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// Printable bindings follow the typed character. Terminal decoders commonly
// report Shift+A as shift+a and Shift+/ as shift+/, while Text is A or ?.
func keyName(k tea.KeyPressMsg) string {
	if k.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModMeta|tea.ModHyper|tea.ModSuper) == 0 && utf8.RuneCountInString(k.Text) == 1 {
		r, _ := utf8.DecodeRuneInString(k.Text)
		if unicode.IsPrint(r) && !unicode.IsSpace(r) {
			return k.Text
		}
	}
	return k.Keystroke()
}

var specialKeyCodes = map[string]rune{
	"esc": tea.KeyEscape, "enter": tea.KeyEnter, "backspace": tea.KeyBackspace,
	"delete": tea.KeyDelete, "tab": tea.KeyTab, "left": tea.KeyLeft, "right": tea.KeyRight,
	"up": tea.KeyUp, "down": tea.KeyDown, "home": tea.KeyHome, "end": tea.KeyEnd,
	"pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "space": tea.KeySpace,
}

// pressForKeyName creates the same event for a catalogued shortcut that a
// terminal sends when it is pressed directly.
func pressForKeyName(name string) tea.KeyPressMsg {
	var modifiers tea.KeyMod
	for prefix, rest, ok := strings.Cut(name, "+"); ok && rest != ""; prefix, rest, ok = strings.Cut(name, "+") {
		switch prefix {
		case "ctrl":
			modifiers |= tea.ModCtrl
		case "shift":
			modifiers |= tea.ModShift
		case "alt":
			modifiers |= tea.ModAlt
		default:
			return tea.KeyPressMsg{}
		}
		name = rest
	}
	if code, ok := specialKeyCodes[name]; ok {
		key := tea.KeyPressMsg{Code: code, Mod: modifiers}
		if name == "space" && modifiers == 0 {
			key.Text = " "
		}
		return key
	}
	if utf8.RuneCountInString(name) != 1 {
		return tea.KeyPressMsg{}
	}
	code, _ := utf8.DecodeRuneInString(name)
	key := tea.KeyPressMsg{Code: code, Mod: modifiers}
	if modifiers == 0 {
		key.Text = name
	}
	return key
}
