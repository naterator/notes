//go:build !plan9

package tui

// MacroPlayback is one bounded invocation of a recorded macro. Keys are
// editor key tokens (for example "h", "ctrl+r", or "esc") and are left
// uninterpreted so the Editor's existing key grammar remains the single
// source of behavior when it consumes them.
type MacroPlayback struct {
	Register rune
	Keys     []string
	Repeat   int
	Depth    int
}

const (
	// These caps prevent a malformed or recursive macro from monopolizing the
	// TUI event loop. They are deliberately finite even when a caller supplies
	// a very large count before @.
	DefaultMacroKeyLimit     = 10_000
	DefaultMacroRepeatLimit  = 1_000
	DefaultMacroRecursionCap = 20
)

// MacroState is the editor-local state for Vim's q/@/@@ grammar. It has no
// dependency on Editor: the caller starts/stops a recording, passes each
// consumed key to AppendKey, and asks for a bounded MacroPlayback when it
// handles @ or @@.
//
// The zero value is usable. NewMacroState makes the default limits explicit.
type MacroState struct {
	registers [26][]string
	set       [26]bool

	recording      bool
	recordingIndex int
	recordingName  rune
	recordingKeys  []string

	lastRegister    rune
	lastRegisterSet bool

	playbackDepth int
	keyLimit      int
	repeatLimit   int
	depthLimit    int
}

// NewMacroState returns a state with bounded recording and playback limits.
func NewMacroState() MacroState {
	return MacroState{
		keyLimit:    DefaultMacroKeyLimit,
		repeatLimit: DefaultMacroRepeatLimit,
		depthLimit:  DefaultMacroRecursionCap,
	}
}

// NewMacroStateWithLimits is useful for focused tests and for callers that
// need tighter resource bounds. Non-positive limits keep their defaults.
func NewMacroStateWithLimits(keyLimit, repeatLimit, depthLimit int) MacroState {
	s := NewMacroState()
	if keyLimit > 0 {
		s.keyLimit = keyLimit
	}
	if repeatLimit > 0 {
		s.repeatLimit = repeatLimit
	}
	if depthLimit > 0 {
		s.depthLimit = depthLimit
	}
	return s
}

func (s *MacroState) init() {
	if s.keyLimit <= 0 {
		s.keyLimit = DefaultMacroKeyLimit
	}
	if s.repeatLimit <= 0 {
		s.repeatLimit = DefaultMacroRepeatLimit
	}
	if s.depthLimit <= 0 {
		s.depthLimit = DefaultMacroRecursionCap
	}
}

func macroRegister(name rune) (index int, canonical rune, ok bool) {
	switch {
	case name >= 'a' && name <= 'z':
		return int(name - 'a'), name, true
	case name >= 'A' && name <= 'Z':
		return int(name - 'A'), name + ('a' - 'A'), true
	default:
		return 0, 0, false
	}
}

// Start begins q{register}. Lowercase names replace a register; uppercase
// names append to the corresponding lowercase register, matching Vim's qA
// append form. Starting while another recording is active is rejected so the
// caller cannot accidentally lose the original recording.
func (s *MacroState) Start(name rune) bool {
	s.init()
	index, canonical, ok := macroRegister(name)
	if !ok || s.recording {
		return false
	}
	keys := []string(nil)
	if name >= 'A' && name <= 'Z' && s.set[index] {
		keys = append(keys, s.registers[index]...)
	}
	s.recording = true
	s.recordingIndex = index
	s.recordingName = canonical
	s.recordingKeys = keys
	return true
}

// Stop ends q recording and publishes the captured keys to its register.
// Empty recordings are valid and replace/append an empty macro just as Vim
// does. Stop returns false when no recording was active.
func (s *MacroState) Stop() bool {
	if !s.recording {
		return false
	}
	s.registers[s.recordingIndex] = append([]string(nil), s.recordingKeys...)
	s.set[s.recordingIndex] = true
	s.lastRegister = s.recordingName
	s.lastRegisterSet = true
	s.recording = false
	s.recordingIndex = 0
	s.recordingName = 0
	s.recordingKeys = nil
	return true
}

// Recording reports the currently recorded lowercase register.
func (s *MacroState) Recording() (rune, bool) {
	if !s.recording {
		return 0, false
	}
	return s.recordingName, true
}

// RecordedKeys returns the keys captured so far, or nil when idle.
func (s *MacroState) RecordedKeys() []string {
	if !s.recording {
		return nil
	}
	return append([]string(nil), s.recordingKeys...)
}

// AppendKey adds one already-decoded key token to the active recording. The
// q used to stop recording should be handled by the caller as Stop rather
// than passed here.
func (s *MacroState) AppendKey(key string) bool {
	s.init()
	if !s.recording || key == "" || len(s.recordingKeys) >= s.keyLimit {
		return false
	}
	s.recordingKeys = append(s.recordingKeys, key)
	return true
}

// Macro returns a copy of a recorded macro. Uppercase names address the same
// lowercase register, as they do for @ playback.
func (s *MacroState) Macro(name rune) ([]string, bool) {
	index, _, ok := macroRegister(name)
	if !ok || !s.set[index] {
		return nil, false
	}
	return append([]string(nil), s.registers[index]...), true
}

// LastRegister returns the register used by the last completed recording or
// playback. It is the register addressed by @@.
func (s *MacroState) LastRegister() (rune, bool) {
	if !s.lastRegisterSet {
		return 0, false
	}
	return s.lastRegister, true
}

// BeginPlayback starts one bounded @ invocation. The returned Keys slice is a
// copy and may be queued or iterated by the caller. Nested @ invocations must
// call EndPlayback when their queue drains; the depth cap then prevents
// runaway recursive macros.
func (s *MacroState) BeginPlayback(name rune, count int) (MacroPlayback, bool) {
	s.init()
	index, canonical, ok := macroRegister(name)
	if !ok || !s.set[index] || s.playbackDepth >= s.depthLimit {
		return MacroPlayback{}, false
	}
	if count <= 0 {
		count = 1
	}
	if count > s.repeatLimit {
		count = s.repeatLimit
	}
	s.playbackDepth++
	s.lastRegister = canonical
	s.lastRegisterSet = true
	return MacroPlayback{
		Register: canonical,
		Keys:     append([]string(nil), s.registers[index]...),
		Repeat:   count,
		Depth:    s.playbackDepth,
	}, true
}

// RepeatLast starts @@ with the last recorded or played register.
func (s *MacroState) RepeatLast(count int) (MacroPlayback, bool) {
	if !s.lastRegisterSet {
		return MacroPlayback{}, false
	}
	return s.BeginPlayback(s.lastRegister, count)
}

// EndPlayback closes the most recent BeginPlayback scope. It is idempotent at
// depth zero so an aborted or empty playback queue cannot underflow state.
func (s *MacroState) EndPlayback() {
	if s.playbackDepth > 0 {
		s.playbackDepth--
	}
}

// PlaybackDepth reports the active nesting depth.
func (s *MacroState) PlaybackDepth() int { return s.playbackDepth }
