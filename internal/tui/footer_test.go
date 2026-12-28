//go:build !plan9

package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/pkg/notebook"
)

func TestTreeFooterKeepsSortAndSearchDiscoverableAtCompactWidth(t *testing.T) {
	longID := "imports/apple-notes/20261014-120000-synthetic-example-for-checking-a-long-notebook-path.md"
	for _, tc := range []struct {
		leader, sortHint string
	}{
		{"space", "Space z sort"},
		{"backslash", `\ z sort`},
		{"off", "Ctrl+G z sort"},
	} {
		t.Run(tc.leader, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if _, err := m.Store.Create(context.Background(), notebook.NewOptions{Title: "Long path note", Path: longID}); err != nil {
				t.Fatal(err)
			}
			if err := m.refresh(); err != nil {
				t.Fatal(err)
			}
			if err := m.open(longID); err != nil {
				t.Fatal(err)
			}
			m.Config.TUI.Leader = tc.leader
			m.Config.Color = "never"
			m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
			m.focus("tree")
			lines := func() (status, hints string) {
				t.Helper()
				rows := strings.Split(ansi.Strip(m.View().Content), "\n")
				return strings.TrimRight(rows[m.Height-3], " "), strings.TrimSpace(rows[m.Height-2])
			}
			status, hints := lines()
			if !strings.HasPrefix(strings.TrimSpace(status), "[TREE] · sort: Title A–Z · ") {
				t.Fatalf("compact tree status hid the active order: %q", status)
			}
			if sortAt, pathAt := strings.Index(status, "sort:"), strings.Index(status, "imports/"); sortAt < 0 || (pathAt >= 0 && sortAt > pathAt) {
				t.Fatalf("sort state did not come before the long path: %q", status)
			}
			if want := "Enter open · / search · " + tc.sortHint; !strings.HasPrefix(hints, want) {
				t.Fatalf("compact tree hints = %q, want prefix %q", hints, want)
			}
			// Toggling the saved order updates the same leading status slot.
			m.Config.TUI.TreeSort = "modified"
			m.rebuildRows()
			status, hints = lines()
			if !strings.HasPrefix(strings.TrimSpace(status), "[TREE] · sort: Newest · ") {
				t.Fatalf("toggled tree order hidden in status: %q", status)
			}
			if !strings.HasPrefix(hints, "Enter open · / search · "+tc.sortHint) {
				t.Fatalf("toggled tree hints = %q", hints)
			}
			// Specific tree sort/selection notices stay ahead of the long path.
			for _, notice := range []struct{ message, lead string }{
				{treeSortFinishSelection, "Finish the visual selection before sorting"},
				{treeSelectionCleared, "Visual selection cleared"},
				{"Sort change not saved: tui.tree_sort changed outside Notes", "Sort change not saved:"},
			} {
				m.Message = notice.message
				status, _ = lines()
				if !strings.Contains(status, "sort: Newest") || !strings.Contains(status, notice.lead) {
					t.Fatalf("tree notice %q hidden in compact status: %q", notice.message, status)
				}
				if noticeAt, pathAt := strings.Index(status, notice.lead), strings.Index(status, "imports/"); noticeAt < 0 || (pathAt >= 0 && noticeAt > pathAt) {
					t.Fatalf("tree notice %q came after the path: %q", notice.message, status)
				}
			}
			// A visual tree range keeps its VISUAL pill and action hints.
			m.focus("tree")
			m.Selected = 0
			m.startTreeSelection()
			status, hints = lines()
			if !strings.HasPrefix(strings.TrimSpace(status), "[VISUAL]") || !strings.Contains(hints, "tags") {
				t.Fatalf("visual-selection state hidden at compact width: status=%q hints=%q", status, hints)
			}
		})
	}
}

func TestContextFooterFitsWholeHints(t *testing.T) {
	for _, width := range []int{80, 120, 200} {
		m := modelFixture(t, "vim")
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		m.Config.Color = "never"
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		for _, state := range []struct {
			focus, mode, flavor, pill, leading string
		}{
			{"editor", "NORMAL", "vim", "[NORMAL]", "i insert"},
			{"editor", "INSERT", "vim", "[INSERT]", "Esc normal"},
			{"editor", "REPLACE", "vim", "[REPLACE]", "Esc normal"},
			{"editor", "VISUAL", "vim", "[VISUAL]", "y yank"},
			{"editor", "ENTRY", "traditional", "[ENTRY]", "Ctrl+O save"},
			{"editor", "COMMAND", "traditional", "[COMMAND]", "i edit"},
			{"tree", "", "vim", "[TREE]", "Enter open"},
		} {
			m.focus(state.focus)
			m.Flavor, m.Editor.Flavor = state.flavor, state.flavor
			if state.mode != "" {
				m.Editor.Mode = state.mode
			}
			lines := strings.Split(m.View().Content, "\n")
			status, hints := lines[m.Height-3], strings.TrimSpace(lines[m.Height-2])
			if !strings.Contains(status, state.pill) || !strings.HasPrefix(hints, state.leading) {
				t.Fatalf("width %d %s/%s: status %q and hints %q", width, state.focus, state.mode, status, hints)
			}
			known := m.footerHints()
			for _, hint := range strings.Split(hints, " · ") {
				if !slices.ContainsFunc(known, func(candidate footerHint) bool {
					return hint == keyLabel(candidate.key)+" "+candidate.label
				}) {
					t.Fatalf("footer cut a hint at width %d: %q", width, hint)
				}
			}
		}
	}
}

func TestTreeSortToggleMessageIsNotDuplicatedWhileTreeIsFocused(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.Config.Color = "never"
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.focus("tree")
	m.Config.TUI.TreeSort = "modified"
	m.rebuildRows()
	m.Message = "Tree sort: " + treeSortLabel("modified")
	rows := strings.Split(ansi.Strip(m.View().Content), "\n")
	status := strings.TrimSpace(rows[m.Height-3])
	if !strings.HasPrefix(status, "[TREE] · sort: Newest · ") || strings.Contains(status, "Tree sort:") || strings.Count(status, "Newest") != 1 {
		t.Fatalf("tree footer duplicated its sort announcement: %q", status)
	}
	// Outside the tree the order is not already visible, so the message stays.
	m.focus("editor")
	rows = strings.Split(ansi.Strip(m.View().Content), "\n")
	status = strings.TrimSpace(rows[m.Height-3])
	if !strings.HasPrefix(status, "[NORMAL] · question.md") || !strings.Contains(status, "Tree sort: Newest") {
		t.Fatalf("editor footer changed ordinary message priority or hid the sort notice: %q", status)
	}
	// Unrelated warnings and ordinary messages keep the editor's existing
	// mode · path · sync · scan · progress · message priority.
	m.saveFailure(errors.New("save failed: disk unavailable"))
	m.closeOverlay()
	rows = strings.Split(ansi.Strip(m.View().Content), "\n")
	status = strings.TrimSpace(rows[m.Height-3])
	if !strings.HasPrefix(status, "[NORMAL] · question.md") || !strings.Contains(status, "save failed: disk unavailable") {
		t.Fatalf("editor footer changed unrelated status order: %q", status)
	}
}

func TestHelpOverlayFiltersThenClearsBeforeClosing(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "never"
	m.openHelp("")
	press(m, '/', "/", 0)
	for _, key := range "sync" {
		press(m, key, string(key), 0)
	}
	press(m, tea.KeyEnter, "", 0)
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "/sync") || !strings.Contains(view, "Save and sync") || strings.Count(view, "j/k scroll") != 1 {
		t.Fatalf("filtered help view did not show the sync action and one footer: %q", view)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "help" || m.help.Query != "" {
		t.Fatalf("Esc did not clear the filter: %q / %q", m.Overlay, m.help.Query)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" {
		t.Fatal("second Esc did not close help")
	}
}
