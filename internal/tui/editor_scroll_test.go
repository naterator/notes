//go:build !plan9

package tui

import (
	"strings"
	"testing"
)

func TestScrollMotionUsesSoftWrappedRows(t *testing.T) {
	e := NewEditor("vim", strings.Join([]string{
		"zero one two three four",
		"one two three four five",
		"two three four five six",
		"three four five six seven",
		"four five six seven eight",
	}, "\n"))
	e.SetSize(12, 5)
	e.jumpLine(3)
	pos := e.Pos

	for _, test := range []struct {
		key  string
		want int
	}{
		{"zt", 0},
		{"zz", 2},
		{"zb", 4},
	} {
		if !e.handleScrollMotion(test.key, 1) {
			t.Fatalf("%s was not handled", test.key)
		}
		if got := e.areaCursorRow(); got != test.want {
			t.Fatalf("%s cursor row = %d, want %d (top %d)", test.key, got, test.want, e.Area.ScrollYOffset())
		}
		if e.Pos != pos {
			t.Fatalf("%s changed source cursor: %d -> %d", test.key, pos, e.Pos)
		}
	}
}

func TestScrollMotionHandlesCountsAndScreenRows(t *testing.T) {
	e := NewEditor("vim", strings.Join([]string{
		"first line",
		"second line",
		"third line",
		"fourth line",
		"fifth line",
		"sixth line",
		"seventh line",
	}, "\n"))
	e.SetSize(20, 5)
	e.jumpLine(4)
	if !e.handleScrollMotion("zt", 1) {
		t.Fatal("zt was not handled")
	}

	if !e.handleScrollMotion("H", 2) || e.areaCursorRow() != 1 {
		t.Fatalf("2H cursor row = %d, want 1", e.areaCursorRow())
	}
	if !e.handleScrollMotion("M", 9) || e.areaCursorRow() != 2 {
		t.Fatalf("M cursor row = %d, want 2", e.areaCursorRow())
	}
	if !e.handleScrollMotion("L", 2) || e.areaCursorRow() != 3 {
		t.Fatalf("2L cursor row = %d, want 3", e.areaCursorRow())
	}
	if e.handleScrollMotion("unknown", 1) {
		t.Fatal("unknown motion was handled")
	}
}

func TestScrollMotionCtrlScrollKeepsCursorAndPreservesCRLF(t *testing.T) {
	original := strings.Join([]string{
		"first wrapped line with words",
		"second wrapped line with words",
		"third wrapped line with words",
		"fourth wrapped line with words",
		"fifth wrapped line with words",
		"sixth wrapped line with words",
		"seventh wrapped line with words",
	}, "\r\n")
	e := NewEditor("vim", original)
	e.SetSize(12, 5)
	e.jumpLine(6)
	pos := e.Pos
	top := e.Area.ScrollYOffset()
	if top == 0 {
		t.Fatal("fixture did not put the cursor below the initial viewport")
	}

	if !e.handleScrollMotion("ctrl+e", 2) {
		t.Fatal("ctrl+e was not handled")
	}
	if got := e.Area.ScrollYOffset(); got != top+2 {
		t.Fatalf("ctrl+e top = %d, want %d", got, top+2)
	}
	if e.Pos != pos || e.Value() != original {
		t.Fatalf("ctrl+e changed source state: pos %d/%d value equal %v", e.Pos, pos, e.Value() == original)
	}

	if !e.handleScrollMotion("ctrl+y", 1) {
		t.Fatal("ctrl+y was not handled")
	}
	if got := e.Area.ScrollYOffset(); got != top+1 {
		t.Fatalf("ctrl+y top = %d, want %d", got, top+1)
	}
	if e.Pos != pos || strings.ContainsRune(e.Value(), '\r') && strings.Count(e.Value(), "\r") != strings.Count(e.Value(), "\r\n") {
		t.Fatalf("CRLF source changed after scrolling: pos %d/%d value %q", e.Pos, pos, e.Value())
	}
}

func TestScrollMotionMapsTabsAndWideRunes(t *testing.T) {
	e := NewEditor("vim", "界界\tfirst\nsecond line\nthird line")
	e.SetSize(12, 4)
	e.jumpLine(1)
	if !e.handleScrollMotion("H", 1) {
		t.Fatal("H was not handled")
	}
	if got := string(e.Text[e.Pos:]); !strings.HasPrefix(got, "界界\tfirst") {
		t.Fatalf("H landed at source offset %d in %q", e.Pos, got)
	}
	if e.Text[e.Pos] == '\r' || e.isCRLFSecond(e.Pos) {
		t.Fatalf("cursor split a line ending at %d", e.Pos)
	}
}

func TestScrollMotionThroughVimKeys(t *testing.T) {
	e := NewEditor("vim", strings.Repeat("wrapped source line\n", 22))
	e.SetSize(24, 6)
	e.Pos = 3
	e.render()
	for _, key := range []string{"1", "0", "z", "t"} {
		e.Handle(pressForKeyName(key))
	}
	if row, col := e.lineCol(e.Pos); row != 9 || col != 3 || e.areaCursorRow() != 0 {
		t.Fatalf("10zt positioned source row %d, column %d and viewport row %d", row, col, e.areaCursorRow())
	}
	start := e.Area.ScrollYOffset()
	e.Handle(pressForKeyName("ctrl+e"))
	if got := e.Area.ScrollYOffset(); got != start+1 || e.areaCursorRow() != 0 {
		t.Fatalf("Ctrl+E from the first screen row left top %d and cursor %d", got, e.areaCursorRow())
	}
	for _, key := range []string{"2", "L"} {
		e.Handle(pressForKeyName(key))
	}
	if row := e.areaCursorRow(); row != 4 {
		t.Fatalf("2L landed at screen row %d, want 4", row)
	}
}

func TestCountedViewportCommandRecordsJump(t *testing.T) {
	e := NewEditor("vim", strings.Repeat("source line\n", 22))
	e.SetSize(24, 6)
	e.Pos = e.lineStartAt(10) + 3
	e.render()
	for _, key := range []string{"3", "z", "b", "ctrl+o"} {
		e.Handle(pressForKeyName(key))
	}
	if row, col := e.lineCol(e.Pos); row != 9 || col != 3 {
		t.Fatalf("Ctrl+O after 3zb positioned source row %d and column %d", row, col)
	}
}
