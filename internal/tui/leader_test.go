//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func pressLeaderKey(m *Model, key rune) {
	press(m, 'g', "", tea.ModCtrl)
	press(m, key, string(key), 0)
}

func TestSpaceLeaderDefersToPendingVimGrammar(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("abcd ef\r\nnext", 0)
	press(m, '3', "3", 0)
	press(m, ' ', " ", 0)
	if m.Leader || m.Editor.Pos != 3 {
		t.Fatalf("3 space: leader=%t cursor=%d", m.Leader, m.Editor.Pos)
	}
	m.Editor.Pos = 0
	press(m, 'd', "d", 0)
	press(m, ' ', " ", 0)
	if m.Leader || m.Editor.Value() != "bcd ef\r\nnext" {
		t.Fatalf("d space: leader=%t value=%q", m.Leader, m.Editor.Value())
	}
	press(m, 'v', "v", 0)
	press(m, ' ', " ", 0)
	if m.Leader || !m.Editor.inVisual() || m.Editor.Pos != 1 {
		t.Fatal("space did not extend the Visual selection")
	}
	press(m, tea.KeyEsc, "", 0)
	m.Config.TUI.Leader = "backslash"
	press(m, '\\', `\`, 0)
	if !m.Leader || m.leaderKey != `\` {
		t.Fatal("configured backslash did not start the leader")
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, ' ', " ", 0)
	if m.Leader || m.Editor.Pos != 2 {
		t.Fatal("Space did not regain its Vim motion")
	}
}

func TestLeaderFilePositionAndStalePopup(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	press(m, 'g', "", tea.ModCtrl)
	first := m.leaderGeneration
	view := ansi.Strip(m.View().Content)
	if strings.Contains(view, "Ctrl+G shortcuts") || !strings.Contains(view, `"question.md" line 1 of`) || !strings.Contains(view, "Esc cancel") {
		t.Fatal("pending leader is missing file information or opened its popup early")
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, 'g', "", tea.ModCtrl)
	m.Update(leaderPopupDue(first))
	if m.leaderPopup {
		t.Fatal("stale leader timer showed the popup")
	}
	m.Update(leaderPopupDue(m.leaderGeneration))
	if !strings.Contains(ansi.Strip(m.View().Content), "Ctrl+G shortcuts") {
		t.Fatal("current timer did not show the popup at 80x20")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 19})
	if strings.Contains(ansi.Strip(m.View().Content), "Ctrl+G shortcuts") {
		t.Fatal("leader popup appears below 20 rows")
	}
}

func TestWindowMotionAndCtrlWInSearchInput(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	for _, move := range []struct {
		key    rune
		target string
	}{{'l', "tree"}, {'h', "editor"}, {'k', "search"}} {
		press(m, 'w', "", tea.ModCtrl)
		press(m, move.key, string(move.key), 0)
		if m.Focus != move.target {
			t.Fatalf("Ctrl+W %c focused %q, want %q", move.key, m.Focus, move.target)
		}
	}
	m.Query.SetValue("one two")
	m.Query.CursorEnd()
	press(m, 'w', "", tea.ModCtrl)
	if m.Focus != "search" || m.windowPending || strings.TrimSpace(m.Query.Value()) != "one" {
		t.Fatal("Ctrl+W did not delete a word in the search field")
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, 'w', "", tea.ModCtrl)
	press(m, 'j', "", tea.ModCtrl)
	if m.Focus != "editor" {
		t.Fatalf("Ctrl+W Ctrl+J focused %q", m.Focus)
	}
}

func TestVimCtrlPAndCtrlQDoNotRunAppActions(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("one\ntwo", 4)
	press(m, 'p', "", tea.ModCtrl)
	if m.Overlay != "" || m.Editor.Pos != 0 {
		t.Fatal("Vim Ctrl+P did not move to the preceding line")
	}
	_, quit := m.Update(tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl})
	if quit != nil {
		t.Fatal("Vim Ctrl+Q attempted to quit")
	}
	if m.Editor.Mode != "VISUAL_BLOCK" {
		t.Fatalf("Vim Ctrl+Q did not enter Visual Block: %s", m.Editor.Mode)
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, 'i', "i", 0)
	press(m, 'q', "", tea.ModCtrl)
	press(m, 'c', "", tea.ModCtrl)
	if m.Editor.Mode != "INSERT" || !strings.HasPrefix(m.Editor.Value(), "\x03one") {
		t.Fatalf("Vim quoted control code was lost: %s %q", m.Editor.Mode, m.Editor.Value())
	}
}
