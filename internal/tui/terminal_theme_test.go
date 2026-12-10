//go:build !plan9

package tui

import (
	"image/color"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/theme"
)

func TestAutomaticDefaultThemeWaitsAndUpdates(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color, m.Config.Theme = "always", theme.Default
	m.enableTerminalThemeProbe()
	if v := m.View(); v.Content != "" || !v.AltScreen || v.Cursor != nil {
		t.Fatalf("startup exposed a fallback frame before the query: %+v", v)
	}
	m.Update(tea.BackgroundColorMsg{Color: color.White})
	if m.currentScheme().ID != theme.DefaultLightID || !strings.Contains(ansi.Strip(m.View().Content), "Search all notes") {
		t.Fatal("light reply did not release the first frame with the light palette")
	}
	m.Update(terminalThemeDeadline{})
	if m.currentScheme().ID != theme.DefaultLightID {
		t.Fatal("late deadline displaced the reported palette")
	}
	m.Update(uv.DarkColorSchemeEvent{})
	if m.currentScheme().ID != theme.DefaultDarkID {
		t.Fatal("live dark report did not re-resolve the palette")
	}
	m.enableTerminalThemeProbe()
	m.Update(terminalThemeDeadline{})
	if m.terminalTheme.pending || m.currentScheme().ID != theme.DefaultDarkID {
		t.Fatal("missing background reply did not choose the dark palette")
	}
	for _, id := range []string{theme.DefaultDarkID, theme.DefaultLightID, theme.ArcticID} {
		m.Config.Theme = id
		m.enableTerminalThemeProbe()
		m.Update(tea.BackgroundColorMsg{Color: color.White})
		if m.terminalTheme.pending || m.currentScheme().ID != id {
			t.Fatalf("explicit %s changed due to a reported background", id)
		}
	}
}
