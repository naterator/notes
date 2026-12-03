//go:build !plan9

package tui

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi/kitty"
)

func TestLogoNegotiation(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "kitty")
	t.Setenv("TERM", "xterm-kitty")
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	m.Update(tea.ColorProfileMsg{Profile: colorprofile.ANSI256})
	reply := uv.KittyGraphicsEvent{Options: kitty.Options{ID: logoID + 1}, Payload: []byte("OK")}
	if _, cmd := m.Update(reply); cmd != nil || m.nativeLogo() != "" {
		t.Fatal("generic graphics support must keep the text logo")
	}
	reply.Options.VirtualPlacement = true
	_, cmd := m.Update(reply)
	if cmd == nil {
		t.Fatal("virtual placement acknowledgement did not trigger upload")
	}
	raw := cmd().(tea.RawMsg).Msg.(string)
	cols := logoColumns(fallbackCellWidth, fallbackCellHeight)
	png := logoImage(cols*fallbackCellWidth, nativeLogoHeight*fallbackCellHeight, fallbackCellHeight)
	if !strings.Contains(raw, "a=T") || !strings.Contains(raw, "U=1") || !strings.Contains(raw, fmt.Sprintf("c=%d", cols)) ||
		!strings.Contains(raw, "r=4") || !strings.Contains(raw, base64.StdEncoding.EncodeToString(png)[:32]) {
		t.Fatal("upload did not include the generated PNG and a four-row virtual placement")
	}
	if _, duplicate := m.Update(reply); duplicate != nil || m.nativeLogo() != "" {
		t.Fatal("duplicate upload or early image")
	}
	reply.Options.ID = logoID
	m.Update(reply)
	if lines := strings.Split(m.nativeLogo(), "\n"); len(lines) != nativeLogoHeight || m.searchBarHeight() != nativeLogoHeight {
		t.Fatalf("native logo has %d rows in a %d-row card", len(lines), m.searchBarHeight())
	}
	for row, line := range strings.Split(m.nativeLogo(), "\n") {
		for col := range cols {
			if !strings.Contains(line, string([]rune{kitty.Placeholder, kitty.Diacritic(row), kitty.Diacritic(col), kitty.Diacritic(logoHigh)})) {
				t.Fatalf("missing image cell at %d,%d", row, col)
			}
		}
	}
	// A reported cell size redraws the image to fit its cells exactly, once.
	_, cmd = m.Update(uv.CellSizeEvent{Width: 14, Height: 34})
	if cmd == nil || !strings.Contains(cmd().(tea.RawMsg).Msg.(string), fmt.Sprintf("c=%d", logoColumns(14, 34))) {
		t.Fatal("cell size report did not redraw the logo")
	}
	if _, cmd = m.Update(uv.CellSizeEvent{Width: 14, Height: 34}); cmd != nil {
		t.Fatal("unchanged cell size redrew the logo")
	}
	if _, cmd = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40}); cmd == nil || cmd().(tea.RawMsg).Msg != requestCellSize {
		t.Fatal("resize did not ask for the cell size")
	}
	m.logoPhase = logoUploading
	reply.Payload = []byte("EINVAL: unsupported placement")
	m.Update(reply)
	if m.nativeLogo() != "" || m.logoPhase != logoUnavailable {
		t.Fatal("failed placement retained native image")
	}
}

func TestLegacyLogoTerminals(t *testing.T) {
	for name, want := range map[string]bool{"kitty(0.39.0)": true, "ghostty 1.3.0": true, "kitty(0.27.1)": false, "tmux 3.5": false, "kitty": false} {
		if supportsLegacyPlaceholders(name) != want {
			t.Errorf("unexpected placeholder support for %s", name)
		}
	}
}
