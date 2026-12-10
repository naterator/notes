//go:build !plan9

package tui

import (
	"bytes"
	"testing"
)

func TestMarkdownSyntaxRoles(t *testing.T) {
	tests := []struct {
		name string
		info string
		body string
		want []markdownSyntaxRole
	}{
		{
			name: "go",
			info: "go",
			body: `package main
import "fmt"
// comment
type Widget struct { Value int }
func main() { fmt.Println("ok", len([]int{1})) }`,
			want: []markdownSyntaxRole{
				markdownSyntaxKeyword, markdownSyntaxType, markdownSyntaxString,
				markdownSyntaxNumber, markdownSyntaxComment, markdownSyntaxFunction,
				markdownSyntaxBuiltin, markdownSyntaxPunctuation,
			},
		},
		{
			name: "shell",
			info: "sh",
			body: "#!/bin/sh\nif [ \"$1\" = \"ok\" ]; then\n  echo 42 # comment\nfi\n",
			want: []markdownSyntaxRole{
				markdownSyntaxKeyword, markdownSyntaxString, markdownSyntaxNumber,
				markdownSyntaxComment, markdownSyntaxBuiltin, markdownSyntaxOperator,
				markdownSyntaxPunctuation,
			},
		},
		{
			name: "json",
			info: "json",
			body: `{"name": "notes", "count": 42, "ok": true}`,
			want: []markdownSyntaxRole{
				markdownSyntaxKeyword, markdownSyntaxString, markdownSyntaxNumber,
				markdownSyntaxPunctuation,
			},
		},
		{
			name: "yaml",
			info: "yaml",
			body: "name: \"notes\"\nenabled: true\nitems:\n  - 42\n# comment\n",
			want: []markdownSyntaxRole{
				markdownSyntaxKeyword, markdownSyntaxString, markdownSyntaxNumber,
				markdownSyntaxComment, markdownSyntaxPunctuation,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			body := []byte(test.body)
			result := tokenizeMarkdownFence(test.info, body, 0)
			if result.Plain {
				t.Fatalf("tokenization fell back to plain text: %#v", result)
			}
			seen := make(map[markdownSyntaxRole]bool)
			for _, token := range result.Tokens {
				if token.Start < 0 || token.End <= token.Start || token.End > len(body) {
					t.Fatalf("invalid token range %#v for %q", token, body)
				}
				seen[token.Role] = true
			}
			for _, role := range test.want {
				if !seen[role] {
					t.Errorf("role %d missing from %#v", role, result.Tokens)
				}
			}
		})
	}
}

func TestMarkdownSyntaxFallbacks(t *testing.T) {
	tests := []struct {
		name        string
		info        string
		body        []byte
		sourceStart int
	}{
		{name: "missing info", body: []byte("func main() {}")},
		{name: "unknown info", info: "not-a-language", body: []byte("hello")},
		{name: "large block", info: "go", body: bytes.Repeat([]byte("x"), markdownSyntaxBlockLimit+1)},
		{name: "outside preview", info: "go", body: []byte("x"), sourceStart: markdownSyntaxPreviewLimit - 0},
		{name: "crosses preview", info: "go", body: []byte("xx"), sourceStart: markdownSyntaxPreviewLimit - 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			result := tokenizeMarkdownFence(test.info, test.body, test.sourceStart)
			if !result.Plain {
				t.Fatalf("expected plain fallback, got %#v", result)
			}
			if len(result.Tokens) != 0 {
				t.Fatalf("plain fallback returned tokens: %#v", result.Tokens)
			}
		})
	}
}

func TestMarkdownSyntaxCRLFAndTabs(t *testing.T) {
	body := []byte("\tif x := \"x\"; x != \"\" {\r\n\t\treturn 7\r\n}\r\n")
	const sourceStart = 17
	result := tokenizeMarkdownFence("go", body, sourceStart)
	if result.Plain {
		t.Fatalf("tokenization fell back to plain text: %#v", result)
	}
	var stringToken, numberToken *markdownSyntaxToken
	for i := range result.Tokens {
		token := &result.Tokens[i]
		if string(tokenSource(body, *token, sourceStart)) == `"x"` && stringToken == nil {
			stringToken = token
		}
		if string(tokenSource(body, *token, sourceStart)) == "7" {
			numberToken = token
		}
		if token.Start < sourceStart || token.End > sourceStart+len(body) {
			t.Fatalf("token escaped source body: %#v", *token)
		}
	}
	if stringToken == nil {
		t.Fatalf("string token not found: %#v", result.Tokens)
	}
	if got := string(tokenSource(body, *stringToken, sourceStart)); got != `"x"` {
		t.Fatalf("string token source = %q", got)
	}
	if stringToken.Line != 0 || stringToken.StartColumn != 12 || stringToken.EndColumn != 15 {
		t.Fatalf("string token columns = %#v, want line 0 columns 12:15", *stringToken)
	}
	if numberToken == nil || numberToken.Line != 1 || numberToken.StartColumn != 15 {
		t.Fatalf("number token = %#v, want line 1 column 15", numberToken)
	}

	positions := markdownSyntaxPositions([]byte("界\tX"))
	if positions[3].column != 2 || positions[4].column != 4 {
		t.Fatalf("wide-rune tab columns = %#v, want byte 3 at 2 and byte 4 at 4", positions)
	}
}

func tokenSource(body []byte, token markdownSyntaxToken, sourceStart int) []byte {
	return body[token.Start-sourceStart : token.End-sourceStart]
}

func TestMarkdownSyntaxCache(t *testing.T) {
	cache := newMarkdownSyntaxCache(2)
	bodyA := []byte("package a\n")
	bodyB := []byte("echo 1\n")
	bodyC := []byte("{\"x\": 1}\n")

	first := cache.Tokenize("go", bodyA, 10)
	if first.Plain || cache.tokenizations != 1 {
		t.Fatalf("first tokenization = %#v, count %d", first, cache.tokenizations)
	}
	moved := cache.Tokenize("go", bodyA, 100)
	if moved.Plain || cache.tokenizations != 1 {
		t.Fatalf("cache hit = %#v, count %d", moved, cache.tokenizations)
	}
	if len(first.Tokens) == 0 || moved.Tokens[0].Start-first.Tokens[0].Start != 90 {
		t.Fatalf("cached source translation = %#v -> %#v", first.Tokens, moved.Tokens)
	}

	cache.Tokenize("sh", bodyB, 200)
	cache.Tokenize("go", bodyA, 250)
	cache.Tokenize("json", bodyC, 300)
	if len(cache.entries) != 2 || cache.tokenizations != 3 {
		t.Fatalf("bounded cache = entries %d, tokenizations %d", len(cache.entries), cache.tokenizations)
	}
	cache.Tokenize("go", bodyA, 400)
	if cache.tokenizations != 3 {
		t.Fatalf("recent A entry was evicted unexpectedly: %d", cache.tokenizations)
	}
	cache.Tokenize("sh", bodyB, 500)
	if cache.tokenizations != 4 {
		t.Fatalf("old B entry was not evicted: %d", cache.tokenizations)
	}
}

func BenchmarkMarkdownSyntax64KiB(b *testing.B) {
	line := []byte("func main() { return 123 }\n")
	body := bytes.Repeat(line, (markdownSyntaxBlockLimit+len(line)-1)/len(line))
	body = body[:markdownSyntaxBlockLimit]
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		result := tokenizeMarkdownFence("go", body, 0)
		if result.Plain {
			b.Fatal("64 KiB benchmark unexpectedly used the plain fallback")
		}
	}
}
