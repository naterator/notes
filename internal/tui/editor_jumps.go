//go:build !plan9

package tui

// JumpPosition is an editor position expressed in zero-based coordinates.
//
// Offset is the editor's absolute rune offset. Line and Column are kept with
// it because marks, jumps, and the change list need to survive a conversion
// between the editor's text and its display widget. Buffer is optional for a
// single-note editor, but lets the integration reject a stale position when a
// future editor instance shares a jump state.
type JumpPosition struct {
	Buffer string
	Offset int
	Line   int
	Column int
}

// Equal reports whether two positions address the same source location.
// Buffer is part of the identity when either position carries one. This
// keeps positions from different notes distinct while allowing the compact
// single-buffer form to leave Buffer empty.
func (p JumpPosition) Equal(other JumpPosition) bool {
	if p.Buffer != "" || other.Buffer != "" {
		if p.Buffer != other.Buffer {
			return false
		}
	}
	return p.Offset == other.Offset && p.Line == other.Line && p.Column == other.Column
}

// JumpTarget is the result of resolving a mark or context mark. Vim's
// apostrophe form is linewise and places the cursor on the first non-blank
// character of the target line. The helper deliberately does not know the
// note text, so it preserves the stored position and sets Linewise; the
// Editor integration should use Position.Line and its firstNonblank helper
// for that final column adjustment. Backtick targets have Linewise=false and
// retain the exact stored offset and column.
type JumpTarget struct {
	Position JumpPosition
	Linewise bool
}

const (
	// Vim keeps up to one hundred entries in both navigation lists. Keeping
	// the limits here also makes bounded state explicit to the Editor caller.
	DefaultJumpListLimit   = 100
	DefaultChangeListLimit = 100
)

// JumpState is the editor-local state needed by phase 9 navigation commands.
// It intentionally has no dependency on Editor, text storage, or Bubble Tea;
// callers provide the current source position and apply returned targets.
//
// The zero value is usable. NewJumpState is provided when a caller wants the
// initial list indices and limits to be explicit.
type JumpState struct {
	marks   [26]JumpPosition
	markSet [26]bool

	current     JumpPosition
	currentSet  bool
	previous    JumpPosition
	previousSet bool

	jumps     []JumpPosition
	jumpIndex int

	lastInsert    JumpPosition
	lastInsertSet bool

	changes     []JumpPosition
	changeIndex int

	jumpLimit   int
	changeLimit int
}

// EditorJumps is an integration-friendly name for JumpState. Keeping the
// alias avoids coupling the helper's public vocabulary to the Editor struct
// while making the eventual field declaration self-explanatory.
type EditorJumps = JumpState

// NewJumpState returns an initialized, bounded navigation state.
func NewJumpState() JumpState {
	return JumpState{
		jumpIndex:   -1,
		changeIndex: -1,
		jumpLimit:   DefaultJumpListLimit,
		changeLimit: DefaultChangeListLimit,
	}
}

// NewEditorJumps is a named constructor for Editor integrations.
func NewEditorJumps() EditorJumps { return NewJumpState() }

// NewJumpStateWithLimits is useful for focused tests and for callers that
// need a smaller memory bound while retaining the same traversal semantics.
func NewJumpStateWithLimits(jumpLimit, changeLimit int) JumpState {
	s := NewJumpState()
	if jumpLimit > 0 {
		s.jumpLimit = jumpLimit
	}
	if changeLimit > 0 {
		s.changeLimit = changeLimit
	}
	return s
}

// init repairs the fields that are not representable by the zero value and
// clamps indexes after a caller changes a list limit.
func (s *JumpState) init() {
	if s.jumpLimit <= 0 {
		s.jumpLimit = DefaultJumpListLimit
	}
	if s.changeLimit <= 0 {
		s.changeLimit = DefaultChangeListLimit
	}
	if len(s.jumps) == 0 {
		s.jumpIndex = -1
	} else if s.jumpIndex < 0 {
		s.jumpIndex = 0
	} else if s.jumpIndex >= len(s.jumps) {
		s.jumpIndex = len(s.jumps) - 1
	}
	if len(s.changes) == 0 {
		s.changeIndex = -1
	} else if s.changeIndex < 0 {
		s.changeIndex = 0
	} else if s.changeIndex >= len(s.changes) {
		s.changeIndex = len(s.changes) - 1
	}
}

func markIndex(name rune) (int, bool) {
	if name < 'a' || name > 'z' {
		return 0, false
	}
	return int(name - 'a'), true
}

// SetCurrent records the source location at which the Editor currently has
// its cursor. Ordinary motions should call this without changing the
// previous-context mark; jump commands use one of the JumpTo methods below.
func (s *JumpState) SetCurrent(position JumpPosition) {
	s.current = position
	s.currentSet = true
}

// Current returns the last position supplied to SetCurrent or a jump
// traversal method.
func (s *JumpState) Current() (JumpPosition, bool) {
	if !s.currentSet {
		return JumpPosition{}, false
	}
	return s.current, true
}

// SetMark stores a local mark. Only lowercase local marks are accepted,
// matching Vim's m{a-z} grammar.
func (s *JumpState) SetMark(name rune, position JumpPosition) bool {
	index, ok := markIndex(name)
	if !ok {
		return false
	}
	s.marks[index] = position
	s.markSet[index] = true
	return true
}

// SetMarkCurrent stores a local mark at the state's current position.
func (s *JumpState) SetMarkCurrent(name rune) bool {
	if !s.currentSet {
		return false
	}
	return s.SetMark(name, s.current)
}

// Mark returns the exact position stored in a local mark.
func (s *JumpState) Mark(name rune) (JumpPosition, bool) {
	index, ok := markIndex(name)
	if !ok || !s.markSet[index] {
		return JumpPosition{}, false
	}
	return s.marks[index], true
}

// MarkTarget resolves a local mark for either the exact backtick form or the
// linewise apostrophe form.
func (s *JumpState) MarkTarget(name rune, linewise bool) (JumpTarget, bool) {
	position, ok := s.Mark(name)
	if !ok {
		return JumpTarget{}, false
	}
	return JumpTarget{Position: position, Linewise: linewise}, true
}

// SetPreviousContext explicitly seeds the previous-context mark. This is
// useful during Editor initialization and for restoring state after a note
// reload; normal jump commands update it automatically.
func (s *JumpState) SetPreviousContext(position JumpPosition) {
	s.previous = position
	s.previousSet = true
}

// PreviousContext returns the previous-context target without moving state.
func (s *JumpState) PreviousContext(linewise bool) (JumpTarget, bool) {
	if !s.previousSet {
		return JumpTarget{}, false
	}
	return JumpTarget{Position: s.previous, Linewise: linewise}, true
}

// moveContext records a jump from the current location to destination. The
// source becomes the previous-context mark, which gives repeated “ and ”
// the same useful toggle behavior as Vim.
func (s *JumpState) moveContext(from, destination JumpPosition) {
	if !from.Equal(destination) {
		s.previous = from
		s.previousSet = true
	}
	s.current = destination
	s.currentSet = true
}

// JumpToMark resolves and moves to a local mark using the current position as
// the source of the previous-context mark. The caller should call SetCurrent
// after ordinary cursor motions so this state remains synchronized.
func (s *JumpState) JumpToMark(name rune, linewise bool) (JumpTarget, bool) {
	target, ok := s.MarkTarget(name, linewise)
	if !ok {
		return JumpTarget{}, false
	}
	if s.currentSet {
		s.moveContext(s.current, target.Position)
	} else {
		s.current = target.Position
		s.currentSet = true
	}
	return target, true
}

// JumpToMarkFrom is the explicit-source variant used by integrations that do
// not keep ordinary cursor motions in the helper state.
func (s *JumpState) JumpToMarkFrom(current JumpPosition, name rune, linewise bool) (JumpTarget, bool) {
	s.SetCurrent(current)
	return s.JumpToMark(name, linewise)
}

// JumpToPrevious resolves and moves to the previous exact or linewise
// context mark. A successful move swaps the current and previous positions,
// so repeated context jumps toggle between the two locations.
func (s *JumpState) JumpToPrevious(linewise bool) (JumpTarget, bool) {
	if !s.previousSet {
		return JumpTarget{}, false
	}
	target := JumpTarget{Position: s.previous, Linewise: linewise}
	if s.currentSet {
		s.moveContext(s.current, target.Position)
	} else {
		s.current = target.Position
		s.currentSet = true
	}
	return target, true
}

// JumpToPreviousFrom is the explicit-source variant of JumpToPrevious.
func (s *JumpState) JumpToPreviousFrom(current JumpPosition, linewise bool) (JumpTarget, bool) {
	s.SetCurrent(current)
	return s.JumpToPrevious(linewise)
}

// RecordJump appends a visited position to the jump list. Recording after a
// jump is the simplest integration: the current list entry is the location
// returned by Ctrl-O/Ctrl-I and ordinary motions do not enter this list. If
// the caller has traversed backwards, a new jump discards the forward tail,
// matching Vim's jump-list behavior.
func (s *JumpState) RecordJump(position JumpPosition) {
	s.init()
	if len(s.jumps) > 0 && s.jumpIndex >= 0 && s.jumps[s.jumpIndex].Equal(position) {
		s.jumps[s.jumpIndex] = position
		s.SetCurrent(position)
		return
	}
	if s.jumpIndex >= 0 && s.jumpIndex < len(s.jumps)-1 {
		s.jumps = append([]JumpPosition(nil), s.jumps[:s.jumpIndex+1]...)
	}
	s.jumps = append(s.jumps, position)
	if len(s.jumps) > s.jumpLimit {
		drop := len(s.jumps) - s.jumpLimit
		s.jumps = append([]JumpPosition(nil), s.jumps[drop:]...)
	}
	s.jumpIndex = len(s.jumps) - 1
	s.SetCurrent(position)
}

// RecordJumpTransition records both ends of a jump. It is convenient when a
// caller handles a jump atomically and wants Ctrl-O to return to its source.
func (s *JumpState) RecordJumpTransition(from, destination JumpPosition) {
	s.init()
	if len(s.jumps) == 0 || s.jumpIndex < 0 || s.jumpIndex >= len(s.jumps) || !s.jumps[s.jumpIndex].Equal(from) {
		s.RecordJump(from)
	}
	s.RecordJump(destination)
	s.moveContext(from, destination)
}

// JumpList returns a copy of the recorded positions in oldest-to-newest
// order.
func (s *JumpState) JumpList() []JumpPosition {
	return append([]JumpPosition(nil), s.jumps...)
}

// JumpIndex returns the current zero-based jump-list index, or -1 when empty.
func (s *JumpState) JumpIndex() int {
	s.init()
	return s.jumpIndex
}

func (s *JumpState) traverseJump(delta int) (JumpPosition, bool) {
	s.init()
	next := s.jumpIndex + delta
	if next < 0 || next >= len(s.jumps) {
		return JumpPosition{}, false
	}
	from := s.current
	fromSet := s.currentSet
	s.jumpIndex = next
	destination := s.jumps[next]
	if fromSet {
		s.moveContext(from, destination)
	} else {
		s.SetCurrent(destination)
	}
	return destination, true
}

// PreviousJump implements Ctrl-O. It never appends a new jump entry.
func (s *JumpState) PreviousJump() (JumpPosition, bool) { return s.traverseJump(-1) }

// NextJump implements Ctrl-I (and the Vim-normal Tab alias).
func (s *JumpState) NextJump() (JumpPosition, bool) { return s.traverseJump(1) }

// JumpBack and JumpForward are readable aliases for integrations that name
// the bindings by direction rather than by Vim's Ctrl-O/Ctrl-I keys.
func (s *JumpState) JumpBack() (JumpPosition, bool)    { return s.PreviousJump() }
func (s *JumpState) JumpForward() (JumpPosition, bool) { return s.NextJump() }

// RecordInsert stores the position where the last Insert session stopped.
// This is the position used by gi, not necessarily the position at which the
// session began (after typing, Vim's cursor is normally one rune farther on).
func (s *JumpState) RecordInsert(position JumpPosition) {
	s.lastInsert = position
	s.lastInsertSet = true
}

// LastInsert returns the position used by gi.
func (s *JumpState) LastInsert() (JumpPosition, bool) {
	if !s.lastInsertSet {
		return JumpPosition{}, false
	}
	return s.lastInsert, true
}

// RecordChange appends a location to the change list. New edits made after
// g; or g, discard the traversed-forward tail.
func (s *JumpState) RecordChange(position JumpPosition) {
	s.init()
	if s.changeIndex >= 0 && s.changeIndex < len(s.changes)-1 {
		s.changes = append([]JumpPosition(nil), s.changes[:s.changeIndex+1]...)
	}
	s.changes = append(s.changes, position)
	if len(s.changes) > s.changeLimit {
		drop := len(s.changes) - s.changeLimit
		s.changes = append([]JumpPosition(nil), s.changes[drop:]...)
	}
	s.changeIndex = len(s.changes) - 1
	s.SetCurrent(position)
}

// ChangeList returns a copy of the recorded positions in oldest-to-newest
// order.
func (s *JumpState) ChangeList() []JumpPosition {
	return append([]JumpPosition(nil), s.changes...)
}

// ChangeIndex returns the current zero-based change-list index, or -1 when
// empty.
func (s *JumpState) ChangeIndex() int {
	s.init()
	return s.changeIndex
}

func (s *JumpState) traverseChange(delta int) (JumpPosition, bool) {
	s.init()
	next := s.changeIndex + delta
	if next < 0 || next >= len(s.changes) {
		return JumpPosition{}, false
	}
	from := s.current
	fromSet := s.currentSet
	s.changeIndex = next
	destination := s.changes[next]
	if fromSet {
		s.moveContext(from, destination)
	} else {
		s.SetCurrent(destination)
	}
	return destination, true
}

// PreviousChange implements g;.
func (s *JumpState) PreviousChange() (JumpPosition, bool) { return s.traverseChange(-1) }

// NextChange implements g,.
func (s *JumpState) NextChange() (JumpPosition, bool) { return s.traverseChange(1) }

// ChangeBack and ChangeForward are readable aliases for the Vim bindings.
func (s *JumpState) ChangeBack() (JumpPosition, bool)    { return s.PreviousChange() }
func (s *JumpState) ChangeForward() (JumpPosition, bool) { return s.NextChange() }
