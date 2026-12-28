//go:build !plan9

package tui

import (
	"strings"
	"testing"
	"unicode"
)

func TestActionRegistryIsConsistent(t *testing.T) {
	if err := ValidateActionRegistry(); err != nil {
		t.Fatal(err)
	}
	actions := Actions()
	seen := map[string]bool{}
	for _, action := range actions {
		if seen[action.ID] {
			t.Fatalf("duplicate action %q", action.ID)
		}
		seen[action.ID] = true
		if action.Available == nil || action.Run == nil || action.Label == "" || action.Description == "" || action.Group == "" {
			t.Fatalf("incomplete action %#v", action)
		}
		for _, binding := range action.Keys {
			got, ok := ActionForSequence(binding.Keys, binding.Contexts, binding.Flavor)
			if !ok || got.ID != action.ID {
				t.Fatalf("binding %q did not resolve to %s: %#v, %t", binding.Keys, action.ID, got, ok)
			}
		}
		for _, command := range action.Commands {
			got, ok := ActionForCommand(":" + command)
			if !ok || got.ID != action.ID {
				t.Fatalf("command :%s did not resolve to %s: %#v, %t", command, action.ID, got, ok)
			}
		}
	}
	for _, id := range []string{
		ActionHelpID, ActionSettingsID, ActionPaletteID, ActionQuitID, ActionSaveQuitID,
		ActionNewID, ActionJournalID, ActionTagsID, ActionSaveID, ActionFindID,
		ActionSearchID, ActionTreeID, ActionEditorID, ActionNextFocusID, ActionPrevFocusID,
		ActionSyncID, ActionRefreshID, ActionWarningsID, ActionMarkdownID, ActionThemesID,
		ActionSortTreeID, ActionExID,
	} {
		if !seen[id] {
			t.Errorf("registry is missing %s", id)
		}
	}
}

func TestRegistryPreservesVimKeysByMode(t *testing.T) {
	used := map[ActionContext]string{
		ContextNormal: "ctrl+a ctrl+b ctrl+c ctrl+d ctrl+e ctrl+f ctrl+h ctrl+i ctrl+j ctrl+l ctrl+m ctrl+n ctrl+o ctrl+p ctrl+q ctrl+r ctrl+t ctrl+u ctrl+v ctrl+w ctrl+x ctrl+y ctrl+z space backspace enter esc left right up down",
		ContextInsert: "ctrl+a ctrl+c ctrl+d ctrl+e ctrl+h ctrl+i ctrl+j ctrl+k ctrl+m ctrl+n ctrl+o ctrl+p ctrl+q ctrl+r ctrl+t ctrl+u ctrl+v ctrl+w ctrl+x ctrl+y ctrl+z tab space backspace enter esc left right up down",
		ContextVisual: "ctrl+a ctrl+b ctrl+c ctrl+d ctrl+e ctrl+f ctrl+h ctrl+j ctrl+k ctrl+l ctrl+m ctrl+n ctrl+o ctrl+p ctrl+q ctrl+r ctrl+u ctrl+v ctrl+w ctrl+x ctrl+y ctrl+z space backspace enter esc left right up down",
	}
	for _, action := range Actions() {
		for _, binding := range action.Keys {
			if binding.Flavor == FlavorTraditional || binding.Scope == "command" {
				continue
			}
			first, _, _ := strings.Cut(binding.Keys, " ")
			if first == "ctrl+g" || first == "ctrl+s" || action.ID == ActionExID && first == ":" || action.ID == ActionFindID && first == "/" {
				// The documented leader/save exceptions and the Ex entry point.
				continue
			}
			for context, keys := range used {
				if binding.Contexts&context == 0 {
					continue
				}
				runes := []rune(first)
				printable := len(runes) == 1 && unicode.IsPrint(runes[0])
				if printable || strings.Contains(" "+keys+" ", " "+first+" ") {
					t.Errorf("%s takes Vim key %q in context %d", action.ID, first, context)
				}
			}
		}
	}
}

func TestActionRegistryPrecedenceAndContexts(t *testing.T) {
	tests := []struct {
		sequence, command, id string
		context               ActionContext
		flavor                string
	}{
		{sequence: "ctrl+g h", id: ActionHelpID, context: ContextNormal, flavor: FlavorVim},
		{sequence: "ctrl+g a", id: ActionSearchID, context: ContextTree, flavor: FlavorVim},
		{sequence: "ctrl+g 1", id: ActionSearchID, context: ContextNormal, flavor: FlavorVim},
		{sequence: "tab", id: ActionNextFocusID, context: ContextNormal, flavor: FlavorVim},
		{sequence: "shift+tab", id: ActionPrevFocusID, context: ContextNormal, flavor: FlavorVim},
		{sequence: "ctrl+o", id: ActionSaveID, context: ContextEntry, flavor: FlavorTraditional},
		{sequence: "wq", id: ActionSaveQuitID, context: ContextCommand, flavor: FlavorVim},
		{command: ":e", id: "", context: ContextNormal}, // Ex owns :e; it is not a Notes alias.
	}
	for _, tc := range tests {
		if tc.sequence != "" {
			got, ok := ActionForSequence(tc.sequence, tc.context, tc.flavor)
			if !ok || got.ID != tc.id {
				t.Errorf("sequence %q = %#v, %t; want %s", tc.sequence, got, ok, tc.id)
			}
			continue
		}
		if _, ok := ActionForCommand(tc.command); ok {
			t.Errorf("command %s unexpectedly belongs to the Notes registry", tc.command)
		}
	}
	if _, ok := ActionForSequence("ctrl+o", ContextEntry, FlavorVim); ok {
		t.Fatal("Traditional-only Ctrl+O matched Vim")
	}
	if _, ok := ActionForSequence("wq", ContextNormal, FlavorVim); ok {
		t.Fatal("command-only wq matched normal mode")
	}
	if got, ok := ActionForCommand("config"); !ok || got.ID != ActionSettingsID {
		t.Fatalf("config alias = %#v, %t", got, ok)
	}
	if got, ok := ActionForCommand(":write"); !ok || got.ID != ActionSaveID {
		t.Fatalf("write alias = %#v, %t", got, ok)
	}
}

func TestActionSnapshotsDoNotMutateRegistry(t *testing.T) {
	actions := Actions()
	actions[0].Keys[0].Keys = "mutated"
	actions[0].Commands[0] = "mutated"
	actions[0].LeaderKeys[0] = "mutated"
	actions[0].Footer[ContextNormal] = 99
	got, ok := ActionByID(ActionHelpID)
	if !ok {
		t.Fatal("help action missing")
	}
	if got.Keys[0].Keys == "mutated" || got.Commands[0] == "mutated" || got.LeaderKeys[0] == "mutated" || got.Footer[ContextNormal] == 99 {
		t.Fatalf("registry snapshot was mutable: %#v", got)
	}
}

func TestActionAvailabilityAndLegacyRunners(t *testing.T) {
	for _, action := range Actions() {
		if action.Available(nil) && action.ID == ActionSaveID {
			t.Fatal("save was available without an active note")
		}
	}
	if action, ok := ActionByLegacyID("next-focus"); !ok || action.ID != ActionNextFocusID {
		t.Fatalf("legacy lookup = %#v, %t", action, ok)
	}
}

func TestKeyLabel(t *testing.T) {
	tests := map[string]string{
		"ctrl+g n":       "Ctrl+G n",
		"ctrl+g N":       "Ctrl+G N",
		"space n":        "Space n",
		"shift+tab":      "Shift+Tab",
		"ctrl+shift+tab": "Ctrl+Shift+Tab",
		"enter":          "Enter",
		"esc":            "Esc",
		"pgup":           "PgUp",
		"up":             "↑",
		"left":           "←",
		"g g":            "g g",
		"backslash":      `\`,
		"ctrl+s":         "Ctrl+S",
	}
	for input, want := range tests {
		if got := KeyLabel(input); got != want {
			t.Errorf("KeyLabel(%q) = %q, want %q", input, got, want)
		}
	}
	search, ok := ActionByID(ActionSearchID)
	if !ok {
		t.Fatal("search action missing")
	}
	if got := KeyLabels(search.Keys); got != "Ctrl+G a / Ctrl+G / / Ctrl+G 1 / Ctrl+G o / /" {
		t.Fatalf("search key labels = %q", got)
	}
}
