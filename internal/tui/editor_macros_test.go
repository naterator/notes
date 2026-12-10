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

func TestMacroStateRecordAndAppend(t *testing.T) {
	state := NewMacroState()
	if state.AppendKey("h") {
		t.Fatal("key appended while macro recording was idle")
	}
	if state.Stop() {
		t.Fatal("idle recording stopped successfully")
	}
	if !state.Start('a') {
		t.Fatal("failed to start lowercase macro")
	}
	if got, ok := state.Recording(); !ok || got != 'a' {
		t.Fatalf("recording = %q, %t; want a, true", got, ok)
	}
	for _, key := range []string{"h", "x", "l"} {
		if !state.AppendKey(key) {
			t.Fatalf("failed to append %q", key)
		}
	}
	if got := state.RecordedKeys(); strings.Join(got, ",") != "h,x,l" {
		t.Fatalf("recorded keys = %#v", got)
	}
	if !state.Stop() {
		t.Fatal("failed to stop macro")
	}
	if _, ok := state.Recording(); ok {
		t.Fatal("recording remained active after Stop")
	}
	if got, ok := state.Macro('a'); !ok || strings.Join(got, ",") != "h,x,l" {
		t.Fatalf("macro a = %#v, %t; want h,x,l", got, ok)
	}
	if got, ok := state.LastRegister(); ok {
		t.Fatalf("recording selected a playback register: %q", got)
	}

	// Uppercase qA appends to the lowercase register.
	if !state.Start('A') {
		t.Fatal("failed to start uppercase append macro")
	}
	if !state.AppendKey("r") || !state.AppendKey("Y") || !state.Stop() {
		t.Fatal("failed to append and stop qA")
	}
	if got, ok := state.Macro('a'); !ok || strings.Join(got, ",") != "h,x,l,r,Y" {
		t.Fatalf("appended macro a = %#v, %t; want h,x,l,r,Y", got, ok)
	}

	// Both retrieval and the recorded-key view are defensive copies.
	got, _ := state.Macro('a')
	got[0] = "changed"
	if stable, _ := state.Macro('a'); stable[0] != "h" {
		t.Fatal("Macro exposed mutable register storage")
	}
}

func TestMacroStatePlaybackCountLastAndRecursionBound(t *testing.T) {
	state := NewMacroStateWithLimits(4, 3, 2)
	if !state.Start('a') {
		t.Fatal("failed to start macro")
	}
	for _, key := range []string{"h", "x", "l", "esc"} {
		if !state.AppendKey(key) {
			t.Fatalf("failed to append %q", key)
		}
	}
	if state.AppendKey("too-many") {
		t.Fatal("recording exceeded key limit")
	}
	if !state.Stop() {
		t.Fatal("failed to stop bounded macro")
	}

	playback, ok := state.BeginPlayback('a', 99)
	if !ok {
		t.Fatal("failed to begin macro playback")
	}
	if playback.Register != 'a' || playback.Repeat != 3 || playback.Depth != 1 || strings.Join(playback.Keys, ",") != "h,x,l,esc" {
		t.Fatalf("playback = %#v; want bounded a x3 at depth 1", playback)
	}
	playback.Keys[0] = "changed"
	if stable, _ := state.Macro('a'); stable[0] != "h" {
		t.Fatal("MacroPlayback exposed mutable register storage")
	}

	nested, ok := state.BeginPlayback('a', 1)
	if !ok || nested.Depth != 2 {
		t.Fatalf("nested playback = %#v, %t; want depth 2", nested, ok)
	}
	if _, ok := state.BeginPlayback('a', 1); ok {
		t.Fatal("recursive playback crossed the depth cap")
	}
	state.EndPlayback()
	state.EndPlayback()
	state.EndPlayback() // idempotent at zero
	if got := state.PlaybackDepth(); got != 0 {
		t.Fatalf("playback depth = %d, want 0", got)
	}

	last, ok := state.RepeatLast(0)
	if !ok || last.Register != 'a' || last.Repeat != 1 {
		t.Fatalf("@@ playback = %#v, %t; want a x1", last, ok)
	}
	state.EndPlayback()
	if _, ok := state.BeginPlayback('@', 1); ok {
		t.Fatal("invalid macro register was accepted")
	}
}

func TestMacroStateRejectsNestedRecordingAndUnknownRegisters(t *testing.T) {
	var state MacroState
	if state.Start('!') {
		t.Fatal("invalid register started recording")
	}
	if !state.Start('z') {
		t.Fatal("failed to start z recording")
	}
	if state.Start('a') {
		t.Fatal("nested recording replaced the active recording")
	}
	if state.AppendKey("") {
		t.Fatal("empty token should not be recorded")
	}
	if !state.Stop() {
		t.Fatal("failed to stop z recording")
	}
	if got, ok := state.Macro('z'); !ok || len(got) != 0 {
		t.Fatalf("empty macro z = %#v, %t; want an empty macro", got, ok)
	}
	if _, ok := state.BeginPlayback('z', 1); !ok {
		t.Fatal("empty macro could not be played")
	}
	state.EndPlayback()
}

func TestMacroStateMatchesNeovim(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}

	resultsPath := filepath.Join(t.TempDir(), "nvim-macro-results.jsonl")
	script := strings.Join([]string{
		"set nomore",
		"call setline(1, ['abcdef'])",
		"call cursor(1, 1)",
		"call feedkeys(\"qahxlq\", 'xt')",
		"call writefile([json_encode({'case': 'record', 'reg': getreg('a'), 'line': getline(1), 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"silent! call feedkeys(\"@@\", 'xt')",
		"call writefile([json_encode({'case': 'no-last', 'line': getline(1), 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"call feedkeys(\"@a\", 'xt')",
		"call writefile([json_encode({'case': 'at', 'line': getline(1), 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"call feedkeys(\"@@\", 'xt')",
		"call writefile([json_encode({'case': 'at-at', 'line': getline(1), 'col': col('.') - 1})], " + strconv.Quote(resultsPath) + ", 'a')",
		"qa!",
	}, "\n")
	scriptPath := filepath.Join(t.TempDir(), "nvim-macros.vim")
	if err := os.WriteFile(scriptPath, []byte(script), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nvim, "--clean", "--headless", "-n", "-u", "NONE", "-i", "NONE", "-S", scriptPath)
	cmd.Dir = t.TempDir()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("nvim macro fixture: %v\n%s\nscript:\n%s", err, output, script)
	}
	data, err := os.ReadFile(resultsPath)
	if err != nil {
		t.Fatalf("read nvim macro fixture: %v", err)
	}
	var got []struct {
		Case string `json:"case"`
		Reg  string `json:"reg"`
		Line string `json:"line"`
		Col  int    `json:"col"`
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var result struct {
			Case string `json:"case"`
			Reg  string `json:"reg"`
			Line string `json:"line"`
			Col  int    `json:"col"`
		}
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode nvim macro result %q: %v", line, err)
		}
		got = append(got, result)
	}
	want := []struct {
		Case string
		Reg  string
		Line string
		Col  int
	}{
		{Case: "record", Reg: "hxl", Line: "bcdef", Col: 1},
		{Case: "no-last", Line: "bcdef", Col: 1},
		{Case: "at", Line: "cdef", Col: 1},
		{Case: "at-at", Line: "def", Col: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("nvim returned %d macro results, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Case != want[i].Case || got[i].Reg != want[i].Reg || got[i].Line != want[i].Line || got[i].Col != want[i].Col {
			t.Errorf("fixture %s = %#v, want %#v", got[i].Case, got[i], want[i])
		}
	}

	state := NewMacroState()
	if !state.Start('a') {
		t.Fatal("failed to seed helper macro")
	}
	for _, key := range []string{"h", "x", "l"} {
		if !state.AppendKey(key) {
			t.Fatalf("failed to seed helper key %q", key)
		}
	}
	if !state.Stop() {
		t.Fatal("failed to publish helper macro")
	}
	keys, ok := state.Macro('a')
	if !ok || strings.Join(keys, "") != got[0].Reg {
		t.Fatalf("helper macro = %#v, %t; Neovim register = %q", keys, ok, got[0].Reg)
	}
	playback, ok := state.BeginPlayback('a', 1)
	if !ok || playback.Repeat != 1 || strings.Join(playback.Keys, "") != got[0].Reg {
		t.Fatalf("helper @a playback = %#v, %t; Neovim register = %q", playback, ok, got[0].Reg)
	}
	state.EndPlayback()
	repeat, ok := state.RepeatLast(1)
	if !ok || repeat.Register != 'a' || strings.Join(repeat.Keys, "") != got[0].Reg {
		t.Fatalf("helper @@ playback = %#v, %t", repeat, ok)
	}
	state.EndPlayback()
}
