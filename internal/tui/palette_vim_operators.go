//go:build !plan9

package tui

import "strings"

type paletteOperator struct {
	key, label string
}

var paletteOperators = []paletteOperator{
	{"d", "Delete"}, {"c", "Change"}, {"y", "Yank"}, {">", "Indent right"}, {"<", "Indent left"},
}

// The replay keys use the same motions as Editor.operatorRange. Character
// motions leave the editor waiting for the character, as a physical key does.
func operatorPaletteCommands(operator paletteOperator, query, pending bool) []commandItem {
	type motionChoice struct{ keys, label, hint string }
	motions := []motionChoice{
		{operator.key, "the current line", operator.key + " / _"},
		{"h", "to previous character", "h"},
		{"l", "to next character", "l"},
		{"w", "to next word", "w"},
		{"W", "to next WORD", "W"},
		{"b", "to previous word", "b"},
		{"B", "to previous WORD", "B"},
		{"e", "to end of word", "e"},
		{"E", "to end of WORD", "E"},
		{"0", "to line start", "0"},
		{"^", "to first non-blank", "^"},
		{"$", "to line end", "$"},
		{"{", "to previous paragraph", "{"},
		{"}", "to next paragraph", "}"},
		{"|", "to column", "|"},
		{"f", "through character forward", "f{char}"},
		{"F", "through character backward", "F{char}"},
		{"t", "to character forward", "t{char}"},
		{"T", "to character backward", "T{char}"},
		{";", "with last character find", ";"},
		{",", "with reversed character find", ","},
	}
	if query {
		// The result list intercepts j, k, Enter, G and gg. The single-line
		// query still accepts + and - as the linewise operator motions.
		motions = append(motions,
			motionChoice{"+", "through next line", "+"},
			motionChoice{"-", "through previous line", "-"})
	} else {
		motions = append(motions,
			motionChoice{"j", "through next line", "j / + / Enter"},
			motionChoice{"k", "through previous line", "k / -"},
			motionChoice{"G", "through last line", "G"},
			motionChoice{"g g", "through first line", "gg"})
	}

	var items []commandItem
	for _, motion := range motions {
		keys, hint := motion.keys, motion.hint
		if !pending {
			keys = operator.key + " " + keys
			hints := strings.Split(hint, " / ")
			for i, name := range hints {
				if name == "Enter" {
					name = " " + name
				}
				hints[i] = operator.key + name
			}
			hint = strings.Join(hints, " / ")
		}
		items = append(items, commandItem{
			label: operator.label + " " + motion.label, keys: keys, keyHint: hint, group: paletteEditing,
		})
	}
	return items
}
