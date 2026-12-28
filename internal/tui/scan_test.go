//go:build !plan9

package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestScanWarningsRemainAccessibleAfterOpenRefreshAndSync(t *testing.T) {
	m := modelFixture(t, "vim")
	for _, name := range []string{"bad-one.md", "bad-two.md"} {
		if err := os.WriteFile(filepath.Join(m.Store.Repo, name), []byte{0xff}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	model, err := NewModel(context.Background(), m.Config, m.Store, "")
	if err != nil {
		t.Fatalf("NewModel error = %v", err)
	}
	if len(model.Notes) != 1 || len(model.ScanIssues) != 2 {
		t.Fatalf("scan result notes=%d issues=%d", len(model.Notes), len(model.ScanIssues))
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "2 skipped · :warnings") {
		t.Fatalf("scan summary is not rendered in the startup picker:\n%s", ansi.Strip(model.View().Content))
	}
	press(model, tea.KeyEsc, "", 0)
	if model.Overlay != "" {
		t.Fatalf("Esc did not dismiss the startup picker: %q", model.Overlay)
	}
	if err := model.open("question.md"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ansi.Strip(model.View().Content), "2 skipped · :warnings") {
		t.Fatal("opening a healthy note hid scan summary")
	}
	model.action("warnings")
	view := ansi.Strip(model.View().Content)
	if model.Overlay != "warnings" || !strings.Contains(view, "bad-one.md") || !strings.Contains(view, "invalid UTF-8") {
		t.Fatalf("warnings overlay missing details:\n%s", view)
	}
	model.closeOverlay()
	model.SyncRunning = true
	model.Update(syncMsg{})
	if len(model.ScanIssues) != 2 || !strings.Contains(ansi.Strip(model.View().Content), "2 skipped · :warnings") {
		t.Fatal("successful sync refresh hid scan warnings")
	}
	for _, name := range []string{"bad-one.md", "bad-two.md"} {
		if err := os.Remove(filepath.Join(m.Store.Repo, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := model.refresh(); err != nil {
		t.Fatal(err)
	}
	if len(model.ScanIssues) != 0 || strings.Contains(ansi.Strip(model.View().Content), "skipped") {
		t.Fatalf("scan warnings did not clear after repair: %q", model.Message)
	}
	model.action("warnings")
	if model.Overlay != "" || !strings.Contains(model.Message, "No scan warnings") {
		t.Fatalf("cleared warnings remained accessible as stale overlay: %q %q", model.Overlay, model.Message)
	}
}

func TestScanWarningsOverlayScrolls(t *testing.T) {
	m := modelFixture(t, "vim")
	for i := 0; i < 8; i++ {
		name := filepath.Join(m.Store.Repo, "bad-"+string(rune('a'+i))+".md")
		if err := os.WriteFile(name, []byte{0xff}, 0600); err != nil {
			t.Fatal(err)
		}
	}
	model, err := NewModel(context.Background(), m.Config, m.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	model.Height = 16
	model.action("warnings")
	first := ansi.Strip(model.View().Content)
	if !strings.Contains(first, "bad-a.md") || strings.Contains(first, "bad-h.md") {
		t.Fatalf("initial warning page is not bounded:\n%s", first)
	}
	model.handleOverlay(tea.KeyPressMsg{Code: 'G', Text: "G"})
	last := ansi.Strip(model.View().Content)
	if !strings.Contains(last, "bad-h.md") || strings.Contains(last, "bad-a.md") {
		t.Fatalf("last warning page did not scroll:\n%s", last)
	}
}
