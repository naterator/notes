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

func TestEditorVimInnerWord(t *testing.T) {
	for _, tc := range []struct {
		name, text, keys, want, register string
		pos                              int
		mode                             string
	}{
		{
			name:     "delete middle word",
			text:     "one two three\n",
			keys:     "w d i w",
			want:     "one  three\n",
			pos:      4,
			mode:     "NORMAL",
			register: "two",
		},
		{
			name:     "change middle word",
			text:     "one two three\n",
			keys:     "w c i w X esc",
			want:     "one X three\n",
			pos:      4,
			mode:     "NORMAL",
			register: "two",
		},
		{
			name:     "delete unicode word",
			text:     "αβ γδ\n",
			keys:     "w d i w",
			want:     "αβ \n",
			pos:      2,
			mode:     "NORMAL",
			register: "γδ",
		},
		{
			name:     "change CRLF word",
			text:     "one two\r\nnext\r\n",
			keys:     "w c i w X esc",
			want:     "one X\r\nnext\r\n",
			pos:      4,
			mode:     "NORMAL",
			register: "two",
		},
		{
			name:     "delete punctuation run",
			text:     "one -- three\n",
			keys:     "w d i w",
			want:     "one  three\n",
			pos:      4,
			mode:     "NORMAL",
			register: "--",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			pressKeys(&e, tc.keys)
			if got := e.Value(); got != tc.want {
				t.Fatalf("value = %q, want %q", got, tc.want)
			}
			if e.Mode != tc.mode || e.Pos != tc.pos {
				t.Fatalf("state = mode %s pos %d, want mode %s pos %d", e.Mode, e.Pos, tc.mode, tc.pos)
			}
			if e.Register != tc.register || e.RegisterLine {
				t.Fatalf("register = %q linewise=%t, want %q linewise=false", e.Register, e.RegisterLine, tc.register)
			}
			if e.Prefix != "" || e.AwaitingChar() {
				t.Fatalf("left pending operator prefix %q", e.Prefix)
			}

			e.UndoEdit()
			if got := e.Value(); got != tc.text {
				t.Fatalf("one undo = %q, want %q", got, tc.text)
			}
			if len(e.Undo) != 0 {
				t.Fatalf("inner-word edit used more than one undo step: %d remain", len(e.Undo))
			}
		})
	}
}

func TestEditorVimInnerWordDotChange(t *testing.T) {
	e := NewEditor("vim", "one two three")
	pressKeys(&e, "w c i w X esc")
	if got := e.Value(); got != "one X three" {
		t.Fatalf("initial ciw = %q", got)
	}
	e.Pos = len([]rune("one X "))
	e.render()
	pressKeys(&e, ".")
	if got := e.Value(); got != "one X X" {
		t.Fatalf("dot ciw = %q, want %q", got, "one X X")
	}
	e.UndoEdit()
	if got := e.Value(); got != "one X three" {
		t.Fatalf("undo dot ciw = %q, want %q", got, "one X three")
	}
}

func TestEditorVimInnerWordMatchesNeovim(t *testing.T) {
	nvim, err := exec.LookPath("nvim")
	if err != nil {
		t.Skip("nvim is not installed")
	}

	type fixture struct {
		name, text, nvimKeys, notesKeys string
		pos, nvimCol                    int
	}
	fixtures := []fixture{
		{name: "ciw", text: "one two three", nvimKeys: "ciwX<Esc>", notesKeys: "c i w X esc", pos: 4, nvimCol: 5},
		{name: "diw", text: "one two three", nvimKeys: "diw", notesKeys: "d i w", pos: 4, nvimCol: 5},
		{name: "unicode-ciw", text: "αβ γδ", nvimKeys: "ciwX<Esc>", notesKeys: "c i w X esc", pos: 3, nvimCol: 6},
		{name: "punctuation-diw", text: "one -- three", nvimKeys: "diw", notesKeys: "d i w", pos: 4, nvimCol: 5},
	}

	resultsPath := filepath.Join(t.TempDir(), "nvim-results.jsonl")
	var script strings.Builder
	script.WriteString("set nomore\nset encoding=utf-8\n")
	for _, tc := range fixtures {
		script.WriteString("enew!\n")
		script.WriteString("call setline(1, [" + strconv.Quote(tc.text) + "])\n")
		script.WriteString("call cursor(1, " + strconv.Itoa(tc.nvimCol) + ")\n")
		script.WriteString("execute \"normal! " + strings.ReplaceAll(tc.nvimKeys, "<Esc>", "\\<Esc>") + "\"\n")
		script.WriteString("call writefile([json_encode({'name': " + strconv.Quote(tc.name) + ", 'text': getline(1), 'pos': strchars(strpart(getline(1), 0, col('.') - 1))})], " + strconv.Quote(resultsPath) + ", 'a')\n")
	}
	script.WriteString("qa!\n")
	scriptPath := filepath.Join(t.TempDir(), "nvim-fixtures.vim")
	if err := os.WriteFile(scriptPath, []byte(script.String()), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(nvim, "--clean", "--headless", "-n", "-u", "NONE", "-i", "NONE", "-S", scriptPath)
	cmd.Dir = t.TempDir()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("nvim fixture: %v\n%s\nscript:\n%s", err, out, script.String())
	}
	data, err := os.ReadFile(resultsPath)
	if err != nil {
		t.Fatalf("read nvim fixtures: %v", err)
	}
	var got []struct {
		Name string `json:"name"`
		Text string `json:"text"`
		Pos  int    `json:"pos"`
	}
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var result struct {
			Name string `json:"name"`
			Text string `json:"text"`
			Pos  int    `json:"pos"`
		}
		if err := json.Unmarshal([]byte(line), &result); err != nil {
			t.Fatalf("decode nvim fixture %q: %v", line, err)
		}
		got = append(got, result)
	}
	if len(got) != len(fixtures) {
		t.Fatalf("nvim returned %d fixtures, want %d", len(got), len(fixtures))
	}
	for i, tc := range fixtures {
		t.Run(tc.name, func(t *testing.T) {
			e := NewEditor("vim", tc.text)
			e.Pos = tc.pos
			e.render()
			pressKeys(&e, tc.notesKeys)
			if got[i].Text != e.Value() || got[i].Pos != e.Pos {
				t.Fatalf("Notes = %q at %d, Neovim = %q at %d", e.Value(), e.Pos, got[i].Text, got[i].Pos)
			}
		})
	}
}
