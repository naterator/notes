//go:build !plan9

package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestPaneBrightnessFollowsFocus(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color, m.Config.Theme = "always", "arctic"
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	var logoColumn int
	for i, tc := range []struct {
		focus, search, sidebar string
	}{
		{"search", "48;2;52;60;76", "48;2;29;33;41"},
		{"tree", "48;2;26;30;38", "48;2;59;66;82"},
		{"editor", "48;2;26;30;38", "48;2;29;33;41"},
	} {
		m.focus(tc.focus)
		lines := strings.Split(m.View().Content, "\n")
		if !strings.Contains(lines[1], tc.search) {
			t.Fatalf("%s focus: unexpected search background in %q", tc.focus, lines[1])
		}
		body := lines[m.searchBarHeight()+2]
		if !strings.Contains(body, tc.sidebar) || !strings.Contains(body, "48;2;46;52;64") {
			t.Fatalf("%s focus: sidebar or editor background is wrong in %q", tc.focus, body)
		}
		gap := lines[m.Height-4]
		if !strings.Contains(gap, "48;2;46;52;64") || strings.Contains(gap, tc.sidebar) {
			t.Fatalf("%s focus: footer spacer should use only the canvas background: %q", tc.focus, gap)
		}
		col := strings.Index(ansi.Strip(lines[3]), "NOTES")
		if col < 0 || i > 0 && col != logoColumn {
			t.Fatalf("%s focus moved or hid the logo", tc.focus)
		}
		logoColumn = col
	}
}

func TestUnfocusedLightPanesFadeTowardCanvas(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Theme = "default-light"
	foreground := m.paneColor(m.palette().Text, .5, false)
	background := m.paneColor(m.fieldBackground(), .5, true)
	black, _, _, _ := foreground.RGBA()
	white, _, _, _ := background.RGBA()
	if black > 80*257 || white < 235*257 {
		t.Fatalf("light theme should keep dark ink and a light surface, got foreground %v and background %v", foreground, background)
	}
}

func TestPaneBrightnessRespectsTerminalAndNoColor(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Theme, m.Config.Color = "terminal-native", "always"
	m.focus("editor")
	if view := m.View().Content; !strings.Contains(view, ansi.Style{}.Faint().String()) {
		t.Fatal("unfocused panels did not use terminal-native dimming")
	}
	m.Config.Color = "never"
	if view := m.View().Content; strings.Contains(view, "\x1b[") {
		t.Fatal("no-color frame contains ANSI styling")
	}
}
