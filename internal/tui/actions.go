//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// ActionContext identifies a pane or editor mode in which a binding can be
// considered. Contexts are a bit set so a binding can apply to several panes
// without duplicating metadata.
type ActionContext uint32

// Context is the short name used by the registry design document. It remains
// an alias so callers can use either spelling while the legacy Binding type in
// model.go is retired during integration.
type Context = ActionContext

const (
	ContextTree ActionContext = 1 << iota
	ContextNormal
	ContextInsert
	ContextVisual
	ContextEntry
	ContextCommand
	ContextDialog
)

const ContextAll = ContextTree | ContextNormal | ContextInsert | ContextVisual | ContextEntry | ContextCommand | ContextDialog

const (
	FlavorAny         = ""
	FlavorVim         = "vim"
	FlavorTraditional = "traditional"
)

// ActionBinding describes one direct or leader sequence. Scope is retained as
// a readable migration aid for the current bindings table; dispatch uses the
// Contexts bit set.
type ActionBinding struct {
	Keys     string
	Contexts ActionContext
	Flavor   string
	Scope    string
	Priority int
}

// Action is the shared metadata consumed by the future footer, help, palette
// and leader popup. Run deliberately calls today's action dispatcher so this
// registry can land before those views are migrated.
type Action struct {
	ID          string
	LegacyID    string
	Label       string
	Description string
	Group       string
	Leader      string
	LeaderKeys  []string
	Keys        []ActionBinding
	Commands    []string
	Footer      map[ActionContext]int
	Available   func(*Model) bool
	Run         func(*Model) tea.Cmd
}

const (
	ActionHelpID        = "app.help"
	ActionSettingsID    = "app.settings"
	ActionPaletteID     = "app.palette"
	ActionQuitID        = "app.quit"
	ActionSaveQuitID    = "app.save-quit"
	ActionNewID         = "note.new"
	ActionDuplicateID   = "note.duplicate"
	ActionJournalID     = "note.journal"
	ActionTagsID        = "note.tags"
	ActionCopyLinkID    = "note.copy-link"
	ActionMoveNoteID    = "note.move"
	ActionDeleteNoteID  = "note.delete"
	ActionRestoreNoteID = "note.restore"
	ActionSaveID        = "note.save"
	ActionFindID        = "search.note"
	ActionSearchID      = "search.notebook"
	ActionTreeID        = "pane.tree"
	ActionEditorID      = "pane.editor"
	ActionNextFocusID   = "pane.next"
	ActionPrevFocusID   = "pane.previous"
	ActionSyncID        = "notebook.sync"
	ActionRefreshID     = "notebook.refresh"
	ActionWarningsID    = "notebook.warnings"
	ActionMarkdownID    = "view.markdown"
	ActionThemesID      = "view.themes"
	ActionSortTreeID    = "tree.sort"
	ActionExID          = "app.ex"
)

type actionSpec struct {
	id, legacy, label, description, group string
	keys                                  []ActionBinding
	commands                              []string
	footer                                map[ActionContext]int
	available                             func(*Model) bool
}

func actionAlways(*Model) bool { return true }

func actionNeedsEditor(m *Model) bool {
	return m != nil && m.Active != nil && m.Editor != nil
}

func actionHasNoteTarget(m *Model) bool {
	return m != nil && len(m.focusedNoteIDs()) > 0
}

func actionRun(legacy string) func(*Model) tea.Cmd {
	return func(m *Model) tea.Cmd {
		if m == nil {
			return nil
		}
		switch legacy {
		case "next-focus":
			return m.cycle(false)
		case "previous-focus":
			return m.cycle(true)
		default:
			return m.action(legacy)
		}
	}
}

func footer(contexts ...ActionContext) map[ActionContext]int {
	result := make(map[ActionContext]int, len(contexts))
	for i, context := range contexts {
		result[context] = i + 1
	}
	return result
}

func allActionSpecs() []actionSpec {
	all := ContextAll
	navigation := ContextTree | ContextNormal | ContextVisual
	return []actionSpec{
		{id: ActionHelpID, legacy: "help", label: "Show all shortcuts", description: "Show all shortcuts", group: "App", keys: []ActionBinding{
			{Keys: "?", Contexts: ContextTree | ContextCommand | ContextDialog, Scope: "navigation", Priority: 0},
			{Keys: "ctrl+g h", Contexts: all, Scope: "all", Priority: 0},
			{Keys: "ctrl+g ?", Contexts: all, Scope: "all", Priority: 0},
		}, commands: []string{"help"}, footer: footer(ContextNormal, ContextTree), available: actionAlways},
		{id: ActionNextFocusID, legacy: "next-focus", label: "Next pane", description: "Move focus to the next pane", group: "Go to", keys: []ActionBinding{
			{Keys: "tab", Contexts: navigation | ContextCommand, Scope: "navigation", Priority: 1},
		}, footer: footer(ContextTree, ContextNormal), available: actionAlways},
		{id: ActionPrevFocusID, legacy: "previous-focus", label: "Previous pane", description: "Move focus to the previous pane", group: "Go to", keys: []ActionBinding{
			{Keys: "shift+tab", Contexts: navigation | ContextCommand, Scope: "navigation", Priority: 1},
		}, footer: footer(ContextTree, ContextNormal), available: actionAlways},
		{id: ActionSettingsID, legacy: "settings", label: "Configure Notes", description: "Open Notes settings", group: "App", keys: []ActionBinding{
			{Keys: "ctrl+g c", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"settings", "config"}, footer: footer(ContextNormal, ContextTree), available: actionAlways},
		{id: ActionMarkdownID, legacy: "markdown", label: "Toggle Markdown formatting", description: "Toggle Markdown formatting", group: "View", keys: []ActionBinding{
			{Keys: "markdown", Contexts: ContextCommand, Scope: "command", Priority: 3},
			{Keys: "ctrl+g v", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"markdown"}, footer: footer(ContextNormal), available: actionNeedsEditor},
		{id: ActionThemesID, legacy: "themes", label: "Choose a theme", description: "Choose a theme", group: "View", keys: []ActionBinding{
			{Keys: "themes", Contexts: ContextCommand, Scope: "command", Priority: 3},
		}, commands: []string{"themes"}, footer: footer(ContextNormal), available: actionAlways},
		{id: ActionSortTreeID, legacy: "sort-tree", label: "Sort notes in tree", description: "Switch tree note order between title A–Z and newest modified", group: "View", keys: []ActionBinding{
			{Keys: "ctrl+g z", Contexts: all, Scope: "all", Priority: 3},
		}, footer: footer(ContextTree), available: actionAlways},
		{id: ActionNewID, legacy: "new", label: "Create a note", description: "Create a note", group: "Note", keys: []ActionBinding{
			{Keys: "ctrl+g n", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"new"}, footer: footer(ContextTree, ContextNormal), available: actionAlways},
		{id: ActionDuplicateID, legacy: "duplicate", label: "Duplicate active note", description: "Create a copy of the active note with a new title", group: "Note", keys: []ActionBinding{
			{Keys: "ctrl+g u", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"duplicate"}, available: actionNeedsEditor},
		{id: ActionJournalID, legacy: "journal", label: "Open today's journal", description: "Open today's journal", group: "Note", keys: []ActionBinding{
			{Keys: "ctrl+g j", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"journal"}, footer: footer(ContextTree, ContextNormal), available: actionAlways},
		{id: ActionTagsID, legacy: "tags", label: "Edit active note tags", description: "Edit the active note's tags", group: "Note", keys: []ActionBinding{
			{Keys: "ctrl+g t", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"tags"}, footer: footer(ContextNormal, ContextTree), available: actionHasNoteTarget},
		{id: ActionCopyLinkID, legacy: "copy-link", label: "Copy note link", description: "Copy a Markdown link to the note", group: "Note", keys: []ActionBinding{
			{Keys: "ctrl+g l", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"copylink"}, available: actionHasNoteTarget},
		{id: ActionMoveNoteID, legacy: "move-note", label: "Move or rename note", description: "Move a note or selection to a new path", group: "Note", keys: []ActionBinding{
			{Keys: "ctrl+g m", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"movenote"}, available: actionHasNoteTarget},
		{id: ActionDeleteNoteID, legacy: "delete-note", label: "Delete note", description: "Make recovery copies and delete the selected notes", group: "Note", keys: []ActionBinding{
			{Keys: "ctrl+g d", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"deletenote"}, available: actionHasNoteTarget},
		{id: ActionRestoreNoteID, legacy: "restore-note", label: "Restore notes", description: "Restore a deleted note or editor draft from a recovery bundle", group: "Note", commands: []string{"restorenote"}, available: actionAlways},
		{id: ActionFindID, legacy: "find", label: "Find within the active note", description: "Find within the active note", group: "Search", keys: []ActionBinding{
			{Keys: "ctrl+g f", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "/", Contexts: ContextNormal | ContextVisual | ContextCommand, Scope: "editor", Priority: 3},
		}, commands: []string{"find"}, footer: footer(ContextNormal), available: actionNeedsEditor},
		{id: ActionSearchID, legacy: "search", label: "Search all notes", description: "Open the all-notes picker, scoped to a tag from its group", group: "Go to", keys: []ActionBinding{
			{Keys: "ctrl+g a", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "ctrl+g /", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "ctrl+g 1", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "ctrl+g o", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "/", Contexts: ContextTree, Scope: "tree", Priority: 3},
		}, commands: []string{"search"}, footer: footer(ContextTree, ContextNormal), available: actionAlways},
		{id: ActionTreeID, legacy: "tree", label: "Focus tag tree", description: "Focus the tag tree", group: "Go to", keys: []ActionBinding{
			{Keys: "ctrl+g b", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "ctrl+g 2", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"tree"}, footer: footer(ContextNormal), available: actionAlways},
		{id: ActionEditorID, legacy: "editor", label: "Focus note editor", description: "Focus the note editor", group: "Go to", keys: []ActionBinding{
			{Keys: "ctrl+g e", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "ctrl+g 3", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"editor"}, footer: footer(ContextTree), available: actionAlways},
		{id: ActionSaveID, legacy: "save", label: "Save note", description: "Save the active note", group: "Note", keys: []ActionBinding{
			{Keys: "ctrl+s", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "ctrl+g s", Contexts: all, Scope: "all", Priority: 3},
			{Keys: "ctrl+o", Contexts: ContextEntry, Flavor: FlavorTraditional, Scope: "traditional entry", Priority: 4},
		}, commands: []string{"w", "write"}, footer: footer(ContextNormal, ContextInsert, ContextEntry), available: actionNeedsEditor},
		{id: ActionSyncID, legacy: "sync", label: "Save and sync", description: "Save pending notes and sync with origin", group: "Notebook", keys: []ActionBinding{
			{Keys: "ctrl+g y", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"sync"}, footer: footer(ContextNormal, ContextTree), available: actionAlways},
		{id: ActionRefreshID, legacy: "refresh", label: "Refresh notes", description: "Refresh notes from disk", group: "Notebook", keys: []ActionBinding{
			{Keys: "ctrl+g r", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"refresh"}, footer: footer(ContextTree, ContextNormal), available: actionAlways},
		{id: ActionWarningsID, legacy: "warnings", label: "Show scan warnings", description: "Show skipped-file scan warnings", group: "Notebook", keys: []ActionBinding{
			{Keys: "ctrl+g w", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"warnings"}, footer: footer(ContextTree, ContextNormal), available: actionAlways},
		{id: ActionQuitID, legacy: "quit", label: "Quit safely", description: "Save, sync and quit safely", group: "App", keys: []ActionBinding{
			{Keys: "ctrl+q", Contexts: all, Flavor: FlavorTraditional, Scope: "all", Priority: 3},
			{Keys: "ctrl+g q", Contexts: all, Scope: "all", Priority: 3},
		}, commands: []string{"q", "quit"}, footer: footer(ContextNormal, ContextTree), available: actionAlways},
		{id: ActionPaletteID, legacy: "command", label: "Open the command palette", description: "Open the general palette with commands, notes, tags and recent notes", group: "App", keys: []ActionBinding{
			{Keys: "ctrl+p", Contexts: all &^ ContextTree, Flavor: FlavorTraditional, Scope: "all", Priority: 3},
			{Keys: "ctrl+g p", Contexts: all, Scope: "all", Priority: 3},
		}, footer: footer(ContextNormal, ContextTree), available: actionAlways},
		{id: ActionExID, legacy: "ex", label: "Run an Ex command", description: "Open the command line for Ex commands, addresses and substitutions", group: "App", keys: []ActionBinding{
			{Keys: ":", Contexts: navigation | ContextCommand, Scope: "navigation", Priority: 3},
		}, footer: footer(ContextNormal, ContextTree), available: actionAlways},
		{id: ActionSaveQuitID, legacy: "save-quit", label: "Save and quit", description: "Save the note, then quit", group: "App", keys: []ActionBinding{
			{Keys: "wq", Contexts: ContextCommand, Scope: "command", Priority: 3},
		}, commands: []string{"wq"}, footer: footer(ContextCommand), available: actionAlways},
	}
}

var actionRegistry []Action

func init() { actionRegistry = buildActionRegistry() }

func buildActionRegistry() []Action {
	specs := allActionSpecs()
	result := make([]Action, 0, len(specs))
	for _, spec := range specs {
		leaderKeys := leaderKeys(spec.keys)
		leader := ""
		if len(leaderKeys) > 0 {
			leader = leaderKeys[0]
		}
		result = append(result, Action{
			ID: spec.id, LegacyID: spec.legacy, Label: spec.label, Description: spec.description,
			Group: spec.group, Leader: leader, LeaderKeys: leaderKeys, Keys: append([]ActionBinding(nil), spec.keys...),
			Commands: append([]string(nil), spec.commands...), Footer: cloneFooter(spec.footer), Available: spec.available, Run: actionRun(spec.legacy),
		})
	}
	return result
}

func cloneFooter(input map[ActionContext]int) map[ActionContext]int {
	if input == nil {
		return nil
	}
	result := make(map[ActionContext]int, len(input))
	for context, rank := range input {
		result[context] = rank
	}
	return result
}

func leaderKeys(bindings []ActionBinding) []string {
	result := []string{}
	seen := map[string]bool{}
	for _, binding := range bindings {
		parts := strings.Fields(binding.Keys)
		if len(parts) != 2 || strings.ToLower(parts[0]) != "ctrl+g" {
			continue
		}
		key := parts[1]
		if !seen[key] {
			seen[key] = true
			result = append(result, key)
		}
	}
	return result
}

// Actions returns a shallowly independent snapshot of the registry. Slices
// and footer maps are copied so tests and future view builders cannot mutate
// the shared table accidentally.
func Actions() []Action {
	result := make([]Action, 0, len(actionRegistry))
	for _, action := range actionRegistry {
		copy := action
		copy.LeaderKeys = append([]string(nil), action.LeaderKeys...)
		copy.Keys = append([]ActionBinding(nil), action.Keys...)
		copy.Commands = append([]string(nil), action.Commands...)
		copy.Footer = cloneFooter(action.Footer)
		result = append(result, copy)
	}
	return result
}

// ActionRegistry is a descriptive alias for Actions.
func ActionRegistry() []Action { return Actions() }

func ActionByID(id string) (Action, bool) {
	for _, action := range actionRegistry {
		if action.ID == id {
			return actionSnapshot(action), true
		}
	}
	return Action{}, false
}

func ActionByLegacyID(id string) (Action, bool) {
	for _, action := range actionRegistry {
		if action.LegacyID == id {
			return actionSnapshot(action), true
		}
	}
	return Action{}, false
}

func actionSnapshot(action Action) Action {
	action.LeaderKeys = append([]string(nil), action.LeaderKeys...)
	action.Keys = append([]ActionBinding(nil), action.Keys...)
	action.Commands = append([]string(nil), action.Commands...)
	action.Footer = cloneFooter(action.Footer)
	return action
}

// ActionForCommand resolves exact aliases only. Fuzzy matching remains the
// palette's responsibility, and Ex parsing runs before this lookup when the
// user typed a real Vim command.
func ActionForCommand(command string) (Action, bool) {
	command = strings.TrimSpace(strings.TrimPrefix(command, ":"))
	for _, action := range actionRegistry {
		for _, alias := range action.Commands {
			if command == alias {
				return actionSnapshot(action), true
			}
		}
	}
	return Action{}, false
}

// ActionForSequence finds a unique binding in the requested context and
// flavor. A zero context accepts any context; an empty flavor accepts any
// flavor-specific binding.
func ActionForSequence(sequence string, context ActionContext, flavor string) (Action, bool) {
	sequence = normalizeKeySequence(sequence)
	var found *Action
	for i := range actionRegistry {
		action := &actionRegistry[i]
		for _, binding := range action.Keys {
			if normalizeKeySequence(binding.Keys) != sequence {
				continue
			}
			if context != 0 && binding.Contexts&context == 0 {
				continue
			}
			if flavor != "" && binding.Flavor != "" && binding.Flavor != flavor {
				continue
			}
			if found != nil && found.ID != action.ID {
				return Action{}, false
			}
			found = action
		}
	}
	if found == nil {
		return Action{}, false
	}
	return actionSnapshot(*found), true
}

func normalizeKeySequence(sequence string) string {
	parts := strings.Fields(strings.TrimSpace(sequence))
	for i, part := range parts {
		if strings.Contains(part, "+") {
			pieces := strings.Split(part, "+")
			for j := range pieces {
				pieces[j] = strings.ToLower(pieces[j])
			}
			parts[i] = strings.Join(pieces, "+")
		} else if len([]rune(part)) > 1 {
			parts[i] = strings.ToLower(part)
		}
	}
	return strings.Join(parts, " ")
}

// ValidateActionRegistry checks the invariants required before the registry
// can replace the legacy bindings table.
func ValidateActionRegistry() error {
	seenIDs := map[string]bool{}
	seenLegacy := map[string]bool{}
	seenCommands := map[string]string{}
	seenBindings := map[string]string{}
	for _, action := range actionRegistry {
		if action.ID == "" || action.Label == "" || action.Description == "" || action.Group == "" {
			return fmt.Errorf("action %q is missing identity metadata", action.ID)
		}
		if seenIDs[action.ID] {
			return fmt.Errorf("duplicate action ID %q", action.ID)
		}
		seenIDs[action.ID] = true
		if action.LegacyID == "" || seenLegacy[action.LegacyID] {
			return fmt.Errorf("duplicate or empty legacy action ID %q", action.LegacyID)
		}
		seenLegacy[action.LegacyID] = true
		if action.Available == nil || action.Run == nil {
			return fmt.Errorf("action %q has no availability or runner", action.ID)
		}
		for _, alias := range action.Commands {
			if alias == "" {
				return fmt.Errorf("action %q has an empty command alias", action.ID)
			}
			if previous, exists := seenCommands[alias]; exists {
				return fmt.Errorf("command alias %q belongs to %s and %s", alias, previous, action.ID)
			}
			seenCommands[alias] = action.ID
		}
		for _, binding := range action.Keys {
			if strings.TrimSpace(binding.Keys) == "" || binding.Contexts == 0 {
				return fmt.Errorf("action %q has an incomplete binding", action.ID)
			}
			for _, context := range contextBits(binding.Contexts) {
				key := fmt.Sprintf("%s|%d|%s", normalizeKeySequence(binding.Keys), context, binding.Flavor)
				if previous, exists := seenBindings[key]; exists && previous != action.ID {
					return fmt.Errorf("binding %q is shared by %s and %s", binding.Keys, previous, action.ID)
				}
				seenBindings[key] = action.ID
			}
		}
	}
	return nil
}

func contextBits(context ActionContext) []ActionContext {
	bits := []ActionContext{}
	for bit := ActionContext(1); bit <= ContextDialog; bit <<= 1 {
		if context&bit != 0 {
			bits = append(bits, bit)
		}
	}
	return bits
}

// KeyLabel formats one sequence for help, footer and palette output.
func KeyLabel(sequence string) string {
	parts := strings.Fields(strings.TrimSpace(sequence))
	for i, part := range parts {
		parts[i] = formatKeyPart(part)
	}
	return strings.Join(parts, " ")
}

func keyLabel(sequence string) string { return KeyLabel(sequence) }

// KeyLabels formats alternative bindings with the shared separator.
func KeyLabels(bindings []ActionBinding) string {
	labels := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		if label := KeyLabel(binding.Keys); label != "" {
			labels = append(labels, label)
		}
	}
	return strings.Join(labels, " / ")
}

func formatKeyPart(part string) string {
	if part == "" {
		return ""
	}
	if !strings.Contains(part, "+") {
		return formatNamedKey(part)
	}
	pieces := strings.Split(part, "+")
	for i := 0; i < len(pieces)-1; i++ {
		pieces[i] = formatModifier(pieces[i])
	}
	last := pieces[len(pieces)-1]
	formatted := formatNamedKey(last)
	if formatted == last && len([]rune(last)) == 1 && unicode.IsLetter([]rune(last)[0]) {
		formatted = strings.ToUpper(last)
	}
	pieces[len(pieces)-1] = formatted
	return strings.Join(pieces, "+")
}

func formatModifier(modifier string) string {
	switch strings.ToLower(modifier) {
	case "ctrl", "control":
		return "Ctrl"
	case "shift":
		return "Shift"
	case "alt", "option":
		return "Alt"
	case "cmd", "command", "meta", "super":
		return "Cmd"
	default:
		if modifier == "" {
			return modifier
		}
		return strings.ToUpper(modifier[:1]) + modifier[1:]
	}
}

func formatNamedKey(key string) string {
	switch strings.ToLower(key) {
	case "enter", "return", "cr":
		return "Enter"
	case "esc", "escape":
		return "Esc"
	case "tab":
		return "Tab"
	case "space":
		return "Space"
	case "pgup", "pageup":
		return "PgUp"
	case "pgdn", "pagedown":
		return "PgDn"
	case "home":
		return "Home"
	case "end":
		return "End"
	case "up":
		return "↑"
	case "down":
		return "↓"
	case "left":
		return "←"
	case "right":
		return "→"
	case "backspace":
		return "Backspace"
	case "delete", "del":
		return "Delete"
	case "insert", "ins":
		return "Insert"
	case "backslash":
		return `\`
	default:
		return key
	}
}
