//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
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

func TestCommandPaletteFillsHeightAndAlignsShortcutColumns(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	press(m, 'p', "", tea.ModCtrl)
	frame := ansi.Strip(m.View().Content)
	if strings.Contains(frame, "{Command palette}") {
		t.Fatal("command palette title still has focus braces")
	}
	if !strings.Contains(frame, "Command palette") {
		t.Fatal("command palette title is missing")
	}
	if got, want := lipgloss.Height(m.View().Content), 30; got != want {
		t.Fatalf("palette changed the terminal height: got %d, want %d", got, want)
	}
	if got, want := m.commandPaletteHeight(), 28; got != want {
		t.Fatalf("palette did not use available height: got %d, want %d", got, want)
	}
	lines := strings.Split(frame, "\n")
	findLine := func(text string) string {
		for _, line := range lines {
			if strings.Contains(line, text) {
				return line
			}
		}
		return ""
	}
	search, tree := findLine("Focus all-notes search"), findLine("Focus tag tree")
	if search == "" || tree == "" {
		t.Fatalf("palette omitted navigation rows: search=%q tree=%q", search, tree)
	}
	column := func(line, hint string) int {
		before, _, found := strings.Cut(line, hint)
		if !found {
			return -1
		}
		return lipgloss.Width(before)
	}
	searchKey, treeKey := column(search, "CTRL+G A"), column(tree, "CTRL+G B")
	searchCommand, treeCommand := column(search, ":search"), column(tree, ":tree")
	if searchKey < 0 || treeKey < 0 || searchKey != treeKey {
		t.Fatalf("keyboard shortcuts are not aligned: search=%d tree=%d", searchKey, treeKey)
	}
	if searchCommand < 0 || treeCommand < 0 || searchCommand != treeCommand {
		t.Fatalf("command shortcuts are not aligned: search=%d tree=%d", searchCommand, treeCommand)
	}
	const footer = "↑/↓ Move · Enter Run · Esc Close"
	if !strings.Contains(lines[27], footer) {
		t.Fatal("palette footer is not anchored near the bottom")
	}
	m.Update(tea.PasteMsg{Content: "search"})
	lines = strings.Split(ansi.Strip(m.View().Content), "\n")
	filteredSearch := findLine("Focus all-notes search")
	if column(filteredSearch, "CTRL+G A") != searchKey || column(filteredSearch, ":search") != searchCommand {
		t.Fatal("filtering moved the shortcut columns")
	}
	if !strings.Contains(lines[27], footer) {
		t.Fatal("filtering moved the palette footer")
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
