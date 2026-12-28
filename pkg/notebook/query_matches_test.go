package notebook

import (
	"context"
	"regexp"
	"slices"
	"testing"
)

func TestMatchingLinesReturnsEveryCRLFMatch(t *testing.T) {
	matcher := regexp.MustCompile("^needle$")
	got := MatchingLines([]byte("needle\r\nmiss\r\nneedle\r\nneedle"), matcher)
	if len(got) != 3 {
		t.Fatalf("matching line count = %d, want 3: %#v", len(got), got)
	}
	wantNumbers := []int{1, 3, 4}
	for i, line := range got {
		if line.Number != wantNumbers[i] || string(line.Text) != "needle" {
			t.Fatalf("matching line %d = (%d, %q), want (%d, %q)", i, line.Number, line.Text, wantNumbers[i], "needle")
		}
	}
}

func TestMatchingLinesNilMatcherIsEmpty(t *testing.T) {
	if got := MatchingLines([]byte("needle\n"), nil); got != nil {
		t.Fatalf("nil matcher returned %#v", got)
	}
}

func TestMatchingLinesUsesRealLinesForLFAndCRLF(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		pattern string
		want    []MatchingLine
	}{
		{
			name:    "LF terminated",
			content: "# Title\n\nneedle\n\n",
			pattern: "^needle$",
			want:    []MatchingLine{{Number: 3, Text: []byte("needle")}},
		},
		{
			name:    "LF unterminated last line",
			content: "# Title\n\nneedle",
			pattern: "^needle$",
			want:    []MatchingLine{{Number: 3, Text: []byte("needle")}},
		},
		{
			name:    "CRLF terminated",
			content: "# Title\r\n\r\nneedle\r\n\r\n",
			pattern: "^needle$",
			want:    []MatchingLine{{Number: 3, Text: []byte("needle")}},
		},
		{
			name:    "CRLF multiline flag",
			content: "# Title\r\n\r\nneedle\r\n\r\nmiss\r\n",
			pattern: "(?m)^needle$",
			want:    []MatchingLine{{Number: 3, Text: []byte("needle")}},
		},
		{
			name:    "CRLF unterminated last line",
			content: "# Title\r\n\r\nneedle",
			pattern: "^needle$",
			want:    []MatchingLine{{Number: 3, Text: []byte("needle")}},
		},
		{
			name:    "LF empty lines",
			content: "# Title\n\nneedle\n\n",
			pattern: "^$",
			want: []MatchingLine{
				{Number: 2, Text: []byte("")},
				{Number: 4, Text: []byte("")},
			},
		},
		{
			name:    "CRLF empty lines",
			content: "# Title\r\n\r\nneedle\r\n\r\n",
			pattern: "^$",
			want: []MatchingLine{
				{Number: 2, Text: []byte("")},
				{Number: 4, Text: []byte("")},
			},
		},
		{
			name:    "terminated empty last line",
			content: "# Title\n\n",
			pattern: "^$",
			want:    []MatchingLine{{Number: 2, Text: []byte("")}},
		},
		{
			name:    "single newline is one empty line",
			content: "\n",
			pattern: "^$",
			want:    []MatchingLine{{Number: 1, Text: []byte("")}},
		},
		{
			name:    "final newline does not add a line",
			content: "needle\n",
			pattern: "^",
			want:    []MatchingLine{{Number: 1, Text: []byte("needle")}},
		},
		{
			name:    "empty content has no lines",
			content: "",
			pattern: "^",
			want:    []MatchingLine{},
		},
		{
			name:    "bare CR on unterminated line is preserved",
			content: "needle\r",
			pattern: "^needle\r$",
			want:    []MatchingLine{{Number: 1, Text: []byte("needle\r")}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			matcher := regexp.MustCompile(tc.pattern)
			got := MatchingLines([]byte(tc.content), matcher)
			if len(got) != len(tc.want) {
				t.Fatalf("MatchingLines(%q, %q) = %#v, want %#v", tc.content, tc.pattern, got, tc.want)
			}
			for i := range got {
				if got[i].Number != tc.want[i].Number || string(got[i].Text) != string(tc.want[i].Text) {
					t.Fatalf("line %d = (%d, %q), want (%d, %q)", i, got[i].Number, got[i].Text, tc.want[i].Number, tc.want[i].Text)
				}
			}
		})
	}
}

func TestHasMatchingLineUsesRealLineBoundaries(t *testing.T) {
	if HasMatchingLine([]byte("needle\n"), nil) {
		t.Fatal("nil matcher reported a match")
	}
	for _, tc := range []struct {
		name    string
		content string
		pattern string
		want    bool
	}{
		{"LF line", "# Title\n\nneedle\n\n", "^needle$", true},
		{"LF untrimmed tail", "# Title\n\nmissing\n\nneedle", "^needle$", true},
		{"CRLF line", "# Title\r\n\r\nneedle\r\n\r\n", "^needle$", true},
		{"CRLF multiline", "# Title\r\n\r\nneedle\r\n", "(?m)^needle$", true},
		{"cross line does not match", "# Title\n\nfirst\nsecond\n", "first\nsecond", false},
		{"no invented empty line", "needle\n", "^$", false},
		{"real empty line", "needle\n\n", "^$", true},
		{"empty content", "", "^", false},
		{"bare CR preserved", "needle\r", "^needle$", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := HasMatchingLine([]byte(tc.content), regexp.MustCompile(tc.pattern))
			if got != tc.want {
				t.Fatalf("HasMatchingLine(%q, %q) = %t, want %t", tc.content, tc.pattern, got, tc.want)
			}
		})
	}
}

func TestFilterNotesMatcherPreservesWholeContentAndTitle(t *testing.T) {
	ctx := context.Background()
	notes := []Note{
		{ID: "a-title.md", Title: "needle", Content: []byte("# needle\n\nBody\n")},
		{ID: "b-cross-lf.md", Title: "Cross LF", Content: []byte("# Cross\n\nfirst\nsecond\n")},
		{ID: "c-cross-crlf.md", Title: "Cross CRLF", Content: []byte("# Cross\r\n\r\nfirst\r\nsecond\r\n")},
		{ID: "d-line.md", Title: "Line", Content: []byte("# Line\n\nneedle\n\n")},
		{ID: "e-miss.md", Title: "Miss", Content: []byte("# Miss\n\nhaystack\n")},
	}
	ids := func(items []Note) []string {
		out := make([]string, 0, len(items))
		for _, note := range items {
			out = append(out, note.ID)
		}
		return out
	}

	// Query.Matcher matches the whole Markdown source and the title, so an
	// ordinary query can still span lines. Line-by-line matching belongs to
	// MatchingLines and find --matches.
	crossLF := regexp.MustCompile("first\nsecond")
	got, err := FilterNotes(ctx, notes, Query{Matcher: crossLF})
	if err != nil || !slices.Equal(ids(got), []string{"b-cross-lf.md"}) {
		t.Fatalf("cross-line LF matcher = %v, %v", ids(got), err)
	}
	crossCRLF := regexp.MustCompile("first\r\nsecond")
	got, err = FilterNotes(ctx, notes, Query{Matcher: crossCRLF})
	if err != nil || !slices.Equal(ids(got), []string{"c-cross-crlf.md"}) {
		t.Fatalf("cross-line CRLF matcher = %v, %v", ids(got), err)
	}
	title := regexp.MustCompile("^needle$")
	got, err = FilterNotes(ctx, notes, Query{Matcher: title})
	if err != nil || !slices.Equal(ids(got), []string{"a-title.md"}) {
		t.Fatalf("whole-content anchored matcher = %v, %v; want title match only", ids(got), err)
	}
	limited, err := FilterNotes(ctx, notes, Query{Matcher: crossLF, Limit: 1})
	if err != nil || !slices.Equal(ids(limited), []string{"b-cross-lf.md"}) {
		t.Fatalf("matcher limit = %v, %v", ids(limited), err)
	}
	if lines := MatchingLines([]byte("# Line\n\nneedle\n\n"), title); len(lines) != 1 || lines[0].Number != 3 {
		t.Fatalf("line matcher = %#v, want line 3", lines)
	}
}

func TestFilterNotesEmptyLineRegexDoesNotMatchTrailingNewlineOnly(t *testing.T) {
	ctx := context.Background()
	blank := []Note{
		{ID: "plain.md", Title: "Plain", Content: []byte("# Plain\n")},
		{ID: "blank.md", Title: "Blank", Content: []byte("# Blank\n\n")},
	}
	got, err := FilterNotes(ctx, blank, Query{Matcher: regexp.MustCompile(`\n\n`)})
	if err != nil || len(got) != 1 || got[0].ID != "blank.md" {
		t.Fatalf("whole-content matcher = %v, %v; want blank.md", got, err)
	}
}
