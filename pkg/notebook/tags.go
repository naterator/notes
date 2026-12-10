package notebook

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/naterator/notes/internal/newline"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

type TagSpan struct {
	Tag        string
	Start, End int
}

var tagPattern = regexp.MustCompile(`#[\pL\pN][\pL\pN_-]*(?:/[\pL\pN][\pL\pN_-]*)*`)
var markdown = goldmark.New(goldmark.WithExtensions(extension.Linkify))

func TagSpans(source []byte) []TagSpan {
	return tagSpansIn(source, parseNotebookMarkdown(source))
}

// TagSpansInText returns tags found in the half-open source byte range
// [start, end). The returned offsets always refer to source, not to a sliced
// copy. Callers that already walked Markdown text nodes can use this helper to
// share the store's tag grammar without parsing the document a second time.
func TagSpansInText(source []byte, start, end int) []TagSpan {
	return tagSpansInRange(source, start, end)
}

func tagSpansIn(source []byte, root ast.Node) []TagSpan {
	out := []TagSpan{}
	contentStart := markdownContentStart(source)
	_ = ast.Walk(root, func(node ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		switch node.(type) {
		case *ast.CodeSpan, *ast.CodeBlock, *ast.FencedCodeBlock, *ast.AutoLink, *ast.Image, *ast.RawHTML, *ast.HTMLBlock:
			return ast.WalkSkipChildren, nil
		}
		n, ok := node.(*ast.Text)
		if !ok {
			return ast.WalkContinue, nil
		}
		start, end := n.Segment.Start, n.Segment.Stop
		if start < 0 || end > len(source) || start >= end {
			return ast.WalkContinue, nil
		}
		for _, span := range tagSpansInRange(source, start, end) {
			if span.Start < contentStart {
				continue
			}
			out = append(out, span)
		}
		return ast.WalkContinue, nil
	})
	return out
}

func tagSpansInRange(source []byte, start, end int) []TagSpan {
	if start < 0 {
		start = 0
	}
	if end > len(source) {
		end = len(source)
	}
	if start >= end {
		return nil
	}
	out := make([]TagSpan, 0)
	for _, m := range tagPattern.FindAllIndex(source[start:end], -1) {
		a, z := start+m[0], start+m[1]
		if a > 0 {
			prev, _ := utf8.DecodeLastRune(source[:a])
			if !(unicode.IsSpace(prev) || unicode.Is(unicode.Ps, prev) || unicode.Is(unicode.Pi, prev) || strings.ContainsRune("([{'\"<,;:", prev)) {
				continue
			}
		}
		if a > 0 && source[a-1] == '\\' {
			continue
		}
		if z < len(source) {
			next, _ := utf8.DecodeRune(source[z:])
			if unicode.IsLetter(next) || unicode.IsNumber(next) || next == '_' || next == '-' {
				continue
			}
		}
		out = append(out, TagSpan{Tag: strings.ToLower(string(source[a+1 : z])), Start: a, End: z})
	}
	return out
}

func Tags(b []byte) []string {
	return sortedTags(TagSpans(b))
}
func sortedTags(spans []TagSpan) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range spans {
		if !seen[s.Tag] {
			out = append(out, s.Tag)
			seen[s.Tag] = true
		}
	}
	sort.Strings(out)
	return out
}
func firstHeading(b []byte) (string, int, bool) {
	return firstHeadingIn(b, parseNotebookMarkdown(b))
}
func firstHeadingIn(b []byte, root ast.Node) (string, int, bool) {
	preamble := leadingContentStart(b)
	var title string
	var end int
	_ = ast.Walk(root, func(node ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		heading, ok := node.(*ast.Heading)
		if !ok || heading.Level != 1 || heading.Parent() != root || heading.Lines().Len() == 0 {
			return ast.WalkContinue, nil
		}
		lineStart := bytes.LastIndexByte(b[:heading.Lines().At(0).Start], '\n') + 1
		if lineStart < preamble || len(bytes.TrimSpace(b[preamble:lineStart])) != 0 {
			return ast.WalkContinue, nil
		}
		candidate := strings.TrimSpace(string(heading.Text(b)))
		if candidate == "" {
			return ast.WalkContinue, nil
		}
		title = candidate
		end = headingEnd(b, heading)
		return ast.WalkStop, nil
	})
	return title, end, title != ""
}

// readMetadata shares one Markdown parse between title and tag extraction.
func readMetadata(b []byte) (string, []string) {
	root := parseNotebookMarkdown(b)
	title, _, _ := firstHeadingIn(b, root)
	return title, sortedTags(tagSpansIn(b, root))
}

func headingEnd(b []byte, heading *ast.Heading) int {
	first := heading.Lines().At(0).Start
	last := heading.Lines().At(heading.Lines().Len() - 1).Stop
	end := lineEnd(b, last)
	lineStart := bytes.LastIndexByte(b[:first], '\n') + 1
	prefix := bytes.TrimSpace(b[lineStart:first])
	if !bytes.HasSuffix(prefix, []byte("#")) {
		// Setext headings include an underline that is not in Lines().
		end = lineEnd(b, end)
	}
	return end
}
func lineEnd(b []byte, from int) int {
	for from < len(b) && b[from] != '\n' {
		from++
	}
	if from < len(b) {
		from++
	}
	return from
}
func titleEnd(b []byte) (int, bool) {
	_, end, found := firstHeading(b)
	return end, found
}

// FrontMatterEnd returns the first Markdown byte after a complete YAML
// front-matter block at the beginning of b. An optional UTF-8 BOM is part of
// the preamble. Both LF and CRLF lines are accepted, and either --- or ...
// closes the block. An unterminated opening block is ordinary Markdown and
// returns (0, false).
func FrontMatterEnd(b []byte) (int, bool) {
	return frontMatterEnd(b, bomLength(b))
}

// MaskFrontMatter masks recognized metadata before parsing Markdown. Matching
// byte offsets and line breaks let the AST refer back to the original note.
func MaskFrontMatter(source []byte) ([]byte, int) {
	end, ok := FrontMatterEnd(source)
	if !ok {
		return source, 0
	}
	body := append([]byte(nil), source...)
	for i, b := range body[:end] {
		if b != '\r' && b != '\n' {
			body[i] = ' '
		}
	}
	return body, end
}

func parseNotebookMarkdown(source []byte) ast.Node {
	body, _ := MaskFrontMatter(source)
	return markdown.Parser().Parse(text.NewReader(body))
}

func frontMatterEnd(b []byte, start int) (int, bool) {
	if start < 0 || start > len(b) {
		return 0, false
	}
	opening := lineEnd(b, start)
	if strings.TrimSpace(string(b[start:opening])) != "---" {
		return 0, false
	}
	for pos := opening; pos < len(b); {
		end := lineEnd(b, pos)
		trim := strings.TrimSpace(string(b[pos:end]))
		if trim == "---" || trim == "..." {
			return end, true
		}
		pos = end
	}
	return 0, false
}

func bomLength(b []byte) int {
	if bytes.HasPrefix(b, []byte{0xef, 0xbb, 0xbf}) {
		return 3
	}
	return 0
}

func markdownContentStart(b []byte) int {
	if end, ok := FrontMatterEnd(b); ok {
		return end
	}
	return bomLength(b)
}

func managedLine(line []byte) bool {
	trim := strings.TrimSpace(string(line))
	indent := line[:len(line)-len(bytes.TrimLeft(line, " \t"))]
	return len(indent) <= 3 && !bytes.ContainsRune(indent, '\t') && strings.HasPrefix(trim, "Tags:")
}

// leadingContentStart skips the optional front matter, blank lines, and a
// legacy top-of-note Tags line. A later heading after prose is deliberately
// not considered a title or metadata anchor.
func leadingContentStart(b []byte) int {
	pos := markdownContentStart(b)
	for pos < len(b) {
		end := lineEnd(b, pos)
		trim := strings.TrimSpace(string(b[pos:end]))
		if trim == "" {
			pos = end
			continue
		}
		if managedLine(b[pos:end]) {
			pos = end
			continue
		}
		break
	}
	return pos
}

func leadingManagedRange(b []byte) (int, int, bool) {
	pos := markdownContentStart(b)
	for pos < len(b) {
		end := lineEnd(b, pos)
		trim := strings.TrimSpace(string(b[pos:end]))
		if trim == "" {
			pos = end
			continue
		}
		if managedLine(b[pos:end]) {
			return pos, end, true
		}
		break
	}
	return 0, 0, false
}

func managedRange(b []byte) (int, int, bool) {
	if a, z, ok := leadingManagedRange(b); ok {
		return a, z, true
	}
	offset, foundTitle := titleEnd(b)
	if !foundTitle {
		offset = markdownContentStart(b)
	}
	for _, line := range bytes.SplitAfter(b[offset:], []byte("\n")) {
		if managedLine(line) {
			return offset, offset + len(line), true
		}
		trim := strings.TrimSpace(string(line))
		if trim != "" {
			break
		}
		offset += len(line)
	}
	return 0, 0, false
}

// ManagedTagRange reports the top-of-note Tags line used by AddTags and
// RemoveTags. The range includes the line ending when the line has one.
// Callers that present tag edits can use this same range to distinguish
// managed metadata from inline prose.
func ManagedTagRange(b []byte) (int, int, bool) {
	return managedRange(b)
}
func AddTags(b []byte, tags []string) ([]byte, error) {
	requested, err := cleanTags(tags)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, v := range Tags(b) {
		seen[v] = true
	}
	var add []string
	for _, v := range requested {
		if !seen[v] {
			add = append(add, "#"+v)
		}
	}
	if len(add) == 0 {
		return b, nil
	}
	a, z, ok := managedRange(b)
	if ok {
		line := strings.TrimRight(string(b[a:z]), "\r\n")
		suffix := b[a+len(line) : z]
		out := append([]byte{}, b[:a]...)
		out = append(out, []byte(line+" "+strings.Join(add, " "))...)
		out = append(out, suffix...)
		out = append(out, b[z:]...)
		return out, nil
	}
	newline := newline.Detect(b)
	tagLine := "Tags: " + strings.Join(add, " ") + newline
	if len(b) == 0 {
		return []byte(tagLine), nil
	}
	if end, found := titleEnd(b); found {
		before := newline
		if end == 0 || b[end-1] != '\n' {
			before += newline
		}
		after := ""
		// A blank line after the heading may use either ending in a mixed note.
		if end < len(b) && b[end] != '\n' && !bytes.HasPrefix(b[end:], []byte("\r\n")) {
			after = newline
		}
		out := append([]byte{}, b[:end]...)
		out = append(out, []byte(before+tagLine+after)...)
		out = append(out, b[end:]...)
		return out, nil
	}
	if anchor := leadingContentStart(b); anchor > 0 {
		out := append([]byte{}, b[:anchor]...)
		if len(out) > 0 && !bytes.HasSuffix(out, []byte(newline)) {
			out = append(out, []byte(newline)...)
		}
		out = append(out, []byte(tagLine)...)
		if anchor < len(b) && !bytes.HasPrefix(b[anchor:], []byte(newline)) && !bytes.HasPrefix(b[anchor:], []byte("\r\n")) {
			out = append(out, []byte(newline)...)
		}
		out = append(out, b[anchor:]...)
		return out, nil
	}
	out := append([]byte(tagLine+newline), b...)
	return out, nil
}
func RemoveTags(b []byte, tags []string) ([]byte, error) {
	requested, err := cleanTags(tags)
	if err != nil {
		return nil, err
	}
	remove := map[string]bool{}
	for _, v := range requested {
		remove[v] = true
	}
	spans := TagSpans(b)
	a, z, managed := managedRange(b)
	out := append([]byte{}, b...)
	managedChanged := false
	for i := len(spans) - 1; i >= 0; i-- {
		s := spans[i]
		if !remove[s.Tag] {
			continue
		}
		if managed && s.Start >= a && s.End <= z {
			// Metadata owns the complete hash token. Keep surrounding prose,
			// punctuation, and spacing, apart from the duplicate gap left when
			// a token between two spaces is removed.
			out = append(out[:s.Start], out[s.End:]...)
			managedChanged = true
			if s.Start > 0 && s.Start < len(out) && isTagSpace(out[s.Start-1]) && isTagSpace(out[s.Start]) {
				out = append(out[:s.Start], out[s.Start+1:]...)
			}
			continue
		}
		// Inline prose retains its word and loses only the tag marker.
		out = append(out[:s.Start], out[s.Start+1:]...)
	}
	if managedChanged {
		// Deleting the only metadata token should remove an empty Tags line,
		// while a line that contains prose or punctuation remains intact.
		a, z, ok := managedRange(out)
		if ok {
			line := out[a:z]
			content := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(line)), "Tags:"))
			if content == "" || strings.Trim(content, ",;| 	\r\n") == "" {
				end := z
				if end < len(out) {
					next := lineEnd(out, end)
					if strings.TrimSpace(string(out[end:next])) == "" {
						end = next
					}
				}
				out = append(out[:a], out[end:]...)
			}
		}
	}
	return out, nil
}

func isTagSpace(b byte) bool {
	return b == ' ' || b == '\t'
}
func (s *Store) TagsEdit(ctx context.Context, id string, tags []string, remove bool) (bool, error) {
	changed := false
	err := s.Mutate(ctx, id, func(content []byte) ([]byte, error) {
		var next []byte
		var err error
		if remove {
			next, err = RemoveTags(content, tags)
		} else {
			next, err = AddTags(content, tags)
		}
		if err != nil {
			return nil, err
		}
		changed = !bytes.Equal(next, content)
		return next, nil
	})
	return changed, err
}
func TagCounts(notes []Note) map[string]int {
	counts := map[string]int{}
	for _, n := range notes {
		for _, t := range n.Tags {
			counts[t]++
		}
	}
	return counts
}
func ValidateTag(tag string) error {
	_, err := cleanTags([]string{tag})
	if err != nil {
		return fmt.Errorf("%w", err)
	}
	return nil
}

// ReplaceTags returns Markdown containing the desired tags and the names of
// any tags removed, including inline tags. Unchanged tags retain their source.
func ReplaceTags(content []byte, desired []string) (body []byte, removed []string, err error) {
	clean, err := cleanTags(desired)
	if err != nil {
		return nil, nil, err
	}
	wanted := make(map[string]bool, len(clean))
	for _, tag := range clean {
		wanted[tag] = true
	}
	for _, tag := range Tags(content) {
		if !wanted[tag] {
			removed = append(removed, tag)
		}
	}
	body = content
	if len(removed) > 0 {
		body, err = RemoveTags(body, removed)
		if err != nil {
			return nil, nil, err
		}
	}
	if len(clean) > 0 {
		body, err = AddTags(body, clean)
	}
	return body, removed, err
}

// HasTagPrefix reports whether a note has the tag itself or a descendant.
func (n Note) HasTagPrefix(tag string) bool {
	tag = strings.ToLower(strings.TrimPrefix(tag, "#"))
	for _, own := range n.Tags {
		if own == tag || strings.HasPrefix(own, tag+"/") {
			return true
		}
	}
	return false
}

// TagTree counts notes once per tag or ancestor. It also reports how many
// notes have no tags.
func TagTree(notes []Note) (counts map[string]int, untagged int) {
	counts = make(map[string]int)
	for _, n := range notes {
		if len(n.Tags) == 0 {
			untagged++
		}
		seen := make(map[string]bool)
		for _, tag := range n.Tags {
			for tag != "" && !seen[tag] {
				seen[tag] = true
				counts[tag]++
				end := strings.LastIndexByte(tag, '/')
				if end < 0 {
					break
				}
				tag = tag[:end]
			}
		}
	}
	return counts, untagged
}
