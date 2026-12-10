//go:build !plan9

package tui

import (
	"reflect"
	"strings"
	"testing"
)

func TestParseSearchCommandDirectionsPatternsAndOffsets(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		direction searchDirection
		pattern   string
		delimiter byte
		offset    searchOffset
	}{
		{name: "forward end", input: "/plan/e", direction: searchForward, pattern: "plan", delimiter: '/', offset: searchOffset{Kind: searchOffsetEnd, Explicit: true}},
		{name: "end plus default", input: "/plan/e+", direction: searchForward, pattern: "plan", delimiter: '/', offset: searchOffset{Kind: searchOffsetEnd, Delta: 1, Explicit: true}},
		{name: "start minus default", input: "/plan/s-", direction: searchForward, pattern: "plan", delimiter: '/', offset: searchOffset{Kind: searchOffsetStart, Delta: -1, Explicit: true}},
		{name: "backward signed end", input: "?plan?e-2", direction: searchBackward, pattern: "plan", delimiter: '?', offset: searchOffset{Kind: searchOffsetEnd, Delta: -2, Explicit: true}},
		{name: "start plus", input: "/éplan/s+3", direction: searchForward, pattern: "éplan", delimiter: '/', offset: searchOffset{Kind: searchOffsetStart, Delta: 3, Explicit: true}},
		{name: "begin minus", input: "/plan/b-", direction: searchForward, pattern: "plan", delimiter: '/', offset: searchOffset{Kind: searchOffsetStart, Delta: -1, Explicit: true}},
		{name: "line count", input: "/plan/+12", direction: searchForward, pattern: "plan", delimiter: '/', offset: searchOffset{Kind: searchOffsetLine, Delta: 12, Explicit: true}},
		{name: "line down default", input: "?plan?3", direction: searchBackward, pattern: "plan", delimiter: '?', offset: searchOffset{Kind: searchOffsetLine, Delta: 3, Explicit: true}},
		{name: "empty offset", input: "/plan/", direction: searchForward, pattern: "plan", delimiter: '/', offset: searchOffset{Kind: searchOffsetNone}},
		{name: "no closing delimiter", input: "?plan", direction: searchBackward, pattern: "plan", delimiter: '?', offset: searchOffset{Kind: searchOffsetNone}},
		{name: "escaped delimiter", input: `/foo\/bar/e`, direction: searchForward, pattern: `foo\/bar`, delimiter: '/', offset: searchOffset{Kind: searchOffsetEnd, Explicit: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseSearchCommand(test.input)
			if err != nil {
				t.Fatal(err)
			}
			if got.Direction != test.direction || got.Pattern != test.pattern || got.Delimiter != test.delimiter || !reflect.DeepEqual(got.Offset, test.offset) {
				t.Fatalf("command = %#v, want direction=%v pattern=%q delimiter=%q offset=%#v", got, test.direction, test.pattern, test.delimiter, test.offset)
			}
		})
	}
}

func TestParseSearchCommandRejectsMalformedOffsets(t *testing.T) {
	for _, input := range []string{
		"",
		"plan",
		"/plan/e2",
		"/plan/e+wat",
		"/plan/+wat",
		"/plan/e+1/",
		"/plan/;next",
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := parseSearchCommand(input); err == nil {
				t.Fatalf("parseSearchCommand(%q) succeeded, want an error", input)
			}
		})
	}
}

func TestVimPatternSearchMarkersSelectRangeButPreserveCaptures(t *testing.T) {
	for _, test := range []struct {
		name     string
		query    string
		text     string
		want     string
		start    int
		end      int
		captures []string
	}{
		{name: "start", query: `foo\zsbar`, text: "foobar", want: "bar", start: 3, end: 6},
		{name: "end", query: `foo\zebar`, text: "foobar", want: "foo", start: 0, end: 3},
		{name: "both", query: `foo\zsbar\ze`, text: "foobar", want: "bar", start: 3, end: 6},
		{name: "unicode captures", query: `\(é\+\)\zs-\(\d\+\)\ze`, text: "éé-12", want: "-12", start: 2, end: 5, captures: []string{"éé", "12"}},
		{name: "crlf end marker", query: `^line\ze$`, text: "line\r\n", want: "line", start: 0, end: 4},
	} {
		t.Run(test.name, func(t *testing.T) {
			matches, err := findVimPatternMatchesWithCaptures(test.text, test.query, "match", false)
			if err != nil {
				t.Fatal(err)
			}
			if len(matches) != 1 {
				t.Fatalf("matches = %#v, want one", matches)
			}
			match := matches[0]
			if match.Start != test.start || match.End != test.end || test.text[match.ByteStart:match.ByteEnd] != test.want {
				t.Fatalf("match = %#v text=%q, want %q [%d,%d]", match, test.text[match.ByteStart:match.ByteEnd], test.want, test.start, test.end)
			}
			if len(test.captures) == 0 {
				return
			}
			if len(match.Captures) != len(test.captures) {
				t.Fatalf("captures = %#v, want %d captures", match.Captures, len(test.captures))
			}
			for i, want := range test.captures {
				capture := match.Captures[i]
				if !capture.Found || test.text[capture.ByteStart:capture.ByteEnd] != want {
					t.Errorf("capture %d = %#v text=%q, want %q", i, capture, test.text[capture.ByteStart:capture.ByteEnd], want)
				}
			}
		})
	}
}

func TestVimPatternSearchMarkersHandleAlternativesAndRepeatedMarkers(t *testing.T) {
	matches, err := findVimPatternMatchesWithCaptures("foobar foobaz", `foo\zsba\(r\|z\)\ze`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || matches[0].Start != 3 || matches[0].End != 6 || matches[1].Start != 10 || matches[1].End != 13 {
		t.Fatalf("matches = %#v, want selected suffix ranges", matches)
	}
	for _, match := range matches {
		if len(match.Captures) != 1 || !match.Captures[0].Found {
			t.Fatalf("capture = %#v, want participating capture", match.Captures)
		}
	}

	match, err := findVimPatternMatches("ab cd", `a\zs\zsb`, "match", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(match) != 1 || match[0].Start != 1 || match[0].End != 2 {
		t.Fatalf("repeated start markers = %#v, want [1,2]", match)
	}
}

func TestFindLiteralSearchMatchesFindsSubstringsWithoutWordBoundaries(t *testing.T) {
	text := "alpha alphabet ALPHA\r\n"
	matches, err := findLiteralSearchMatches(text, "alpha", "match")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 || text[matches[0].ByteStart:matches[0].ByteEnd] != "alpha" || text[matches[1].ByteStart:matches[1].ByteEnd] != "alpha" {
		t.Fatalf("matches = %#v, want lower-case substrings only", matches)
	}
	if matches[1].Start != 6 || matches[1].End != 11 || matches[1].ByteStart != 6 || matches[1].ByteEnd != 11 {
		t.Fatalf("second range = %#v, want byte/rune [6,11]", matches[1])
	}

	ignore, err := findVimLiteralMatches(text, "alpha", "smart")
	if err != nil {
		t.Fatal(err)
	}
	if len(ignore) != 3 {
		t.Fatalf("smart literal matches = %#v, want star-search ignorecase behavior", ignore)
	}
	if got := text[ignore[2].ByteStart:ignore[2].ByteEnd]; got != "ALPHA" {
		t.Fatalf("third match = %q, want ALPHA", got)
	}

	if _, err := findLiteralSearchMatches(text, "", "match"); err == nil {
		t.Fatal("empty literal query succeeded")
	}
	if !strings.Contains(text[ignore[2].ByteStart:ignore[2].ByteEnd], "ALPHA") {
		t.Fatal("literal range lost source text")
	}
}
