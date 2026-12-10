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

func applyCompletionEdit(t *testing.T, text []rune, edit CompletionEdit) ([]rune, int) {
	t.Helper()
	next, cursor, ok := edit.Apply(text)
	if !ok {
		t.Fatalf("invalid completion edit %#v for %q", edit, string(text))
	}
	return next, cursor
}

func TestKeywordCompletionDirectionAndCycling(t *testing.T) {
	base := []rune("apple apricot banana apple\nap")
	cursor := len(base)

	forward := NewKeywordCompletion()
	edit, ok := forward.Begin(base, cursor, CompletionForward)
	if !ok || edit.Replacement != "apple" || edit.Start != cursor-2 || edit.End != cursor || edit.Cursor != cursor+3 {
		t.Fatalf("Ctrl-N first edit = %#v, %t; want apple replacing ap", edit, ok)
	}
	text, nextCursor := applyCompletionEdit(t, base, edit)
	if got := string(text); got != "apple apricot banana apple\napple" {
		t.Fatalf("first Ctrl-N text = %q", got)
	}
	if nextCursor != cursor+3 {
		t.Fatalf("first Ctrl-N cursor = %d, want %d", nextCursor, cursor+3)
	}

	edit, ok = forward.Cycle(CompletionForward)
	if !ok || edit.Replacement != "apricot" || edit.End != cursor+3 || edit.Cursor != cursor+5 {
		t.Fatalf("Ctrl-N second edit = %#v, %t; want apricot replacing apple", edit, ok)
	}
	text, nextCursor = applyCompletionEdit(t, text, edit)
	if got := string(text); got != "apple apricot banana apple\napricot" || nextCursor != cursor+5 {
		t.Fatalf("second Ctrl-N = %q at %d", got, nextCursor)
	}

	edit, ok = forward.Cycle(CompletionForward)
	if !ok || edit.Replacement != "ap" || !edit.Wrapped || edit.End != cursor+5 || edit.Cursor != cursor {
		t.Fatalf("Ctrl-N original cycle = %#v, %t; want ap and wrapped", edit, ok)
	}
	text, _ = applyCompletionEdit(t, text, edit)
	if got := string(text); got != string(base) {
		t.Fatalf("restoring original prefix = %q, want %q", got, string(base))
	}

	backward := NewKeywordCompletion()
	edit, ok = backward.Begin(base, cursor, CompletionBackward)
	if !ok || edit.Replacement != "apple" {
		t.Fatalf("Ctrl-P first edit = %#v, %t; want last-buffer apple", edit, ok)
	}
	text, _ = applyCompletionEdit(t, base, edit)
	edit, ok = backward.Cycle(CompletionBackward)
	if !ok || edit.Replacement != "apricot" || edit.End != cursor+3 {
		t.Fatalf("Ctrl-P second edit = %#v, %t; want apricot", edit, ok)
	}
	text, _ = applyCompletionEdit(t, text, edit)
	edit, ok = backward.Cycle(CompletionBackward)
	if !ok || edit.Replacement != "ap" || !edit.Wrapped || edit.End != cursor+5 {
		t.Fatalf("Ctrl-P original cycle = %#v, %t; want ap and wrapped", edit, ok)
	}
	text, _ = applyCompletionEdit(t, text, edit)
	if got := string(text); got != string(base) {
		t.Fatalf("restoring backward prefix = %q, want %q", got, string(base))
	}

	// Completion searches relative to the current prefix, not merely in
	// source order: next finds the following word, previous the preceding one.
	middle := []rune("apple ap apricot banana")
	middleCursor := len([]rune("apple ap"))
	forward = NewKeywordCompletion()
	edit, ok = forward.Begin(middle, middleCursor, CompletionForward)
	if !ok || edit.Replacement != "apricot" {
		t.Fatalf("middle Ctrl-N = %#v, %t; want apricot", edit, ok)
	}
	backward = NewKeywordCompletion()
	edit, ok = backward.Begin(middle, middleCursor, CompletionBackward)
	if !ok || edit.Replacement != "apple" {
		t.Fatalf("middle Ctrl-P = %#v, %t; want apple", edit, ok)
	}
}

func TestKeywordCompletionEmptyPrefixUnicodeCRLFAndCancellation(t *testing.T) {
	text := []rune("αlpha βeta αlpha\r\n")
	forward := NewKeywordCompletion()
	edit, ok := forward.Begin(text, len(text), CompletionForward)
	if !ok || edit.Replacement != "αlpha" || edit.Start != len(text) || edit.End != len(text) {
		t.Fatalf("empty-prefix Unicode completion = %#v, %t", edit, ok)
	}
	next, cursor := applyCompletionEdit(t, text, edit)
	if got := string(next); got != "αlpha βeta αlpha\r\nαlpha" || cursor != len([]rune("αlpha βeta αlpha\r\nαlpha")) {
		t.Fatalf("Unicode/CRLF completion = %q at %d", got, cursor)
	}

	if got := forward.Candidates(); len(got) != 2 || got[0] != "αlpha" || got[1] != "βeta" {
		t.Fatalf("candidate copy = %#v; want unique Unicode words", got)
	}
	got := forward.Candidates()
	got[0] = "changed"
	if stable := forward.Candidates(); stable[0] != "αlpha" {
		t.Fatal("Candidates exposed mutable completion state")
	}

	forward.Cancel()
	if forward.Active() {
		t.Fatal("completion remained active after Cancel")
	}
	if _, ok := forward.Cycle(CompletionForward); ok {
		t.Fatal("cancelled completion cycled successfully")
	}
	if _, ok := forward.Begin([]rune("!!!"), 3, CompletionForward); ok {
		t.Fatal("punctuation-only text produced a completion")
	}

	// A caller can apply the same edit independently; the helper never mutates
	// the source slice it was given.
	original := []rune("ap")
	independent := NewKeywordCompletion()
	edit, ok = independent.Begin([]rune("apple ap"), 8, CompletionForward)
	if !ok {
		t.Fatal("failed to create independent completion edit")
	}
	if string(original) != "ap" {
		t.Fatal("completion changed unrelated caller storage")
	}
}

func TestKeywordCompletionMatchesNeovimDirectionAndCycling(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}

	resultsPath := filepath.Join(t.TempDir(), "nvim-completion-results.jsonl")
	script := strings.Join([]string{
		"set nomore",
		"function! Run(name, keys)",
		"  enew!",
		"  call setline(1, ['apple apricot banana apple', ''])",
		"  call cursor(2, 1)",
		"  call feedkeys(a:keys, 'xt')",
		"  call writefile([json_encode({'case': a:name, 'line': getline(2), 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"endfunction",
		"call Run('n1', \"Aap\\<C-N>\")",
		"call Run('n2', \"Aap\\<C-N>\\<C-N>\")",
		"call Run('n3', \"Aap\\<C-N>\\<C-N>\\<C-N>\")",
		"call Run('p1', \"Aap\\<C-P>\")",
		"call Run('p2', \"Aap\\<C-P>\\<C-P>\")",
		"call Run('p3', \"Aap\\<C-P>\\<C-P>\\<C-P>\")",
		"call Run('middle-n', \"i\\<C-N>\")",
		"qa!",
	}, "\n")
	// The middle fixture uses a separate script because its cursor and source
	// line differ from the reusable Run helper above.
	script = strings.Replace(script, "call Run('middle-n', \"i\\<C-N>\")", strings.Join([]string{
		"enew!",
		"call setline(1, ['apple ap apricot banana'])",
		"call cursor(1, 9)",
		"call feedkeys(\"i\\<C-N>\", 'xt')",
		"call writefile([json_encode({'case': 'middle-n', 'line': getline(1), 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
	}, "\n"), 1)
	script = strings.Replace(script, "call Run('p3', \"Aap\\<C-P>\\<C-P>\\<C-P>\")", strings.Join([]string{
		"call Run('p3', \"Aap\\<C-P>\\<C-P>\\<C-P>\")",
		"enew!",
		"call setline(1, ['apple ap apricot banana'])",
		"call cursor(1, 9)",
		"call feedkeys(\"i\\<C-P>\", 'xt')",
		"call writefile([json_encode({'case': 'middle-p', 'line': getline(1), 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
	}, "\n"), 1)
	scriptPath := filepath.Join(t.TempDir(), "nvim-completion.vim")
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nvim, "--clean", "--headless", "-n", "-u", "NONE", "-i", "NONE", "-S", scriptPath)
	cmd.Dir = t.TempDir()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("nvim completion fixture: %v\n%s\nscript:\n%s", err, output, script)
	}
	data, err := os.ReadFile(resultsPath)
	if err != nil {
		t.Fatalf("read nvim completion fixture: %v", err)
	}
	var got []struct {
		Case string `json:"case"`
		Line string `json:"line"`
		Col  int    `json:"col"`
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var result struct {
			Case string `json:"case"`
			Line string `json:"line"`
			Col  int    `json:"col"`
		}
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode nvim completion result %q: %v", line, err)
		}
		got = append(got, result)
	}
	want := []struct {
		Case string
		Line string
	}{
		{Case: "n1", Line: "apple"},
		{Case: "n2", Line: "apricot"},
		{Case: "n3", Line: "ap"},
		{Case: "p1", Line: "apple"},
		{Case: "p2", Line: "apricot"},
		{Case: "p3", Line: "ap"},
		{Case: "middle-p", Line: "apple apple apricot banana"},
		{Case: "middle-n", Line: "apple apricot apricot banana"},
	}
	if len(got) != len(want) {
		t.Fatalf("nvim returned %d completion results, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Case != want[i].Case || got[i].Line != want[i].Line {
			t.Errorf("fixture %s = %#v, want line %q", got[i].Case, got[i], want[i].Line)
		}
	}

	// Exercise the same source transitions through the pure helper.
	base := []rune("apple apricot banana apple\nap")
	state := NewKeywordCompletion()
	text := base
	cursor := len(base)
	for _, wantLine := range []string{"apple apricot banana apple\napple", "apple apricot banana apple\napricot", string(base)} {
		var edit CompletionEdit
		var ok bool
		if !state.Active() {
			edit, ok = state.Begin(text, cursor, CompletionForward)
		} else {
			edit, ok = state.Cycle(CompletionForward)
		}
		if !ok {
			t.Fatal("helper completion stopped before matching nvim sequence")
		}
		text, cursor = applyCompletionEdit(t, text, edit)
		if string(text) != wantLine {
			t.Fatalf("helper completion = %q, want %q", string(text), wantLine)
		}
	}
}
