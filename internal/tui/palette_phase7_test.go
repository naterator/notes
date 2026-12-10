//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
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
