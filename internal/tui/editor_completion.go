//go:build !plan9

package tui

import (
	"strings"
	"unicode"
)

// CompletionDirection is the direction in which Vim keyword completion scans
// the current buffer. Ctrl-N moves forward and Ctrl-P moves backward.
type CompletionDirection int

const (
	CompletionForward  CompletionDirection = 1
	CompletionBackward CompletionDirection = -1

	// Readable aliases for callers whose key handling names the commands.
	CompletionNext     = CompletionForward
	CompletionPrevious = CompletionBackward
)

// CompletionEdit describes one replacement of the keyword prefix. Start and
// End are rune offsets in the caller's current text; Cursor is the resulting
// insertion position after Replacement is applied.
type CompletionEdit struct {
	Start       int
	End         int
	Cursor      int
	Replacement string
	Candidate   string
	Index       int
	Wrapped     bool
}

// Apply replaces the requested rune range without modifying the input slice.
// It returns the new text, the cursor position, and whether the range was
// valid. The Editor integration can use this instead of duplicating the
// Unicode-safe splice in its INSERT handler.
func (edit CompletionEdit) Apply(text []rune) ([]rune, int, bool) {
	if edit.Start < 0 || edit.End < edit.Start || edit.End > len(text) {
		return nil, 0, false
	}
	replacement := []rune(edit.Replacement)
	next := make([]rune, 0, len(text)-(edit.End-edit.Start)+len(replacement))
	next = append(next, text[:edit.Start]...)
	next = append(next, replacement...)
	next = append(next, text[edit.End:]...)
	cursor := edit.Start + len(replacement)
	return next, cursor, true
}

// IsCompletionKeyword reports whether r belongs to Notes' Unicode-aware
// keyword class. It follows the editor's word class for letters, numbers,
// marks and underscore, while keeping punctuation and line breaks separate.
func IsCompletionKeyword(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '_'
}

// KeywordCompletion is the isolated state machine behind INSERT Ctrl-N and
// Ctrl-P. It captures both scan directions when a completion starts, so the
// caller can cycle without rereading or mutating the Editor buffer. Calling
// Cancel after any ordinary insert, cursor move, deletion, Escape, or mode
// change returns the next Ctrl-N/Ctrl-P to a fresh completion session.
type KeywordCompletion struct {
	active bool

	start    int
	original string
	current  string
	end      int

	forward   []string
	backward  []string
	items     []string
	direction CompletionDirection
	index     int
}

// EditorCompletion is an integration-friendly name for KeywordCompletion.
type EditorCompletion = KeywordCompletion

// NewKeywordCompletion returns an idle completion state.
func NewKeywordCompletion() KeywordCompletion { return KeywordCompletion{} }

// NewEditorCompletion is a named constructor for Editor integrations.
func NewEditorCompletion() EditorCompletion { return NewKeywordCompletion() }

// Active reports whether the next completion key should cycle the existing
// candidate session instead of rebuilding it from the buffer.
func (s *KeywordCompletion) Active() bool { return s.active }

// Cancel ends the active session. It is safe to call repeatedly.
func (s *KeywordCompletion) Cancel() { *s = KeywordCompletion{} }

// Original returns the prefix captured when the active session began.
func (s *KeywordCompletion) Original() (string, bool) {
	if !s.active {
		return "", false
	}
	return s.original, true
}

// Current returns the replacement represented by the active candidate. The
// returned edit is useful when a caller needs to redraw the current menu
// without advancing it.
func (s *KeywordCompletion) Current() (CompletionEdit, bool) {
	if !s.active {
		return CompletionEdit{}, false
	}
	return s.edit(false), true
}

// Candidates returns the active scan order. It is a copy so a completion
// popup cannot mutate the state machine's candidate list.
func (s *KeywordCompletion) Candidates() []string {
	return append([]string(nil), s.items...)
}

// Begin starts a new completion session at cursor, returning the first
// direction-appropriate candidate. Cursor is a rune offset between 0 and
// len(text), exactly like Editor.Pos.
func (s *KeywordCompletion) Begin(text []rune, cursor int, direction CompletionDirection) (CompletionEdit, bool) {
	s.Cancel()
	cursor = clampCompletionCursor(cursor, len(text))
	if direction != CompletionBackward {
		direction = CompletionForward
	}
	start := completionWordStart(text, cursor)
	prefix := string(text[start:cursor])
	forward := completionCandidates(text, start, cursor, prefix, CompletionForward)
	backward := completionCandidates(text, start, cursor, prefix, CompletionBackward)
	items := forward
	if direction == CompletionBackward {
		items = backward
	}
	if len(items) == 0 {
		return CompletionEdit{}, false
	}
	s.active = true
	s.start = start
	s.original = prefix
	s.current = items[0]
	s.end = cursor
	s.forward = append([]string(nil), forward...)
	s.backward = append([]string(nil), backward...)
	s.items = append([]string(nil), items...)
	s.direction = direction
	s.index = 0
	edit := s.edit(false)
	s.end = edit.Cursor
	return edit, true
}

// Complete starts or advances a session. It is the method an INSERT key
// handler can call for either Ctrl-N or Ctrl-P.
func (s *KeywordCompletion) Complete(text []rune, cursor int, direction CompletionDirection) (CompletionEdit, bool) {
	if s.active {
		return s.Cycle(direction)
	}
	return s.Begin(text, cursor, direction)
}

// Cycle advances in the requested direction. Repeated keys include the
// original prefix as the final no-candidate item, then wrap to the first
// candidate in that direction. This mirrors Neovim's visible sequence for
// repeated Ctrl-N or Ctrl-P while allowing the caller to restore the partial
// word without a special case.
func (s *KeywordCompletion) Cycle(direction CompletionDirection) (CompletionEdit, bool) {
	if !s.active {
		return CompletionEdit{}, false
	}
	if direction != CompletionBackward && direction != CompletionForward {
		direction = s.direction
	}
	if direction != s.direction {
		s.switchDirection(direction)
	}
	s.direction = direction
	if len(s.items) == 0 {
		return CompletionEdit{}, false
	}
	previousEnd := s.end
	s.index++
	wrapped := false
	if s.index > len(s.items) {
		s.index = 0
		wrapped = true
	}
	if s.index == len(s.items) {
		s.current = s.original
	} else {
		s.current = s.items[s.index]
	}
	newEnd := s.start + len([]rune(s.current))
	s.end = newEnd
	return s.editAt(previousEnd, wrapped || s.index == len(s.items)), true
}

// switchDirection keeps the current replacement when possible and chooses
// the corresponding position in the other scan order. The next Cycle then
// advances once in that direction. This is deliberately state-only; the
// Editor does not need to reconstruct the source text for Ctrl-N/Ctrl-P
// alternation.
func (s *KeywordCompletion) switchDirection(direction CompletionDirection) {
	current := s.current
	if direction == CompletionBackward {
		s.items = append([]string(nil), s.backward...)
	} else {
		s.items = append([]string(nil), s.forward...)
	}
	if current == s.original {
		s.index = len(s.items)
		return
	}
	for i, item := range s.items {
		if item == current {
			s.index = i
			return
		}
	}
	s.index = len(s.items)
}

func (s *KeywordCompletion) edit(wrapped bool) CompletionEdit {
	return s.editAt(s.end, wrapped)
}

func (s *KeywordCompletion) editAt(end int, wrapped bool) CompletionEdit {
	return CompletionEdit{
		Start:       s.start,
		End:         end,
		Cursor:      s.start + len([]rune(s.current)),
		Replacement: s.current,
		Candidate:   s.current,
		Index:       s.index,
		Wrapped:     wrapped,
	}
}

func clampCompletionCursor(cursor, length int) int {
	if cursor < 0 {
		return 0
	}
	if cursor > length {
		return length
	}
	return cursor
}

func completionWordStart(text []rune, cursor int) int {
	start := cursor
	for start > 0 && IsCompletionKeyword(text[start-1]) {
		start--
	}
	return start
}

type completionWord struct {
	start int
	end   int
	value string
}

func completionWords(text []rune) []completionWord {
	words := make([]completionWord, 0)
	for i := 0; i < len(text); {
		if !IsCompletionKeyword(text[i]) {
			i++
			continue
		}
		start := i
		for i < len(text) && IsCompletionKeyword(text[i]) {
			i++
		}
		words = append(words, completionWord{start: start, end: i, value: string(text[start:i])})
	}
	return words
}

func completionCandidates(text []rune, start, end int, prefix string, direction CompletionDirection) []string {
	words := completionWords(text)
	ordered := make([]completionWord, 0, len(words))
	if direction == CompletionBackward {
		// Vim searches backward from the cursor, then wraps at the start of
		// the buffer. A word before the prefix is therefore considered before
		// one after it, and each group is visited from nearest to farthest.
		for i := len(words) - 1; i >= 0; i-- {
			if words[i].end <= start {
				ordered = append(ordered, words[i])
			}
		}
		for i := len(words) - 1; i >= 0; i-- {
			if words[i].start >= end {
				ordered = append(ordered, words[i])
			}
		}
	} else {
		// Forward completion starts after the current prefix and wraps at
		// the end of the buffer.
		for _, word := range words {
			if word.start >= end {
				ordered = append(ordered, word)
			}
		}
		for _, word := range words {
			if word.end <= start {
				ordered = append(ordered, word)
			}
		}
	}
	seen := make(map[string]struct{}, len(ordered))
	candidates := make([]string, 0, len(ordered))
	for _, word := range ordered {
		if word.start == start && word.end == end {
			continue
		}
		if word.value == prefix || !strings.HasPrefix(word.value, prefix) {
			continue
		}
		if _, ok := seen[word.value]; ok {
			continue
		}
		seen[word.value] = struct{}{}
		candidates = append(candidates, word.value)
	}
	return candidates
}
