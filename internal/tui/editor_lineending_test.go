//go:build !plan9

package tui

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// namedKey builds the key press for a keyName-style name such as "esc",
// "shift+left", "ctrl+r" or a single printable character.
func namedKey(name string) tea.KeyPressMsg {
	codes := map[string]rune{
		"esc": tea.KeyEscape, "enter": tea.KeyEnter, "backspace": tea.KeyBackspace,
		"delete": tea.KeyDelete, "tab": tea.KeyTab, "left": tea.KeyLeft,
		"right": tea.KeyRight, "up": tea.KeyUp, "down": tea.KeyDown,
		"home": tea.KeyHome, "end": tea.KeyEnd,
	}
	if base, ok := strings.CutPrefix(name, "shift+"); ok {
		return tea.KeyPressMsg{Code: codes[base], Mod: tea.ModShift}
	}
	if base, ok := strings.CutPrefix(name, "ctrl+"); ok {
		return tea.KeyPressMsg{Code: []rune(base)[0], Mod: tea.ModCtrl}
	}
	if name == "space" {
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	if code, ok := codes[name]; ok {
		return tea.KeyPressMsg{Code: code}
	}
	return tea.KeyPressMsg{Code: []rune(name)[0], Text: name}
}

// pasteKey is a pseudo-key in differential runs: it pastes text with every
// kind of line break instead of pressing a key.
const pasteKey = "<paste>"

// Key pools by mode. Choosing from the pool for the current mode reaches
// states such as an edit inside a Visual selection far more often than
// uniformly random keys do.
var (
	normalKeys = strings.Fields("h j k l w b e W B E 0 ^ $ { } + - _ | G g f F t T ; , x X s S ~ J > < d c y p P o O A a i I D C Y u ctrl+r v V v V . r 2 3 q enter ctrl+d ctrl+u")
	visualKeys = strings.Fields("h j k l w b e W E 0 $ { } | G g f t ; o O x X d D c C s S R y Y p P u U ~ J > < r v V esc . i A ctrl+r q 2")
	insertKeys = strings.Fields("q Z tab enter enter backspace delete left right up down home end ctrl+w ctrl+u esc esc " + pasteKey)
	// charKeys follow r, f, F, t and T; most occur in the seed notes.
	charKeys        = strings.Fields("e o i l ( ) , space q")
	tradKeys        = strings.Fields("shift+left shift+right shift+down shift+up shift+home shift+end ctrl+k ctrl+u ctrl+e ctrl+a")
	lineEndingSeeds = []string{
		"# Title\n\nBody line one\n  indented two\n\nlast\n",
		"# Title\nno final newline",
		"a\n\n\nb\n",
		"\n",
		"x\n",
		"one\ttab\nAB cd\n\n- [ ] item\n",
		"- item (one), two\n  - nested(x)  \n\tdeep, last\n\npara a\npara b",
	}
)

// keyPool returns the keys worth pressing next in e's current mode.
func keyPool(e *Editor) []string {
	switch {
	case e.AwaitingChar():
		return charKeys
	case e.inVisual():
		return visualKeys
	case e.Mode == "INSERT" || e.Mode == "ENTRY":
		if e.Flavor == "traditional" {
			return append(append([]string{}, insertKeys...), tradKeys...)
		}
		return insertKeys
	}
	return normalKeys
}

// lfOffset maps a position in a CRLF buffer to the same position in its LF
// copy by discounting the carriage returns before it.
func lfOffset(text []rune, pos int) int {
	n := pos
	for i := 0; i < pos && i < len(text); i++ {
		if text[i] == '\r' {
			n--
		}
	}
	return n
}

// runLineEndingDifferential presses the same keys in an LF note and its CRLF
// copy. After every key both must hold the same text apart from line endings,
// the same cursor and the same textarea row and scroll, and the CRLF copy must
// still use only CRLF. No key may edit the buffer while a Visual selection
// stays active. It returns a description of the first difference.
//
// choose picks key i from the pool for the CRLF editor's mode; ok=false ends
// the run.
func runLineEndingDifferential(flavor, seed string, choose func(i int, pool []string) (string, bool)) string {
	lf := NewEditor(flavor, seed)
	cr := NewEditor(flavor, strings.ReplaceAll(seed, "\n", "\r\n"))
	lf.SetSize(30, 6)
	cr.SetSize(30, 6)
	var keys []string
	inSelection, selectionText := false, "" // CRLF buffer when the selection began
	for i := 0; ; i++ {
		k, ok := choose(i, keyPool(&cr))
		if !ok {
			return ""
		}
		keys = append(keys, k)
		if k == pasteKey {
			for _, e := range []*Editor{&lf, &cr} {
				if e.Mode == "INSERT" || e.Mode == "ENTRY" {
					e.Paste("p1\np2\r\np3\rp4")
				}
			}
		} else {
			lf.Handle(namedKey(k))
			cr.Handle(namedKey(k))
		}
		cv := cr.Value()
		visual := cr.Mode == "VISUAL" || cr.Mode == "VISUAL_LINE"
		if visual && !inSelection {
			selectionText = cv
		}
		inSelection = visual
		problem := ""
		switch {
		case strings.ReplaceAll(cv, "\r\n", "\n") != lf.Value():
			problem = "text differs"
		case strings.Count(cv, "\r") != strings.Count(cv, "\r\n") || strings.Count(cv, "\n") != strings.Count(cv, "\r\n"):
			problem = "CRLF note gained a bare CR or LF"
		case lfOffset(cr.Text, cr.Pos) != lf.Pos:
			problem = "cursor differs"
		case visual && cv != selectionText:
			// An edit with a selection still active leaves its anchor pointing
			// into the old text.
			problem = "buffer edited inside a Visual selection"
		case cr.Mode != lf.Mode:
			problem = "mode differs"
		case cr.Area.Line() != lf.Area.Line() || cr.Area.Column() != lf.Area.Column() || cr.Area.ScrollYOffset() != lf.Area.ScrollYOffset():
			problem = "display differs"
		}
		if problem != "" {
			return fmt.Sprintf("%s after %v\n LF:   %q pos %d\n CRLF: %q pos %d", problem, keys, lf.Value(), lf.Pos, cv, cr.Pos)
		}
	}
}

// fixedKeys replays a recorded key sequence, ignoring the pool.
func fixedKeys(keys ...string) func(int, []string) (string, bool) {
	return func(i int, _ []string) (string, bool) {
		if i >= len(keys) {
			return "", false
		}
		return keys[i], true
	}
}

// TestEditorCRLFMatchesLFDifferential guards the CRLF fix as a whole: random
// key sequences, including visual commands, undo, dot-repeat and paste, must
// behave the same in a CRLF note as in its LF copy. FuzzEditorCRLFMatchesLF
// explores further with `go test -fuzz`.
func TestEditorCRLFMatchesLFDifferential(t *testing.T) {
	// The race detector slows each render about tenfold and adds little to
	// this single-goroutine check, so CI's -race run uses fewer sequences.
	sequences := 120
	if testing.Short() || raceEnabled {
		sequences = 30
	}
	for _, flavor := range []string{"vim", "traditional"} {
		rng := rand.New(rand.NewSource(20261202))
		for i := range sequences {
			seed := lineEndingSeeds[i%len(lineEndingSeeds)]
			choose := func(step int, pool []string) (string, bool) {
				return pool[rng.Intn(len(pool))], step < 40
			}
			if problem := runLineEndingDifferential(flavor, seed, choose); problem != "" {
				t.Fatalf("%s seed %q: %s", flavor, seed, problem)
			}
		}
	}
}

func FuzzEditorCRLFMatchesLF(f *testing.F) {
	f.Add(uint8(2), true, []byte{19, 23, 10, 3, 9, 30})
	f.Add(uint8(0), false, []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12})
	f.Add(uint8(1), true, []byte("vjdVkpuU~.rxo"))
	f.Add(uint8(2), false, []byte("VuXdcpP~rq"))
	f.Fuzz(func(t *testing.T, seedIndex uint8, vim bool, input []byte) {
		if len(input) > 200 {
			input = input[:200]
		}
		flavor := "traditional"
		if vim {
			flavor = "vim"
		}
		seed := lineEndingSeeds[int(seedIndex)%len(lineEndingSeeds)]
		choose := func(i int, pool []string) (string, bool) {
			if i >= len(input) {
				return "", false
			}
			return pool[int(input[i])%len(pool)], true
		}
		if problem := runLineEndingDifferential(flavor, seed, choose); problem != "" {
			t.Fatalf("%s seed %q: %s", flavor, seed, problem)
		}
	})
}

// Regression: u in Visual mode used to run undo with the selection still
// active, so the following d deleted lines chosen by a stale anchor, and the
// LF and CRLF copies lost different lines.
func TestEditorVisualUndoKeyDoesNotLeaveStaleAnchor(t *testing.T) {
	for _, seq := range [][]string{
		strings.Fields("I r D . esc V u d"),
		strings.Fields("down esc V b x c"),
	} {
		for _, flavor := range []string{"vim", "traditional"} {
			if problem := runLineEndingDifferential(flavor, "a\n\n\nb\n# Title\n\nBody line one\n", fixedKeys(seq...)); problem != "" {
				t.Errorf("%s: %s", flavor, problem)
			}
		}
	}
}

func TestEditorDisplaysSanitizedRunesAsPlaceholders(t *testing.T) {
	// Bubbles drops these runes from its display, which shifted the cursor one
	// column right per rune and made every key take the SetValue slow path.
	for _, tc := range []struct{ raw, shown string }{
		{"\x1b", "␛"}, {"\f", "␌"}, {"\x00", "␀"}, {"\x7f", "␡"},
		{"\u0085", "␦"}, {"�", "␦"}, {"\r", "␍"},
	} {
		e := NewEditor("vim", "ab"+tc.raw+"cdef\nnext\n")
		e.SetSize(40, 10)
		e.Handle(namedKey("$"))
		if want := "ab" + tc.shown + "cdef\nnext\n"; e.Area.Value() != want {
			t.Errorf("%q: display %q, want %q", tc.raw, e.Area.Value(), want)
		}
		line := []rune(strings.Split(e.Area.Value(), "\n")[e.Area.Line()])
		if col := e.Area.Column(); e.Text[e.Pos] != 'f' || col >= len(line) || line[col] != 'f' {
			t.Errorf("%q: editor cursor on %q, textarea cursor at column %d of %q", tc.raw, e.Text[e.Pos], col, string(line))
		}
		if e.Value() != "ab"+tc.raw+"cdef\nnext\n" {
			t.Errorf("%q: buffer changed to %q", tc.raw, e.Value())
		}
	}
}

func TestEditorRevisionTracksBufferChangesOnly(t *testing.T) {
	e := NewEditor("vim", "alpha beta\n")
	rev := e.Revision()
	for _, k := range strings.Fields("w l v e y esc") {
		e.Handle(namedKey(k))
	}
	if e.Revision() != rev {
		t.Fatalf("motions and yank changed the revision")
	}
	e.Handle(namedKey("x"))
	if e.Revision() == rev {
		t.Fatalf("x did not change the revision")
	}
	rev = e.Revision()
	e.UndoEdit()
	if e.Revision() == rev {
		t.Fatalf("undo did not change the revision")
	}
	if e.Paste("") {
		t.Fatalf("empty paste reported a change")
	}
}
