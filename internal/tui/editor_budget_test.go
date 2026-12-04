//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"testing"
)

func historyBytes(history []editorSnapshot) int {
	total := 0
	for _, snapshot := range history {
		total += len(snapshot.Text)
	}
	return total
}

func TestEditorUndoHistoryHasByteBudget(t *testing.T) {
	e := NewEditor("vim", "")
	// Keep the large snapshots without repeatedly wrapping a 1 MiB line.
	body := strings.Repeat(strings.Repeat("x", 511)+"\n", 1<<11)[1:]
	e.Text = []rune("z" + body)
	e.Pos = len(e.Text)
	for i := 0; i < 20; i++ {
		// Keep each state large enough that the old entry-count-only limit
		// would exceed the budget quickly.
		e.pushUndo(editorSnapshot{Text: fmt.Sprintf("%c%s", 'a'+rune(i%26), body)})
	}
	if got := historyBytes(e.Undo); got > editorUndoBudget || got != e.undoBytes {
		t.Fatalf("undo history exceeded byte budget: bytes=%d tracked=%d budget=%d entries=%d", got, e.undoBytes, editorUndoBudget, len(e.Undo))
	}
	if len(e.Undo) >= 20 {
		t.Fatal("byte budget did not discard old snapshots")
	}

	for range 4 {
		e.UndoEdit()
		if got := historyBytes(e.Redo); got > editorUndoBudget || got != e.redoBytes {
			t.Fatalf("redo history exceeded byte budget: bytes=%d tracked=%d", got, e.redoBytes)
		}
	}
}

func TestCountedVisualIndentRejectsAtomically(t *testing.T) {
	e := NewEditor("vim", "a\nb\n")
	e.Mode = "VISUAL_LINE"
	e.VisualStart = 0
	e.Pos = len(e.Text) - 1
	before, undo := e.Value(), append([]editorSnapshot(nil), e.Undo...)
	if _, changed := e.handleVisual(">", 1_000_000); changed {
		t.Fatal("oversized counted indent was applied")
	}
	if e.Value() != before || len(e.Undo) != len(undo) {
		t.Fatalf("rejected indent changed editor state: text=%q undo=%d/%d", e.Value(), len(e.Undo), len(undo))
	}
	if changed := e.handleNormal("."); changed {
		t.Fatal("dot repeated an oversized indent")
	}
	if e.Value() != before || len(e.Undo) != len(undo) {
		t.Fatal("rejected dot indent changed editor state")
	}
}

func benchmarkEditorNearLimit() *Editor {
	content := strings.Repeat("line\n", maxEditable/5)
	return ptrEditor(NewEditor("vim", content))
}

func BenchmarkEditorMotionNearLimit(b *testing.B) {
	e := benchmarkEditorNearLimit()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.move("j", 1)
	}
}

func BenchmarkEditorTypingNearLimit(b *testing.B) {
	e := benchmarkEditorNearLimit()
	e.Pos = 0
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.insert("x")
		e.deleteRange(e.Pos-1, e.Pos)
	}
}

func BenchmarkEditorUndoNearLimit(b *testing.B) {
	e := benchmarkEditorNearLimit()
	e.Pos = len(e.Text)
	e.insert("x")
	e.pushUndo(editorSnapshot{Text: e.Value()[:len(e.Value())-1], Pos: len(e.Text) - 1})
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		e.UndoEdit()
		e.RedoEdit()
	}
}
