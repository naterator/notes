//go:build !plan9

package tui

import (
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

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
			{"search", "INPUT", "vim", "[SEARCH]", "Enter open"},
			{"search", "NAV", "vim", "[SEARCH]", "j/k results"},
			{"tree", "", "vim", "[TREE]", "Enter open"},
		} {
			m.focus(state.focus)
			m.Flavor, m.Editor.Flavor = state.flavor, state.flavor
			m.Editor.Mode, m.SearchMode = state.mode, state.mode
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
