//go:build !plan9

package tui

import (
	"strings"
	"testing"

	"charm.land/bubbles/v2/textarea"
	"github.com/charmbracelet/x/ansi"
)

func TestMarkSoftWrappedRowsUsesLastCellAndKeepsSourceRows(t *testing.T) {
	area := textarea.New()
	area.ShowLineNumbers = false
	area.Prompt = ""
	area.SetWidth(8)
	area.SetHeight(4)
	area.SetValue("abcdefghijk\nplain")

	got := markSoftWrappedRows("abcdefgh\ndefghijk\nplain", area, 8, "↳")
	rows := strings.Split(ansi.Strip(got), "\n")
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3: %q", len(rows), got)
	}
	if rows[0] != "abcdefgh ↳" {
		t.Fatalf("first wrapped row = %q, want marker in last cell", rows[0])
	}
	if rows[1] != "defghijk" || rows[2] != "plain" {
		t.Fatalf("non-marker rows changed: %q", rows)
	}
}

func TestMarkSoftWrappedRowsMarksShortRenderedRows(t *testing.T) {
	area := textarea.New()
	area.ShowLineNumbers = false
	area.Prompt = ""
	area.SetWidth(8)
	area.SetHeight(4)
	area.SetValue("abcdefghijk")

	got := markSoftWrappedRows("short\n", area, 8, "↳")
	rows := strings.Split(ansi.Strip(got), "\n")
	if rows[0] != "short    ↳" {
		t.Fatalf("short rendered row = %q, want right-aligned marker", rows[0])
	}
}

func TestMarkSoftWrappedRowsLeavesFullRowsAndUnwrappedRows(t *testing.T) {
	area := textarea.New()
	area.ShowLineNumbers = false
	area.Prompt = ""
	area.SetWidth(8)
	area.SetHeight(4)
	area.SetValue("abcdefg\nplain")

	content := "abcdefg\nplain"
	if got := markSoftWrappedRows(content, area, 8, "↳"); got != content {
		t.Fatalf("unwrapped content changed: %q", got)
	}

	area.SetValue("abcdefghijk")
	content = "abcdefgh\ndefgh"
	if got := markSoftWrappedRows(content, area, 8, "↳"); got != "abcdefgh ↳\ndefgh" {
		t.Fatalf("full wrapped row did not use pane inset: %q", got)
	}
}

func TestMarkSoftWrappedRowsIgnoresViewportPadding(t *testing.T) {
	area := textarea.New()
	area.ShowLineNumbers = false
	area.Prompt = ""
	area.SetWidth(8)
	area.SetHeight(4)
	area.SetValue("short")

	content := "short\n\n\n\n"
	if got := markSoftWrappedRows(content, area, 8, "↳"); got != content {
		t.Fatalf("viewport padding was decorated: %q", got)
	}
}

func TestMarkSoftWrappedRowsIncludesWhitespacePastViewport(t *testing.T) {
	area := textarea.New()
	area.ShowLineNumbers = false
	area.Prompt = ""
	area.SetWidth(8)
	area.SetHeight(1)
	area.SetValue("bold" + strings.Repeat(" ", 15))
	area.MoveToBegin()
	content := area.View()
	got := markSoftWrappedRows(content, area, 8, editorWrapMarker)
	if !strings.HasSuffix(ansi.Strip(got), editorWrapMarker) || ansi.StringWidth(got) != 10 {
		t.Fatalf("whitespace wrap below the viewport lacked a marker: %q", got)
	}
}

func TestEditorFrameWrapMarkerSitsBeyondPointerText(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.sizeEditor()
	m.Config.Color = "always"
	m.Editor.replaceText("# Heading\n\n**bold** tail"+strings.Repeat(" ", 160)+"\nshort", 0)
	for _, mode := range []string{"source", "highlighted", "rendered"} {
		m.setMarkdownView(mode)
		view := m.View()
		editor := m.pointerFrame.editor
		marked := 0
		for y, row := range strings.Split(ansi.Strip(view.Content), "\n") {
			left, _, ok := strings.Cut(row, editorWrapMarker)
			if !ok {
				continue
			}
			marked++
			if x := ansi.StringWidth(left); x != editor.Max.X+1 || y < editor.Min.Y || y >= editor.Max.Y {
				t.Fatalf("%s wrap marker at %d,%d outside inset for %v", mode, x, y, editor)
			}
		}
		if marked == 0 {
			t.Fatalf("%s view hid the whitespace wrap", mode)
		}
	}
}
