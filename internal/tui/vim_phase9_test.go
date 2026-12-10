//go:build !plan9

package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestVimSearchOffsetsAndSubstringKeysThroughModel(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("plan plan tail\nhere plan there", 0)
	press(m, '/', "/", 0)
	for _, key := range "plan/e" {
		press(m, key, string(key), 0)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Editor.Pos != 3 {
		t.Fatalf("/plan/e reached %d, want 3", m.Editor.Pos)
	}
	for _, step := range []struct {
		key rune
		pos int
	}{{'N', 23}, {'n', 3}, {'n', 8}, {'N', 3}} {
		press(m, step.key, string(step.key), 0)
		if m.Editor.Pos != step.pos {
			t.Fatalf("repeat %c reached %d, want %d", step.key, m.Editor.Pos, step.pos)
		}
	}
	m.Editor.replaceText("plan\nreplan planned\nplan", 0)
	press(m, 'g', "g", 0)
	press(m, '*', "*", 0)
	if m.Editor.Pos != 7 || !m.noteSearchLiteral {
		t.Fatalf("g* did not reach the first substring: %d", m.Editor.Pos)
	}
	press(m, 'z', "z", 0)
	press(m, 't', "t", 0)
	if m.Editor.Pos != 7 {
		t.Fatalf("zt after g* moved the cursor to %d, want 7", m.Editor.Pos)
	}
	m.Editor.Pos = 0
	press(m, 'g', "g", 0)
	press(m, '#', "#", 0)
	if m.Editor.Pos != 20 {
		t.Fatalf("g# did not search backward: %d", m.Editor.Pos)
	}
	press(m, 'z', "z", 0)
	press(m, 't', "t", 0)
	if m.Editor.Pos != 20 {
		t.Fatalf("zt after g# moved the cursor to %d, want 20", m.Editor.Pos)
	}
}

func TestVimMarksJumpsAndMacrosThroughModel(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("  one\n  two\n  three\n", 3)
	keys := func(value string) {
		for _, key := range value {
			press(m, key, string(key), 0)
		}
	}
	keys("maG")
	press(m, 'o', "", tea.ModCtrl)
	if m.Editor.Pos != 3 {
		t.Fatalf("Ctrl+O reached %d, want 3", m.Editor.Pos)
	}
	press(m, 'i', "", tea.ModCtrl)
	if m.Editor.Pos != 14 || m.Focus != "editor" {
		t.Fatalf("Ctrl+I reached %s/%d, want editor/14", m.Focus, m.Editor.Pos)
	}
	press(m, 'o', "", tea.ModCtrl)
	if m.Editor.Pos != 3 {
		t.Fatalf("second Ctrl+O reached %d, want 3", m.Editor.Pos)
	}
	press(m, tea.KeyTab, "", 0)
	if m.Focus != "tree" || m.Editor.Pos != 3 {
		t.Fatalf("Tab reached %s/%d, want tree/3", m.Focus, m.Editor.Pos)
	}
	press(m, tea.KeyTab, "", tea.ModShift)
	if m.Focus != "editor" || m.Editor.Pos != 3 {
		t.Fatalf("Shift+Tab reached %s/%d, want editor/3", m.Focus, m.Editor.Pos)
	}
	keys("'a")
	if m.Editor.Pos != 2 {
		t.Fatalf("'a reached %d, want first nonblank", m.Editor.Pos)
	}
	keys("`a")
	if m.Editor.Pos != 3 {
		t.Fatalf("`a reached %d, want exact mark", m.Editor.Pos)
	}
	m.Editor.replaceText("one two three four", 0)
	keys("qadwq")
	if got := m.Editor.Value(); got != "two three four" {
		t.Fatalf("recording command did not execute: %q", got)
	}
	keys("@@")
	if got := m.Editor.Value(); got != "two three four" {
		t.Fatalf("@@ replayed a macro before its first playback: %q", got)
	}
	keys("@a@@")
	if got := m.Editor.Value(); got != "four" {
		t.Fatalf("@a or @@ missed an edit: %q", got)
	}
	keys("qbi")
	press(m, 'q', "", tea.ModCtrl)
	press(m, 'c', "", tea.ModCtrl)
	press(m, tea.KeyEsc, "", 0)
	keys("q@b")
	if got := m.Editor.Value(); got != "\x03\x03four" {
		t.Fatalf("macro did not replay the quoted key: %q", got)
	}
}

func TestVimLastInsertChangeListNumberAndJoinThroughModel(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Editor.replaceText("one\r\ntwo\r\nthree\r\nfour\r\n", 0)
	keys := func(value string) {
		for _, key := range value {
			press(m, key, string(key), 0)
		}
	}
	keys("iXX")
	press(m, tea.KeyEsc, "", 0)
	keys("G0iYY")
	press(m, tea.KeyEsc, "", 0)
	keys("gg0g;")
	if m.Editor.Pos != len([]rune("XXone\r\ntwo\r\nthree\r\n")) {
		t.Fatalf("g; did not go to the last edit's start: %d", m.Editor.Pos)
	}
	keys("g;")
	if m.Editor.Pos != 0 {
		t.Fatalf("second g; reached %d", m.Editor.Pos)
	}
	keys("g,gi!")
	press(m, tea.KeyEsc, "", 0)
	if got := m.Editor.Value(); got != "XXone\r\ntwo\r\nthree\r\nYY!four\r\n" {
		t.Fatalf("gi did not resume the last insertion: %q", got)
	}
	m.Editor.replaceText("0x0f\r\n  next\r\nlast\r\n", 0)
	press(m, 'a', "", tea.ModCtrl)
	if got := m.Editor.Value(); got != "0x10\r\n  next\r\nlast\r\n" {
		t.Fatalf("Ctrl+A changed the wrong bytes: %q", got)
	}
	keys("gJ")
	if got := m.Editor.Value(); got != "0x10  next\r\nlast\r\n" {
		t.Fatalf("gJ changed indentation or line endings: %q", got)
	}
	keys("u")
	if got := m.Editor.Value(); got != "0x10\r\n  next\r\nlast\r\n" {
		t.Fatalf("gJ did not undo as a single edit: %q", got)
	}
}

func TestVimInsertCompletionCyclesInBothDirections(t *testing.T) {
	for _, trial := range []struct{ keys, word string }{
		{"n", "algebra"}, {"nn", "alpha"}, {"p", "alpine"}, {"np", "al"},
	} {
		m := modelFixture(t, "vim")
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		m.focus("editor")
		m.Editor.replaceText("alpha alpine\r\nal\r\nalgebra\r\n", len([]rune("alpha alpine\r\n")))
		press(m, 'A', "A", 0)
		for _, key := range trial.keys {
			press(m, key, "", tea.ModCtrl)
		}
		press(m, tea.KeyEsc, "", 0)
		if got := m.Editor.Value(); got != "alpha alpine\r\n"+trial.word+"\r\nalgebra\r\n" {
			t.Fatalf("completion %s yielded %q", trial.keys, got)
		}
	}
}

func TestVimVisualBlockInsertAndAppendThroughModel(t *testing.T) {
	for _, trial := range []struct {
		chord, operation rune
		want             string
	}{
		{'v', 'I', "a!bcd\r\na!\r\na!bcd\r\n"},
		{'q', 'A', "abc!d\r\na  !\r\nabc!d\r\n"},
	} {
		m := modelFixture(t, "vim")
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		m.focus("editor")
		original := "abcd\r\na\r\nabcd\r\n"
		m.Editor.replaceText(original, 1)
		press(m, trial.chord, "", tea.ModCtrl)
		if m.Editor.Mode != "VISUAL_BLOCK" {
			t.Fatalf("Ctrl+%c reached %s", trial.chord, m.Editor.Mode)
		}
		for _, key := range []rune{'l', 'j', 'j', trial.operation, '!'} {
			press(m, key, string(key), 0)
		}
		m.Dirty = false // The first line may already have been autosaved.
		press(m, tea.KeyEsc, "", 0)
		if got := m.Editor.Value(); got != trial.want || m.Editor.Pos != 1 || !m.Dirty {
			t.Fatalf("block %c yielded %q at %d, dirty %t", trial.operation, got, m.Editor.Pos, m.Dirty)
		}
		press(m, 'u', "u", 0)
		if got := m.Editor.Value(); got != original {
			t.Fatalf("block %c required more than one undo: %q", trial.operation, got)
		}
	}
}
