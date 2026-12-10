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
		return []footerHint{
			{"enter", "open"}, {"V", "select"}, leaderActionHint(leader, ActionNewID, "new"),
			leaderActionHint(leader, ActionMoveNoteID, "move"), leaderActionHint(leader, ActionDeleteNoteID, "delete"),
			leaderActionHint(leader, ActionTagsID, "tags"), {"/", "search"}, {"?", "help"},
		}
	case ContextSearchInput:
		return []footerHint{{"enter", "open"}, {"↑↓", "results"}, {"esc", "navigate"}, actionHint(ActionNextFocusID, "", "editor")}
	case ContextSearchNavigation:
		return []footerHint{{"j/k", "results"}, {"enter", "open"}, {"i", "edit query"}, actionHint(ActionNextFocusID, "", "editor")}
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
	mode, color := "SEARCH", p.Muted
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

func (m *Model) footerStatus() string {
	parts := []string{m.modePill()}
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
	if len(m.ScanIssues) > 0 {
		parts = append(parts, scanSummary(len(m.ScanIssues)))
	}
	if m.Focus == "search" && m.Query.Value() != "" && m.Selected >= 0 && m.Selected < len(m.Rows) {
		row := m.Rows[m.Selected]
		if !row.Root && row.Snippet != "" {
			parts = append(parts, "match: "+termtext.Line(row.Snippet))
		}
	}
	if progress := m.notebookWriteStatus(); progress != "" {
		parts = append(parts, termtext.Line(progress))
	}
	if m.Message != "" && m.Message != scanSummary(len(m.ScanIssues)) {
		parts = append(parts, termtext.Line(m.Message))
	}
	return strings.Join(parts, " · ")
}
