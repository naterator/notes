//go:build !plan9

package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestNoteSearchMatchesPreserveSourceRanges(t *testing.T) {
	text := []rune("Éclair éCLAIR Éclair")
	query := []rune("éclair")
	want := []searchMatch{
		{Start: 0, End: 6, ByteStart: 0, ByteEnd: 7},
		{Start: 7, End: 13, ByteStart: 8, ByteEnd: 15},
		{Start: 14, End: 20, ByteStart: 16, ByteEnd: 23},
	}
	cursor := len(text)
	for _, expected := range want {
		got, found := nextNoteSearchMatch(text, query, cursor, searchForward, false)
		if !found || got != expected {
			t.Fatalf("after %d: got %#v, want %#v", cursor, got, expected)
		}
		cursor = got.Start
	}
}

func TestNextNoteSearchMatchThreeMatchWraparound(t *testing.T) {
	text := []rune("alpha beta alpha gamma alpha")
	query := []rune("alpha")
	for _, tc := range []struct {
		name      string
		cursor    int
		direction searchDirection
		want      searchMatch
	}{
		{name: "forward first", cursor: len(text) - 1, direction: searchForward, want: searchMatch{Start: 0, End: 5, ByteStart: 0, ByteEnd: 5}},
		{name: "forward middle", cursor: 0, direction: searchForward, want: searchMatch{Start: 11, End: 16, ByteStart: 11, ByteEnd: 16}},
		{name: "forward last", cursor: 11, direction: searchForward, want: searchMatch{Start: 23, End: 28, ByteStart: 23, ByteEnd: 28}},
		{name: "forward wraps", cursor: 23, direction: searchForward, want: searchMatch{Start: 0, End: 5, ByteStart: 0, ByteEnd: 5}},
		{name: "backward first wraps", cursor: 0, direction: searchBackward, want: searchMatch{Start: 23, End: 28, ByteStart: 23, ByteEnd: 28}},
		{name: "backward middle", cursor: 23, direction: searchBackward, want: searchMatch{Start: 11, End: 16, ByteStart: 11, ByteEnd: 16}},
		{name: "backward last", cursor: 11, direction: searchBackward, want: searchMatch{Start: 0, End: 5, ByteStart: 0, ByteEnd: 5}},
		{name: "backward wraps", cursor: 0, direction: searchBackward, want: searchMatch{Start: 23, End: 28, ByteStart: 23, ByteEnd: 28}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := nextNoteSearchMatch(text, query, tc.cursor, tc.direction, false)
			if !ok {
				t.Fatal("search returned no match")
			}
			if got != tc.want {
				t.Fatalf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestNoteSearchWholeWordSkipsEmbeddedMatch(t *testing.T) {
	text := []rune("alpha alphabet ALPHA")
	query := []rune("alpha")
	got, found := nextNoteSearchMatch(text, query, 0, searchForward, true)
	if want := (searchMatch{Start: 15, End: 20, ByteStart: 15, ByteEnd: 20}); !found || got != want {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func TestRepeatSearchDirectionPreservesOriginalDirection(t *testing.T) {
	for _, tc := range []struct {
		original searchDirection
		same     bool
		want     searchDirection
	}{
		{original: searchForward, same: true, want: searchForward},
		{original: searchForward, same: false, want: searchBackward},
		{original: searchBackward, same: true, want: searchBackward},
		{original: searchBackward, same: false, want: searchForward},
	} {
		if got := repeatSearchDirection(tc.original, tc.same); got != tc.want {
			t.Errorf("original=%d same=%t: got %d, want %d", tc.original, tc.same, got, tc.want)
		}
	}
}

func TestCurrentNoteSearchRepeatsOriginalDirection(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("alpha beta alpha gamma alpha\n", 0)
	m.Editor.Pos = 2

	press(m, '#', "#", 0)
	if m.Editor.Pos != 23 {
		t.Fatalf("# landed at %d, want final match at 23", m.Editor.Pos)
	}
	press(m, 'n', "n", 0)
	if m.Editor.Pos != 11 {
		t.Fatalf("n after # landed at %d, want 11", m.Editor.Pos)
	}
	press(m, 'N', "N", 0)
	if m.Editor.Pos != 23 {
		t.Fatalf("N after # landed at %d, want 23", m.Editor.Pos)
	}
	press(m, 'n', "n", 0)
	if m.Editor.Pos != 11 {
		t.Fatalf("second n after # landed at %d, want 11", m.Editor.Pos)
	}

	// ? starts a backward search from the current cursor.  Its repeats must
	// retain that direction instead of silently becoming forward searches.
	m.Editor.Pos = len(m.Editor.Text) - 1
	press(m, '?', "?", 0)
	if m.Overlay != "find" {
		t.Fatalf("? opened %q, want find overlay", m.Overlay)
	}
	for _, r := range "alpha" {
		press(m, r, string(r), 0)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Editor.Pos != 23 {
		t.Fatalf("? landed at %d, want final match at 23", m.Editor.Pos)
	}
	press(m, 'n', "n", 0)
	if m.Editor.Pos != 11 {
		t.Fatalf("n after ? landed at %d, want 11", m.Editor.Pos)
	}
	press(m, 'N', "N", 0)
	if m.Editor.Pos != 23 {
		t.Fatalf("N after ? landed at %d, want 23", m.Editor.Pos)
	}
}
