//go:build !plan9

package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/pkg/notebook"
)

func tagGroupsInLine(line markdownLine) []string {
	var groups []string
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			groups = append(groups, current.String())
			current.Reset()
		}
	}
	for _, span := range line {
		if markdownRoleFor(span) == roleTag {
			current.WriteString(span.text)
			continue
		}
		flush()
	}
	flush()
	return groups
}

func lineRenderedText(line markdownLine) string {
	return ansi.Strip((markdownStyles{}).render(line))
}

func TestCompiledMarkdownFrontMatterScalarAndUnderscoreTags(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for _, eolName := range []string{"lf", "crlf"} {
		eol := "\n"
		if eolName == "crlf" {
			eol = "\r\n"
		}
		for _, closer := range []string{"---", "..."} {
			t.Run(eolName+" "+closer, func(t *testing.T) {
				source := bom + "---" + eol +
					"summary: |" + eol +
					"  ---" + eol +
					"  Tags: #example" + eol +
					"title: Draft" + eol +
					closer + eol +
					"# A" + eol + eol +
					"Body #home_office and #work/project_name and **#bold_tag**; " +
					"literal abc_#home_office; code `#work/project_name`; " +
					"https://example.com/#home_office and \\#work/project_name." + eol
				rows := compileMarkdown([]byte(source)).lines
				for row := 0; row <= 5; row++ {
					for _, span := range rows[row] {
						if markdownRoleFor(span) == roleTag {
							t.Fatalf("front matter row %d highlighted tag span %q", row, span.text)
						}
					}
				}
				for _, span := range rows[2] {
					if role := markdownRoleFor(span); role == roleRule || role == roleH1 || role == roleH2 {
						t.Fatalf("indented scalar delimiter rendered as %d: %+v", role, rows[2])
					}
				}
				if !hasRoleText(rows[3], roleFrontMatterValue, "#example") {
					t.Fatalf("scalar metadata value missing: %+v", rows[3])
				}
				if !hasRoleText(rows[6], roleH1, "A") {
					t.Fatalf("real heading missing: %+v", rows[6])
				}
				groups := tagGroupsInLine(rows[8])
				want := []string{"#home_office", "#work/project_name", "#bold_tag"}
				if strings.Join(groups, ",") != strings.Join(want, ",") {
					t.Fatalf("tag spans = %q, want %q; row=%+v", groups, want, rows[8])
				}
				rendered := lineRenderedText(rows[8])
				for _, token := range want {
					if !strings.Contains(rendered, token) {
						t.Fatalf("rendered body missing full tag %q: %q", token, rendered)
					}
				}
				if !strings.Contains(rendered, "abc_#home_office") {
					t.Fatalf("literal text altered: %q", rendered)
				}
			})
		}
	}
}

func hasRoleText(line markdownLine, role markdownRole, want string) bool {
	for _, span := range line {
		if markdownRoleFor(span) == role && strings.Contains(span.text, want) {
			return true
		}
	}
	return false
}

func TestCompiledMarkdownBOMHeadingsAndTags(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for _, eol := range []string{"\n", "\r\n"} {
		eolName := map[string]string{"\n": "lf", "\r\n": "crlf"}[eol]
		for _, indent := range []string{"", " ", "  ", "   "} {
			t.Run("atx "+eolName+" indent "+string(rune('0'+len(indent))), func(t *testing.T) {
				base := indent + "# Titled" + eol + "Body"
				plain := compileMarkdown([]byte(base)).lines
				bomRows := compileMarkdown([]byte(bom + base)).lines
				if !hasRoleText(bomRows[0], roleH1, "Titled") {
					t.Fatalf("BOM heading row = %+v", bomRows[0])
				}
				if lineRenderedText(bomRows[0]) != lineRenderedText(plain[0]) {
					t.Fatalf("BOM heading = %q, plain = %q", lineRenderedText(bomRows[0]), lineRenderedText(plain[0]))
				}
				if strings.ContainsRune(lineRenderedText(bomRows[0]), '\ufeff') {
					t.Fatalf("BOM leaked into rendered heading: %q", lineRenderedText(bomRows[0]))
				}
				if lineRenderedText(bomRows[1]) != lineRenderedText(plain[1]) {
					t.Fatalf("BOM body row = %q, plain = %q", lineRenderedText(bomRows[1]), lineRenderedText(plain[1]))
				}
			})
		}
		t.Run("setext "+eolName, func(t *testing.T) {
			base := "Setext title" + eol + "=====" + eol + "Body"
			plain := compileMarkdown([]byte(base)).lines
			bomRows := compileMarkdown([]byte(bom + base)).lines
			if !hasRoleText(bomRows[0], roleH1, "Setext") {
				t.Fatalf("BOM setext row = %+v", bomRows[0])
			}
			for row := 0; row < 2; row++ {
				if lineRenderedText(bomRows[row]) != lineRenderedText(plain[row]) {
					t.Fatalf("BOM setext row %d = %q, plain = %q", row, lineRenderedText(bomRows[row]), lineRenderedText(plain[row]))
				}
			}
		})
		t.Run("four spaces remain indented code "+eolName, func(t *testing.T) {
			rows := compileMarkdown([]byte(bom + "    # Not heading" + eol + "Body")).lines
			for _, span := range rows[0] {
				if markdownRoleFor(span) == roleH1 {
					t.Fatalf("indented code became H1: %+v", rows[0])
				}
			}
		})
		t.Run("first line underscore tags "+eolName, func(t *testing.T) {
			base := "#home_office and #work/project_name" + eol
			plain := compileMarkdown([]byte(base)).lines
			bomRows := compileMarkdown([]byte(bom + base)).lines
			want := []string{"#home_office", "#work/project_name"}
			if got := tagGroupsInLine(plain[0]); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("plain tags = %q", got)
			}
			if got := tagGroupsInLine(bomRows[0]); strings.Join(got, ",") != strings.Join(want, ",") {
				t.Fatalf("BOM tags = %q, row=%+v", got, bomRows[0])
			}
			if lineRenderedText(bomRows[0]) != lineRenderedText(plain[0]) {
				t.Fatalf("BOM tag row = %q, plain = %q", lineRenderedText(bomRows[0]), lineRenderedText(plain[0]))
			}
		})
	}
}

func TestPaletteHeadingsRespectBOMAndYAML(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{"bom atx lf", bom + "# Title\n\nBody\n", []string{"# Title"}},
		{"bom atx crlf", bom + "# Title\r\n\r\nBody\r\n", []string{"# Title"}},
		{"bom indented atx", bom + "  # Title\nBody\n", []string{"# Title"}},
		{"bom setext", bom + "Setext title\n=====\nBody\n", []string{"# Setext title"}},
		{"yaml scalar and comments", bom + "---\nsummary: |\n  ---\n  ## Fake\n  Tags: #example\n...\n# Real\n\n## Activities\n", []string{"# Real", "## Activities"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			items := paletteHeadingItems(notebook.Note{ID: "note.md", Content: []byte(tc.content)})
			got := make([]string, len(items))
			for i, item := range items {
				got[i] = item.label
			}
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Fatalf("palette headings = %q, want %q", got, tc.want)
			}
		})
	}
}
