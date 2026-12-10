//go:build !plan9

package tui

import (
	"fmt"
	"reflect"
	"testing"
)

func TestFuzzyMatchReturnsDeterministicUnicodePositions(t *testing.T) {
	t.Parallel()

	match, ok := fuzzyMatch("nt", "Notes")
	if !ok {
		t.Fatal("fuzzyMatch did not find an ordered subsequence")
	}
	if got, want := match.Tier, 2; got != want {
		t.Fatalf("tier = %d, want %d", got, want)
	}
	if got, want := match.Positions, []int{0, 2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("positions = %v, want %v", got, want)
	}

	unicodeMatch, ok := fuzzyMatch("cr", "café Résumé")
	if !ok {
		t.Fatal("fuzzyMatch did not find the Unicode subsequence")
	}
	// The second position is the rune index of R, not its byte offset.
	if got, want := unicodeMatch.Positions, []int{0, 5}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Unicode positions = %v, want %v", got, want)
	}

	caseMatch, ok := fuzzyMatch("NOTES", "Notes")
	if !ok || caseMatch.Tier != 0 {
		t.Fatalf("case-insensitive exact match = %#v, ok=%v; want exact", caseMatch, ok)
	}
	prefixMatch, ok := fuzzyMatch("not", "Notes")
	if !ok || prefixMatch.Tier != 1 {
		t.Fatalf("prefix match = %#v, ok=%v; want prefix", prefixMatch, ok)
	}

	if _, ok := fuzzyMatch("xyz", "Notes"); ok {
		t.Fatal("fuzzyMatch accepted a nonmatching query")
	}
}

func TestFuzzyMatchRewardsWordStartsAndConsecutiveRuns(t *testing.T) {
	t.Parallel()

	wordStart, ok := fuzzyMatch("or", "open-release")
	if !ok {
		t.Fatal("word-start candidate did not match")
	}
	incidental, ok := fuzzyMatch("or", "ordinary")
	if !ok {
		t.Fatal("incidental candidate did not match")
	}
	if wordStart.Score <= incidental.Score {
		t.Fatalf("word-start score = %d, incidental score = %d; want word start higher", wordStart.Score, incidental.Score)
	}

	run, ok := fuzzyMatch("not", "Notes")
	if !ok {
		t.Fatal("consecutive candidate did not match")
	}
	gapped, ok := fuzzyMatch("not", "Narrow old title")
	if !ok {
		t.Fatal("gapped candidate did not match")
	}
	if run.Score <= gapped.Score {
		t.Fatalf("consecutive score = %d, gapped score = %d; want consecutive higher", run.Score, gapped.Score)
	}
}

func TestRankPaletteMatchesUsesTiersAndStableTieBreakers(t *testing.T) {
	t.Parallel()

	items := []paletteMatchItem{
		{Key: "fuzzy", Text: "my notes", Group: 0, Recent: 0, Order: 0},
		{Key: "prefix", Text: "Notes overview", Group: 0, Recent: 0, Order: 1},
		{Key: "exact", Text: "Notes", Group: 9, Recent: 9, Order: 9},
		{Key: "recent", Text: "Alpha", Group: 2, Recent: 1, Order: 3},
		{Key: "older", Text: "Alpha", Group: 2, Recent: 5, Order: 2},
		{Key: "group", Text: "Alpha", Group: 4, Recent: 1, Order: 0},
	}
	got := rankPaletteMatches("notes", items)
	if len(got) != 3 {
		t.Fatalf("got %d matches, want 3", len(got))
	}
	if got[0].Item.Key != "exact" || got[1].Item.Key != "prefix" || got[2].Item.Key != "fuzzy" {
		keys := make([]string, len(got))
		for i, result := range got {
			keys[i] = result.Item.Key
		}
		t.Fatalf("tier order = %v, want [exact prefix fuzzy]", keys)
	}

	tie := rankPaletteMatches("alpha", items)
	if got, want := []string{tie[0].Item.Key, tie[1].Item.Key, tie[2].Item.Key}, []string{"recent", "group", "older"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tie order = %v, want %v", got, want)
	}
}

func BenchmarkPaletteMatch4000(b *testing.B) {
	items := make([]paletteMatchItem, 4000)
	for i := range items {
		items[i] = paletteMatchItem{
			Key:    fmt.Sprintf("note-%04d", i),
			Text:   fmt.Sprintf("work/release-checklist-%04d", i),
			Group:  i % 4,
			Recent: i,
			Order:  i,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = rankPaletteMatches("rel checklist", items)
	}
}
