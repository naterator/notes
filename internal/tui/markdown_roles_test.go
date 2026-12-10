//go:build !plan9

package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestMarkdownCompiledRolesAndPrecedence(t *testing.T) {
	const source = "\xef\xbb\xbf---\r\ncolor: \"#fff\"\r\n...\r\n\r\n# Top\r\n## **Heading**\r\n\r\n> quote #work and \\#escaped\r\n\r\n- [x] done [link with `chip`](https://example.org/path)\r\n\r\n```go\r\n\tcode #not-a-tag\r\n```\r\n"
	rows := compileMarkdown([]byte(source)).lines
	cases := []struct {
		row  int
		text string
		role markdownRole
	}{
		{1, "color:", roleFrontMatterKey}, {1, "#fff", roleFrontMatterValue},
		{4, "Top", roleH1}, {5, "Heading", roleStrong},
		{7, "▌", roleQuoteBar}, {7, "quote", roleQuoteText}, {7, "#work", roleTag},
		{9, "☑", roleTaskDone}, {9, "done", roleTaskDoneText}, {9, "link with", roleLink}, {9, "chip", roleCode}, {9, "↗ example.org", roleURL},
		{11, "```", roleCodeFence}, {11, "go", roleCodeLanguage}, {12, "code", roleCodeBlock},
	}
	for _, tc := range cases {
		found := false
		for _, span := range rows[tc.row] {
			if !strings.Contains(span.text, tc.text) {
				continue
			}
			found = true
			if actual := markdownRoleFor(span); actual != tc.role {
				t.Errorf("row %d span %q: role %d, want %d", tc.row, span.text, actual, tc.role)
			}
			if tc.row == 9 && tc.role != roleTaskDone && span.format&mdTaskDoneText == 0 {
				t.Errorf("completed-task span %q lost its strikethrough flag", span.text)
			}
			break
		}
		if !found {
			t.Errorf("row %d has no span containing %q: %+v", tc.row, tc.text, rows[tc.row])
		}
	}
	for _, row := range []int{1, 7, 12} {
		for _, span := range rows[row] {
			if markdownRoleFor(span) == roleTag && span.text != "#work" {
				t.Errorf("unexpected tag color on row %d: %q", row, span.text)
			}
		}
	}
}

func TestColorlessPreviewKeepsSyntaxAndStructuralSymbols(t *testing.T) {
	const raw = "first\n\n# Heading\n\n**bold** `code` [link](other.md)\n\n- [x] finished\n\n> quote\n\n---\n"
	e := NewEditor("vim", raw)
	e.SetSize(50, 18)
	view := ansi.Strip(e.markdownView(markdownStyles{preserveSyntax: true}))
	for _, want := range []string{"# Heading", "**bold** `code` [link](other.md)", "☑ finished", "│ quote", strings.Repeat("─", 50)} {
		if !strings.Contains(view, want) {
			t.Errorf("missing %q from colorless preview:\n%s", want, view)
		}
	}
}

func TestATXMarkersAndBadgePreserveHeadingWidth(t *testing.T) {
	for level := 1; level <= 6; level++ {
		marker := strings.Repeat("#", level)
		raw := marker + " Heading " + marker
		preview := buildMarkdownPreview(raw+"\r\n", 1)
		line, ok := preview.lineForView(0, 40, false)
		if !ok {
			t.Fatalf("heading level %d missing from preview", level)
		}
		colored := ansi.Strip((markdownStyles{}).render(line))
		if ansi.StringWidth(colored) != ansi.StringWidth(raw) {
			t.Errorf("level %d changed width: %q to %q", level, raw, colored)
		}
		if level == 1 && (!strings.HasPrefix(colored, " Heading ") || markdownRoleFor(line[0]) != roleH1) {
			t.Errorf("H1 badge = %q, first role %d", colored, markdownRoleFor(line[0]))
		}
		if level > 1 && (!strings.HasPrefix(colored, marker) || line[0].format&mdHeadingMarker == 0) {
			t.Errorf("level %d markers lost dim rendering: %q", level, colored)
		}
		plain, _ := preview.lineForView(0, 40, true)
		if got := ansi.Strip((markdownStyles{}).render(plain)); got != raw {
			t.Errorf("colorless heading changed: %q, want %q", got, raw)
		}
	}
}

func TestSetextUnderlineFillsItsOwnRow(t *testing.T) {
	for _, tc := range []struct{ source, line string }{{"Heading\n===\n", "═"}, {"Heading\n---\n", "─"}} {
		preview := buildMarkdownPreview(tc.source, 1)
		underline, ok := preview.lineForView(1, 23, false)
		if !ok || len(underline) != 1 || underline[0].text != strings.Repeat(tc.line, 23) {
			t.Fatalf("Setext underline = %+v", underline)
		}
	}
}

func TestMarkdownStyledATXHeadingKeepsFollowingColumns(t *testing.T) {
	raw := "## **Bold** and [link](https://example.test) ##"
	preview := buildMarkdownPreview(raw, 1)
	line, ok := preview.lineForView(0, 80, false)
	view := ansi.Strip((markdownStyles{}).render(line))
	if !ok || ansi.StringWidth(view) != ansi.StringWidth(raw) {
		t.Fatalf("styled heading changed width: %q to %q", raw, view)
	}
	for _, span := range line {
		if span.text == "Bold" && markdownRoleFor(span) == roleStrong {
			return
		}
	}
	t.Fatal("strong heading text lost its own role")
}
