//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestEditorNamedAndBlackHoleRegisters(t *testing.T) {
	e := NewEditor("vim", "alpha\nbeta\ngamma\n")
	for _, r := range `"ayyjyyj"_dd"aP` {
		e.Handle(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if got := e.Value(); got != "alpha\nalpha\nbeta\n" {
		t.Fatalf("put from named register produced %q", got)
	}
	if e.Register != "beta\n" || e.registers.yank.text != "beta\n" || e.registers.named[0].text != "alpha\n" {
		t.Fatalf("black-hole delete changed registers: unnamed=%q yank=%q named=%q", e.Register, e.registers.yank.text, e.registers.named[0].text)
	}
}

func TestEditorRegisterZeroKeepsLastYankAcrossDeletes(t *testing.T) {
	e := NewEditor("vim", "one\ntwo\nthree\n")
	for _, r := range `yyjddG"0p` {
		e.Handle(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	if got := e.Value(); got != "one\nthree\none\n" || e.Register != "two\n" {
		t.Fatalf("put from register 0 = %q, unnamed %q", got, e.Register)
	}
}

func TestVimClipboardRegistersInSSH(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "test")
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("alpha\r\nbeta", 0)
	for _, reg := range []rune{'+', '*'} {
		for _, r := range []rune{'"', reg, 'y'} {
			press(m, r, string(r), 0)
		}
		_, copy := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
		if copy == nil || fmt.Sprint(copy()) != "alpha\n" {
			t.Fatalf("register %c did not send the line to OSC 52", reg)
		}
		press(m, '"', `"`, 0)
		press(m, reg, string(reg), 0)
		_, paste := m.Update(tea.KeyPressMsg{Code: 'p', Text: "p"})
		if paste == nil {
			t.Fatal("paste did not request clipboard contents")
		}
		m.Update(paste())
		if !strings.Contains(m.Message, "unavailable over SSH") || m.Editor.Value() != "alpha\r\nbeta" {
			t.Fatalf("SSH paste yielded %q and message %q", m.Editor.Value(), m.Message)
		}
	}
	m.Config.TUI.YankToClipboard = true
	press(m, 'y', "y", 0)
	_, copy := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	if copy == nil || fmt.Sprint(copy()) != "alpha\n" {
		t.Fatal("unnamed yank did not use the clipboard setting")
	}
}
