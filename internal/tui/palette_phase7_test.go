//go:build !plan9

package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/pkg/notebook"
)

func TestPalettePrefixesKeepContentKindsSeparate(t *testing.T) {
	m := &Model{}
	items := []commandItem{
		{kind: paletteCommandItem, action: "sync", label: "Save and sync", aliases: []string{"sync"}},
		{kind: paletteNoteItem, noteID: "ideas.md", label: "Ideas"},
		{kind: paletteTagItem, tag: "work", label: "#work"},
		{kind: paletteHeadingItem, noteID: "ideas.md", line: 3, label: "## Plan", searchText: "Plan"},
	}
	for _, test := range []struct {
		name   string
		filter string
		kind   paletteItemKind
	}{
		{name: "commands", filter: "> sync", kind: paletteCommandItem},
		{name: "tags", filter: "# work", kind: paletteTagItem},
		{name: "headings", filter: "@ plan", kind: paletteHeadingItem},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := m.matchingCommands(items, test.filter)
			if len(got) != 1 || got[0].kind != test.kind {
				t.Fatalf("matchingCommands(%q) = %#v, want one kind %d", test.filter, got, test.kind)
			}
		})
	}
}

func TestPaletteHighlightsLabelsWhenSecondaryFieldsWin(t *testing.T) {
	for _, item := range []commandItem{
		{kind: paletteTagItem, label: "#release", tag: "release"},
		{kind: paletteHeadingItem, label: "## Release", searchText: "Release"},
	} {
		got, ok := matchPaletteItem(item, "release", false)
		if !ok {
			t.Fatalf("matchPaletteItem(%q) did not match", item.label)
		}
		if len(got.matchPositions) == 0 {
			t.Fatalf("matchPaletteItem(%q) lost label highlights: %#v", item.label, got)
		}
	}
}

func TestPaletteTabWithoutCompletionPreservesPrefixQuery(t *testing.T) {
	m := modelFixture(t, "vim")
	m.openCommandPalette(">something")
	before := m.CommandPrompt.Value()
	m.commandPaletteKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if got := m.CommandPrompt.Value(); got != before {
		t.Fatalf("Tab changed an incomplete palette query from %q to %q", before, got)
	}
}

func TestPaletteScoreMatcherHandlesLongAndNegativePaths(t *testing.T) {
	longCandidate := strings.Repeat("a", 140) + "z"
	query := foldedRunes("z")
	if _, _, ok := fuzzyMatchScoreRunes(query, longCandidate); !ok {
		t.Fatal("long candidate did not match")
	}
	if _, ok := fuzzyMatch("z", longCandidate); !ok {
		t.Fatal("interactive matcher rejected long candidate")
	}
	if got := rankPaletteMatches("z", []paletteMatchItem{{Key: "long", Text: longCandidate}}); len(got) != 1 {
		t.Fatalf("rankPaletteMatches long candidate = %d rows, want 1", len(got))
	}
}

func TestPalettePrefixParserUsesUnicodeRunes(t *testing.T) {
	prefix, query := palettePrefix("@ résumé")
	if prefix != '@' || query != "résumé" {
		t.Fatalf("palettePrefix = %q, %q", string(prefix), query)
	}
	prefix, query = palettePrefix("plain")
	if prefix != 0 || query != "plain" {
		t.Fatalf("plain palettePrefix = %q, %q", string(prefix), query)
	}
}

func TestPaletteCatalogUsesVimNormalTabForPaneFocus(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	var found bool
	for _, item := range m.paletteCommands() {
		if item.keys != "tab" {
			continue
		}
		if item.label == "Focus next pane" {
			found = true
		}
	}
	if !found {
		t.Fatal("Vim NORMAL palette omitted pane focus for Tab")
	}
	start := m.Editor.jumpPosition()
	destination := start
	destination.Offset++
	destination.Column++
	m.Editor.jumps.RecordJumpTransition(start, destination)
	if _, ok := m.Editor.jumps.PreviousJump(); !ok {
		t.Fatal("jump fixture did not expose an older location")
	}
	m.Editor.Pos = start.Offset
	m.openCommandPalette(">newer")
	press(m, tea.KeyEnter, "", 0)
	if m.Editor.Pos != destination.Offset || m.Focus != "editor" {
		t.Fatalf("palette Ctrl+I reached %s/%d, want editor/%d", m.Focus, m.Editor.Pos, destination.Offset)
	}
}

func TestPaletteUsesLiveEditorHeadingsOnlyWithAtPrefix(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.Text = []rune("# Unsaved outline\n\nBody")
	m.Editor.Pos = 0
	m.Editor.render()
	m.Active.Content = []byte("# Saved outline\n\nBody")
	m.openCommandPalette("@ unsaved")
	items := m.paletteCommands()
	for _, item := range m.matchingCommands(items, "") {
		if item.kind == paletteHeadingItem {
			t.Fatalf("heading leaked into an unprefixed palette: %#v", item)
		}
	}
	got := m.matchingCommands(items, m.CommandPrompt.Value())
	if len(got) != 1 || got[0].label != "# Unsaved outline" {
		t.Fatalf("live @ heading = %#v", got)
	}
}

func TestPaletteTabDoesNotEraseAliaslessPrefixedQuery(t *testing.T) {
	m := &Model{}
	m.openCommandPalette(">something")
	items := []commandItem{{kind: paletteCommandItem, label: "Something useful"}}
	got := m.paletteCompletion(ExParseResult{Kind: ExParsePlain}, m.matchingCommands(items, m.CommandPrompt.Value()))
	if got != "" {
		t.Fatalf("aliasless completion = %q, want empty", got)
	}
	before := m.CommandPrompt.Value()
	m.commandPaletteKey(tea.KeyPressMsg{Code: tea.KeyTab})
	if m.CommandPrompt.Value() != before {
		t.Fatalf("Tab changed aliasless query from %q to %q", before, m.CommandPrompt.Value())
	}
}

func TestPaletteNoMatchUsesVimE492Diagnostic(t *testing.T) {
	m := modelFixture(t, "vim")
	m.openCommandPalette("no-such-command")
	m.commandPaletteKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !strings.Contains(m.DialogMessage, "E492: Not an editor command") {
		t.Fatalf("no-match diagnostic = %q", m.DialogMessage)
	}
}

func TestPaletteRememberedPickBeatsFuzzyScoreWithinTier(t *testing.T) {
	m := &Model{paletteHistory: &paletteRecentsStore{
		state: paletteRecentsState{
			Version:   1,
			Picks:     map[string]string{"sync": "command:remembered"},
			PickOrder: []string{"sync"},
		},
		loaded: true,
	}}
	items := []commandItem{
		{kind: paletteCommandItem, action: "remembered", label: "long prefix sync"},
		{kind: paletteCommandItem, action: "other", label: "xsync now"},
	}
	got := m.matchingCommands(items, "sync")
	if len(got) != 2 || got[0].action != "remembered" {
		t.Fatalf("remembered ordering = %#v", got)
	}
}

func BenchmarkCommandPaletteKeyAndView4000(b *testing.B) {
	base := b.TempDir()
	c := config.Defaults(filepath.Join(base, "config.toml"))
	c.Repo = filepath.Join(base, "repo")
	c.StateDir = filepath.Join(base, "state")
	c.Git.AutoSync = false
	c.TUI.EditorMode = "vim"
	s := notebook.New(c.Repo, c.StateDir)
	if _, err := s.Create(context.Background(), notebook.NewOptions{Title: "Seed", Path: "seed.md"}); err != nil {
		b.Fatal(err)
	}
	m, err := NewModel(context.Background(), c, s, "")
	if err != nil {
		b.Fatal(err)
	}
	m.Width, m.Height = 120, 32
	m.Notes = make([]notebook.Note, 4000)
	for i := range m.Notes {
		m.Notes[i] = notebook.Note{
			ID:      fmt.Sprintf("work/note-%04d.md", i),
			Title:   fmt.Sprintf("Release checklist %04d", i),
			Content: []byte("# Release checklist\n\nBody\n"),
		}
	}
	m.openCommandPalette("")
	m.CommandPrompt.SetValue("release checklis")
	m.CommandPrompt.CursorEnd()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; b.Loop(); i++ {
		if i%2 == 0 {
			m.commandPaletteKey(tea.KeyPressMsg{Code: 't', Text: "t"})
		} else {
			m.commandPaletteKey(tea.KeyPressMsg{Code: tea.KeyBackspace})
		}
		_ = m.View()
	}
}
