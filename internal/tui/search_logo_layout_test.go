//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestSearchLogoPaddingAndQueryViewport(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	query := strings.Repeat("界", 80) + "-TAIL"
	m.Query.SetValue(query)
	m.Query.CursorEnd()
	for _, size := range [][2]int{{113, 44}, {120, 35}, {80, 16}, {96, 24}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		screen := strings.Split(ansi.Strip(m.View().Content), "\n")
		fieldWidth := m.layout().width
		right := 2 + fieldWidth // screen-level inset
		start := right - logoRightPadding - textLogoWidth
		height := m.searchBarHeight()
		// Screen row 0 is the frame margin. The badge has one blank card row
		// above and below it, matching the two-column right inset.
		for i, want := range strings.Split(ansi.Strip(m.textLogo(1)), "\n") {
			if got := ansi.Cut(screen[2+i], start, right); got != want+"  " {
				t.Fatalf("logo row %d at %v: got %q, want %q and two spaces", i, size, got, want)
			}
		}
		for _, y := range []int{1, height} {
			if strings.TrimSpace(ansi.Cut(screen[y], 0, right)) != "" {
				t.Fatalf("wanted blank card row %d at %v", y, size)
			}
		}
		if height != 5 || !strings.Contains(screen[2], "Search all notes") || strings.TrimSpace(ansi.Cut(screen[3], 0, start)) != "" {
			t.Fatalf("wanted the title, then a blank row above the query at %v", size)
		}
		if !strings.Contains(ansi.Cut(screen[4], 0, start), "-TAIL") ||
			lipgloss.Width(screen[4]) != m.Width || len(screen) != m.Height ||
			m.Query.Value() != query || m.Query.Position() != len([]rune(query)) {
			t.Fatalf("search viewport or cursor changed incorrectly at %v: %q", size, screen[4])
		}
	}
}
