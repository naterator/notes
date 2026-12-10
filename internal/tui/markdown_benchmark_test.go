//go:build !plan9

package tui

import (
	"fmt"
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

func BenchmarkCompileMarkdownTenFences(b *testing.B) {
	var source strings.Builder
	for block := range 10 {
		fmt.Fprintf(&source, "## Block %d\n\n```go\npackage example\n", block)
		for line := range 32 {
			fmt.Fprintf(&source, "func Value%d() int { return %d }\n", line, block*32+line)
		}
		source.WriteString("```\n\n")
	}
	data := []byte(source.String())
	b.Run("cold", func(b *testing.B) {
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		for b.Loop() {
			compileMarkdownWithSyntax(data, defaultMarkdownSyntaxCache())
		}
	})
	b.Run("cached", func(b *testing.B) {
		cache := defaultMarkdownSyntaxCache()
		compileMarkdownWithSyntax(data, cache)
		b.SetBytes(int64(len(data)))
		b.ReportAllocs()
		for b.Loop() {
			compileMarkdownWithSyntax(data, cache)
		}
	})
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
