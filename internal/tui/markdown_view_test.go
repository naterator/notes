//go:build !plan9

package tui

import (
	"context"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/theme"
	"github.com/naterator/notes/pkg/notebook"
)

const markdownViewFixture = "# Heading\n\n**bold** and *emphasis*\n[link](https://example.test) and `inline`\n> quote\n- [ ] task\n```go\nfmt.Println(\"ok\")\n```\ntail\n"

func markdownViewModel(t *testing.T, content string) *Model {
	t.Helper()
	m := modelFixture(t, "vim")
	n, err := m.Store.Create(context.Background(), notebook.NewOptions{
		Title: "Markdown sample",
		Path:  "markdown.md",
		Stdin: []byte(content),
	})
	if err != nil {
		t.Fatal(err)
	}
	// notebook.Create writes title metadata before the supplied body. Replace
	// that generated document so the editor fixture exercises exact source
	// offsets and line endings instead of the notebook title template.
	if err := os.WriteFile(n.Path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.open(n.ID); err != nil {
		t.Fatal(err)
	}
	m.Config.Color = "never"
	m.Update(tea.WindowSizeMsg{Width: 140, Height: 40})
	m.focus("editor")
	return m
}

func markdownViewAtEnd(m *Model) {
	m.Editor.Pos = len(m.Editor.Text)
	m.Editor.render()
}

func TestMarkdownViewLeavesActiveLineAsSource(t *testing.T) {
	m := markdownViewModel(t, markdownViewFixture)
	m.Config.Color = "always"
	m.Editor.Pos = 0
	m.Editor.render()
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "# Heading") {
		t.Fatalf("active Markdown line was rendered instead of left editable:\n%s", plain)
	}

	markdownViewAtEnd(m)
	plain = ansi.Strip(m.View().Content)
	for _, source := range []string{"# Heading", "**bold**", "*emphasis*", "[link](https://example.test)", "`inline`", "> quote", "- [ ] task"} {
		if strings.Contains(plain, source) {
			t.Fatalf("inactive source marker %q remained in rendered view:\n%s", source, plain)
		}
	}
	for _, rendered := range []string{"Heading", "bold", "emphasis", "link", "inline", "quote", "task", "fmt.Println(\"ok\")"} {
		if !strings.Contains(plain, rendered) {
			t.Fatalf("rendered Markdown text %q is missing:\n%s", rendered, plain)
		}
	}
}

func TestMarkdownViewDoesNotMutateEditorState(t *testing.T) {
	m := markdownViewModel(t, markdownViewFixture)
	markdownViewAtEnd(m)
	source, pos, area, row, scroll := m.Editor.Value(), m.Editor.Pos, m.Editor.Area.Value(), m.Editor.Area.Line(), m.Editor.Area.ScrollYOffset()
	_ = m.View()
	if got := m.Editor.Value(); got != source {
		t.Fatalf("rendered Markdown changed source text: got %q, want %q", got, source)
	}
	if m.Editor.Pos != pos || m.Editor.Area.Value() != area || m.Editor.Area.Line() != row || m.Editor.Area.ScrollYOffset() != scroll {
		t.Fatalf("rendered Markdown changed editor state: pos %d/%d row %d/%d scroll %d/%d", m.Editor.Pos, pos, m.Editor.Area.Line(), row, m.Editor.Area.ScrollYOffset(), scroll)
	}
	if m.Dirty {
		t.Fatal("rendering Markdown marked the note dirty")
	}
}

func TestMarkdownPaletteTogglePreservesSourcePosition(t *testing.T) {
	m := markdownViewModel(t, markdownViewFixture)
	marker := strings.Index(m.Editor.Value(), "emphasis")
	if marker < 0 {
		t.Fatal("fixture lost emphasis marker")
	}
	m.Editor.Pos = marker
	m.Editor.render()
	before := m.Editor.Pos
	if cmd := m.action("markdown"); cmd != nil {
		m.Update(cmd())
	}
	if m.Editor.Pos != before {
		t.Fatalf("Markdown view toggle moved source cursor: got %d, want %d", m.Editor.Pos, before)
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "**bold**") || !strings.Contains(plain, "[link](https://example.test)") {
		t.Fatalf("Markdown source toggle did not restore editable source:\n%s", plain)
	}
	if cmd := m.action("markdown"); cmd != nil {
		m.Update(cmd())
	}
	if m.Editor.Pos != before {
		t.Fatalf("second Markdown toggle moved source cursor: got %d, want %d", m.Editor.Pos, before)
	}
}

func TestMarkdownVisualSelectionKeepsSourceLiteral(t *testing.T) {
	m := markdownViewModel(t, markdownViewFixture)
	m.Editor.Mode = "VISUAL"
	m.Editor.VisualStart = 0
	m.Editor.Pos = strings.Index(m.Editor.Value(), "emphasis") + len("emphasis")
	m.Editor.render()
	plain := ansi.Strip(m.View().Content)
	for _, source := range []string{"# Heading", "**bold**", "*emphasis*"} {
		if !strings.Contains(plain, source) {
			t.Fatalf("visual selection lost source Markdown %q:\n%s", source, plain)
		}
	}
	if got := m.Editor.Value(); got != markdownViewFixture {
		t.Fatalf("visual Markdown rendering changed source text: %q", got)
	}
}

func TestMarkdownViewHandlesCRLFWithoutChangingLineEndings(t *testing.T) {
	content := "# One\r\n\r\n**two**\r\nlast\r\n"
	m := markdownViewModel(t, content)
	m.Config.Color = "always"
	markdownViewAtEnd(m)
	plain := ansi.Strip(m.View().Content)
	if strings.Contains(plain, "\r") {
		t.Fatalf("CRLF carriage returns leaked into rendered terminal view:\n%s", plain)
	}
	if strings.Contains(plain, "# One") || !strings.Contains(plain, "One") || strings.Contains(plain, "**two**") || !strings.Contains(plain, "two") {
		t.Fatalf("CRLF Markdown lines were not rendered correctly:\n%s", plain)
	}
	if got := m.Editor.Value(); got != content {
		t.Fatalf("rendering CRLF Markdown changed line endings: %q", got)
	}
}

func TestMarkdownViewNeverEmitsColorWhenDisabled(t *testing.T) {
	m := markdownViewModel(t, markdownViewFixture)
	markdownViewAtEnd(m)
	if view := m.View().Content; strings.Contains(view, "\x1b[") {
		t.Fatalf("Color=never Markdown view contains ANSI escapes: %q", view)
	}
}

func TestMarkdownFormattingSettingCanDisablePreview(t *testing.T) {
	m := markdownViewModel(t, markdownViewFixture)
	m.Config.TUI.MarkdownFormatting = false
	markdownViewAtEnd(m)
	plain := ansi.Strip(m.View().Content)
	for _, source := range []string{"# Heading", "**bold**", "*emphasis*", "[link](https://example.test)", "`inline`", "> quote", "- [ ] task"} {
		if !strings.Contains(plain, source) {
			t.Fatalf("disabled Markdown formatting hid source %q:\n%s", source, plain)
		}
	}
	m.action("markdown")
	if !m.markdownFormatting() || m.Config.TUI.MarkdownFormatting {
		t.Fatal("the session toggle did not override the saved preference")
	}
	m.applySetting(m.Config, "tui.markdown_formatting")
	if m.markdownFormatting() {
		t.Fatal("applying the saved preference did not clear the session override")
	}
}

func TestMarkdownStylesApplyToRenderedSpans(t *testing.T) {
	m := markdownViewModel(t, markdownViewFixture)
	m.Config.Color = "always"
	rendered := m.markdownStyles().render(markdownLine{{text: "Heading", format: mdHeading}})
	if !strings.Contains(rendered, "\x1b[") {
		t.Fatalf("heading span did not receive a terminal style: %q", rendered)
	}
	if got := ansi.Strip(rendered); got != "Heading" {
		t.Fatalf("styling changed heading text: %q", got)
	}
}

func TestMarkdownInlineCodeUsesDerivedRole(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	for _, scheme := range theme.List() {
		if scheme.Kind == "terminal" {
			continue
		}
		m.Config.Theme = scheme.ID
		p := m.palette().Markdown
		actual := m.markdownStyles().render(markdownLine{{text: "inline", format: mdCode}})
		want := lipgloss.NewStyle().Foreground(lipgloss.Color(p.Code)).Background(lipgloss.Color(p.CodeBackground)).Render("inline")
		if actual != want || !strings.Contains(actual, "\x1b[") {
			t.Fatalf("%s: inline code did not use derived foreground and background: %q, want %q", scheme.ID, actual, want)
		}
		if got := theme.Get(scheme.ID).Key; got != scheme.Palette.Key {
			t.Fatalf("%s: Markdown rendering changed shared palette Key from %q to %q", scheme.ID, scheme.Palette.Key, got)
		}
	}
}

func TestMarkdownViewPreservesPrintableControlPlaceholder(t *testing.T) {
	content := "# Heading\n\n**bold** and control \x01\nlast\n"
	m := markdownViewModel(t, content)
	markdownViewAtEnd(m)
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "␁") {
		t.Fatalf("control character did not receive a printable placeholder:\n%s", plain)
	}
	if !strings.Contains(m.Editor.Value(), "\x01") {
		t.Fatal("control character was changed in the editable source")
	}
}

func TestMarkdownPreviewFitsWrappedSourceRows(t *testing.T) {
	content := strings.Repeat("Long **phrase** ", 7) + "\n\nTail"
	e := NewEditor("vim", content)
	e.SetSize(24, 16)
	if active := ansi.Strip(e.markdownView(markdownStyles{})); !strings.Contains(active, "**phrase**") {
		t.Fatalf("wrapped active paragraph lost source: %q", active)
	}
	e.Pos = e.lastLine()
	e.render()
	src := ansi.Strip(e.view())
	got := ansi.Strip(e.markdownView(markdownStyles{}))
	if strings.Contains(got, "**") || strings.Count(got, "phrase") != 7 {
		t.Fatalf("wrapped preview lost text or kept syntax: %q", got)
	}
	if strings.Count(src, "\n") != strings.Count(got, "\n") || strings.Index(src, "\nTail") < 0 ||
		strings.Count(strings.SplitN(src, "Tail", 2)[0], "\n") != strings.Count(strings.SplitN(got, "Tail", 2)[0], "\n") {
		t.Fatalf("preview changed the number of source rows: source %q, preview %q", src, got)
	}
}

func TestMarkdownCursorFallbackStylesSourceAndKeepsWideCursor(t *testing.T) {
	t.Setenv("TERM", "dumb")
	m := markdownViewModel(t, "**你** tail\r\n\r\n**other**\r\n")
	m.Config.Color, m.Config.Theme = "always", "default-dark"
	m.realCursor = false
	m.Editor.Pos = 2
	m.Editor.Area.SetVirtualCursor(true)
	m.Editor.Area.Focus()
	m.Editor.render()
	styles := m.markdownStyles()
	view := m.Editor.markdownView(styles)
	row := strings.Split(view, "\n")[0]
	if got := ansi.Strip(row); !strings.HasPrefix(got, "**你** tail") {
		t.Fatalf("virtual cursor source row concealed markup: %q", got)
	}
	if !strings.Contains(row, styles.roles.colors[roleMarker].Render("**")) {
		t.Fatalf("virtual cursor source row did not color its markers: %q", row)
	}
	cell := ansi.Cut(row, 2, 4)
	// The widget can encode its reverse video with or without an explicit
	// foreground. Check the cursor on the full-width glyph in either case.
	reversed := strings.Contains(cell, "\x1b[7m你") || strings.Contains(cell, "\x1b[7;37m你")
	if ansi.Strip(cell) != "你" || !reversed {
		t.Fatalf("virtual cursor did not survive on the wide rune: %q", cell)
	}
	if strings.Contains(ansi.Strip(view), "**other**") {
		t.Fatal("inactive row stopped rendering markup in the fallback")
	}
}

func TestMarkdownViewAlignsTableAndFallsBackAtNarrowWidths(t *testing.T) {
	const content = "| Project | Count |\n| ------- | ----: |\n| **Notes** | 2 |\n\nTail"
	e := NewEditor("vim", content)
	e.Pos = len(e.Text)
	e.render()
	wide := ansi.Strip(e.markdownView(markdownStyles{}))
	for _, row := range []string{"Project │ Count", "────────┼─────", "Notes   │     2"} {
		if !strings.Contains(wide, row) {
			t.Fatalf("formatted table row %q missing from %q", row, wide)
		}
	}
	e.SetSize(14, 16)
	narrow := ansi.Strip(e.markdownView(markdownStyles{}))
	if !strings.Contains(narrow, "| Project |") || strings.Contains(narrow, "│") {
		t.Fatalf("narrow table did not keep its source: %q", narrow)
	}
}
