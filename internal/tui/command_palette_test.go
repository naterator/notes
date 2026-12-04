//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestCommandPaletteFiltersAndRunsSelection(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
	press(m, 'p', "", tea.ModCtrl)
	if m.Overlay != "command" {
		t.Fatalf("Ctrl+P opened %q, want command palette", m.Overlay)
	}
	press(m, tea.KeyUp, "", 0)
	last := matchingCommands("")[m.CommandSelection]
	initial := ansi.Strip(m.View().Content)
	for _, expected := range []string{"Command palette", "Find a command", "› " + last.label, "Esc Close"} {
		if !strings.Contains(initial, expected) {
			t.Fatalf("compact palette omitted %q", expected)
		}
	}

	for _, r := range "focus" {
		press(m, r, string(r), 0)
	}
	frame := ansi.Strip(m.View().Content)
	if !strings.Contains(frame, "› Focus all-notes search") || strings.Contains(frame, "Save note") {
		t.Fatalf("filter did not narrow or reset selection: %q", frame)
	}
	press(m, 'j', "", tea.ModCtrl)
	if !strings.Contains(ansi.Strip(m.View().Content), "› Focus tag tree") {
		t.Fatal("Ctrl+J did not select the next matching command")
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.Focus != "tree" {
		t.Fatalf("Enter did not run selected command: overlay=%q, focus=%q", m.Overlay, m.Focus)
	}
}

func TestVimCommandPaletteRunsExactAlias(t *testing.T) {
	for _, command := range []struct {
		alias, label string
		quit         bool
	}{{"w", "Save note", false}, {"q", "Quit safely", true}, {"wq", "Save and quit", true}} {
		t.Run(command.alias, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.focus("editor")
			press(m, 'i', "i", 0)
			press(m, 'X', "X", 0)
			press(m, tea.KeyEsc, "", 0)
			press(m, ':', ":", 0)
			for _, r := range command.alias {
				press(m, r, string(r), 0)
			}
			if !strings.Contains(ansi.Strip(m.View().Content), "› "+command.label) {
				t.Fatalf("exact alias %q was not selected", command.alias)
			}
			_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if command.quit {
				if cmd == nil {
					t.Fatal("quit command did not return a quit message")
				}
				if _, ok := cmd().(tea.QuitMsg); !ok {
					t.Fatal("quit command did not request an exit")
				}
			} else if cmd != nil {
				t.Fatal("save unexpectedly returned a command")
			}
			note, err := m.Store.Read(t.Context(), "question.md")
			if err != nil || !strings.HasPrefix(string(note.Content), "X") || m.Dirty || m.Overlay != "" {
				t.Fatalf("command failed to save: content=%q, overlay=%q, dirty=%t, err=%v", note.Content, m.Overlay, m.Dirty, err)
			}
		})
	}
}

func TestCommandPaletteCancelPreservesEntry(t *testing.T) {
	for _, flavor := range []string{"vim", "traditional"} {
		t.Run(flavor, func(t *testing.T) {
			m := modelFixture(t, flavor)
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.focus("editor")
			if flavor == "vim" {
				press(m, 'i', "i", 0)
			}
			mode := m.Editor.Mode
			press(m, ':', ":", 0)
			if m.Overlay != "" || !strings.HasPrefix(m.Editor.Value(), ":") {
				t.Fatal("colon in text entry opened the palette or lost the text")
			}
			press(m, 'p', "", tea.ModCtrl)
			if m.Overlay != "command" {
				t.Fatal("Ctrl+P did not open the palette from text entry")
			}
			m.Update(tea.PasteMsg{Content: "no-such-command"})
			if !strings.Contains(ansi.Strip(m.View().Content), "No matching commands") {
				t.Fatal("pasting a filter did not update the command list")
			}
			press(m, 'p', "", tea.ModCtrl)
			if m.Overlay != "" || m.Focus != "editor" || m.Editor.Mode != mode || !strings.HasPrefix(m.Editor.Value(), ":") {
				t.Fatalf("closing palette lost entry state: overlay=%q, focus=%q, mode=%q", m.Overlay, m.Focus, m.Editor.Mode)
			}
		})
	}
}
