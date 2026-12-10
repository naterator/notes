//go:build !plan9

package tui

import "testing"

func TestEditorMarkdownSyntaxCachePersistsAcrossInlineEdits(t *testing.T) {
	const original = "```go\nvar value = 1\n```\n\nnote\n"
	e := NewEditor("vim", original)
	styles := markdownStyles{codeHighlighting: true}

	_ = e.renderMarkdown(styles, true)
	if e.markdownSyntaxCache == nil {
		t.Fatal("inline compilation did not create a syntax cache")
	}
	cache := e.markdownSyntaxCache
	if cache.tokenizations != 1 {
		t.Fatalf("initial inline tokenizations = %d, want 1", cache.tokenizations)
	}

	e.replaceText("```go\nvar value = 1\n```\n\nchanged\n", len(e.Text))
	_ = e.renderMarkdown(styles, true)
	if e.markdownSyntaxCache != cache {
		t.Fatal("inline compilation replaced the editor's syntax cache")
	}
	if cache.tokenizations != 1 {
		t.Fatalf("unrelated inline edit retokenized the fenced block: %d", cache.tokenizations)
	}
}
