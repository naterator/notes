//go:build !plan9

package tui

import (
	"strings"
	"testing"
)

func TestVimPatternUnicodeKeywordBoundaries(t *testing.T) {
	text := "éfoo fooé foo-bar foo_bar foo"
	matches, err := findVimPatternMatches(text, `\<foo\>`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 {
		t.Fatalf("got %d matches: %#v", len(matches), matches)
	}
	for i, match := range matches {
		if got := text[match.ByteStart:match.ByteEnd]; got != "foo" {
			t.Errorf("match %d = %q, want foo", i, got)
		}
	}
	if matches[0].Start != 10 || matches[0].End != 13 || matches[1].Start != 26 || matches[1].End != 29 {
		t.Fatalf("rune ranges = %#v, want [10,13] and [26,29]", matches)
	}
}

func TestVimPatternBoundaryRejectionDoesNotHideLaterAlternation(t *testing.T) {
	matches, err := findVimPatternMatches("foobar foo", `\<foo\>\|foo`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || matches[0].ByteStart != 0 || matches[1].ByteStart != 7 {
		t.Fatalf("matches = %#v, want starts 0 and 7", matches)
	}
}

func TestVimPatternVeryMagicAlternationPreservesBoundaryFiltering(t *testing.T) {
	matches, err := findVimPatternMatches("foobar foo", `\v\<foo\>|foo`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || matches[0].ByteStart != 0 || matches[1].ByteStart != 7 {
		t.Fatalf("matches = %#v, want starts 0 and 7", matches)
	}
}

func TestVimPatternBoundaryMarkersInsideAlternationIgnoreUnchosenBranch(t *testing.T) {
	matches, err := findVimPatternMatches("foobar foo bar", `\(\<foo\>\|\<bar\>\)`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || matches[0].ByteStart != 7 || matches[1].ByteStart != 11 {
		t.Fatalf("matches = %#v, want starts 7 and 11", matches)
	}
}

func TestVimPatternCaseModesAndOverrides(t *testing.T) {
	text := "plan Plan PLAN"
	for _, tc := range []struct {
		name  string
		query string
		mode  string
		want  int
	}{
		{name: "smart lowercase", query: "plan", mode: "smart", want: 3},
		{name: "smart uppercase", query: "Plan", mode: "smart", want: 1},
		{name: "ignore", query: "Plan", mode: "ignore", want: 3},
		{name: "match", query: "plan", mode: "match", want: 1},
		{name: "force ignore", query: `\cPlan`, mode: "match", want: 3},
		{name: "force match", query: `\Cplan`, mode: "ignore", want: 1},
		{name: "smart scans every alternative", query: `plan\|Plan`, mode: "smart", want: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := findVimPatternMatches(text, tc.query, tc.mode, false)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.want {
				t.Fatalf("got %d matches %#v, want %d", len(got), got, tc.want)
			}
		})
	}
}

func TestVimPatternLiteralWordSearchHonorsWholeWordAndPunctuation(t *testing.T) {
	text := "++ +++ ++"
	matches, err := findVimPatternMatches(text, "++", "match", true)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || text[matches[0].ByteStart:matches[0].ByteEnd] != "++" || text[matches[1].ByteStart:matches[1].ByteEnd] != "++" {
		t.Fatalf("matches = %#v, want two literal ++ words (not the embedded +++)", matches)
	}
}

func TestVimPatternCRLFAnchorKeepsSourceRangeBeforeCarriageReturn(t *testing.T) {
	text := "first\r\nsecond\r\n"
	matches, err := findVimPatternMatches(text, `^second$`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || text[matches[0].ByteStart:matches[0].ByteEnd] != "second" {
		t.Fatalf("matches = %#v, want second without CRLF", matches)
	}
}

func TestVimPatternGrammar(t *testing.T) {
	for _, tc := range []struct {
		name  string
		query string
		text  string
		want  []string
	}{
		{name: "dot star", query: `foo.*bar`, text: "foo xx bar\nfoo-bar", want: []string{"foo xx bar", "foo-bar"}},
		{name: "one or more", query: `fo\+`, text: "f foo fooo", want: []string{"foo", "fooo"}},
		{name: "optional", query: `foo\?`, text: "f fo foo", want: []string{"fo", "foo"}},
		{name: "count", query: `a\{2,3}`, text: "a aa aaa aaaa", want: []string{"aa", "aaa", "aaa"}},
		{name: "very magic", query: `\v(foo|bar)+`, text: "foobar baz", want: []string{"foobar"}},
		{name: "very magic count", query: `\v(foo){2}`, text: "foo foofoo", want: []string{"foofoo"}},
		{name: "classes", query: `\d\+`, text: "a12 b3", want: []string{"12", "3"}},
		{name: "unicode word", query: `\w\+`, text: "é_42 -", want: []string{"é_42"}},
		{name: "alphabetic", query: `\a\+`, text: "é42 99", want: []string{"é"}},
		{name: "lowercase", query: `\l\+`, text: "Éé A", want: []string{"é"}},
		{name: "uppercase", query: `\u\+`, text: "é É A", want: []string{"É", "A"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matches, err := findVimPatternMatches(tc.text, tc.query, "match", false)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(matches))
			for _, match := range matches {
				got = append(got, tc.text[match.ByteStart:match.ByteEnd])
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("matches = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestVimPatternCapturesKeepByteAndRuneRanges(t *testing.T) {
	matches, err := findVimPatternMatchesWithCaptures("éé-12\r\n", `\(é\+\)-\(\d\+\)`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || len(matches[0].Captures) != 2 {
		t.Fatalf("matches = %#v", matches)
	}
	if got := matches[0].Captures[0]; !got.Found || got.ByteStart != 0 || got.ByteEnd != 4 || got.Start != 0 || got.End != 2 {
		t.Fatalf("first capture = %#v", got)
	}
	if got := matches[0].Captures[1]; !got.Found || got.ByteStart != 5 || got.ByteEnd != 7 || got.Start != 3 || got.End != 5 {
		t.Fatalf("second capture = %#v", got)
	}
}

func TestVimPatternAlternationCaptureSlotsRemainStable(t *testing.T) {
	matches, err := findVimPatternMatchesWithCaptures("abc 12", `\(\d\+\)\|\([a-z]\+\)`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || len(matches[0].Captures) != 2 || len(matches[1].Captures) != 2 {
		t.Fatalf("matches = %#v", matches)
	}
	if matches[0].Captures[0].Found || !matches[0].Captures[1].Found {
		t.Fatalf("letters captured in wrong slot: %#v", matches[0].Captures)
	}
	if !matches[1].Captures[0].Found || matches[1].Captures[1].Found {
		t.Fatalf("digits captured in wrong slot: %#v", matches[1].Captures)
	}
}

func TestVimPatternRejectsUnsupportedAndMalformedItems(t *testing.T) {
	for _, query := range []string{`\1`, `foo\@=`, `foo\@!`, `foo\zs`, `foo\ze`} {
		if _, err := findVimPatternMatches("foo", query, "match", false); err == nil || !strings.Contains(err.Error(), unsupportedVimPatternItem) {
			t.Errorf("query %q error = %v, want unsupported-pattern error", query, err)
		}
	}
	for _, query := range []string{`\`, `\(foo`, `[abc`, `\{2,1}`} {
		if _, err := findVimPatternMatches("foo", query, "match", false); err == nil || !strings.Contains(err.Error(), "invalid search pattern") {
			t.Errorf("query %q error = %v, want malformed-pattern error", query, err)
		}
	}
}
