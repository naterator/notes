//go:build !plan9

package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestExSubstitutionRangeCapturesAndSingleUndo(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	const original = "café café\r\ncafé café\r\nCAFE café\r\n"
	m.Editor.replaceText(original, 0)
	if err := m.startSubstitution(2, 3, exSubstitution{`\(café\)`, `\1-&\rnext`}, "gI"); err != nil {
		t.Fatal(err)
	}
	const want = "café café\r\ncafé-café\r\nnext café-café\r\nnext\r\nCAFE café-café\r\nnext\r\n"
	if got := m.Editor.Value(); got != want || !m.Dirty {
		t.Fatalf("substitution = %q, dirty=%t, want %q", got, m.Dirty, want)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("one undo restored %q, want %q", got, original)
	}
}

func TestExSubstitutionConfirmationAndRejectedSyntax(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	const original = "foo foo\nfoo foo"
	m.Editor.replaceText(original, 0)
	for _, sub := range []exSubstitution{{`foo\@=`, `ok`}, {`foo`, `trailing\`}, {`foo`, `\a`}} {
		if err := m.startSubstitution(1, 2, sub, "g"); err == nil || m.Editor.Value() != original || m.Dirty || m.Overlay != "" {
			t.Fatalf("invalid substitution %+v produced error %v, text %q", sub, err, m.Editor.Value())
		}
	}
	if err := m.startSubstitution(1, 2, exSubstitution{"foo", "yes"}, "gc"); err != nil {
		t.Fatal(err)
	}
	if m.Overlay != "substitute" || !strings.Contains(m.View().Content, "replace with yes") {
		t.Fatal("confirmation prompt is not visible")
	}
	press(m, 'n', "n", 0)
	press(m, 'y', "y", 0)
	press(m, 'q', "q", 0)
	if got := m.Editor.Value(); got != "foo yes\nfoo foo" || m.Overlay != "" {
		t.Fatalf("confirm-and-stop = %q, overlay %q", got, m.Overlay)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("confirmation did not produce one undo change: %q", got)
	}
}

func TestExSubstitutionStaysWithinLogicalLines(t *testing.T) {
	const original = "a  b\r\n\r\ncd\r\nef\r\n"
	for _, tc := range []struct {
		name, pattern, replacement, want string
	}{
		{name: "whitespace", pattern: `\s\+`, replacement: " ", want: "a b\r\n\r\ncd\r\nef\r\n"},
		{name: "dot", pattern: `.`, replacement: "x", want: "xxxx\r\n\r\nxx\r\nxx\r\n"},
		{name: "negated class", pattern: `[^a]`, replacement: "x", want: "axxx\r\n\r\nxx\r\nxx\r\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.focus("editor")
			m.Editor.replaceText(original, 0)
			m.Dirty = false
			if err := m.startSubstitution(1, 4, exSubstitution{tc.pattern, tc.replacement}, "g"); err != nil {
				t.Fatal(err)
			}
			if got := m.Editor.Value(); got != tc.want || !m.Dirty {
				t.Fatalf("substitution = %q, dirty=%t, want %q", got, m.Dirty, tc.want)
			}
			if err := m.save(); err != nil {
				t.Fatal(err)
			}
			assertNoteBytes(t, m, "question.md", tc.want)
			press(m, 'u', "u", 0)
			if got := m.Editor.Value(); got != original {
				t.Fatalf("one undo restored %q, want %q", got, original)
			}
		})
	}
}

func TestExSubstitutionAnchorsCapturesMixedEndingsAndRanges(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	const original = "café\r\n\r\nnaïve\nend"
	// Initialize through the real editor so newline detection matches opening
	// this source as a note (replaceText does not update editor.newline).
	m.Editor = ptrEditor(NewEditor("vim", original))
	m.Dirty = false
	if err := m.startSubstitution(1, 2, exSubstitution{`^\(.*\)$`, `[\1]`}, "g"); err != nil {
		t.Fatal(err)
	}
	const want = "[café]\r\n[]\r\nnaïve\nend"
	if got := m.Editor.Value(); got != want {
		t.Fatalf("anchored range substitution = %q, want %q", got, want)
	}
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	assertNoteBytes(t, m, "question.md", want)
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("one undo restored %q, want %q", got, original)
	}

	// Non-global applies once per line, and explicit replacement breaks use
	// each line's own ending while leaving an unterminated final line alone.
	m.Editor.replaceText("x x\r\nx x\r\nlast", 0)
	m.Dirty = false
	if err := m.startSubstitution(1, 3, exSubstitution{`x`, `y`}, ""); err != nil {
		t.Fatal(err)
	}
	if got, want := m.Editor.Value(), "y x\r\ny x\r\nlast"; got != want {
		t.Fatalf("non-global substitution = %q, want %q", got, want)
	}
	press(m, 'u', "u", 0)
	if err := m.startSubstitution(2, 2, exSubstitution{`\(\w\+\) \(\w\+\)`, `\2\r\1`}, ""); err != nil {
		t.Fatal(err)
	}
	if got, want := m.Editor.Value(), "x x\r\nx\r\nx\r\nlast"; got != want {
		t.Fatalf("ranged replacement break substitution = %q, want %q", got, want)
	}
	press(m, 'u', "u", 0)
	if err := m.startSubstitution(3, 3, exSubstitution{`last`, `a\rb`}, ""); err != nil {
		t.Fatal(err)
	}
	if got, want := m.Editor.Value(), "x x\r\nx x\r\na\r\nb"; got != want {
		t.Fatalf("unterminated-line replacement break substitution = %q, want %q", got, want)
	}
}

// limitFixtureText fills to an exact byte size with short lines so near-limit
// tests do not repeatedly wrap one multi-megabyte line under the race detector.
func limitFixtureText(prefix string, size int) string {
	if len(prefix) > size {
		panic("limit fixture prefix exceeds requested size")
	}
	const line = "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"
	var b strings.Builder
	b.Grow(size)
	b.WriteString(prefix)
	for remaining := size - len(prefix); remaining > 0; {
		take := min(remaining, len(line))
		b.WriteString(line[:take])
		remaining -= take
		if remaining > 0 {
			b.WriteByte('\n')
			remaining--
		}
	}
	return b.String()
}

func substitutionLimitText(prefix string, size int) string {
	return limitFixtureText(prefix, size)
}

// substitutionLimitModel assigns a near-limit fixture directly to avoid an
// extra full-buffer render before the operation under test.
func substitutionLimitModel(t *testing.T, content string) *Model {
	t.Helper()
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.Text = []rune(content)
	m.Editor.Pos = 0
	m.Editor.Undo, m.Editor.Redo = nil, nil
	m.Editor.undoBytes, m.Editor.redoBytes = 0, 0
	m.Editor.rev++
	m.Editor.displayCacheSet = false
	m.Dirty = false
	return m
}

func TestExSubstitutionRejectsOversizedResultAtomically(t *testing.T) {
	original := substitutionLimitText("a\nb\n", maxEditable-1)
	m := substitutionLimitModel(t, original)
	m.Editor.Undo = []editorSnapshot{{Text: "older", Pos: 0}}
	m.Editor.undoBytes = len("older")
	m.Editor.Redo = []editorSnapshot{{Text: "redo", Pos: 0}}
	m.Editor.redoBytes = len("redo")
	if err := m.startSubstitution(1, 1, exSubstitution{"a", "abc"}, ""); err == nil || !strings.Contains(err.Error(), "2 MiB") || !strings.Contains(err.Error(), "limit") {
		t.Fatalf("oversized substitution error = %v, want visible 2 MiB limit", err)
	}
	if got := m.Editor.Value(); got != original || len(got) != maxEditable-1 {
		t.Fatalf("rejected substitution changed buffer: len=%d", len(got))
	}
	if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != "older" || m.Editor.undoBytes != len("older") ||
		len(m.Editor.Redo) != 1 || m.Editor.Redo[0].Text != "redo" || m.Editor.redoBytes != len("redo") || m.Dirty {
		t.Fatalf("rejected substitution changed history/dirty: undo=%d/%d redo=%d/%d dirty=%t", len(m.Editor.Undo), m.Editor.undoBytes, len(m.Editor.Redo), m.Editor.redoBytes, m.Dirty)
	}
}

func TestExSubstitutionExactByteLimitAndMultibyte(t *testing.T) {
	for _, tc := range []struct {
		name, replacement string
		originalSize      int
		wantSize          int
		save, undo        bool
		wantErr           bool
	}{
		{name: "ascii exact fit", replacement: "ab", originalSize: maxEditable - 1, wantSize: maxEditable, save: true, undo: true},
		{name: "multibyte exact fit", replacement: "éé", originalSize: maxEditable - 3, wantSize: maxEditable},
		{name: "multibyte one byte over", replacement: "éé", originalSize: maxEditable - 2, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := substitutionLimitText("a\nb\n", tc.originalSize)
			m := substitutionLimitModel(t, original)
			err := m.startSubstitution(1, 1, exSubstitution{"a", tc.replacement}, "")
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), "2 MiB") {
					t.Fatalf("oversized multibyte substitution error = %v", err)
				}
				if got := m.Editor.Value(); got != original || m.Dirty || len(m.Editor.Undo) != 0 {
					t.Fatalf("rejected multibyte substitution changed state: len=%d dirty=%t undo=%d", len(got), m.Dirty, len(m.Editor.Undo))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := m.Editor.Value()
			if len(got) != tc.wantSize || len(got) != maxEditable {
				t.Fatalf("result size = %d, want exact limit %d", len(got), maxEditable)
			}
			if tc.save {
				if err := m.save(); err != nil {
					t.Fatalf("exact-fit note did not save: %v", err)
				}
				assertNoteBytes(t, m, "question.md", got)
			}
			if tc.undo {
				press(m, 'u', "u", 0)
				if m.Editor.Value() != original {
					t.Fatal("exact-fit substitution did not undo in one step")
				}
			}
		})
	}
}

func TestExSubstitutionOverLimitExpansionDoesNotExpandEveryMatch(t *testing.T) {
	// A near-limit multi-line note with a short pattern and long replacement
	// would allocate roughly 2 GiB of expanded strings if every match expanded
	// before the aggregate check.
	body := limitFixtureText("a\nb\n", maxEditable)
	m := substitutionLimitModel(t, body)
	replacement := strings.Repeat("z", 2048)
	start := time.Now()
	if _, _, _, err := m.prepareSubstitution(1, 2000000, exSubstitution{".", replacement}, "g"); err == nil || !strings.Contains(err.Error(), "2 MiB") {
		t.Fatalf("oversized expansion error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("oversized expansion check took %s", elapsed)
	}
	if got := m.Editor.Value(); got != body || m.Dirty || len(m.Editor.Undo) != 0 {
		t.Fatalf("rejected expansion changed editor state: len=%d dirty=%t undo=%d", len(got), m.Dirty, len(m.Editor.Undo))
	}
}

func TestExSubstitutionConfirmationHonorsAggregateByteLimit(t *testing.T) {
	original := substitutionLimitText("a\na\n", maxEditable-1)
	m := substitutionLimitModel(t, original)
	m.Editor.Undo = []editorSnapshot{{Text: "older", Pos: 0}}
	m.Editor.undoBytes = len("older")
	m.Editor.Redo = []editorSnapshot{{Text: "redo", Pos: 0}}
	m.Editor.redoBytes = len("redo")
	if err := m.startSubstitution(1, 2, exSubstitution{"a", "ab"}, "gc"); err != nil {
		t.Fatal(err)
	}
	if m.Overlay != "substitute" {
		t.Fatalf("confirmation overlay = %q", m.Overlay)
	}
	press(m, 'a', "a", 0)
	if m.Editor.Value() != original || m.Dirty || m.Overlay != "" || !strings.Contains(m.Message, "2 MiB") {
		t.Fatalf("oversized confirmation applied: overlay=%q dirty=%t message=%q len=%d", m.Overlay, m.Dirty, m.Message, len(m.Editor.Value()))
	}
	if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != "older" || m.Editor.undoBytes != len("older") ||
		len(m.Editor.Redo) != 1 || m.Editor.Redo[0].Text != "redo" || m.Editor.redoBytes != len("redo") {
		t.Fatalf("rejected confirmation changed history: undo=%d/%d redo=%d/%d", len(m.Editor.Undo), m.Editor.undoBytes, len(m.Editor.Redo), m.Editor.redoBytes)
	}

	// Accepting only one of the two matches fits the exact byte limit.
	if err := m.startSubstitution(1, 2, exSubstitution{"a", "ab"}, "gc"); err != nil {
		t.Fatal(err)
	}
	press(m, 'y', "y", 0)
	press(m, 'n', "n", 0)
	want := substitutionLimitText("ab\na\n", maxEditable)
	if got := m.Editor.Value(); got != want || len(got) != maxEditable || !m.Dirty || m.Overlay != "" {
		t.Fatalf("accepted subset = len %d, dirty=%t overlay=%q", len(got), m.Dirty, m.Overlay)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatal("accepted confirmation did not undo in one step")
	}
}

func TestExSubstitutionConfirmationRejectsWholeOverLimitAggregate(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []rune
	}{
		{name: "y then y", keys: []rune{'y', 'y'}},
		{name: "y then a", keys: []rune{'y', 'a'}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			original := substitutionLimitText("a\nb\n", maxEditable-1)
			m := substitutionLimitModel(t, original)
			m.Editor.Undo = []editorSnapshot{{Text: "older", Pos: 0}}
			m.Editor.undoBytes = len("older")
			m.Editor.Redo = []editorSnapshot{{Text: "redo", Pos: 0}}
			m.Editor.redoBytes = len("redo")
			if err := m.startSubstitution(1, 2, exSubstitution{`[ab]`, `xx`}, "gc"); err != nil {
				t.Fatal(err)
			}
			if m.Overlay != "substitute" {
				t.Fatalf("confirmation overlay = %q", m.Overlay)
			}
			press(m, tc.keys[0], string(tc.keys[0]), 0)
			if m.Editor.Value() != original || m.Dirty || m.Overlay != "substitute" {
				t.Fatalf("first acceptance applied early or closed confirmation: overlay=%q dirty=%t len=%d", m.Overlay, m.Dirty, len(m.Editor.Value()))
			}
			press(m, tc.keys[1], string(tc.keys[1]), 0)
			if got := m.Editor.Value(); got != original || m.Dirty || m.Overlay != "" || !strings.Contains(m.Message, "2 MiB") || !strings.Contains(m.Message, "limit") {
				t.Fatalf("over-limit confirmation was not discarded atomically: overlay=%q dirty=%t message=%q len=%d", m.Overlay, m.Dirty, m.Message, len(got))
			}
			if len(m.Editor.Undo) != 1 || m.Editor.Undo[0].Text != "older" || m.Editor.undoBytes != len("older") ||
				len(m.Editor.Redo) != 1 || m.Editor.Redo[0].Text != "redo" || m.Editor.redoBytes != len("redo") {
				t.Fatalf("rejected aggregate changed history: undo=%d/%d redo=%d/%d", len(m.Editor.Undo), m.Editor.undoBytes, len(m.Editor.Redo), m.Editor.redoBytes)
			}
		})
	}
}

func TestExSubstitutionConfirmationVoluntarySubsets(t *testing.T) {
	const original = "a a\n"
	for _, tc := range []struct {
		name, keys, want string
	}{
		{name: "y then n", keys: "yn", want: "xx a\n"},
		{name: "n then y", keys: "ny", want: "a xx\n"},
		{name: "y then q", keys: "yq", want: "xx a\n"},
		{name: "last", keys: "l", want: "xx a\n"},
		{name: "accept all", keys: "a", want: "xx xx\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.focus("editor")
			m.Editor.replaceText(original, 0)
			m.Dirty = false
			if err := m.startSubstitution(1, 1, exSubstitution{"a", "xx"}, "gc"); err != nil {
				t.Fatal(err)
			}
			for _, key := range tc.keys {
				press(m, key, string(key), 0)
			}
			if got := m.Editor.Value(); got != tc.want || !m.Dirty || m.Overlay != "" || len(m.Editor.Undo) != 1 {
				t.Fatalf("subset %q = %q dirty=%t overlay=%q undo=%d, want %q", tc.keys, got, m.Dirty, m.Overlay, len(m.Editor.Undo), tc.want)
			}
			press(m, 'u', "u", 0)
			if got := m.Editor.Value(); got != original {
				t.Fatalf("subset %q did not undo in one step: %q", tc.keys, got)
			}
		})
	}
}

func TestExSubstitutionConfirmationPreviewBoundsHugeCaptureExpansion(t *testing.T) {
	content := strings.Repeat("a", 16<<10)
	m := substitutionLimitModel(t, content)
	// This replacement expands the capture to 4 MiB, over the 2 MiB limit, but
	// the prompt must only build a bounded preview.
	if err := m.startSubstitution(1, 1, exSubstitution{`\(a\+\)`, strings.Repeat(`\1`, 256)}, "gc"); err != nil {
		t.Fatal(err)
	}
	if m.Overlay != "substitute" {
		t.Fatalf("confirmation overlay = %q", m.Overlay)
	}
	prompt := m.substitutionPrompt()
	if len(prompt) > substitutionPreviewLimit+64 || !strings.HasPrefix(prompt, "replace with aaa") || !strings.HasSuffix(prompt, "… (y/n/a/q/l)?") {
		t.Fatalf("bounded preview = len %d %q", len(prompt), prompt)
	}
	press(m, 'y', "y", 0)
	if got := m.Editor.Value(); got != content || m.Dirty || m.Overlay != "" || !strings.Contains(m.Message, "2 MiB") || len(m.Editor.Undo) != 0 {
		t.Fatalf("over-limit capture replacement applied: len=%d dirty=%t overlay=%q message=%q undo=%d", len(got), m.Dirty, m.Overlay, m.Message, len(m.Editor.Undo))
	}
}

func TestExSubstitutionOverLimitErrorVisibleInCommandPalette(t *testing.T) {
	original := substitutionLimitText("a\nb\n", maxEditable-1)
	m := substitutionLimitModel(t, original)
	press(m, ':', ":", 0)
	for _, r := range "%s/a/abc/" {
		press(m, r, string(r), 0)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Editor.Value() != original || m.Dirty || m.Overlay != "command" || !strings.Contains(m.DialogMessage, "2 MiB") || !strings.Contains(m.View().Content, "2 MiB") {
		t.Fatalf("limit error not visible: overlay=%q dialog=%q dirty=%t len=%d", m.Overlay, m.DialogMessage, m.Dirty, len(m.Editor.Value()))
	}
}
