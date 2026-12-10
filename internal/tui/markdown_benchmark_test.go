//go:build !plan9

package tui

import (
	"strings"
	"testing"

	"github.com/naterator/notes/internal/config"
)

func benchmarkMarkdownSource() string {
	const example = "## A heading\n\nA paragraph with **strong**, _emphasis_, `code`, and [a link](https://example.com/path).\n\n" +
		"- [ ] Next step #work/notes\n- [x] Completed task\n\n> A quote with `code`\n\n" +
		"```go\nfunc main() {\n\tprintln(\"hello\")\n}\n```\n\n"
	const limit = 256 << 10
	return strings.Repeat(example, limit/len(example)) + strings.Repeat("x", limit%len(example))
}

func BenchmarkCompileMarkdown(b *testing.B) {
	source := []byte(benchmarkMarkdownSource())
	b.SetBytes(int64(len(source)))
	b.ReportAllocs()
	for b.Loop() {
		compileMarkdown(source)
	}
}

func BenchmarkMarkdownView(b *testing.B) {
	e := NewEditor("vim", benchmarkMarkdownSource())
	e.SetSize(100, 24)
	e.jumpLine(500)
	m := Model{Config: config.Defaults("")}
	m.Config.Color = "always"
	styles := m.markdownStyles()
	e.markdownView(styles)
	b.ReportAllocs()
	for b.Loop() {
		e.markdownView(styles)
	}
}
