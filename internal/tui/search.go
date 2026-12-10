//go:build !plan9

package tui

import (
	"unicode"
	"unicode/utf8"
)

// searchDirection is the direction of the original search command. Keeping
// this separate from the direction of one repeat is important: Vim's n uses
// the original direction and N uses its opposite, including after #.
type searchDirection uint8

const (
	searchForward searchDirection = iota
	searchBackward
)

// searchMatch keeps both source byte and rune ranges. The editor stores its
// cursor as a rune offset, while later render mapping needs byte ranges to
// relate a match back to the original note bytes.
type searchMatch struct {
	Start     int // rune offset, inclusive
	End       int // rune offset, exclusive
	ByteStart int // UTF-8 byte offset, inclusive
	ByteEnd   int // UTF-8 byte offset, exclusive
}

func searchMatchAt(text, query []rune, start int, wholeWord bool) bool {
	if start < 0 || start+len(query) > len(text) {
		return false
	}
	for offset, want := range query {
		if unicode.ToLower(text[start+offset]) != unicode.ToLower(want) {
			return false
		}
	}
	end := start + len(query)
	return !wholeWord || isSearchWordBoundary(text, start, end)
}

func isSearchWordBoundary(text []rune, start, end int) bool {
	return (start == 0 || wordClass(text[start-1]) != 1) &&
		(end == len(text) || wordClass(text[end]) != 1)
}

func newSearchMatch(text []rune, start, end int) searchMatch {
	byteStart, byteEnd := 0, 0
	for i, r := range text[:end] {
		size := utf8.RuneLen(r)
		if i < start {
			byteStart += size
		}
		byteEnd += size
	}
	return searchMatch{Start: start, End: end, ByteStart: byteStart, ByteEnd: byteEnd}
}

// nextNoteSearchMatch returns the next match strictly after (forward) or
// strictly before (backward) cursor. It wraps once, so the same three-match
// fixture always produces a deterministic cycle in either direction.
func nextNoteSearchMatch(text, query []rune, cursor int, direction searchDirection, wholeWord bool) (searchMatch, bool) {
	if len(text) == 0 || len(query) == 0 || len(query) > len(text) {
		return searchMatch{}, false
	}
	wholeWord = wholeWord && wordClass(query[0]) == 1

	step := 1
	start := min(max(cursor, 0), len(text)-1)
	if direction == searchBackward {
		step = -1
		start = min(max(cursor, 0), len(text))
	}
	for range len(text) {
		start = (start + step + len(text)) % len(text)
		if searchMatchAt(text, query, start, wholeWord) {
			return newSearchMatch(text, start, start+len(query)), true
		}
	}
	return searchMatch{}, false
}

func repeatSearchDirection(original searchDirection, same bool) searchDirection {
	if same {
		return original
	}
	if original == searchForward {
		return searchBackward
	}
	return searchForward
}
