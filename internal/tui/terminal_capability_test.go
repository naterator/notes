//go:build !plan9

package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
)

func TestAppleTerminalDoesNotReceiveKittyProbe(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	t.Setenv("TERM", "xterm-256color")
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	if _, cmd := m.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor}); cmd != nil {
		t.Fatal("Apple Terminal received a Kitty graphics command")
	}
	if m.logoPhase != logoUnavailable {
		t.Fatalf("Apple Terminal probe phase = %d, want unavailable", m.logoPhase)
	}
}

func TestUnknownXtermMayProbeKitty(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "")
	t.Setenv("TERM", "xterm-256color")
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	if _, cmd := m.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI256}); cmd == nil {
		t.Fatal("unknown xterm did not produce the feature probe")
	}
	if m.logoPhase != logoProbing {
		t.Fatalf("unknown xterm probe phase = %d, want probing", m.logoPhase)
	}
}
