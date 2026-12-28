//go:build !plan9

package tui

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/naterator/notes/pkg/notebook"
)

// notebookMatch is one note returned by matchNotebook. Note is a shallow copy
// of the snapshot entry (Content still shares the snapshot's read-only bytes),
// Snippet is a bounded excerpt for the selected row, and Rank is the relevance
// tier with lower values ranking better.
type notebookMatch struct {
	Note    notebook.Note
	Snippet string
	Rank    int
}

// Relevance tiers stored in notebookMatch.Rank. Lower is better. Empty queries
// give every scoped note notebookRankExact so a single rank scale covers both
// unfiltered and filtered result sets; those rows carry no excerpt.
const (
	// notebookRankExact is a query equal to the whole folded title, the whole
	// relative path, or the relative path without its ".md" suffix.
	notebookRankExact = iota
	// notebookRankTitlePrefix is a query that prefixes the folded title. A
	// real title prefix always outranks a path-only prefix.
	notebookRankTitlePrefix
	// notebookRankPathPrefix is a query that prefixes the folded relative path
	// without prefixing the title.
	notebookRankPathPrefix
	// notebookRankMetadata is every term matching literally in the title or
	// relative path; different terms may use different fields.
	notebookRankMetadata
	// notebookRankBody is every term matching literally across title, relative
	// path and body, with at least one term needing body text.
	notebookRankBody
	// notebookRankFuzzy is the metadata-only fallback: quoted terms match
	// literally and unquoted terms match as ordered, case-insensitive
	// subsequences of the title or relative path.
	notebookRankFuzzy
)

// Order values accepted by matchNotebook.
const (
	notebookOrderBest     = "best"
	notebookOrderModified = "modified"
	notebookOrderTitle    = "title"
)

// notebookTerm is one parsed search term. text is trimmed and folded to lower
// case. quoted records whether any part of the term came from a double-quoted
// phrase; quoted terms match only literally and contiguously within one field
// and never take part in fuzzy matching.
type notebookTerm struct {
	text   string
	folded []byte // text as bytes for allocation-light bounded excerpt scans
	quoted bool
}

// notebookTerms parses a query into case-insensitive whitespace-separated
// terms and double-quoted phrases. Quoted phrases keep their internal spacing
// and are flagged quoted so they are matched contiguously inside one field and
// never fuzzy-matched. An unmatched quote consumes the remaining text as one
// in-progress phrase, which keeps queries usable while typing. Empty terms are
// dropped.
func notebookTerms(query string) []notebookTerm {
	var terms []notebookTerm
	var b strings.Builder
	quoted := false
	tokenQuoted := false
	flush := func() {
		text := strings.ToLower(strings.TrimSpace(b.String()))
		b.Reset()
		hadQuote := tokenQuoted
		tokenQuoted = false
		if text == "" {
			return
		}
		terms = append(terms, notebookTerm{text: text, folded: []byte(text), quoted: hadQuote})
	}
	for _, r := range query {
		switch {
		case r == '"':
			quoted = !quoted
			tokenQuoted = true
		case !quoted && unicode.IsSpace(r):
			flush()
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return terms
}

// notebookJoinedTerms joins folded terms in typed order with single spaces.
// The exact and prefix tiers compare this normalized query against the folded
// title and relative path.
func notebookJoinedTerms(terms []notebookTerm) string {
	if len(terms) == 1 {
		return terms[0].text
	}
	var b strings.Builder
	for i, term := range terms {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(term.text)
	}
	return b.String()
}

// notebookScopeKey maps accepted scope spellings onto noteInTagKey keys. Empty,
// "all" and allGroupKey are global; "untagged" and untaggedGroupKey select
// notes without tags; every other value, including actualTagKey("all") and
// actualTagKey("untagged"), is matched with the tree's membership test.
func notebookScopeKey(scope string) string {
	switch scope {
	case "", "all", allGroupKey:
		return ""
	case "untagged", untaggedGroupKey:
		return untaggedGroupKey
	default:
		return scope
	}
}

// notebookRelativePath returns the repository-relative slash path used for
// matching and excerpts. Real snapshots always carry ID; Path is only a
// fallback for synthetic callers that leave ID empty.
func notebookRelativePath(note notebook.Note) string {
	if note.ID != "" {
		return note.ID
	}
	return filepath.ToSlash(note.Path)
}

// notebookDedupKey identifies a snapshot entry for "every ID once" counting.
// Real notes use ID; empty-ID fixtures fall back to Path or their slice index.
func notebookDedupKey(note notebook.Note, index int) string {
	if note.ID != "" {
		return note.ID
	}
	if note.Path != "" {
		return "\x00" + note.Path
	}
	return "\x00#" + strconv.Itoa(index)
}

// notebookSubsequence reports whether term is an ordered, case-insensitive
// subsequence of candidate. Both strings must already be folded to lower case.
// It performs no allocations.
func notebookSubsequence(term, candidate string) bool {
	if term == "" {
		return true
	}
	for _, r := range term {
		at := strings.IndexRune(candidate, r)
		if at < 0 {
			return false
		}
		candidate = candidate[at+utf8.RuneLen(r):]
	}
	return true
}

// notebookExcerptPrefixLimit bounds how many leading content bytes are
// inspected when building an excerpt for an exact, prefix or literal metadata
// match. Empty queries never read content and body-ranked hits reuse the
// folded body they already scanned.
const notebookExcerptPrefixLimit = 4 << 10

// notebookMetadataExcerpt returns a short matching source line from a bounded
// prefix of the original content for a metadata-only match, or "" so the
// caller falls back to the relative path. It never folds or scans the rest of
// the body. YAML front matter, a legacy top-of-note Tags line, blank lines and
// lines that merely duplicate the note title (plain or ATX heading, any level
// and case) are skipped. The first complete line in the window containing any
// query term literal is returned through matchSnippet, cloned so it does not
// pin the prefix window; a line cut off by the 4 KiB boundary is ignored.
func notebookMetadataExcerpt(content []byte, title string, terms []notebookTerm) string {
	if len(content) == 0 {
		return ""
	}
	window := content
	truncated := false
	if len(window) > notebookExcerptPrefixLimit {
		window = window[:notebookExcerptPrefixLimit]
		truncated = true
	}
	window = notebookTrimMetadataPrefix(window)
	if len(window) == 0 {
		return ""
	}
	foldedTitle := []byte(strings.ToLower(strings.TrimSpace(title)))
	leading := true
	var lowerScratch []byte
	for len(window) > 0 {
		line, rest, complete := notebookCutLineBytes(window)
		window = rest
		// A final line cut by the prefix limit may end mid-rune or mid-token;
		// ignore it and keep the excerpt bounded.
		if truncated && !complete {
			break
		}
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		if leading {
			if notebookManagedMetadataLine(line) {
				continue
			}
			leading = false
		}
		if notebookDuplicateTitleLine(trimmed, foldedTitle) {
			continue
		}
		lowerLine := notebookFoldASCIIInto(lowerScratch, line)
		if lowerLine == nil {
			lowerLine = bytes.ToLower(line)
		} else {
			lowerScratch = lowerLine
		}
		best := -1
		for _, term := range terms {
			at := bytes.Index(lowerLine, term.folded)
			if at >= 0 && (best < 0 || at < best) {
				best = at
			}
		}
		if best >= 0 {
			return strings.Clone(matchSnippet(string(line), string(lowerLine), best))
		}
	}
	return ""
}

// notebookFoldASCIIInto folds an ASCII line to lower case into buf, growing
// buf only when needed, and returns nil when a non-ASCII byte is present so the
// caller can fall back to Unicode-aware bytes.ToLower. It is a single linear
// pass; line matching uses bytes.Index rather than a nested character loop.
func notebookFoldASCIIInto(buf, line []byte) []byte {
	if cap(buf) < len(line) {
		buf = make([]byte, len(line))
	} else {
		buf = buf[:len(line)]
	}
	for i, b := range line {
		if b >= utf8.RuneSelf {
			return nil
		}
		if b >= 'A' && b <= 'Z' {
			b += 'a' - 'A'
		}
		buf[i] = b
	}
	return buf
}

func notebookCutLineBytes(b []byte) (line, rest []byte, complete bool) {
	if i := bytes.IndexByte(b, '\n'); i >= 0 {
		return b[:i], b[i+1:], true
	}
	return b, nil, false
}

// notebookTrimMetadataPrefix drops a UTF-8 BOM and a leading YAML front-matter
// block whose closing marker is visible inside window. When metadata opens but
// does not close inside the window, nil is returned because the bounded prefix
// contains no body text.
func notebookTrimMetadataPrefix(window []byte) []byte {
	window = bytes.TrimPrefix(window, []byte{0xef, 0xbb, 0xbf})
	if len(window) == 0 {
		return nil
	}
	line, rest, _ := notebookCutLineBytes(window)
	if !bytes.Equal(bytes.TrimRight(line, " \t\r"), []byte("---")) {
		return window
	}
	for len(rest) > 0 {
		line, after, _ := notebookCutLineBytes(rest)
		trimmed := bytes.TrimRight(line, " \t\r")
		if bytes.Equal(trimmed, []byte("---")) || bytes.Equal(trimmed, []byte("...")) {
			return after
		}
		rest = after
	}
	return nil
}

func notebookManagedMetadataLine(line []byte) bool {
	trimmed := bytes.TrimSpace(line)
	indent := line[:len(line)-len(bytes.TrimLeft(line, " \t"))]
	return len(indent) <= 3 && bytes.IndexByte(indent, '\t') < 0 && bytes.HasPrefix(trimmed, []byte("Tags:"))
}

// notebookDuplicateTitleLine reports whether a trimmed source line just repeats
// the note title: a plain title line or an ATX heading with the same text,
// ignoring case and optional closing hashes.
func notebookDuplicateTitleLine(trimmed, foldedTitle []byte) bool {
	if len(foldedTitle) == 0 {
		return false
	}
	if bytes.EqualFold(trimmed, foldedTitle) {
		return true
	}
	if len(trimmed) == 0 || trimmed[0] != '#' {
		return false
	}
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level > 6 || level >= len(trimmed) || (trimmed[level] != ' ' && trimmed[level] != '\t') {
		return false
	}
	heading := bytes.TrimSpace(trimmed[level:])
	heading = bytes.TrimSpace(bytes.TrimRight(heading, "#"))
	return bytes.EqualFold(heading, foldedTitle)
}

// notebookBodyMatch looks for every term not already covered by the folded
// title or path in the note body. It folds the body once and uses the
// linear-time strings.Index for every body-required term (repeated-character
// inputs never trigger a quadratic character loop), then reuses that same
// folded text for matchSnippet so highlights are never found by a second scan.
// The returned excerpt is cloned so a short snippet never keeps a whole folded
// body alive. Cancellation is checked before and after folding and before each
// term, bounding a cancelled scan to at most one body fold plus one Index call.
func notebookBodyMatch(ctx context.Context, content []byte, terms []notebookTerm, foldedTitle, foldedPath string) (string, bool, error) {
	if len(content) == 0 {
		return "", false, nil
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	body := string(content)
	lowerBody := strings.ToLower(body)
	if err := ctx.Err(); err != nil {
		return "", false, err
	}
	anchor := -1
	for _, term := range terms {
		if err := ctx.Err(); err != nil {
			return "", false, err
		}
		if strings.Contains(foldedTitle, term.text) || strings.Contains(foldedPath, term.text) {
			continue
		}
		at := strings.Index(lowerBody, term.text)
		if at < 0 {
			return "", false, nil
		}
		if anchor < 0 {
			anchor = at
		}
	}
	if anchor < 0 {
		return "", false, nil
	}
	return strings.Clone(matchSnippet(body, lowerBody, anchor)), true, nil
}

// sortNotebookMatches orders results for bookkeeping. Best order sorts by rank
// tier and delegates equal-rank ties to noteLess(..., "modified"), which
// supplies newest timestamp first, folded title and ID, with missing
// timestamps last. Explicit modified and title orders delegate entirely to
// noteLess so the picker shares the tree's comparators.
func sortNotebookMatches(matches []notebookMatch, order string) {
	if len(matches) < 2 {
		return
	}
	switch order {
	case notebookOrderTitle:
		sort.SliceStable(matches, func(i, j int) bool {
			return noteLess(matches[i].Note, matches[j].Note, notebookOrderTitle)
		})
	case notebookOrderModified:
		sort.SliceStable(matches, func(i, j int) bool {
			return noteLess(matches[i].Note, matches[j].Note, notebookOrderModified)
		})
	default:
		sort.SliceStable(matches, func(i, j int) bool {
			if matches[i].Rank != matches[j].Rank {
				return matches[i].Rank < matches[j].Rank
			}
			return noteLess(matches[i].Note, matches[j].Note, notebookOrderModified)
		})
	}
}

// matchNotebook runs a pure, cancellable, scoped full-text search over an
// immutable notebook snapshot. It never mutates notes or Content and never
// touches the filesystem.
//
// scope is empty, "all" or allGroupKey for the whole notebook, "untagged" or
// untaggedGroupKey for notes without tags, or actualTagKey(tag) for a tag and
// its descendants. Scope is applied before matching using noteInTagKey, and a
// note is counted at most once by ID even when it belongs to a parent and a
// descendant or appears twice in the snapshot. total is the unfiltered unique
// count in scope.
//
// query uses case-insensitive, order-independent words and double-quoted
// phrases; every term must match, different terms may match different fields
// across title, repository-relative path (note.ID) and raw body bytes, and a
// quoted phrase must be contiguous inside a single field. Results rank exact
// whole-title/path matches first, then title prefixes, path-only prefixes,
// literal metadata matches covering every term, literal matches needing body
// text, and finally a fuzzy metadata fallback: every term must match inside
// the title or relative path, with quoted terms matched literally and unquoted
// terms as an ordered subsequence. Prose is never fuzzy-matched and quoted
// phrases are never split.
//
// order is notebookOrderBest (or empty), notebookOrderModified or
// notebookOrderTitle. Each order reorders the same match set, and unknown
// values return an error.
//
// Snippets: body-matched notes excerpt the first body-required matching term's
// source line with matchSnippet, cloned so the excerpt never retains the
// folded body. Exact, prefix and literal metadata matches inspect at most the
// first 4 KiB of content for the first useful matching source line (metadata,
// duplicate title lines and blank lines are skipped) and otherwise use the
// relative path; fuzzy matches use the relative path; empty queries return no
// excerpt and read no content.
//
// Cancellation is checked at entry, around every note and before/after body
// folding and per term. A cancelled call returns nil, 0, ctx.Err() so partial
// results are never applied.
func matchNotebook(ctx context.Context, notes []notebook.Note, scope, query, order string) (matches []notebookMatch, total int, err error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if order == "" {
		order = notebookOrderBest
	}
	switch order {
	case notebookOrderBest, notebookOrderModified, notebookOrderTitle:
	default:
		return nil, 0, fmt.Errorf("unknown notebook match order %q", order)
	}
	scope = notebookScopeKey(scope)
	terms := notebookTerms(query)

	// Empty query: metadata-only. Every unique scoped note matches, no title,
	// path or body is folded or scanned, and no excerpt is produced.
	if len(terms) == 0 {
		seen := make(map[string]struct{}, len(notes))
		for i, note := range notes {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
			key := notebookDedupKey(note, i)
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			if !noteInTagKey(note, scope) {
				continue
			}
			total++
			matches = append(matches, notebookMatch{Note: note, Rank: notebookRankExact})
		}
		sortNotebookMatches(matches, order)
		return matches, total, nil
	}

	joined := notebookJoinedTerms(terms)

	seen := make(map[string]struct{}, len(notes))
	for i, note := range notes {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		key := notebookDedupKey(note, i)
		if _, duplicate := seen[key]; duplicate {
			continue
		}
		seen[key] = struct{}{}
		if !noteInTagKey(note, scope) {
			continue
		}
		total++

		relative := notebookRelativePath(note)
		foldedTitle := strings.ToLower(note.Title)
		foldedPath := strings.ToLower(relative)

		allInMetadata := true
		for _, term := range terms {
			if !strings.Contains(foldedTitle, term.text) && !strings.Contains(foldedPath, term.text) {
				allInMetadata = false
				break
			}
		}
		if allInMetadata {
			rank := notebookRankMetadata
			switch {
			case joined == foldedTitle || joined == foldedPath || joined == strings.TrimSuffix(foldedPath, ".md"):
				rank = notebookRankExact
			case strings.HasPrefix(foldedTitle, joined):
				rank = notebookRankTitlePrefix
			case strings.HasPrefix(foldedPath, joined):
				rank = notebookRankPathPrefix
			}
			snippet := relative
			if excerpt := notebookMetadataExcerpt(note.Content, note.Title, terms); excerpt != "" {
				snippet = excerpt
			}
			matches = append(matches, notebookMatch{Note: note, Snippet: snippet, Rank: rank})
			continue
		}

		snippet, bodyMatched, err := notebookBodyMatch(ctx, note.Content, terms, foldedTitle, foldedPath)
		if err != nil {
			return nil, 0, err
		}
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		if bodyMatched {
			matches = append(matches, notebookMatch{Note: note, Snippet: snippet, Rank: notebookRankBody})
			continue
		}

		// Literal matching failed. Fall back to metadata only: every term must
		// be found in the folded title or relative path. Quoted terms must
		// still match literally and contiguously in one field; unquoted terms
		// may match as an ordered subsequence. Body prose is never
		// fuzzy-matched and a quoted phrase is never split.
		fuzzy := true
		for _, term := range terms {
			if term.quoted {
				if !strings.Contains(foldedTitle, term.text) && !strings.Contains(foldedPath, term.text) {
					fuzzy = false
					break
				}
				continue
			}
			if !notebookSubsequence(term.text, foldedTitle) && !notebookSubsequence(term.text, foldedPath) {
				fuzzy = false
				break
			}
		}
		if !fuzzy {
			continue
		}
		matches = append(matches, notebookMatch{Note: note, Snippet: relative, Rank: notebookRankFuzzy})
	}
	sortNotebookMatches(matches, order)
	return matches, total, nil
}
