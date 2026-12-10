//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

func TestDeferredMarkdownDropsStaleCompileAndKeepsLatestRevision(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.deferMarkdown = true
	e := m.Editor
	e.replaceText("# Previous\n\n**old**\n", 0)
	old := m.queueMarkdownCompile()
	if old == nil {
		t.Fatal("initial preview was not queued")
	}
	e.replaceText("# Current\n\n**fresh**\n", 0)
	if other := m.queueMarkdownCompile(); other != nil {
		t.Fatal("running preview did not coalesce another edit")
	}
	m.View()
	if e.markdown != nil {
		t.Fatal("View compiled Markdown synchronously")
	}
	_, latest := m.Update(old())
	if latest == nil || e.markdown != nil {
		t.Fatal("stale preview was installed or the latest revision was not queued")
	}
	m.Update(latest())
	if e.markdown == nil || e.markdown.revision != e.rev || e.markdown.source != "# Current\n\n**fresh**\n" {
		t.Fatalf("latest preview = %+v", e.markdown)
	}
}

func TestDeferredMarkdownKeepsUnchangedRowsRenderedDuringInsert(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.deferMarkdown = true
	m.Config.Color = "always"
	m.focus("editor")
	e := m.Editor
	const original = "# Heading\r\n\r\n- type here\r\n\r\n**bold** tail and `code`\r\n"
	e.replaceText(original, strings.Index(original, "type"))
	e.newline = "\r\n"
	m.Update(m.queueMarkdownCompile()())
	press(m, 'i', "i", 0)

	assertFrame := func(row, wantEdited string) {
		t.Helper()
		frame := m.View()
		plain := ansi.Strip(frame.Content)
		if strings.Contains(plain, "# Heading") || strings.Contains(plain, "**bold**") || strings.Contains(plain, "`code`") {
			t.Fatalf("%s: unchanged Markdown reverted to source:\n%s", row, plain)
		}
		if !strings.Contains(plain, wantEdited) {
			t.Fatalf("%s: edited text missing %q:\n%s", row, wantEdited, plain)
		}
		at := strings.Index(e.Value(), "tail")
		for y, line := range m.editorFrame.rows {
			if strings.HasPrefix(line.text, "bold tail") {
				p, ok := m.editorFrame.sourceAt(5, y)
				if !ok || p != (sourcePosition{at, len([]rune(e.Value()[:at]))}) {
					t.Fatalf("%s: shifted rendered tail mapped to %+v, ok=%t", row, p, ok)
				}
				return
			}
		}
		t.Fatalf("%s: missing projection for bold row", row)
	}

	assertFrame("before editing", "- type here")
	_, pending := m.Update(key('界', "界"))
	if pending == nil {
		t.Fatal("edit did not queue a compile")
	}
	assertFrame("while compile is pending", "- 界type here")
	press(m, tea.KeyEnter, "", 0)
	assertFrame("after inserting a new line", "type here")
	_, latest := m.Update(pending())
	if latest == nil {
		t.Fatal("stale result did not queue the latest revision")
	}
	assertFrame("after stale completion", "- 界")
	m.Update(latest())
	assertFrame("after latest completion", "type here")
}

func TestDeferredMarkdownKeepsActiveListMarkerStyleWhileTyping(t *testing.T) {
	for _, marker := range []string{"- ", "  1. ", "> - "} {
		t.Run(marker, func(t *testing.T) {
			const heading = "## Activities\r\n\r\n"
			body := strings.Repeat("words ", 24) + "tail"
			original := heading + marker + body + "\r\n\r\n## Notes\r\n"
			m := markdownViewModel(t, original)
			m.Config.Color = "always"
			m.deferMarkdown = true
			e := m.Editor
			e.replaceText(original, len(heading+marker+body)-1)
			m.Update(m.queueMarkdownCompile()())
			press(m, 'A', "A", 0)

			column := strings.IndexAny(marker, "-1")
			markerCell := func(view string) uv.Cell {
				t.Helper()
				for y, row := range strings.Split(view, "\n") {
					pos := e.Area.PositionAt(0, y)
					if pos.Row == e.Area.Line() && pos.Col == 0 {
						screen := uv.NewScreenBuffer(e.Area.Width(), 1)
						uv.NewStyledString(row).Draw(&screen, screen.Bounds())
						return *screen.CellAt(column, 0)
					}
				}
				t.Fatal("start of wrapped list item fell out of view")
				return uv.Cell{}
			}
			styles := m.markdownStyles()
			want := markerCell(e.renderMarkdown(styles, false))
			plain := markerCell(e.view())
			if want.Equal(&plain) || want.Content != marker[column:column+1] {
				t.Fatal("fixture requires a styled source list marker")
			}
			assertMarker := func(when string) {
				t.Helper()
				if got := markerCell(e.renderMarkdown(styles, false)); !got.Equal(&want) {
					t.Fatalf("%s: marker %q has style %+v, want %q with style %+v", when, got.Content, got.Style, want.Content, want.Style)
				}
			}
			_, pending := m.Update(key('界', "界"))
			if pending == nil || !strings.Contains(e.Value(), "tail界") {
				t.Fatal("insert did not update the source and queue a compile")
			}
			assertMarker("while compile is pending")
			m.Update(pending())
			assertMarker("after compile")

			// Editing the marker itself must display the new source and drop
			// the old marker styling until the current revision is parsed.
			withoutMarker := strings.Replace(e.Value(), marker+body, marker[:column]+"x "+body, 1)
			e.replaceText(withoutMarker, len(heading)+column+2)
			if got, plain := markerCell(e.renderMarkdown(styles, false)), markerCell(e.view()); !got.Equal(&plain) || got.Content != "x" {
				t.Fatalf("edited marker %q has style %+v, want plain current source", got.Content, got.Style)
			}
		})
	}
}

func TestDeferredMarkdownStopsReusingRowsAcrossAnEditedFence(t *testing.T) {
	for _, marker := range []string{"```", "~~~"} {
		t.Run(marker, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.deferMarkdown = true
			m.Config.Color = "always"
			m.focus("editor")
			e := m.Editor
			const before = "# Heading\r\n\r\ntext\r\n\r\n**bold** tail\r\n"
			after := strings.Replace(before, "text", marker, 1)
			position := strings.Index(before, "text")
			e.replaceText(before, position)
			m.Update(m.queueMarkdownCompile()())
			if plain := ansi.Strip(m.View().Content); strings.Contains(plain, "**bold** tail") {
				t.Fatal("initial fixture was not rendered as prose")
			}

			e.replaceText(after, position)
			pending := m.queueMarkdownCompile()
			for _, completion := range []bool{false, true} {
				if completion {
					m.Update(pending())
				}
				plain := ansi.Strip(m.View().Content)
				if strings.Contains(plain, "# Heading") || !strings.Contains(plain, "**bold** tail") {
					t.Fatalf("bad frame after opening fence (compile completed=%t):\n%s", completion, plain)
				}
			}
		})
	}
}
