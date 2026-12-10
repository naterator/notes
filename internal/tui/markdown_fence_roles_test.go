//go:build !plan9

package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestFencedSyntaxUsesOriginalRangesAndFollowsMarkdownView(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color, m.Config.Theme = "always", "default-dark"
	raw := "# Example\r\n\r\n```go\r\n\tvar sample = \"界\"\r\n```\r\n"
	cache := defaultMarkdownSyntaxCache()
	preview := buildMarkdownPreviewWithSyntax(raw, 0, cache)
	spans := preview.lines[3]
	keyword := false
	for _, span := range spans {
		if span.syntax == markdownSyntaxKeyword && span.text == "var" {
			keyword = raw[span.byteStart:span.byteEnd] == "var" && markdownRoleFor(span) == roleSyntaxKeyword
		}
	}
	if !keyword {
		t.Fatalf("Go keyword range did not point to raw source: %+v", spans)
	}
	for _, mode := range []string{"rendered", "highlighted"} {
		m.Config.TUI.CodeHighlighting = true
		m.setMarkdownView(mode)
		e := NewEditor("vim", raw)
		e.SetSize(48, 10)
		styles := m.markdownStyles()
		out := e.markdownView(styles)
		keywordText := styles.roles.colors[roleSyntaxKeyword].Render("var")
		if !strings.Contains(out, keywordText) || !strings.Contains(ansi.Strip(out), "    var sample = \"界\"") {
			t.Fatalf("%s did not style Go keyword in its source column: %q", mode, out)
		}
		m.Config.TUI.CodeHighlighting = false
		off := e.markdownView(m.markdownStyles())
		if strings.Contains(off, keywordText) || ansi.Strip(out) != ansi.Strip(off) {
			t.Fatalf("%s setting changed source geometry", mode)
		}
	}
	reused := buildMarkdownPreviewWithSyntax("\r\n"+raw, 1, cache)
	if cache.tokenizations != 1 || len(reused.lines[4]) < 2 {
		t.Fatal("moving an unchanged fenced block did not reuse cached tokens")
	}
}

func TestFencedSyntaxRendersLexerRolesInBothDefaults(t *testing.T) {
	raw := strings.Join([]string{
		"# Example", "",
		"```go", "var sample = 7", "```", "",
		"```sh", "echo ok", "```", "",
		"```json", `{"count": 42}`, "```", "",
		"```yaml", "# named comment", "enabled: true", "```", "",
	}, "\n")
	e := NewEditor("vim", raw)
	e.SetSize(48, 20)
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	for _, scheme := range []string{"default-dark", "default-light"} {
		t.Run(scheme, func(t *testing.T) {
			m.Config.Theme = scheme
			styles := m.markdownStyles()
			view := e.markdownView(styles)
			for _, expected := range []struct {
				role markdownRole
				text string
			}{
				{roleSyntaxKeyword, "var"},
				{roleSyntaxBuiltin, "echo"},
				{roleSyntaxNumber, "42"},
				{roleSyntaxComment, "# named comment"},
			} {
				if !strings.Contains(view, styles.roles.colors[expected.role].Render(expected.text)) {
					t.Errorf("%q did not render with syntax role %d", expected.text, expected.role)
				}
			}
		})
	}
}
