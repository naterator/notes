//go:build !plan9

package tui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func jumpPos(buffer string, offset, line, column int) JumpPosition {
	return JumpPosition{Buffer: buffer, Offset: offset, Line: line, Column: column}
}

func TestJumpStateMarksAndPreviousContext(t *testing.T) {
	start := jumpPos("note-a", 7, 0, 7)
	other := jumpPos("note-a", 13, 1, 0)

	var state JumpState
	state.SetCurrent(start)
	if !state.SetMarkCurrent('a') {
		t.Fatal("SetMarkCurrent(a) rejected a lowercase local mark")
	}
	if got, ok := state.Mark('a'); !ok || !got.Equal(start) {
		t.Fatalf("mark a = %#v, %t; want %#v, true", got, ok, start)
	}
	if state.SetMark('A', start) {
		t.Fatal("uppercase local mark was accepted")
	}

	state.SetCurrent(other)
	exact, ok := state.JumpToMark('a', false)
	if !ok || exact.Linewise || !exact.Position.Equal(start) {
		t.Fatalf("backtick mark target = %#v, %t; want exact %#v", exact, ok, start)
	}
	previous, ok := state.PreviousContext(false)
	if !ok || previous.Linewise || !previous.Position.Equal(other) {
		t.Fatalf("previous context = %#v, %t; want exact %#v", previous, ok, other)
	}

	toggled, ok := state.JumpToPrevious(false)
	if !ok || !toggled.Position.Equal(other) {
		t.Fatalf("backtick backtick target = %#v, %t; want %#v", toggled, ok, other)
	}
	toggled, ok = state.JumpToPrevious(false)
	if !ok || !toggled.Position.Equal(start) {
		t.Fatalf("repeated context jump = %#v, %t; want %#v", toggled, ok, start)
	}

	linewise, ok := state.MarkTarget('a', true)
	if !ok || !linewise.Linewise || linewise.Position.Line != start.Line {
		t.Fatalf("apostrophe mark target = %#v, %t; want line %d and linewise=true", linewise, ok, start.Line)
	}
	if linewise.Position.Column != start.Column || linewise.Position.Offset != start.Offset {
		t.Fatalf("linewise target lost the source coordinates: %#v, source %#v", linewise.Position, start)
	}

	if _, ok := state.JumpToMark('z', false); ok {
		t.Fatal("unset mark resolved successfully")
	}
	if _, ok := state.JumpToPrevious(false); !ok {
		t.Fatal("previous context unexpectedly disappeared")
	}
}

func TestJumpStateJumpListTraversalAndBound(t *testing.T) {
	a := jumpPos("note", 0, 0, 0)
	b := jumpPos("note", 4, 0, 4)
	c := jumpPos("note", 9, 1, 0)
	d := jumpPos("note", 15, 2, 0)

	state := NewJumpStateWithLimits(3, 3)
	state.RecordJumpTransition(a, b)
	state.RecordJump(c)
	if got := state.JumpList(); len(got) != 3 || !got[0].Equal(a) || !got[1].Equal(b) || !got[2].Equal(c) {
		t.Fatalf("jump list = %#v; want a,b,c", got)
	}
	if got := state.JumpIndex(); got != 2 {
		t.Fatalf("jump index = %d, want 2", got)
	}

	if got, ok := state.PreviousJump(); !ok || !got.Equal(b) {
		t.Fatalf("Ctrl-O first result = %#v, %t; want %#v", got, ok, b)
	}
	if got, ok := state.JumpBack(); !ok || !got.Equal(a) {
		t.Fatalf("Ctrl-O second result = %#v, %t; want %#v", got, ok, a)
	}
	if _, ok := state.PreviousJump(); ok {
		t.Fatal("Ctrl-O crossed the oldest jump")
	}
	if got, ok := state.NextJump(); !ok || !got.Equal(b) {
		t.Fatalf("Ctrl-I result = %#v, %t; want %#v", got, ok, b)
	}

	// A new jump after going backwards drops the forward tail.
	state.RecordJumpTransition(b, d)
	got := state.JumpList()
	if len(got) != 3 || !got[0].Equal(a) || !got[1].Equal(b) || !got[2].Equal(d) {
		t.Fatalf("jump list after forward fork = %#v; want a,b,d", got)
	}

	state.RecordJump(jumpPos("note", 20, 3, 0))
	got = state.JumpList()
	if len(got) != 3 || !got[0].Equal(b) || !got[1].Equal(d) || !got[2].Equal(jumpPos("note", 20, 3, 0)) {
		t.Fatalf("bounded jump list = %#v; want b,d,newest", got)
	}

	// Callers receive a copy, not writable internal state.
	got[0] = a
	if state.JumpList()[0].Equal(a) {
		t.Fatal("JumpList exposed mutable internal storage")
	}
}

func TestJumpStateInsertAndChangeList(t *testing.T) {
	first := jumpPos("note", 2, 0, 2)
	second := jumpPos("note", 8, 0, 8)
	third := jumpPos("note", 14, 1, 1)
	fork := jumpPos("note", 20, 2, 0)

	var state JumpState
	if _, ok := state.LastInsert(); ok {
		t.Fatal("zero-value state reported a last insert")
	}
	state.RecordInsert(third)
	if got, ok := state.LastInsert(); !ok || !got.Equal(third) {
		t.Fatalf("last insert = %#v, %t; want %#v", got, ok, third)
	}

	state.RecordChange(first)
	state.RecordChange(second)
	state.RecordChange(third)
	if got := state.ChangeIndex(); got != 2 {
		t.Fatalf("change index = %d, want 2", got)
	}
	if got, ok := state.PreviousChange(); !ok || !got.Equal(second) {
		t.Fatalf("g; first result = %#v, %t; want %#v", got, ok, second)
	}
	if got, ok := state.PreviousChange(); !ok || !got.Equal(first) {
		t.Fatalf("g; second result = %#v, %t; want %#v", got, ok, first)
	}
	if _, ok := state.PreviousChange(); ok {
		t.Fatal("g; crossed the oldest change")
	}
	if got, ok := state.NextChange(); !ok || !got.Equal(second) {
		t.Fatalf("g, first result = %#v, %t; want %#v", got, ok, second)
	}
	state.RecordChange(fork)
	changes := state.ChangeList()
	if len(changes) != 3 || !changes[0].Equal(first) || !changes[1].Equal(second) || !changes[2].Equal(fork) {
		t.Fatalf("change list after fork = %#v; want first,second,fork", changes)
	}

	changes[0] = third
	if state.ChangeList()[0].Equal(third) {
		t.Fatal("ChangeList exposed mutable internal storage")
	}
}

func TestJumpStatePreservesUnicodeAndCRLFCoordinates(t *testing.T) {
	position := JumpPosition{Buffer: "crlf", Offset: 6, Line: 1, Column: 2}
	state := NewJumpState()
	state.SetCurrent(position)
	if !state.SetMarkCurrent('u') {
		t.Fatal("failed to set Unicode/CRLF mark")
	}
	state.RecordJump(position)
	state.RecordChange(position)
	if got, ok := state.Mark('u'); !ok || !got.Equal(position) {
		t.Fatalf("mark changed CRLF/Unicode coordinates: %#v, %t", got, ok)
	}
	if got := state.JumpList(); len(got) != 1 || !got[0].Equal(position) {
		t.Fatalf("jump changed CRLF/Unicode coordinates: %#v", got)
	}
	if got := state.ChangeList(); len(got) != 1 || !got[0].Equal(position) {
		t.Fatalf("change changed CRLF/Unicode coordinates: %#v", got)
	}

	if position.Equal(JumpPosition{Buffer: "other", Offset: position.Offset, Line: position.Line, Column: position.Column}) {
		t.Fatal("positions from different non-empty buffers compared equal")
	}
}

func TestJumpStateMatchesNeovimMarksAndJumps(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}

	resultsPath := filepath.Join(t.TempDir(), "nvim-results.jsonl")
	script := strings.Join([]string{
		"set nomore",
		"call setline(1, ['  alpha beta', '    gamma delta', 'omega'])",
		"call cursor(1, 8)",
		"execute \"normal! ma\"",
		"execute \"normal! j0\"",
		"execute \"normal! `a\"",
		"call writefile([json_encode({'case': 'mark-exact', 'line': line('.') - 1, 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"execute \"normal! ``\"",
		"call writefile([json_encode({'case': 'context-exact', 'line': line('.') - 1, 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"execute \"normal! ``\"",
		"call writefile([json_encode({'case': 'context-toggle', 'line': line('.') - 1, 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"execute \"normal! 'a\"",
		"call writefile([json_encode({'case': 'mark-line', 'line': line('.') - 1, 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"call setline(1, ['one', 'two', 'three', 'four'])",
		"call cursor(1, 1)",
		"call feedkeys('G', 'xt')",
		"call feedkeys('gg', 'xt')",
		"call feedkeys(\"\\<C-O>\", 'xt')",
		"call writefile([json_encode({'case': 'jump-back', 'line': line('.') - 1, 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"call feedkeys(\"\\<C-I>\", 'xt')",
		"call writefile([json_encode({'case': 'jump-forward', 'line': line('.') - 1, 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"call setline(1, ['one two'])",
		"call cursor(1, 4)",
		"call feedkeys(\"iXYZ\\<Esc>\", 'xt')",
		"call cursor(1, 1)",
		"call feedkeys(\"gi\", 'xt')",
		"call writefile([json_encode({'case': 'gi', 'line': line('.') - 1, 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"qa!",
	}, "\n")
	scriptPath := filepath.Join(t.TempDir(), "nvim-jumps.vim")
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nvim, "--clean", "--headless", "-n", "-u", "NONE", "-i", "NONE", "-S", scriptPath)
	cmd.Dir = t.TempDir()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("nvim jump fixture: %v\n%s\nscript:\n%s", err, output, script)
	}
	data, err := os.ReadFile(resultsPath)
	if err != nil {
		t.Fatalf("read nvim jump fixture: %v", err)
	}
	var got []struct {
		Case string `json:"case"`
		Line int    `json:"line"`
		Col  int    `json:"col"`
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var result struct {
			Case string `json:"case"`
			Line int    `json:"line"`
			Col  int    `json:"col"`
		}
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode nvim jump result %q: %v", line, err)
		}
		got = append(got, result)
	}
	if len(got) != 7 {
		t.Fatalf("nvim returned %d jump results, want 7", len(got))
	}

	start := jumpPos("note", 7, 0, 7)
	other := jumpPos("note", 13, 1, 0)
	state := NewJumpState()
	state.SetCurrent(start)
	if !state.SetMarkCurrent('a') {
		t.Fatal("failed to seed mark a")
	}
	state.SetCurrent(other)
	mark, ok := state.JumpToMark('a', false)
	if !ok || !mark.Position.Equal(start) {
		t.Fatalf("helper mark target = %#v, %t", mark, ok)
	}
	context, ok := state.JumpToPrevious(false)
	if !ok || !context.Position.Equal(other) {
		t.Fatalf("helper context target = %#v, %t", context, ok)
	}
	toggle, ok := state.JumpToPrevious(false)
	if !ok || !toggle.Position.Equal(start) {
		t.Fatalf("helper context toggle = %#v, %t", toggle, ok)
	}
	linewise, ok := state.MarkTarget('a', true)
	if !ok || !linewise.Linewise || linewise.Position.Line != 0 {
		t.Fatalf("helper linewise mark = %#v, %t", linewise, ok)
	}
	lastInsert := jumpPos("note", 5, 0, 5)
	state.RecordInsert(lastInsert)
	if got, ok := state.LastInsert(); !ok || !got.Equal(lastInsert) {
		t.Fatalf("helper gi position = %#v, %t; want %#v", got, ok, lastInsert)
	}

	state = NewJumpState()
	one := jumpPos("note", 0, 0, 0)
	four := jumpPos("note", 15, 3, 0)
	state.RecordJumpTransition(one, four)
	state.RecordJump(one)
	back, ok := state.PreviousJump()
	if !ok || !back.Equal(four) {
		t.Fatalf("helper Ctrl-O = %#v, %t; want %#v", back, ok, four)
	}
	forward, ok := state.NextJump()
	if !ok || !forward.Equal(one) {
		t.Fatalf("helper Ctrl-I = %#v, %t; want %#v", forward, ok, one)
	}

	want := []struct {
		Case string
		Line int
		Col  int
	}{
		{Case: "mark-exact", Line: 0, Col: 7},
		{Case: "context-exact", Line: 1, Col: 0},
		{Case: "context-toggle", Line: 0, Col: 7},
		{Case: "mark-line", Line: 0, Col: 2}, // first non-blank in "  alpha beta"
		{Case: "jump-back", Line: 3, Col: 0},
		{Case: "jump-forward", Line: 0, Col: 0},
		{Case: "gi", Line: 0, Col: 5},
	}
	for i := range want {
		if got[i].Case != want[i].Case || got[i].Line != want[i].Line || got[i].Col != want[i].Col {
			t.Errorf("fixture %s = %#v, want %#v", got[i].Case, got[i], want[i])
		}
	}
}
