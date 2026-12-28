//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/termtext"
)

type footerHint struct{ key, label string }

func actionHint(id, key, label string) footerHint {
	if key == "" {
		if action, ok := ActionByID(id); ok {
			key = action.Keys[0].Keys
		}
	}
	return footerHint{key, label}
}

func leaderActionHint(leader, id, label string) footerHint {
	action, _ := ActionByID(id)
	return footerHint{leader + " " + action.Leader, label}
}

func (m *Model) configuredLeader() string {
	switch m.Config.TUI.Leader {
	case "space":
		return "space"
	case "backslash":
		return `\`
	default:
		return "ctrl+g"
	}
}

func (m *Model) footerHints() []footerHint {
	leader := m.configuredLeader()
	switch m.actionContext() {
	case ContextNormal:
		hints := []footerHint{{"i", "insert"}, {"/", "find"}}
		if m.Config.TUI.Leader != "off" {
			hints = append(hints, footerHint{leader, "actions"})
		}
		return append(hints, footerHint{":", "commands"}, footerHint{leader + " ?", "help"})
	case ContextInsert:
		if m.Editor != nil && m.Editor.Mode == "REPLACE" {
			return []footerHint{{"esc", "normal"}}
		}
		return []footerHint{{"esc", "normal"}, actionHint(ActionSaveID, "", "save"), {"ctrl+g", "actions"}}
	case ContextVisual:
		return []footerHint{{"y", "yank"}, {"d", "delete"}, {">", "indent"}, {"esc", "cancel"}}
	case ContextEntry:
		return []footerHint{{"ctrl+o", "save"}, {"ctrl+g", "actions"}, actionHint(ActionPaletteID, "", "commands"), {"esc", "command mode"}}
	case ContextCommand:
		return []footerHint{{"i", "edit"}, {leader, "actions"}, actionHint(ActionPaletteID, "", "commands"), {"?", "help"}}
	case ContextTree:
		if m.treeSelection.active {
			count := fmt.Sprintf(" %d", len(m.focusedNoteIDs()))
			return []footerHint{
				leaderActionHint(leader, ActionTagsID, "tags"+count), leaderActionHint(leader, ActionMoveNoteID, "move"+count),
				leaderActionHint(leader, ActionDeleteNoteID, "delete"+count), {"esc", "cancel"},
			}
		}
		// Search and the tree sort shortcut come early so they stay visible in
		// compact terminals even with many contextual tree actions.
		hints := []footerHint{{"enter", "open"}, {"/", "search"}, leaderActionHint(leader, ActionSortTreeID, "sort")}
		if m.Active != nil && m.Editor != nil {
			hints = append(hints, footerHint{"tab", "editor"})
		}
		return append(hints,
			footerHint{"V", "select"}, leaderActionHint(leader, ActionNewID, "new"),
			leaderActionHint(leader, ActionMoveNoteID, "move"), leaderActionHint(leader, ActionDeleteNoteID, "delete"),
			leaderActionHint(leader, ActionTagsID, "tags"),
			footerHint{"?", "help"},
		)
	default:
		return nil
	}
}

func (m *Model) drawFooterHints(hints []footerHint, width int) string {
	p, canvas := m.palette(), m.canvasBackground()
	key := m.textStyle(p.Key, canvas).Inherit(m.textStyle(p.Muted, canvas))
	if m.colored() {
		key = key.Bold(true)
	}
	label := m.textStyle(p.Muted, canvas)
	var out strings.Builder
	used := 0
	for _, hint := range hints {
		keys := keyLabel(hint.key)
		needed := ansi.StringWidth(keys) + 1 + ansi.StringWidth(hint.label)
		if used > 0 {
			needed += 3
		}
		if used+needed > width {
			continue
		}
		if used > 0 {
			out.WriteString(label.Render(" · "))
		}
		out.WriteString(key.Render(keys))
		out.WriteByte(' ')
		out.WriteString(label.Render(hint.label))
		used += needed
	}
	return out.String()
}

func (m *Model) modePill() string {
	p := m.palette()
	mode, color := "TREE", p.Muted
	switch m.Focus {
	case "tree":
		mode = "TREE"
		if m.treeSelection.active {
			mode, color = "VISUAL", p.Warning
		}
	case "editor":
		mode, color = "NORMAL", p.Accent
		if m.Editor != nil {
			mode = m.Editor.Mode
		}
		switch mode {
		case "INSERT", "ENTRY":
			color = p.Success
		case "VISUAL", "VISUAL_LINE", "VISUAL_BLOCK":
			mode, color = "VISUAL", p.Warning
		case "REPLACE":
			color = p.Error
		case "COMMAND":
			color = p.Key
		}
	}
	if !m.colored() {
		return "[" + mode + "]"
	}
	if !m.fixedColor() {
		return m.textStyle("", "").Bold(true).Reverse(true).Render(" " + mode + " ")
	}
	return m.textStyle(p.Base, color).Bold(true).Render(" " + mode + " ")
}

// treeFooterNotice lists the specific tree sort/selection notices that should
// stay ahead of a long active path when the tree is focused.
func treeFooterNotice(message string) bool {
	return message == treeSortFinishSelection || message == treeSelectionCleared || strings.HasPrefix(message, "Sort change not saved:")
}

func (m *Model) footerStatus() string {
	parts := []string{m.modePill()}
	treeFocused := m.Focus == "tree"
	if treeFocused {
		// The active tree order stays immediately beside [TREE] so a long note
		// path cannot hide it.
		parts = append(parts, "sort: "+treeSortLabel(m.Config.TUI.TreeSort))
	}
	progress := ""
	if status := m.notebookWriteStatus(); status != "" {
		progress = termtext.Line(status)
	}
	scan := ""
	if len(m.ScanIssues) > 0 {
		scan = scanSummary(len(m.ScanIssues))
	}
	message := ""
	if m.Message != "" && m.Message != scan {
		message = termtext.Line(m.Message)
		// While the tree is focused its order is already shown beside [TREE];
		// skip the redundant successful-toggle announcement.
		if treeFocused && message == "Tree sort: "+treeSortLabel(m.Config.TUI.TreeSort) {
			message = ""
		}
	}
	// Only the tree-specific order/selection notices move ahead of the path,
	// and only while the tree is focused. Every other status keeps its normal
	// mode · path · sync · scan · progress · message ordering.
	priorityNotice := treeFocused && message != "" && treeFooterNotice(message)
	if priorityNotice {
		parts = append(parts, message)
	}
	if m.Active != nil {
		note := termtext.Line(m.Active.ID)
		if m.Dirty {
			note += " *"
		}
		parts = append(parts, note)
	}
	switch {
	case m.SyncRunning:
		parts = append(parts, "syncing", "local edits enabled")
	case m.SyncFailed || m.SyncBlocked:
		parts = append(parts, "sync blocked")
	case m.SyncPending || m.Dirty:
		parts = append(parts, "sync pending")
	case !m.lastSyncSuccess.IsZero():
		elapsed := max(time.Second, time.Since(m.lastSyncSuccess).Truncate(time.Second))
		duration := elapsed.String()
		if elapsed >= time.Minute {
			duration = strings.TrimSuffix(elapsed.Truncate(time.Minute).String(), "0s")
		}
		parts = append(parts, "synced "+duration+" ago")
	}
	if scan != "" {
		parts = append(parts, scan)
	}
	if progress != "" {
		parts = append(parts, progress)
	}
	if message != "" && !priorityNotice {
		parts = append(parts, message)
	}
	return strings.Join(parts, " · ")
}
