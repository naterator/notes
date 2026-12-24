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
	pressLeaderKey(m, 'p')
	if m.Overlay != "command" {
		t.Fatalf("Palette leader opened %q, want command palette", m.Overlay)
	}
	if width := lipgloss.Width(m.commandPaletteView()); width > 70 {
		t.Fatalf("compact palette width = %d, want at most 70", width)
	}
	press(m, tea.KeyUp, "", 0)
	last := m.matchingCommands(m.paletteCommands(), "")[m.CommandSelection]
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
	pressLeaderKey(m, 'p')
	frame := ansi.Strip(m.View().Content)
	if strings.Contains(frame, "{Command palette}") {
		t.Fatal("command palette title still has focus braces")
	}
	if !strings.Contains(frame, "Command palette") {
		t.Fatal("command palette title is missing")
	}
	if width := lipgloss.Width(m.commandPaletteView()); width > 70 {
		t.Fatalf("palette width = %d, want at most 70", width)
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
	searchKey, treeKey := column(search, "Ctrl+G a"), column(tree, "Ctrl+G b")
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
	if column(filteredSearch, "Ctrl+G a") != searchKey || column(filteredSearch, ":search") != searchCommand {
		t.Fatal("filtering moved the shortcut columns")
	}
	if !strings.Contains(lines[27], footer) {
		t.Fatal("filtering moved the palette footer")
	}
}

func TestCommandPaletteSizesColumnsToContent(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Update(tea.WindowSizeMsg{Width: 98, Height: 30})
	pressLeaderKey(m, 'p')
	frame := ansi.Strip(m.View().Content)
	if width := lipgloss.Width(m.commandPaletteView()); width > 70 {
		t.Fatalf("content-sized palette width = %d, want at most 70", width)
	}
	findLine := func(text string) string {
		for _, line := range strings.Split(frame, "\n") {
			if strings.Contains(line, text) {
				return line
			}
		}
		return ""
	}
	search := findLine("Focus all-notes search")
	if search == "" {
		t.Fatal("palette omitted the search command")
	}
	key := strings.Index(search, "Ctrl+G a")
	descriptionEnd := strings.Index(search, "Focus all-notes search") + len("Focus all-notes search")
	if key < 0 || key-descriptionEnd > 14 {
		t.Fatalf("shortcut column left an excessive gap: %q", search)
	}
	m2 := modelFixture(t, "vim")
	m2.Update(tea.WindowSizeMsg{Width: 98, Height: 30})
	if err := m2.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m2.focus("editor")
	pressLeaderKey(m2, 'p')
	for _, r := range "save" {
		press(m2, r, string(r), 0)
	}
	save := ""
	for _, line := range strings.Split(ansi.Strip(m2.View().Content), "\n") {
		if strings.Contains(line, "Save note") {
			save = line
			break
		}
	}
	if !strings.Contains(save, ":w / :write") {
		t.Fatalf("save aliases were clipped from the row: %q", save)
	}
}

func TestVimCommandPaletteRunsExactAlias(t *testing.T) {
	for _, command := range []struct {
		alias, label string
		quit         bool
	}{{"w", "Save note", false}, {"wa", "Save note", false}, {"wq", "Save and quit", true}, {"x", "Save and quit", true}} {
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
			cmd = finishNoteWrites(m, cmd)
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
				t.Fatalf("command failed to save: content=%q, overlay=%q, dialog=%q, dirty=%t, err=%v", note.Content, m.Overlay, m.DialogMessage, m.Dirty, err)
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
			if flavor == "traditional" {
				press(m, 'p', "", tea.ModCtrl)
			} else {
				pressLeaderKey(m, 'p')
			}
			if m.Overlay != "command" {
				t.Fatal("Palette shortcut did not open the palette from text entry")
			}
			m.Update(tea.PasteMsg{Content: "no-such-command"})
			if !strings.Contains(ansi.Strip(m.View().Content), "No matching commands") {
				t.Fatal("pasting a filter did not update the command list")
			}
			press(m, tea.KeyEsc, "", 0)
			if m.Overlay != "" || m.Focus != "editor" || m.Editor.Mode != mode || !strings.HasPrefix(m.Editor.Value(), ":") {
				t.Fatalf("closing palette lost entry state: overlay=%q, focus=%q, mode=%q", m.Overlay, m.Focus, m.Editor.Mode)
			}
		})
	}
}

func TestExPaletteDisambiguatesVimGrammarAndFreeformQueries(t *testing.T) {
	m := dirtySaveModel(t, "unsaved text")
	m.focus("editor")
	press(m, ':', ":", 0)
	if got := m.CommandPrompt.Value(); got != ":" {
		t.Fatalf("colon opened prompt %q, want :", got)
	}
	press(m, 'q', "q", 0)
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "command" || m.DialogMessage != unsavedExMessage || m.Editor.Value() != "unsaved text" {
		t.Fatalf("dirty :q returned overlay=%q message=%q text=%q", m.Overlay, m.DialogMessage, m.Editor.Value())
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, ':', ":", 0)
	m.updateCommandFilter(tea.PasteMsg{Content: "r"})
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "command" || !strings.Contains(m.DialogMessage, "doesn't support :r") || m.Editor.Value() != "unsaved text" {
		t.Fatalf(":r fell through to an app command: overlay=%q message=%q", m.Overlay, m.DialogMessage)
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, ':', ":", 0)
	m.updateCommandFilter(tea.PasteMsg{Content: "scan warnings"})
	if items := m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value()); len(items) != 1 || items[0].action != "warnings" {
		t.Fatalf("colon-prefixed words lost fuzzy results: %+v", items)
	}
	if !strings.Contains(m.View().Content, "Enter: Show scan warnings") {
		t.Fatal("the selected fuzzy command does not describe what Enter will run")
	}
	press(m, tea.KeyEsc, "", 0)
	m.openCommandPalette("")
	m.updateCommandFilter(tea.PasteMsg{Content: "wa"})
	if items := m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value()); len(items) == 0 || items[0].action != "warnings" {
		t.Fatalf("bare wa was treated as wall: %+v", items)
	}
}

func choosePaletteShortcut(t *testing.T, m *Model, keys string) tea.Cmd {
	t.Helper()
	press(m, 'g', "", tea.ModCtrl)
	press(m, 'p', "p", 0)
	if m.Overlay != "command" {
		t.Fatalf("palette did not open in this context: %q", m.Overlay)
	}
	items := m.matchingCommands(m.paletteCommands(), "")
	for i, item := range items {
		if item.keys == keys {
			for j := 0; j < i; j++ {
				press(m, tea.KeyDown, "", 0)
			}
			_, cmd := m.Update(pressForKeyName("enter"))
			return cmd
		}
	}
	t.Fatalf("shortcut %q is missing in %s (%s)", keys, m.Focus, m.paletteOrigin())
	return nil
}

func TestCommandPaletteRunsContextualActions(t *testing.T) {
	t.Run("search", func(t *testing.T) {
		m := modelFixture(t, "vim")
		m.Query.SetValue("first second")
		m.Query.CursorEnd()
		choosePaletteShortcut(t, m, "ctrl+w")
		if m.Overlay != "" || m.SearchMode != "INPUT" || strings.TrimSpace(m.Query.Value()) != "first" {
			t.Fatalf("palette did not edit the search field: %q, %q", m.Overlay, m.Query.Value())
		}
	})
	t.Run("tree", func(t *testing.T) {
		m := modelFixture(t, "vim")
		m.focus("tree")
		// The model restores All notes expanded by default. Exercise the
		// palette's expand action from its collapsed state so the label and
		// expected result describe the same transition.
		m.Expanded[allGroupKey] = false
		m.rebuildRows()
		if !m.highlightTreeRoot(allGroupKey) {
			t.Fatal("All notes is missing")
		}
		choosePaletteShortcut(t, m, "enter")
		if m.Overlay != "" || !m.Expanded[allGroupKey] || m.Focus != "tree" {
			t.Fatalf("palette did not expand All notes: %q, %v", m.Overlay, m.Expanded)
		}
	})
	t.Run("editor", func(t *testing.T) {
		m := modelFixture(t, "vim")
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		m.focus("editor")
		before := m.Editor.Value()
		pressLeaderKey(m, 'p')
		catalog := m.paletteCommands()
		for query, keys := range map[string]string{"dd": "d d", "dw": "d w", "y$": "y $", "W": "W"} {
			if items := m.matchingCommands(catalog, query); len(items) == 0 || items[0].keys != keys {
				t.Fatalf("%q did not match the exact Vim keys %q", query, keys)
			}
		}
		m.Update(tea.PasteMsg{Content: "dd"})
		if items := m.matchingCommands(m.paletteCommands(), "dd"); len(items) == 0 || items[0].keys != "d d" {
			t.Fatal("the Vim delete-line keys are not directly searchable")
		}
		press(m, tea.KeyEnter, "", 0)
		if m.Editor.Value() == before || !m.Dirty || m.Overlay != "" {
			t.Fatal("palette delete did not change the active editor")
		}
		press(m, 'd', "d", 0)
		pending := m.Editor.Prefix
		if pending == "" {
			t.Fatal("delete operator not pending")
		}
		pressLeaderKey(m, 'p')
		press(m, tea.KeyEsc, "", 0)
		if m.Editor.Prefix != pending {
			t.Fatal("closing the palette lost the pending Vim operator")
		}
	})
	t.Run("visual selection", func(t *testing.T) {
		m := modelFixture(t, "vim")
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		m.focus("editor")
		m.Editor.Pos = strings.Index(m.Editor.Value(), "Question")
		press(m, 'v', "v", 0)
		press(m, 'l', "l", 0)
		choosePaletteShortcut(t, m, "U")
		if m.Overlay != "" || !strings.Contains(m.Editor.Value(), "QUestion") {
			t.Fatalf("palette did not edit the Visual selection: %q", m.Editor.Value())
		}
	})
	t.Run("new note", func(t *testing.T) {
		m := modelFixture(t, "vim")
		m.openNew()
		m.Fields[0].SetValue("Draft title")
		choosePaletteShortcut(t, m, "tab")
		if m.Overlay != "new" || m.Field != 1 || m.Fields[0].Value() != "Draft title" {
			t.Fatal("new-note field navigation did not preserve the draft")
		}
	})
	t.Run("find prompt", func(t *testing.T) {
		m := modelFixture(t, "vim")
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		m.find(searchForward)
		m.noteSearchInput.field.SetValue("Question")
		choosePaletteShortcut(t, m, "enter")
		if m.NoteSearch != "Question" || m.Overlay != "" || m.Focus != "editor" {
			t.Fatal("running find from the palette lost the current search text")
		}
	})
	t.Run("settings", func(t *testing.T) {
		m := modelFixture(t, "vim")
		settingsCmd(t, m, m.openSettings(false))
		m.Settings.Selected = 1
		press(m, 'p', "", tea.ModCtrl)
		if m.Overlay != "settings" || m.Settings.Selected != 0 {
			t.Fatal("Settings lost its existing Ctrl+P navigation")
		}
		choosePaletteShortcut(t, m, "tab")
		if m.Overlay != "settings" || m.Settings.Focus != "list" {
			t.Fatal("palette did not switch Settings focus")
		}
	})
}
