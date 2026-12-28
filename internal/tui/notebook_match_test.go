//go:build !plan9

package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/naterator/notes/pkg/notebook"
)

// nbmDay returns noon UTC on a December 2026 day. All fixtures use synthetic
// content and explicit timestamps so no test reads personal notebooks or
// depends on the host time zone.
func nbmDay(day int) time.Time {
	return time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC)
}

// nbmProjectsFixture is the plan's five #projects notes in deliberately
// non-alphabetical, non-chronological path order.
func nbmProjectsFixture() []notebook.Note {
	return []notebook.Note{
		{
			ID: "work/desktop-release.md", Path: "/fixture/work/desktop-release.md",
			Title: "Release checklist for the desktop app", Category: "work",
			Tags: []string{"projects", "reference"}, ModifiedAt: nbmDay(28),
			Content: []byte("# Release checklist for the desktop app\n\nDesktop build notes for the team.\n"),
		},
		{
			ID: "planning/research.md", Path: "/fixture/planning/research.md",
			Title: "Research notes for the next planning session", Category: "planning",
			Tags: []string{"projects"}, ModifiedAt: nbmDay(23),
			Content: []byte("Research notes\n\nCompare planning approaches for the next session.\n"),
		},
		{
			ID: "design/api-review.md", Path: "/fixture/design/api-review.md",
			Title: "API design review and open questions", Category: "design",
			Tags: []string{"projects"}, ModifiedAt: nbmDay(19),
			Content: []byte("API design review\n\nOpen questions about pagination.\n"),
		},
		{
			ID: "work/migration.md", Path: "/fixture/work/migration.md",
			Title: "Database migration and rollback plan", Category: "work",
			Tags: []string{"projects"}, ModifiedAt: nbmDay(27),
			Content: []byte("# Database migration and rollback plan\n\nCheck the schema before the change.\nTest the rollback procedure before the next release.\n"),
		},
		{
			ID: "build/setup.md", Path: "/fixture/build/setup.md",
			Title: "Setup guide for the new build server", Category: "build",
			Tags: []string{"projects"}, ModifiedAt: nbmDay(26),
			Content: []byte("Setup guide\n\nInstall the build tools.\n"),
		},
	}
}

func nbmScopeFixture() []notebook.Note {
	notes := nbmProjectsFixture()
	return append(notes,
		notebook.Note{
			ID: "nested/project.md", Path: "/fixture/nested/project.md",
			Title: "Nested project note", Tags: []string{"projects/archive"},
			ModifiedAt: nbmDay(22), Content: []byte("Nested project detail.\n"),
		},
		notebook.Note{
			ID: "nested/deep.md", Path: "/fixture/nested/deep.md",
			Title: "Deep archive note", Tags: []string{"projects/archive/2025"},
			ModifiedAt: nbmDay(17), Content: []byte("Deep archive detail.\n"),
		},
		notebook.Note{
			ID: "loose/untagged.md", Path: "/fixture/loose/untagged.md",
			Title: "Loose untagged note", ModifiedAt: nbmDay(21),
			Content: []byte("Untagged body text.\n"),
		},
		notebook.Note{
			ID: "literal/all.md", Path: "/fixture/literal/all.md",
			Title: "Literal all tag note", Tags: []string{"all"},
			ModifiedAt: nbmDay(20), Content: []byte("Tagged all literally.\n"),
		},
		notebook.Note{
			ID: "literal/untagged.md", Path: "/fixture/literal/untagged.md",
			Title: "Literal untagged tag note", Tags: []string{"untagged"},
			ModifiedAt: nbmDay(18), Content: []byte("Tagged untagged literally.\n"),
		},
		notebook.Note{
			ID: "other/projects2.md", Path: "/fixture/other/projects2.md",
			Title: "Adjacent tag note", Tags: []string{"projects2"},
			ModifiedAt: nbmDay(16), Content: []byte("Adjacent tag detail.\n"),
		},
	)
}

func nbmIDs(matches []notebookMatch) []string {
	ids := make([]string, len(matches))
	for i, match := range matches {
		ids[i] = match.Note.ID
	}
	return ids
}

func nbmRun(t *testing.T, notes []notebook.Note, scope, query, order string) ([]notebookMatch, int) {
	t.Helper()
	matches, total, err := matchNotebook(context.Background(), notes, scope, query, order)
	if err != nil {
		t.Fatalf("matchNotebook(scope=%q query=%q order=%q): %v", scope, query, order, err)
	}
	return matches, total
}

func nbmSortedIDs(matches []notebookMatch) []string {
	ids := nbmIDs(matches)
	slices.Sort(ids)
	return ids
}

func TestNotebookMatcherTermsParser(t *testing.T) {
	type wantTerm struct {
		text   string
		quoted bool
	}
	for _, tc := range []struct {
		name  string
		query string
		want  []wantTerm
	}{
		{name: "empty", query: "", want: nil},
		{name: "whitespace", query: " \t\n ", want: nil},
		{name: "empty quotes", query: `"" ""`, want: nil},
		{name: "words", query: "  Rollback   MIGRATION ", want: []wantTerm{{"rollback", false}, {"migration", false}}},
		{name: "quoted phrase", query: `"Rollback Procedure"`, want: []wantTerm{{"rollback procedure", true}}},
		{name: "quoted inner spacing", query: `"Rollback   Procedure"`, want: []wantTerm{{"rollback   procedure", true}}},
		{name: "mixed", query: `release "rollback procedure" work`, want: []wantTerm{{"release", false}, {"rollback procedure", true}, {"work", false}}},
		{name: "unclosed quote consumes rest", query: `release "rollback procedure`, want: []wantTerm{{"release", false}, {"rollback procedure", true}}},
		{name: "padded quote trims", query: `"  rollback  "`, want: []wantTerm{{"rollback", true}}},
		{name: "quote inside word", query: `roll"back plan"`, want: []wantTerm{{"rollback plan", true}}},
		{name: "unicode fold", query: `ÉCLAIR`, want: []wantTerm{{"éclair", false}}},
		{name: "unicode quoted", query: `"Éclair"`, want: []wantTerm{{"éclair", true}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := notebookTerms(tc.query)
			if len(got) != len(tc.want) {
				t.Fatalf("notebookTerms(%q) = %#v, want %d terms", tc.query, got, len(tc.want))
			}
			for i, want := range tc.want {
				if got[i].text != want.text || got[i].quoted != want.quoted || string(got[i].folded) != want.text {
					t.Fatalf("term %d = %+v, want text %q quoted %t", i, got[i], want.text, want.quoted)
				}
			}
		})
	}
}

func TestNotebookMatcherScopeAndTotals(t *testing.T) {
	notes := nbmScopeFixture()
	projects := []string{
		"build/setup.md", "design/api-review.md", "nested/deep.md",
		"nested/project.md", "planning/research.md",
		"work/desktop-release.md", "work/migration.md",
	}
	for _, tc := range []struct {
		name      string
		scope     string
		wantTotal int
		wantIDs   []string // nil means every unique note in scope
	}{
		{name: "empty scope is global", scope: "", wantTotal: 11},
		{name: "all group key is global", scope: allGroupKey, wantTotal: 11},
		{name: "plain all is global", scope: "all", wantTotal: 11},
		{name: "projects includes descendants", scope: actualTagKey("projects"), wantTotal: 7, wantIDs: projects},
		{name: "archive tag includes deeper descendants", scope: actualTagKey("projects/archive"), wantTotal: 2, wantIDs: []string{"nested/deep.md", "nested/project.md"}},
		{name: "leaf tag excludes ancestors", scope: actualTagKey("projects/archive/2025"), wantTotal: 1, wantIDs: []string{"nested/deep.md"}},
		{name: "untagged group", scope: untaggedGroupKey, wantTotal: 1, wantIDs: []string{"loose/untagged.md"}},
		{name: "plain untagged group", scope: "untagged", wantTotal: 1, wantIDs: []string{"loose/untagged.md"}},
		{name: "literal all tag is not global", scope: actualTagKey("all"), wantTotal: 1, wantIDs: []string{"literal/all.md"}},
		{name: "literal untagged tag is not untagged group", scope: actualTagKey("untagged"), wantTotal: 1, wantIDs: []string{"literal/untagged.md"}},
		{name: "reference tag", scope: actualTagKey("reference"), wantTotal: 1, wantIDs: []string{"work/desktop-release.md"}},
		{name: "missing tag", scope: actualTagKey("missing"), wantTotal: 0, wantIDs: []string{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matches, total := nbmRun(t, notes, tc.scope, "", notebookOrderBest)
			if total != tc.wantTotal {
				t.Fatalf("total = %d, want %d", total, tc.wantTotal)
			}
			if len(matches) != total {
				t.Fatalf("empty query returned %d matches, want total %d", len(matches), total)
			}
			var want []string
			if tc.wantIDs == nil {
				for _, note := range notes {
					if noteInTagKey(note, notebookScopeKey(tc.scope)) {
						want = append(want, note.ID)
					}
				}
				slices.Sort(want)
			} else {
				want = slices.Clone(tc.wantIDs)
				slices.Sort(want)
			}
			if got := nbmSortedIDs(matches); !slices.Equal(got, want) {
				t.Fatalf("IDs = %v, want %v", got, want)
			}
		})
	}

	t.Run("total counts unfiltered scope while matches follow query", func(t *testing.T) {
		matches, total := nbmRun(t, notes, actualTagKey("projects"), "checklist", notebookOrderBest)
		if total != 7 {
			t.Fatalf("total = %d, want unfiltered unique projects count 7", total)
		}
		if got, want := nbmIDs(matches), []string{"work/desktop-release.md"}; !slices.Equal(got, want) {
			t.Fatalf("IDs = %v, want %v", got, want)
		}
		matches, total = nbmRun(t, notes, actualTagKey("reference"), "migration", notebookOrderBest)
		if total != 1 || len(matches) != 0 {
			t.Fatalf("reference/migration: total=%d matches=%v, want total 1 and no matches", total, nbmIDs(matches))
		}
	})

	t.Run("duplicate IDs count and match once", func(t *testing.T) {
		duplicate := append(slices.Clone(notes), notes[0], notes[3], notes[5], notes[6])
		matches, total := nbmRun(t, duplicate, "", "", notebookOrderBest)
		if total != len(notes) || len(matches) != len(notes) {
			t.Fatalf("global: total=%d matches=%d, want %d", total, len(matches), len(notes))
		}
		unique, _ := nbmRun(t, notes, "", "", notebookOrderBest)
		if got, want := nbmSortedIDs(matches), nbmSortedIDs(unique); !slices.Equal(got, want) {
			t.Fatalf("global dedup IDs = %v, want %v", got, want)
		}
		matches, total = nbmRun(t, duplicate, actualTagKey("projects"), "rollback", notebookOrderBest)
		if total != 7 {
			t.Fatalf("projects total = %d, want 7", total)
		}
		if got, want := nbmIDs(matches), []string{"work/migration.md"}; !slices.Equal(got, want) {
			t.Fatalf("projects rollback IDs = %v, want %v", got, want)
		}
	})

	t.Run("first occurrence wins for duplicate ID", func(t *testing.T) {
		firstWins := []notebook.Note{
			{ID: "dup.md", Title: "First needle", Content: []byte("first"), ModifiedAt: nbmDay(2)},
			{ID: "dup.md", Title: "Second needle", Content: []byte("second"), ModifiedAt: nbmDay(1)},
		}
		matches, total := nbmRun(t, firstWins, "", "needle", notebookOrderBest)
		if total != 1 || len(matches) != 1 || matches[0].Note.Title != "First needle" {
			t.Fatalf("duplicate resolution: total=%d matches=%+v", total, matches)
		}
	})

	t.Run("empty ID fixtures remain distinct", func(t *testing.T) {
		anonymous := []notebook.Note{
			{Title: "Needle one", ModifiedAt: nbmDay(2)},
			{Title: "Needle two", ModifiedAt: nbmDay(1)},
		}
		matches, total := nbmRun(t, anonymous, "", "needle", notebookOrderBest)
		if total != 2 || len(matches) != 2 {
			t.Fatalf("anonymous: total=%d matches=%d, want 2", total, len(matches))
		}
	})
}

func TestNotebookMatcherFieldsAndQuotes(t *testing.T) {
	notes := nbmProjectsFixture()
	for _, tc := range []struct {
		name        string
		query       string
		wantIDs     []string
		wantRank    int      // only checked when wantIDs has one entry
		wantSnippet []string // substrings expected in the first match's snippet
	}{
		{name: "title word", query: "rollback", wantIDs: []string{"work/migration.md"}, wantRank: notebookRankMetadata, wantSnippet: []string{"Test the rollback procedure before the next release."}},
		{name: "title word uppercase", query: "ROLLBACK", wantIDs: []string{"work/migration.md"}, wantRank: notebookRankMetadata, wantSnippet: []string{"Test the rollback procedure before the next release."}},
		{name: "path without extension", query: "work/migration", wantIDs: []string{"work/migration.md"}, wantRank: notebookRankExact, wantSnippet: []string{"work/migration.md"}},
		{name: "whole path", query: "work/migration.md", wantIDs: []string{"work/migration.md"}, wantRank: notebookRankExact, wantSnippet: []string{"work/migration.md"}},
		{name: "quoted body phrase", query: `"rollback procedure"`, wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"Test the rollback procedure before the next release."}},
		{name: "reversed quoted phrase does not match", query: `"procedure rollback"`, wantIDs: []string{}},
		{name: "unclosed quote phrase stays usable", query: `"rollback procedure`, wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"Test the rollback procedure before the next release."}},
		{name: "unclosed quote phrase mixes with earlier word", query: `release "rollback proc`, wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"before the next release."}},
		{name: "quoted internal spacing is literal", query: `"rollback  procedure"`, wantIDs: []string{}},
		{name: "body word", query: "procedure", wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"Test the rollback procedure before the next release."}},
		{name: "title plus body terms", query: "release migration", wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"before the next release."}},
		{name: "quoted phrase cannot combine fields", query: `"release migration"`, wantIDs: []string{}},
		{name: "quoted uppercase phrase in body", query: `"ROLLBACK PROCEDURE"`, wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"Test the rollback procedure before the next release."}},
		{name: "quoted phrase keeps punctuation literal", query: `"next release."`, wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"next release."}},
		{name: "quoted phrase punctuation must match literally", query: `"next release?"`, wantIDs: []string{}},
		{name: "unquoted path term plus quoted body phrase", query: `work "rollback procedure"`, wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"Test the rollback procedure before the next release."}},
		// Both terms need the body; the first in query order (release) anchors
		// the bounded excerpt, so the window starts 20 runes before it.
		{name: "unquoted body term plus quoted body phrase", query: `release "rollback procedure"`, wantIDs: []string{"work/migration.md"}, wantRank: notebookRankBody, wantSnippet: []string{"before the next release."}},
		{name: "terms across path and title", query: "work desktop", wantIDs: []string{"work/desktop-release.md"}, wantRank: notebookRankMetadata, wantSnippet: []string{"Desktop build notes for the team."}},
		{name: "quoted phrase cannot span title into path", query: `"plan work"`, wantIDs: []string{}},
		{name: "hyphenated phrase in path", query: `"desktop-release"`, wantIDs: []string{"work/desktop-release.md"}, wantRank: notebookRankMetadata, wantSnippet: []string{"work/desktop-release.md"}},
		{name: "quoted metadata across fields", query: `work "desktop app"`, wantIDs: []string{"work/desktop-release.md"}, wantRank: notebookRankMetadata},
		{name: "whole title", query: "release checklist for the desktop app", wantIDs: []string{"work/desktop-release.md"}, wantRank: notebookRankExact},
		{name: "quoted whole title", query: `"Release checklist for the desktop app"`, wantIDs: []string{"work/desktop-release.md"}, wantRank: notebookRankExact},
		{name: "title prefix from quoted phrase", query: `"Release checklist"`, wantIDs: []string{"work/desktop-release.md"}, wantRank: notebookRankTitlePrefix},
		{name: "reordered title words", query: "desktop release checklist", wantIDs: []string{"work/desktop-release.md"}, wantRank: notebookRankMetadata},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matches, total := nbmRun(t, notes, allGroupKey, tc.query, notebookOrderBest)
			if total != len(notes) {
				t.Fatalf("total = %d, want %d", total, len(notes))
			}
			if got := nbmIDs(matches); !slices.Equal(got, tc.wantIDs) {
				t.Fatalf("IDs = %v, want %v", got, tc.wantIDs)
			}
			if len(matches) == 0 {
				return
			}
			first := matches[0]
			if len(tc.wantIDs) == 1 {
				if first.Rank != tc.wantRank {
					t.Fatalf("rank = %d, want %d", first.Rank, tc.wantRank)
				}
			}
			for _, want := range tc.wantSnippet {
				if !strings.Contains(first.Snippet, want) {
					t.Fatalf("snippet %q does not contain %q", first.Snippet, want)
				}
			}
		})
	}

	t.Run("quoted metadata term combines with unquoted body term", func(t *testing.T) {
		mixed := []notebook.Note{
			{ID: "mixed/body.md", Title: "Desktop app guide", Content: []byte("Run the procedure first.\n"), ModifiedAt: nbmDay(2)},
			{ID: "mixed/other.md", Title: "Desktop app notes", Content: []byte("Nothing to run here.\n"), ModifiedAt: nbmDay(1)},
		}
		matches, total := nbmRun(t, mixed, "", `procedure "desktop app"`, notebookOrderBest)
		if total != 2 {
			t.Fatalf("total = %d, want 2", total)
		}
		if len(matches) != 1 || matches[0].Note.ID != "mixed/body.md" {
			t.Fatalf("matches = %+v, want only mixed/body.md", matches)
		}
		if matches[0].Rank != notebookRankBody || matches[0].Snippet != "Run the procedure first." {
			t.Fatalf("mixed match = %+v, want body rank and matching line", matches[0])
		}
		// The same quoted phrase alone prefers metadata and needs no body.
		matches, _ = nbmRun(t, mixed, "", `"desktop app"`, notebookOrderBest)
		if got, want := nbmIDs(matches), []string{"mixed/body.md", "mixed/other.md"}; !slices.Equal(got, want) {
			t.Fatalf("quoted metadata IDs = %v, want %v", got, want)
		}
		for _, match := range matches {
			if match.Rank != notebookRankTitlePrefix || match.Snippet != match.Note.ID {
				t.Fatalf("quoted metadata match = %+v, want prefix rank and path excerpt", match)
			}
		}
	})

	t.Run("quoted phrase stays inside one field and one line", func(t *testing.T) {
		split := []notebook.Note{
			{ID: "split/one.md", Title: "First", Content: []byte("alpha\nbeta\n"), ModifiedAt: nbmDay(2)},
			{ID: "split/two.md", Title: "Second", Content: []byte("alpha\nbeta is on this line\n"), ModifiedAt: nbmDay(1)},
		}
		matches, total := nbmRun(t, split, allGroupKey, `"alpha beta"`, notebookOrderBest)
		if total != 2 || len(matches) != 0 {
			t.Fatalf("quoted across newline matched: total=%d matches=%+v", total, matches)
		}
		matches, _ = nbmRun(t, split, allGroupKey, "beta alpha", notebookOrderBest)
		if got, want := nbmIDs(matches), []string{"split/one.md", "split/two.md"}; !slices.Equal(got, want) {
			t.Fatalf("unquoted across newline IDs = %v, want %v", got, want)
		}
		for _, match := range matches {
			if match.Rank != notebookRankBody {
				t.Fatalf("%s rank = %d, want body", match.Note.ID, match.Rank)
			}
		}
		if matches[0].Snippet != "beta" || matches[1].Snippet != "beta is on this line" {
			t.Fatalf("excerpts = %q / %q, want matching beta lines", matches[0].Snippet, matches[1].Snippet)
		}
	})
}

func TestNotebookMatcherRankTiersAndOrders(t *testing.T) {
	notes := []notebook.Note{
		{ID: "z/exact.md", Title: "Plan", ModifiedAt: nbmDay(8), Content: []byte("unrelated prose")},
		{ID: "a/title-prefix.md", Title: "Plan rollout", ModifiedAt: nbmDay(10), Content: []byte("unrelated prose")},
		{ID: "planpath.md", Title: "Unrelated notes", ModifiedAt: nbmDay(22), Content: []byte("unrelated prose")},
		{ID: "b/meta.md", Title: "Release plan", ModifiedAt: nbmDay(12), Content: []byte("unrelated prose")},
		{ID: "c/body.md", Title: "Other", ModifiedAt: nbmDay(14), Content: []byte("notes\nthe plan is here\n")},
		{ID: "d/fuzzy.md", Title: "Please listen again now", ModifiedAt: nbmDay(24), Content: []byte("unrelated prose")},
	}
	best, total := nbmRun(t, notes, "", "plan", notebookOrderBest)
	if total != len(notes) {
		t.Fatalf("total = %d, want %d", total, len(notes))
	}
	wantBest := []struct {
		id   string
		rank int
	}{
		{"z/exact.md", notebookRankExact},
		{"a/title-prefix.md", notebookRankTitlePrefix},
		{"planpath.md", notebookRankPathPrefix},
		{"b/meta.md", notebookRankMetadata},
		{"c/body.md", notebookRankBody},
		{"d/fuzzy.md", notebookRankFuzzy},
	}
	if len(best) != len(wantBest) {
		t.Fatalf("best matches = %+v, want %d", best, len(wantBest))
	}
	for i, want := range wantBest {
		if best[i].Note.ID != want.id || best[i].Rank != want.rank {
			t.Fatalf("best[%d] = (%s, rank %d), want (%s, rank %d)", i, best[i].Note.ID, best[i].Rank, want.id, want.rank)
		}
	}
	wantSnippets := []string{"z/exact.md", "a/title-prefix.md", "planpath.md", "b/meta.md", "the plan is here", "d/fuzzy.md"}
	for i, want := range wantSnippets {
		if best[i].Snippet != want {
			t.Fatalf("best[%d] snippet = %q, want %q", i, best[i].Snippet, want)
		}
	}

	modified, _ := nbmRun(t, notes, "", "plan", notebookOrderModified)
	if got, want := nbmIDs(modified), []string{"d/fuzzy.md", "planpath.md", "c/body.md", "b/meta.md", "a/title-prefix.md", "z/exact.md"}; !slices.Equal(got, want) {
		t.Fatalf("modified IDs = %v, want %v", got, want)
	}
	title, _ := nbmRun(t, notes, "", "plan", notebookOrderTitle)
	if got, want := nbmIDs(title), []string{"c/body.md", "z/exact.md", "a/title-prefix.md", "d/fuzzy.md", "b/meta.md", "planpath.md"}; !slices.Equal(got, want) {
		t.Fatalf("title IDs = %v, want %v", got, want)
	}

	wantSet := nbmSortedIDs(best)
	for _, tc := range []struct {
		order   string
		matches []notebookMatch
	}{
		{notebookOrderModified, modified},
		{notebookOrderTitle, title},
		{"", best},
	} {
		if got := nbmSortedIDs(tc.matches); !slices.Equal(got, wantSet) {
			t.Fatalf("order %q result set = %v, want %v", tc.order, got, wantSet)
		}
	}
	emptyOrder, _ := nbmRun(t, notes, "", "plan", "")
	if got := nbmIDs(emptyOrder); !slices.Equal(got, nbmIDs(best)) {
		t.Fatalf("empty order IDs = %v, want best %v", got, nbmIDs(best))
	}
}

func TestNotebookMatcherBestTieBreaksModifiedTitleAndID(t *testing.T) {
	notes := []notebook.Note{
		{ID: "b.md", Title: "Beta needle", ModifiedAt: nbmDay(20)},
		{ID: "a2.md", Title: "Alpha needle", ModifiedAt: nbmDay(20)},
		{ID: "c.md", Title: "Gamma needle", ModifiedAt: nbmDay(25)},
		{ID: "z.md", Title: "Zulu needle"}, // missing timestamp sorts last
		{ID: "a.md", Title: "Alpha needle", ModifiedAt: nbmDay(20)},
	}
	best, total := nbmRun(t, notes, "", "needle", notebookOrderBest)
	if total != 5 {
		t.Fatalf("total = %d, want 5", total)
	}
	for _, match := range best {
		if match.Rank != notebookRankMetadata {
			t.Fatalf("%s rank = %d, want metadata", match.Note.ID, match.Rank)
		}
	}
	want := []string{"c.md", "a.md", "a2.md", "b.md", "z.md"}
	if got := nbmIDs(best); !slices.Equal(got, want) {
		t.Fatalf("best IDs = %v, want %v (newest, folded title, ID, missing last)", got, want)
	}
	modified, _ := nbmRun(t, notes, "", "needle", notebookOrderModified)
	if got := nbmIDs(modified); !slices.Equal(got, want) {
		t.Fatalf("modified IDs = %v, want %v", got, want)
	}
	title, _ := nbmRun(t, notes, "", "needle", notebookOrderTitle)
	if got, wantTitle := nbmIDs(title), []string{"a.md", "a2.md", "b.md", "c.md", "z.md"}; !slices.Equal(got, wantTitle) {
		t.Fatalf("title IDs = %v, want %v", got, wantTitle)
	}
}

func TestNotebookMatcherTieBreaksWithinEachRank(t *testing.T) {
	// Two notes per tier with reversed timestamps: within a tier the newer
	// note wins even though ranks themselves dominate timestamps.
	notes := []notebook.Note{
		{ID: "exact-old.md", Title: "Orbit", ModifiedAt: nbmDay(2)},
		{ID: "exact-new.md", Title: "orbit", ModifiedAt: nbmDay(9)},
		{ID: "titleprefix-old.md", Title: "Orbit plan old", ModifiedAt: nbmDay(3)},
		{ID: "titleprefix-new.md", Title: "Orbit plan new", ModifiedAt: nbmDay(8)},
		{ID: "orbit-path-old.md", Title: "Unrelated old", ModifiedAt: nbmDay(1)},
		{ID: "orbit-path-new.md", Title: "Unrelated new", ModifiedAt: nbmDay(10)},
		{ID: "meta-old.md", Title: "Old orbit report", ModifiedAt: nbmDay(4)},
		{ID: "meta-new.md", Title: "New orbit report", ModifiedAt: nbmDay(7)},
		{ID: "body-old.md", Title: "Body old", ModifiedAt: nbmDay(5), Content: []byte("an orbit appears here")},
		{ID: "body-new.md", Title: "Body new", ModifiedAt: nbmDay(6), Content: []byte("another orbit appears here")},
	}
	best, _ := nbmRun(t, notes, "", "orbit", notebookOrderBest)
	want := []string{
		"exact-new.md", "exact-old.md",
		"titleprefix-new.md", "titleprefix-old.md",
		"orbit-path-new.md", "orbit-path-old.md",
		"meta-new.md", "meta-old.md",
		"body-new.md", "body-old.md",
	}
	if got := nbmIDs(best); !slices.Equal(got, want) {
		t.Fatalf("best IDs = %v, want %v", got, want)
	}
	wantRanks := []int{
		notebookRankExact, notebookRankExact,
		notebookRankTitlePrefix, notebookRankTitlePrefix,
		notebookRankPathPrefix, notebookRankPathPrefix,
		notebookRankMetadata, notebookRankMetadata,
		notebookRankBody, notebookRankBody,
	}
	for i, wantRank := range wantRanks {
		if best[i].Rank != wantRank {
			t.Fatalf("best[%d] %s rank = %d, want %d", i, best[i].Note.ID, best[i].Rank, wantRank)
		}
	}
}

func TestNotebookMatcherTitlePrefixOutranksPathPrefix(t *testing.T) {
	// The PTY regression: a newer file whose path starts with the query must
	// not outrank an older note whose actual title starts with it.
	notes := []notebook.Note{
		{ID: "topicpath.md", Title: "Unrelated notes", ModifiedAt: nbmDay(28), Content: []byte("Miscellaneous details.\n")},
		{ID: "guide.md", Title: "Topic guide", ModifiedAt: nbmDay(1), Content: []byte("A practical walkthrough.\n")},
		{ID: "notes/topic-notes.md", Title: "Topic notes", ModifiedAt: nbmDay(15), Content: []byte("Short notes.\n")},
		{ID: "using-topic.md", Title: "Using topic filters", ModifiedAt: nbmDay(29), Content: []byte("Filtering examples.\n")},
	}
	best, total := nbmRun(t, notes, "", "topic", notebookOrderBest)
	if total != len(notes) {
		t.Fatalf("total = %d, want %d", total, len(notes))
	}
	wantIDs := []string{"notes/topic-notes.md", "guide.md", "topicpath.md", "using-topic.md"}
	if got := nbmIDs(best); !slices.Equal(got, wantIDs) {
		t.Fatalf("best IDs = %v, want %v", got, wantIDs)
	}
	wantRanks := []int{
		notebookRankTitlePrefix, notebookRankTitlePrefix,
		notebookRankPathPrefix, notebookRankMetadata,
	}
	for i, want := range wantRanks {
		if best[i].Rank != want {
			t.Fatalf("best[%d] %s rank = %d, want %d", i, best[i].Note.ID, best[i].Rank, want)
		}
	}
	for _, match := range best {
		if match.Snippet != match.Note.ID {
			t.Fatalf("%s snippet = %q, want path fallback %q", match.Note.ID, match.Snippet, match.Note.ID)
		}
	}
	modified, _ := nbmRun(t, notes, "", "topic", notebookOrderModified)
	if got, want := nbmIDs(modified), []string{"using-topic.md", "topicpath.md", "notes/topic-notes.md", "guide.md"}; !slices.Equal(got, want) {
		t.Fatalf("modified IDs = %v, want %v", got, want)
	}
}

func TestNotebookMatcherFuzzyFallback(t *testing.T) {
	notes := []notebook.Note{
		{ID: "raw/token.md", Title: "Raw token", Tags: []string{"projects"}, ModifiedAt: nbmDay(10), Content: []byte("the rlchk value\n")},
		{ID: "work/desktop-release.md", Title: "Release checklist for the desktop app", Tags: []string{"projects"}, ModifiedAt: nbmDay(20), Content: []byte("Release notes without the token.\n")},
		{ID: "work/migration.md", Title: "Database migration and rollback plan", Tags: []string{"projects"}, ModifiedAt: nbmDay(15), Content: []byte("Nothing relevant here.\n")},
		{ID: "misc/prose.md", Title: "Unrelated", Tags: []string{"projects"}, ModifiedAt: nbmDay(12), Content: []byte("z a z b q\n")},
	}

	t.Run("body literal outranks fuzzy metadata", func(t *testing.T) {
		matches, total := nbmRun(t, notes, "", "rlchk", notebookOrderBest)
		if total != 4 {
			t.Fatalf("total = %d, want 4", total)
		}
		if got, want := nbmIDs(matches), []string{"raw/token.md", "work/desktop-release.md"}; !slices.Equal(got, want) {
			t.Fatalf("IDs = %v, want %v", got, want)
		}
		if matches[0].Rank != notebookRankBody || matches[0].Snippet != "the rlchk value" {
			t.Fatalf("literal body match = %+v", matches[0])
		}
		if matches[1].Rank != notebookRankFuzzy || matches[1].Snippet != "work/desktop-release.md" {
			t.Fatalf("fuzzy title match = %+v", matches[1])
		}
	})

	t.Run("unquoted terms may mix literal path and fuzzy title", func(t *testing.T) {
		matches, _ := nbmRun(t, notes, "", "work rlchk", notebookOrderBest)
		if got, want := nbmIDs(matches), []string{"work/desktop-release.md"}; !slices.Equal(got, want) {
			t.Fatalf("IDs = %v, want %v", got, want)
		}
		if matches[0].Rank != notebookRankFuzzy {
			t.Fatalf("rank = %d, want fuzzy", matches[0].Rank)
		}
	})

	t.Run("quoted terms never fuzzy match", func(t *testing.T) {
		matches, _ := nbmRun(t, notes, "", `"rlchk"`, notebookOrderBest)
		if got, want := nbmIDs(matches), []string{"raw/token.md"}; !slices.Equal(got, want) {
			t.Fatalf("quoted IDs = %v, want only the literal body match %v", got, want)
		}
		matches, _ = nbmRun(t, notes, "", `work "rlchk"`, notebookOrderBest)
		if len(matches) != 0 {
			t.Fatalf("mixed quoted fuzzy IDs = %v, want none", nbmIDs(matches))
		}
	})

	t.Run("fuzzy matches relative path", func(t *testing.T) {
		matches, _ := nbmRun(t, notes, actualTagKey("projects"), "wkmig", notebookOrderBest)
		if got, want := nbmIDs(matches), []string{"work/migration.md"}; !slices.Equal(got, want) {
			t.Fatalf("IDs = %v, want %v", got, want)
		}
		if matches[0].Rank != notebookRankFuzzy {
			t.Fatalf("rank = %d, want fuzzy", matches[0].Rank)
		}
	})

	t.Run("mixed quoted literal and unquoted fuzzy metadata", func(t *testing.T) {
		for _, query := range []string{`rlchk "desktop app"`, `"desktop app" wrk`, `rlchk "work/"`, `"desktop-release.md" rlchk`} {
			matches, _ := nbmRun(t, notes, "", query, notebookOrderBest)
			if got, want := nbmIDs(matches), []string{"work/desktop-release.md"}; !slices.Equal(got, want) {
				t.Fatalf("query %q IDs = %v, want %v", query, got, want)
			}
			if matches[0].Rank != notebookRankFuzzy || matches[0].Snippet != "work/desktop-release.md" {
				t.Fatalf("query %q match = %+v, want fuzzy rank and path excerpt", query, matches[0])
			}
		}
		// A quoted phrase stays literal: it cannot satisfy the unquoted
		// abbreviation through the fuzzy fallback.
		matches, total := nbmRun(t, notes, "", `rlchk "rlchk"`, notebookOrderBest)
		if got, want := nbmIDs(matches), []string{"raw/token.md"}; total != 4 || !slices.Equal(got, want) {
			t.Fatalf(`query "rlchk \"rlchk\"": total=%d IDs=%v, want only the literal body match %v`, total, got, want)
		}
		for _, query := range []string{`rlchk "desktop application"`, `zzbq "desktop app"`} {
			matches, total := nbmRun(t, notes, "", query, notebookOrderBest)
			if total != 4 || len(matches) != 0 {
				t.Fatalf("query %q: total=%d IDs=%v, want total 4 and no matches", query, total, nbmIDs(matches))
			}
		}
	})

	t.Run("prose is never fuzzy matched", func(t *testing.T) {
		matches, total := nbmRun(t, notes, "", "zzbq", notebookOrderBest)
		if total != 4 || len(matches) != 0 {
			t.Fatalf("prose fuzzy: total=%d IDs=%v, want total 4 and no matches", total, nbmIDs(matches))
		}
	})
}

func TestNotebookMatcherMetadataExcerpts(t *testing.T) {
	t.Run("title keyword finds the matching source line", func(t *testing.T) {
		notes := nbmProjectsFixture()
		matches, _ := nbmRun(t, notes, actualTagKey("projects"), "rollback", notebookOrderBest)
		if len(matches) != 1 || matches[0].Note.ID != "work/migration.md" {
			t.Fatalf("matches = %+v, want migration note", matches)
		}
		match := matches[0]
		want := "Test the rollback procedure before the next release."
		if match.Rank != notebookRankMetadata || match.Snippet != want {
			t.Fatalf("match = rank %d snippet %q, want metadata rank and %q", match.Rank, match.Snippet, want)
		}
	})

	t.Run("exact and prefix hits also use a matching line", func(t *testing.T) {
		notes := []notebook.Note{
			{ID: "work/migration.md", Title: "Migration", Content: []byte("# Migration\n\nRun migration now.\n"), ModifiedAt: nbmDay(4)},
			{ID: "ops/staging.md", Title: "Rollback plan for staging", Content: []byte("# Rollback plan for staging\n\nTake a backup first.\nThen run rollback now.\n"), ModifiedAt: nbmDay(3)},
			{ID: "rollback/steps.md", Title: "Ops notes", Content: []byte("Rollback steps here.\n"), ModifiedAt: nbmDay(2)},
		}
		for _, tc := range []struct {
			query    string
			wantID   string
			wantRank int
			want     string
		}{
			{"migration", "work/migration.md", notebookRankExact, "Run migration now."},
			{"rollback plan", "ops/staging.md", notebookRankTitlePrefix, "Then run rollback now."},
			{"rollback", "rollback/steps.md", notebookRankPathPrefix, "Rollback steps here."},
		} {
			matches, _ := nbmRun(t, notes, "", tc.query, notebookOrderBest)
			var found *notebookMatch
			for i := range matches {
				if matches[i].Note.ID == tc.wantID {
					found = &matches[i]
					break
				}
			}
			if found == nil {
				t.Fatalf("query %q: matches = %+v, want %s", tc.query, matches, tc.wantID)
			}
			if found.Rank != tc.wantRank || found.Snippet != tc.want {
				t.Fatalf("query %q: rank=%d snippet=%q, want rank %d and %q", tc.query, found.Rank, found.Snippet, tc.wantRank, tc.want)
			}
		}
	})

	t.Run("skips duplicate title headings and lines", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			title   string
			content string
			want    string
		}{
			{
				name: "closing hashes and different case", title: "Rollback Plan",
				content: "## rollback plan ##\n\nDo rollback now.\n", want: "Do rollback now.",
			},
			{
				name: "plain title line", title: "Rollback Plan",
				content: "rollback plan\nRepeated title without hashes.\nDo rollback.\n", want: "Do rollback.",
			},
			{
				name: "other heading is useful", title: "Rollback Plan",
				content: "# Rollback notes\nDetails.\n", want: "# Rollback notes",
			},
			{
				name: "heading without space is not a duplicate", title: "Rollback Plan",
				content: "#Rollback\n", want: "#Rollback",
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				note := notebook.Note{ID: "ops/rollback.md", Title: tc.title, Content: []byte(tc.content), ModifiedAt: nbmDay(2)}
				matches, _ := nbmRun(t, []notebook.Note{note}, "", "rollback", notebookOrderBest)
				if len(matches) != 1 {
					t.Fatalf("matches = %+v, want one metadata hit", matches)
				}
				if matches[0].Rank != notebookRankTitlePrefix || matches[0].Snippet != tc.want {
					t.Fatalf("match = rank %d snippet %q, want title prefix rank and %q", matches[0].Rank, matches[0].Snippet, tc.want)
				}
			})
		}
	})

	t.Run("skips front matter and leading Tags metadata", func(t *testing.T) {
		notes := []notebook.Note{
			{
				ID: "ops/front.md", Title: "Rollback plan", ModifiedAt: nbmDay(4),
				Content: []byte("---\ntitle: Rollback plan\ntags: [rollback]\n---\n# Rollback plan\n\nActual rollback step.\n"),
			},
			{
				ID: "ops/dots.md", Title: "Rollback plan", ModifiedAt: nbmDay(3),
				Content: []byte("---\ntitle: x\n...\nBody rollback line.\n"),
			},
			{
				ID: "ops/unclosed.md", Title: "Rollback plan", ModifiedAt: nbmDay(2),
				Content: []byte("---\ntags: [rollback]\n"),
			},
			{
				ID: "ops/bom.md", Title: "Rollback plan", ModifiedAt: nbmDay(1),
				Content: []byte("\xef\xbb\xbf---\ntags: rollback\n---\n# Rollback plan\n\nAfter BOM rollback.\n"),
			},
			{
				ID: "ops/tags.md", Title: "Rollback plan", ModifiedAt: nbmDay(5),
				Content: []byte("Tags: rollback, work\n\nBody mentions rollback here.\n"),
			},
		}
		matches, total := nbmRun(t, notes, "", "rollback", notebookOrderBest)
		if total != len(notes) || len(matches) != len(notes) {
			t.Fatalf("total=%d matches=%d, want %d metadata hits", total, len(matches), len(notes))
		}
		got := make(map[string]string, len(matches))
		for _, match := range matches {
			got[match.Note.ID] = match.Snippet
		}
		want := map[string]string{
			"ops/front.md":    "Actual rollback step.",
			"ops/dots.md":     "Body rollback line.",
			"ops/bom.md":      "After BOM rollback.",
			"ops/tags.md":     "Body mentions rollback here.",
			"ops/unclosed.md": "ops/unclosed.md",
		}
		for id, wantSnippet := range want {
			if got[id] != wantSnippet {
				t.Fatalf("%s snippet = %q, want %q", id, got[id], wantSnippet)
			}
		}
	})

	t.Run("bounded prefix falls back to relative path", func(t *testing.T) {
		late := strings.Repeat("filler line without the target word\n", 200) + "rollback at the end\n"
		lineCut := strings.Repeat("a", notebookExcerptPrefixLimit-6) + "\nrollback crosses boundary\n"
		early := "rollback starts here\n" + strings.Repeat("filler\n", 1000)
		notes := []notebook.Note{
			{ID: "ops/late.md", Title: "Rollback plan", Content: []byte(late), ModifiedAt: nbmDay(3)},
			{ID: "ops/cut.md", Title: "Rollback plan", Content: []byte(lineCut), ModifiedAt: nbmDay(2)},
			{ID: "ops/early.md", Title: "Rollback plan", Content: []byte(early), ModifiedAt: nbmDay(1)},
		}
		matches, _ := nbmRun(t, notes, "", "rollback", notebookOrderBest)
		got := make(map[string]string, len(matches))
		for _, match := range matches {
			got[match.Note.ID] = match.Snippet
		}
		want := map[string]string{
			"ops/late.md":  "ops/late.md",
			"ops/cut.md":   "ops/cut.md",
			"ops/early.md": "rollback starts here",
		}
		for id, wantSnippet := range want {
			if got[id] != wantSnippet {
				t.Fatalf("%s snippet = %q, want %q", id, got[id], wantSnippet)
			}
		}
	})

	t.Run("Unicode-safe bounded excerpt", func(t *testing.T) {
		note := notebook.Note{
			ID: "ops/unicode.md", Title: "Rollback plan", ModifiedAt: nbmDay(2),
			Content: []byte("Intro\n" + strings.Repeat("Ⱥ", 500) + " rollback now\nTail\n"),
		}
		matches, _ := nbmRun(t, []notebook.Note{note}, "", "rollback", notebookOrderBest)
		if len(matches) != 1 || matches[0].Rank != notebookRankTitlePrefix {
			t.Fatalf("matches = %+v, want title prefix hit", matches)
		}
		snippet := matches[0].Snippet
		if !strings.Contains(snippet, "rollback now") || !strings.HasPrefix(snippet, "…") {
			t.Fatalf("snippet = %q, want clipped matching line", snippet)
		}
		if !utf8.ValidString(snippet) || strings.ContainsAny(snippet, "\n\r") {
			t.Fatalf("snippet is not a valid single line: %q", snippet)
		}
		if runes := utf8.RuneCountInString(snippet); runes > 102 {
			t.Fatalf("snippet rune width = %d, want bounded <= 102", runes)
		}

		// A non-ASCII line before the match forces the Unicode fold fallback
		// for that line while later ASCII lines return to the scratch path.
		nonASCII := notebook.Note{
			ID: "ops/unicode-lines.md", Title: "Rollback plan", ModifiedAt: nbmDay(1),
			Content: []byte("Ⱥnrelated intro\nÀ rollback line\n"),
		}
		matches, _ = nbmRun(t, []notebook.Note{nonASCII}, "", "rollback", notebookOrderBest)
		if len(matches) != 1 || matches[0].Snippet != "À rollback line" {
			t.Fatalf("non-ASCII line matches = %+v, want source line with original casing", matches)
		}
	})

	t.Run("CRLF and quoted metadata terms", func(t *testing.T) {
		notes := []notebook.Note{
			{ID: "ops/crlf.md", Title: "Rollback plan", Content: []byte("# Rollback plan\r\n\r\nRun rollback now\r\n"), ModifiedAt: nbmDay(2)},
			{ID: "ops/quoted.md", Title: "Rollback procedure notes", Content: []byte("First line.\nRun the rollback procedure safely.\n"), ModifiedAt: nbmDay(1)},
		}
		matches, _ := nbmRun(t, notes, "", "rollback", notebookOrderBest)
		if len(matches) != 2 || matches[0].Snippet != "Run rollback now" {
			t.Fatalf("CRLF matches = %+v, want trimmed matching line", matches)
		}
		quoted, _ := nbmRun(t, notes, "", `"rollback procedure"`, notebookOrderBest)
		if len(quoted) != 1 || quoted[0].Note.ID != "ops/quoted.md" || quoted[0].Rank != notebookRankTitlePrefix ||
			quoted[0].Snippet != "Run the rollback procedure safely." {
			t.Fatalf("quoted metadata matches = %+v", quoted)
		}
	})

	t.Run("fuzzy hits keep the path fallback", func(t *testing.T) {
		note := notebook.Note{
			ID: "work/desktop-release.md", Title: "Release checklist for the desktop app",
			Content: []byte("Release notes without the abbreviation.\n"), ModifiedAt: nbmDay(2),
		}
		matches, _ := nbmRun(t, []notebook.Note{note}, "", "rlchk", notebookOrderBest)
		if len(matches) != 1 || matches[0].Rank != notebookRankFuzzy || matches[0].Snippet != "work/desktop-release.md" {
			t.Fatalf("fuzzy match = %+v, want fuzzy rank and path fallback", matches)
		}
	})
}

func TestNotebookMatcherSnippets(t *testing.T) {
	t.Run("body hit clips long Unicode line safely", func(t *testing.T) {
		note := notebook.Note{
			ID: "long/unicode.md", Title: "Long line",
			Content: []byte("Intro\n" + strings.Repeat("Ⱥ", 500) + " Pack lunch\nTail"),
		}
		matches, _ := nbmRun(t, []notebook.Note{note}, "", "lunch", notebookOrderBest)
		if len(matches) != 1 {
			t.Fatalf("matches = %d, want 1", len(matches))
		}
		got := matches[0]
		if got.Rank != notebookRankBody {
			t.Fatalf("rank = %d, want body", got.Rank)
		}
		if !strings.Contains(got.Snippet, "Pack lunch") || !strings.HasPrefix(got.Snippet, "…") {
			t.Fatalf("snippet = %q, want clipped line containing Pack lunch", got.Snippet)
		}
		if strings.ContainsAny(got.Snippet, "\n\r") || strings.Contains(got.Snippet, "Intro") || strings.Contains(got.Snippet, "Tail") {
			t.Fatalf("snippet escaped its source line: %q", got.Snippet)
		}
		if !utf8.ValidString(got.Snippet) {
			t.Fatalf("snippet is not valid UTF-8: %q", got.Snippet)
		}
		if runes := utf8.RuneCountInString(got.Snippet); runes > 102 {
			t.Fatalf("snippet rune width = %d, want bounded <= 102", runes)
		}
	})

	t.Run("metadata hits use relative path", func(t *testing.T) {
		notes := []notebook.Note{
			{ID: "work/migration.md", Title: "Database migration plan", Content: []byte("# Database migration plan\n\nBody text.\n")},
			{Path: "fallback/path.md", Title: "Fallback title"},
		}
		matches, _ := nbmRun(t, notes, "", "migration", notebookOrderBest)
		if len(matches) != 1 || matches[0].Snippet != "work/migration.md" {
			t.Fatalf("metadata snippet = %+v, want relative path", matches)
		}
		matches, _ = nbmRun(t, notes, "", "fallback", notebookOrderBest)
		if len(matches) != 1 || matches[0].Rank != notebookRankTitlePrefix || matches[0].Snippet != "fallback/path.md" {
			t.Fatalf("path fallback snippet = %+v, want slash path", matches)
		}
	})

	t.Run("empty query has no excerpt", func(t *testing.T) {
		notes := []notebook.Note{
			{ID: "a.md", Title: "Alpha", Content: []byte("some body text")},
			{ID: "b.md", Title: "Beta"},
		}
		for _, query := range []string{"", "   ", `""`} {
			matches, total := nbmRun(t, notes, "", query, notebookOrderBest)
			if total != 2 || len(matches) != 2 {
				t.Fatalf("query %q: total=%d matches=%d, want 2", query, total, len(matches))
			}
			for _, match := range matches {
				if match.Snippet != "" {
					t.Fatalf("query %q: stale/non-empty snippet %q for %s", query, match.Snippet, match.Note.ID)
				}
				if match.Rank != notebookRankExact {
					t.Fatalf("query %q: rank = %d, want top neutral rank", query, match.Rank)
				}
			}
		}
	})

	t.Run("note without body", func(t *testing.T) {
		notes := []notebook.Note{{ID: "empty/note.md", Title: "Empty note"}}
		matches, _ := nbmRun(t, notes, "", "empty", notebookOrderBest)
		if len(matches) != 1 || matches[0].Snippet != "empty/note.md" {
			t.Fatalf("metadata-only snippet = %+v, want path", matches)
		}
		matches, total := nbmRun(t, notes, "", "body", notebookOrderBest)
		if total != 1 || len(matches) != 0 {
			t.Fatalf("body query on empty note: total=%d IDs=%v, want none", total, nbmIDs(matches))
		}
	})

	t.Run("body excerpt is the matching source line", func(t *testing.T) {
		note := notebook.Note{ID: "lines/body.md", Title: "Lines", Content: []byte("first line\nsecond line has needle\nthird line")}
		matches, _ := nbmRun(t, []notebook.Note{note}, "", "needle", notebookOrderBest)
		if len(matches) != 1 || matches[0].Snippet != "second line has needle" {
			t.Fatalf("snippet = %+v, want matching line", matches)
		}
	})

	t.Run("first body term chooses the excerpt line", func(t *testing.T) {
		note := notebook.Note{ID: "lines/order.md", Title: "Order", Content: []byte("alpha line one\nbeta line two\n")}
		for _, tc := range []struct {
			query string
			want  string
		}{
			{"alpha beta", "alpha line one"},
			{"beta alpha", "beta line two"},
		} {
			matches, _ := nbmRun(t, []notebook.Note{note}, "", tc.query, notebookOrderBest)
			if len(matches) != 1 || matches[0].Snippet != tc.want {
				t.Fatalf("query %q snippet = %+v, want %q", tc.query, matches, tc.want)
			}
		}
	})

	t.Run("CRLF source line", func(t *testing.T) {
		note := notebook.Note{ID: "lines/crlf.md", Title: "CRLF", Content: []byte("first\r\nsecond needle here\r\nthird")}
		matches, _ := nbmRun(t, []notebook.Note{note}, "", "needle", notebookOrderBest)
		if len(matches) != 1 || matches[0].Snippet != "second needle here" {
			t.Fatalf("CRLF snippet = %+v, want trimmed matching line", matches)
		}
	})

	t.Run("Unicode case folding preserves source excerpt", func(t *testing.T) {
		notes := []notebook.Note{
			{ID: "dessert/eclair.md", Title: "Éclair notes", Content: []byte("unrelated")},
			{ID: "long/body.md", Title: "Unrelated", Content: []byte("Éclair line\n")},
			{ID: "unit/sign.md", Title: "\u212A"},
			{ID: "unit/body-sign.md", Title: "Unrelated symbol", Content: []byte("\u212A value\n")},
			{ID: "unit/istanbul.md", Title: "İstanbul notes"},
			{ID: "lines/tail.md", Title: "Tail", Content: []byte("Needle first\nÉclair later\n")},
		}
		matches, _ := nbmRun(t, notes, "", "éCLAIR", notebookOrderBest)
		byID := make(map[string]notebookMatch, len(matches))
		for _, match := range matches {
			byID[match.Note.ID] = match
		}
		prefix, ok := byID["dessert/eclair.md"]
		if !ok || prefix.Rank != notebookRankTitlePrefix || prefix.Snippet != "dessert/eclair.md" {
			t.Fatalf("eclair prefix match = %+v (present=%t)", prefix, ok)
		}
		body, ok := byID["long/body.md"]
		if !ok || body.Rank != notebookRankBody || body.Snippet != "Éclair line" {
			t.Fatalf("eclair body match = %+v (present=%t), want source casing", body, ok)
		}

		kelvin, _ := nbmRun(t, notes, "", "k", notebookOrderBest)
		ids := nbmIDs(kelvin)
		if !slices.Contains(ids, "unit/sign.md") || !slices.Contains(ids, "unit/body-sign.md") {
			t.Fatalf("kelvin sign IDs = %v, want folded title and body matches", ids)
		}
		for _, match := range kelvin {
			switch match.Note.ID {
			case "unit/sign.md":
				if match.Rank != notebookRankExact {
					t.Fatalf("kelvin title match = %+v, want exact rank", match)
				}
			case "unit/body-sign.md":
				if match.Rank != notebookRankBody || match.Snippet != "\u212A value" {
					t.Fatalf("kelvin body match = %+v, want body rank and source text", match)
				}
			}
		}

		istanbul, _ := nbmRun(t, notes, "", "istanbul", notebookOrderBest)
		if len(istanbul) == 0 || istanbul[0].Note.ID != "unit/istanbul.md" || istanbul[0].Rank != notebookRankTitlePrefix {
			t.Fatalf("istanbul match = %+v, want prefix match for İstanbul", istanbul)
		}

		tailMatches, _ := nbmRun(t, []notebook.Note{notes[5]}, "", "NEEDLE", notebookOrderBest)
		if len(tailMatches) != 1 || tailMatches[0].Snippet != "Needle first" {
			t.Fatalf("ASCII hit before non-ASCII tail = %+v, want Needle first", tailMatches)
		}
	})
}

func TestNotebookMatcherInvalidOrder(t *testing.T) {
	notes := nbmProjectsFixture()
	matches, total, err := matchNotebook(context.Background(), notes, "", "", "newest")
	if err == nil || !strings.Contains(err.Error(), `unknown notebook match order "newest"`) {
		t.Fatalf("err = %v, want unknown order error", err)
	}
	if matches != nil || total != 0 {
		t.Fatalf("invalid order returned matches=%v total=%d, want nil/0", matches, total)
	}
}

type nbmCancelAfter struct {
	context.Context
	remaining atomic.Int32
}

func nbmCancelAfterCalls(allowed int32) *nbmCancelAfter {
	c := &nbmCancelAfter{Context: context.Background()}
	c.remaining.Store(allowed)
	return c
}

// Err returns nil for the first allowed calls and context.Canceled after, so a
// test can cancel at an exact check inside the scan without sleeps.
func (c *nbmCancelAfter) Err() error {
	if c.remaining.Add(-1) < 0 {
		return context.Canceled
	}
	return nil
}

func TestNotebookMatcherCancellation(t *testing.T) {
	notes := nbmProjectsFixture()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	matches, total, err := matchNotebook(ctx, notes, "", "", notebookOrderBest)
	if !errors.Is(err, context.Canceled) || matches != nil || total != 0 {
		t.Fatalf("pre-cancelled: matches=%v total=%d err=%v", matches, total, err)
	}
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	_, _, err = matchNotebook(expired, notes, "", "rollback", notebookOrderBest)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired deadline err = %v, want deadline exceeded", err)
	}

	t.Run("cancelled at entry", func(t *testing.T) {
		// allowed=0 cancels on the entry check.
		matches, total, err := matchNotebook(nbmCancelAfterCalls(0), notes, "", "rollback", notebookOrderBest)
		if !errors.Is(err, context.Canceled) || matches != nil || total != 0 {
			t.Fatalf("matches=%v total=%d err=%v", matches, total, err)
		}
	})

	t.Run("cancelled between metadata notes", func(t *testing.T) {
		// "release" matches note 0 in metadata (whose bounded excerpt scan
		// does not consult ctx); check 1 is entry, 2 is note 0 and 3 is note
		// 1, so allowed=2 cancels at note 1 before any result is returned.
		matches, total, err := matchNotebook(nbmCancelAfterCalls(2), notes, "", "release", notebookOrderBest)
		if !errors.Is(err, context.Canceled) || matches != nil || total != 0 {
			t.Fatalf("matches=%v total=%d err=%v", matches, total, err)
		}
	})

	t.Run("cancelled around body scan", func(t *testing.T) {
		bodyNotes := []notebook.Note{
			{ID: "a.md", Title: "Plain", Content: []byte("needle here")},
			{ID: "b.md", Title: "Other", Content: []byte("needle there")},
		}
		// Checks are: 1 entry, 2 note top, 3 helper start, 4 after fold,
		// 5 first term loop, 6 caller after the helper returns.
		for _, tc := range []struct {
			name    string
			allowed int32
		}{
			{"before body fold", 2},
			{"after body fold", 3},
			{"before body term", 4},
			{"after body helper returns", 5},
		} {
			t.Run(tc.name, func(t *testing.T) {
				matches, total, err := matchNotebook(nbmCancelAfterCalls(tc.allowed), bodyNotes, "", "needle", notebookOrderBest)
				if !errors.Is(err, context.Canceled) || matches != nil || total != 0 {
					t.Fatalf("allowed=%d: matches=%v total=%d err=%v", tc.allowed, matches, total, err)
				}
			})
		}
		t.Run("between body terms", func(t *testing.T) {
			// allowed=5 lets entry, note top, helper start, fold and the
			// first term check pass, then cancels on the second term.
			matches, total, err := matchNotebook(nbmCancelAfterCalls(5), bodyNotes[:1], "", "needle here", notebookOrderBest)
			if !errors.Is(err, context.Canceled) || matches != nil || total != 0 {
				t.Fatalf("matches=%v total=%d err=%v", matches, total, err)
			}
		})
	})

	t.Run("cancelled during empty query scan", func(t *testing.T) {
		matches, total, err := matchNotebook(nbmCancelAfterCalls(2), notes, "", "", notebookOrderBest)
		if !errors.Is(err, context.Canceled) || matches != nil || total != 0 {
			t.Fatalf("matches=%v total=%d err=%v", matches, total, err)
		}
	})
}

func TestNotebookMatcherAdversarialRepeatedCharacterBody(t *testing.T) {
	// A nested character loop would compare roughly 8 billion bytes for this
	// query. The folded strings.Index path must stay linear, finish quickly,
	// and still observe cancellation before and after the fold and term scan.
	notes := []notebook.Note{{ID: "huge/a.md", Title: "Plain", Content: []byte(strings.Repeat("a", 2<<20))}}
	query := strings.Repeat("a", 4096) + "b"
	matches, total, err := matchNotebook(context.Background(), notes, "", query, notebookOrderBest)
	if err != nil || total != 1 || len(matches) != 0 {
		t.Fatalf("adversarial body: total=%d matches=%d err=%v", total, len(matches), err)
	}
	for _, allowed := range []int32{2, 3, 4, 5} {
		matches, total, err := matchNotebook(nbmCancelAfterCalls(allowed), notes, "", query, notebookOrderBest)
		if !errors.Is(err, context.Canceled) || matches != nil || total != 0 {
			t.Fatalf("allowed=%d: matches=%v total=%d err=%v", allowed, matches, total, err)
		}
	}
}

func TestNotebookMatcherConcurrentSnapshot(t *testing.T) {
	notes := nbmScopeFixture()
	for i := range 120 {
		body := strings.Repeat(fmt.Sprintf("Line %d filler text for the bulk note.\n", i), 8)
		if i%17 == 0 {
			body += "A rollback procedure belongs in this synthetic note.\n"
		}
		notes = append(notes, notebook.Note{
			ID: fmt.Sprintf("bulk/note-%03d.md", i), Path: fmt.Sprintf("/fixture/bulk/note-%03d.md", i),
			Title: fmt.Sprintf("Bulk note %03d", i), Tags: []string{"projects", "bulk"},
			ModifiedAt: nbmDay(1 + i%27), Content: []byte(body),
		})
	}
	beforeContents := make([]string, len(notes))
	beforeTitles := make([]string, len(notes))
	beforeTags := make([][]string, len(notes))
	for i, note := range notes {
		beforeContents[i] = string(note.Content)
		beforeTitles[i] = note.Title
		beforeTags[i] = slices.Clone(note.Tags)
	}

	queries := []string{"", "rollback", "bulk", "rlchk", `"rollback procedure"`, "release migration", "zzbq"}
	type expectedResult struct {
		ids      []string
		total    int
		snippets []string
	}
	expected := make([]expectedResult, len(queries))
	for i, query := range queries {
		matches, total := nbmRun(t, notes, allGroupKey, query, notebookOrderBest)
		snippets := make([]string, len(matches))
		for j, match := range matches {
			snippets[j] = match.Snippet
		}
		expected[i] = expectedResult{ids: nbmIDs(matches), total: total, snippets: snippets}
	}

	var wg sync.WaitGroup
	failures := make(chan string, 32)
	for worker := range 6 {
		for qi, query := range queries {
			wg.Add(1)
			go func(worker, qi int, query string) {
				defer wg.Done()
				if worker%2 == 0 {
					cancelled, cancel := context.WithCancel(context.Background())
					cancel()
					matches, total, err := matchNotebook(cancelled, notes, allGroupKey, query, notebookOrderBest)
					if !errors.Is(err, context.Canceled) || matches != nil || total != 0 {
						failures <- fmt.Sprintf("worker %d query %q: cancelled result matches=%d total=%d err=%v", worker, query, len(matches), total, err)
					}
					return
				}
				matches, total, err := matchNotebook(context.Background(), notes, allGroupKey, query, notebookOrderBest)
				if err != nil {
					failures <- fmt.Sprintf("worker %d query %q: %v", worker, query, err)
					return
				}
				gotSnippets := make([]string, len(matches))
				for j, match := range matches {
					gotSnippets[j] = match.Snippet
				}
				want := expected[qi]
				if total != want.total || !slices.Equal(nbmIDs(matches), want.ids) || !slices.Equal(gotSnippets, want.snippets) {
					failures <- fmt.Sprintf("worker %d query %q: got IDs=%v total=%d, want IDs=%v total=%d", worker, query, nbmIDs(matches), total, want.ids, want.total)
				}
			}(worker, qi, query)
		}
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}

	for i, note := range notes {
		if string(note.Content) != beforeContents[i] || note.Title != beforeTitles[i] || !slices.Equal(note.Tags, beforeTags[i]) {
			t.Fatalf("snapshot note %d mutated by matcher", i)
		}
	}
}
