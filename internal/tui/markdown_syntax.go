//go:build !plan9

package tui

import (
	"crypto/sha256"
	"strings"
	"unicode/utf8"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/x/ansi"
)

// Syntax highlighting is deliberately kept separate from the Markdown
// renderer. The renderer can use the source ranges below without depending
// on Chroma's styles or formatters.
const (
	markdownSyntaxPreviewLimit = 256 << 10
	markdownSyntaxBlockLimit   = 64 << 10
	markdownSyntaxTabWidth     = 4

	defaultMarkdownSyntaxCacheEntries = 64
)

type markdownSyntaxRole uint8

const (
	markdownSyntaxText markdownSyntaxRole = iota
	markdownSyntaxKeyword
	markdownSyntaxString
	markdownSyntaxNumber
	markdownSyntaxComment
	markdownSyntaxFunction
	markdownSyntaxBuiltin
	markdownSyntaxType
	markdownSyntaxOperator
	markdownSyntaxPunctuation
)

// markdownSyntaxToken describes a token in the original source, rather than
// in Chroma's CRLF-normalized input. Start and End are half-open byte offsets.
// Line and the two columns are relative to the code block and use terminal
// cells, so a renderer can use them without reimplementing tab expansion.
type markdownSyntaxToken struct {
	Role                   markdownSyntaxRole
	Start, End             int
	Line                   int
	StartColumn, EndColumn int
}

type markdownSyntaxResult struct {
	Language string
	Plain    bool
	Tokens   []markdownSyntaxToken
}

type markdownSyntaxCacheEntry struct {
	result markdownSyntaxResult
}

// markdownSyntaxCache is a bounded LRU cache of local (block-relative)
// results. The source start is intentionally not part of the key: moving an
// unchanged block should only translate its ranges, not tokenize it again.
type markdownSyntaxCache struct {
	capacity int
	entries  map[[sha256.Size]byte]markdownSyntaxCacheEntry
	order    [][sha256.Size]byte

	// tokenizations is useful to keep the cache's editing behavior explicit in
	// tests. It counts successful Chroma tokenizations, not plain fallbacks.
	tokenizations int
}

func newMarkdownSyntaxCache(capacity int) *markdownSyntaxCache {
	if capacity < 0 {
		capacity = 0
	}
	return &markdownSyntaxCache{
		capacity: capacity,
		entries:  make(map[[sha256.Size]byte]markdownSyntaxCacheEntry),
	}
}

func defaultMarkdownSyntaxCache() *markdownSyntaxCache {
	return newMarkdownSyntaxCache(defaultMarkdownSyntaxCacheEntries)
}

// Tokenize returns source-relative tokens for one fenced block. The body is
// only highlighted when it lies wholly inside the synchronous preview window.
func (c *markdownSyntaxCache) Tokenize(info string, body []byte, sourceStart int) markdownSyntaxResult {
	if sourceStart < 0 || sourceStart >= markdownSyntaxPreviewLimit || len(body) > markdownSyntaxPreviewLimit-sourceStart {
		return markdownSyntaxResult{Language: markdownSyntaxLanguage(info), Plain: true}
	}

	key := markdownSyntaxCacheKey(info, body)
	if c != nil && c.capacity > 0 {
		if entry, ok := c.entries[key]; ok {
			c.touch(key)
			return markdownSyntaxTranslate(entry.result, sourceStart)
		}
	}

	result := tokenizeMarkdownFence(info, body, 0)
	if c != nil && c.capacity > 0 {
		if !result.Plain {
			c.tokenizations++
		}
		c.insert(key, result)
	}
	return markdownSyntaxTranslate(result, sourceStart)
}

// tokenizeMarkdownFence is the cache-free backend used by the cache and the
// benchmark. Its token offsets are relative to body; sourceStart translates
// them to the note's original byte offsets in the returned result.
func tokenizeMarkdownFence(info string, body []byte, sourceStart int) markdownSyntaxResult {
	language := markdownSyntaxLanguage(info)
	result := markdownSyntaxResult{Language: language}
	if language == "" || len(body) > markdownSyntaxBlockLimit || sourceStart < 0 || sourceStart >= markdownSyntaxPreviewLimit || len(body) > markdownSyntaxPreviewLimit-sourceStart {
		result.Plain = true
		return result
	}

	lexer := lexers.Get(language)
	if lexer == nil {
		result.Plain = true
		return result
	}

	input := normalizeMarkdownSyntaxInput(body)
	chromaTokens, err := chroma.Tokenise(chroma.Coalesce(lexer), nil, string(input.text))
	if err != nil {
		result.Plain = true
		return result
	}

	positions := markdownSyntaxPositions(input.text)
	normalizedOffset := 0
	for _, line := range chroma.SplitTokensIntoLines(chromaTokens) {
		for _, token := range line {
			start := normalizedOffset
			end := start + len(token.Value)
			normalizedOffset = end
			if start >= len(input.text) {
				continue
			}

			// SplitTokensIntoLines leaves the line ending on the preceding
			// token. Do not paint the newline (or its CRLF pair), while still
			// advancing the normalized offset for the following line.
			visibleEnd := end
			if strings.HasSuffix(token.Value, "\n") {
				visibleEnd--
			}
			visibleEnd = min(len(input.text), visibleEnd)
			if visibleEnd <= start {
				continue
			}

			localStart, localEnd := input.sourceRange(start, visibleEnd)
			if localStart >= localEnd {
				continue
			}
			startPosition := positions[start]
			endPosition := positions[visibleEnd]
			result.Tokens = append(result.Tokens, markdownSyntaxToken{
				Role:        markdownSyntaxRoleFor(token.Type),
				Start:       sourceStart + localStart,
				End:         sourceStart + localEnd,
				Line:        startPosition.line,
				StartColumn: startPosition.column,
				EndColumn:   endPosition.column,
			})
		}
	}
	return result
}

func markdownSyntaxLanguage(info string) string {
	fields := strings.Fields(info)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func markdownSyntaxRoleFor(tokenType chroma.TokenType) markdownSyntaxRole {
	switch {
	case tokenType == chroma.KeywordType || tokenType == chroma.NameClass:
		return markdownSyntaxType
	case tokenType.InCategory(chroma.Keyword):
		return markdownSyntaxKeyword
	case tokenType.InSubCategory(chroma.LiteralString):
		return markdownSyntaxString
	case tokenType.InSubCategory(chroma.LiteralNumber):
		return markdownSyntaxNumber
	case tokenType.InSubCategory(chroma.Comment) || tokenType.InSubCategory(chroma.CommentPreproc):
		return markdownSyntaxComment
	case tokenType.InSubCategory(chroma.NameFunction):
		return markdownSyntaxFunction
	case tokenType.InSubCategory(chroma.NameBuiltin):
		return markdownSyntaxBuiltin
	case tokenType.InSubCategory(chroma.Operator):
		return markdownSyntaxOperator
	case tokenType.InSubCategory(chroma.Punctuation):
		return markdownSyntaxPunctuation
	default:
		return markdownSyntaxText
	}
}

func markdownSyntaxCacheKey(info string, body []byte) [sha256.Size]byte {
	hash := sha256.New()
	_, _ = hash.Write([]byte(info))
	_, _ = hash.Write([]byte{0})
	_, _ = hash.Write(body)
	var key [sha256.Size]byte
	copy(key[:], hash.Sum(nil))
	return key
}

func (c *markdownSyntaxCache) touch(key [sha256.Size]byte) {
	for i, current := range c.order {
		if current == key {
			copy(c.order[i:], c.order[i+1:])
			c.order[len(c.order)-1] = key
			return
		}
	}
}

func (c *markdownSyntaxCache) insert(key [sha256.Size]byte, result markdownSyntaxResult) {
	if c.capacity <= 0 {
		return
	}
	if _, ok := c.entries[key]; ok {
		c.entries[key] = markdownSyntaxCacheEntry{result: markdownSyntaxCloneResult(result)}
		c.touch(key)
		return
	}
	if len(c.order) >= c.capacity {
		oldest := c.order[0]
		delete(c.entries, oldest)
		c.order = c.order[1:]
	}
	c.entries[key] = markdownSyntaxCacheEntry{result: markdownSyntaxCloneResult(result)}
	c.order = append(c.order, key)
}

func markdownSyntaxCloneResult(result markdownSyntaxResult) markdownSyntaxResult {
	result.Tokens = append([]markdownSyntaxToken(nil), result.Tokens...)
	return result
}

func markdownSyntaxTranslate(result markdownSyntaxResult, sourceStart int) markdownSyntaxResult {
	result = markdownSyntaxCloneResult(result)
	if sourceStart == 0 {
		return result
	}
	for i := range result.Tokens {
		result.Tokens[i].Start += sourceStart
		result.Tokens[i].End += sourceStart
	}
	return result
}

type markdownSyntaxInput struct {
	text   []byte
	starts []int
	ends   []int
}

func normalizeMarkdownSyntaxInput(body []byte) markdownSyntaxInput {
	input := markdownSyntaxInput{
		text:   make([]byte, 0, len(body)),
		starts: make([]int, 0, len(body)),
		ends:   make([]int, 0, len(body)),
	}
	for i := 0; i < len(body); i++ {
		start, end := i, i+1
		if body[i] == '\r' && i+1 < len(body) && body[i+1] == '\n' {
			// Chroma lexers should see one LF. Keep the source range for
			// that LF wide enough to cover the original CRLF pair.
			end = i + 2
			i++
		}
		input.text = append(input.text, body[end-1])
		input.starts = append(input.starts, start)
		input.ends = append(input.ends, end)
	}
	return input
}

func (i markdownSyntaxInput) sourceRange(start, end int) (int, int) {
	if start < 0 {
		start = 0
	}
	if end < start {
		end = start
	}
	if start >= len(i.starts) {
		return len(i.starts), len(i.starts)
	}
	if end > len(i.ends) {
		end = len(i.ends)
	}
	if end <= start {
		return i.starts[start], i.starts[start]
	}
	return i.starts[start], i.ends[end-1]
}

type markdownSyntaxPosition struct {
	line, column int
}

func markdownSyntaxPositions(text []byte) []markdownSyntaxPosition {
	positions := make([]markdownSyntaxPosition, len(text)+1)
	line, column := 0, 0
	for offset := 0; offset < len(text); {
		start := markdownSyntaxPosition{line: line, column: column}
		runeValue, size := utf8.DecodeRune(text[offset:])
		if runeValue == utf8.RuneError && size == 0 {
			size = 1
		}
		if size <= 0 || offset+size > len(text) {
			size = 1
		}
		for i := 0; i < size; i++ {
			positions[offset+i] = start
		}
		if runeValue == '\n' {
			line++
			column = 0
		} else if runeValue == '\t' {
			column += markdownSyntaxTabWidth - column%markdownSyntaxTabWidth
		} else {
			width := ansi.StringWidth(string(text[offset : offset+size]))
			if width > 0 {
				column += width
			}
		}
		offset += size
		positions[offset] = markdownSyntaxPosition{line: line, column: column}
	}
	return positions
}
