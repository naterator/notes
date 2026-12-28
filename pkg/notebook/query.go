package notebook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/naterator/notes/internal/category"
)

// MatchingLine is one real source line matched by a Query.Matcher. Number is
// one-based. A final newline terminates the last line rather than starting
// another. A CR that belongs to a CRLF line ending is omitted from Text;
// other source bytes are preserved.
type MatchingLine struct {
	Number int
	Text   []byte
}

// walkSourceLines visits each real source line in content, in order. A final
// newline terminates the last line; it does not add an empty line after it.
// A trailing CR is omitted only when it belongs to a CRLF line ending.
func walkSourceLines(content []byte, visit func(MatchingLine) bool) {
	rest := content
	for number := 1; len(rest) > 0; number++ {
		line := rest
		terminated := false
		if end := bytes.IndexByte(rest, '\n'); end >= 0 {
			line = rest[:end]
			rest = rest[end+1:]
			terminated = true
		} else {
			rest = nil
		}
		if terminated {
			line = bytes.TrimSuffix(line, []byte("\r"))
		}
		if !visit(MatchingLine{Number: number, Text: line}) {
			return
		}
	}
}

// MatchingLines returns every source line matched by matcher. Title matching
// is intentionally separate: FilterNotes can select a note by its title, but
// matching-line output reports only matching Markdown source lines. Matcher is
// evaluated independently against each real line, so ^ and $ anchor to the
// line boundaries for LF and CRLF content alike.
func MatchingLines(content []byte, matcher *regexp.Regexp) []MatchingLine {
	if matcher == nil {
		return nil
	}
	lines := make([]MatchingLine, 0)
	walkSourceLines(content, func(line MatchingLine) bool {
		if matcher.Match(line.Text) {
			lines = append(lines, line)
		}
		return true
	})
	return lines
}

// HasMatchingLine reports whether matcher matches at least one real source
// line in content, using the same line boundaries as MatchingLines. It stops
// at the first match and does not collect matching lines.
func HasMatchingLine(content []byte, matcher *regexp.Regexp) bool {
	if matcher == nil {
		return false
	}
	matched := false
	walkSourceLines(content, func(line MatchingLine) bool {
		if matcher.Match(line.Text) {
			matched = true
			return false
		}
		return true
	})
	return matched
}

// Query selects notes by category, exact tags, a hierarchical tag, and
// a pattern matched against Markdown and title. Combine filters with AND.
type Query struct {
	Category  string
	Tags      []string
	TagPrefix string
	Untagged  bool
	Matcher   *regexp.Regexp
	Sort      string // path (default), modified, title, title-ignore-case, or category
	Reverse   bool
	Limit     int // zero means all
}

func (q Query) validateSortAndLimit() error {
	if q.Limit < 0 {
		return fmt.Errorf("%w: query limit cannot be negative", ErrInvalidInput)
	}
	switch q.Sort {
	case "", "path", "modified", "title", "title-ignore-case", "category":
		return nil
	default:
		return fmt.Errorf("%w: invalid query sort %q", ErrInvalidInput, q.Sort)
	}
}

// Query reads the current notebook and filters the resulting snapshot.
func (s *Store) Query(ctx context.Context, q Query) ([]Note, error) {
	if err := q.validateSortAndLimit(); err != nil {
		return nil, err
	}
	records, err := s.List(ctx)
	var scanErr *ScanError
	if err != nil && !errors.As(err, &scanErr) {
		return nil, err
	}
	filtered, filterErr := filterNotes(ctx, records, q)
	if filterErr != nil {
		return nil, filterErr
	}
	if scanErr != nil {
		return filtered, scanErr
	}
	return filtered, nil
}

// FilterNotes matches a snapshot without reading from disk. It leaves the
// input order and records intact. With no sort, results are ordered by ID.
func FilterNotes(ctx context.Context, notes []Note, f Query) ([]Note, error) {
	if err := f.validateSortAndLimit(); err != nil {
		return nil, err
	}
	return filterNotes(ctx, notes, f)
}

func filterNotes(ctx context.Context, notes []Note, f Query) ([]Note, error) {
	if f.Category != "" {
		canonical, err := category.Normalize(f.Category)
		if err != nil {
			return nil, err
		}
		f.Category = canonical
	}
	out := make([]Note, 0, len(notes))
	for _, n := range notes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if f.Category != "" && n.Category != f.Category && !strings.HasPrefix(n.Category, f.Category+"/") {
			continue
		}
		if f.Untagged && len(n.Tags) != 0 {
			continue
		}
		if f.TagPrefix != "" && !n.HasTagPrefix(f.TagPrefix) {
			continue
		}
		ok := true
		for _, tag := range f.Tags {
			tag = strings.ToLower(strings.TrimPrefix(tag, "#"))
			seen := false
			for _, t := range n.Tags {
				if t == tag {
					seen = true
					break
				}
			}
			if !seen {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		if f.Matcher != nil && !f.Matcher.Match(n.Content) && !f.Matcher.MatchString(n.Title) {
			continue
		}
		out = append(out, n)
	}
	var sortedTitles map[string]string
	if f.Sort == "title-ignore-case" {
		sortedTitles = make(map[string]string, len(out))
		for _, n := range out {
			sortedTitles[n.Title] = strings.ToLower(n.Title)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		switch f.Sort {
		case "modified":
			if !out[i].ModifiedAt.Equal(out[j].ModifiedAt) {
				return out[i].ModifiedAt.Before(out[j].ModifiedAt)
			}
		case "title":
			if out[i].Title != out[j].Title {
				return out[i].Title < out[j].Title
			}
		case "title-ignore-case":
			if left, right := sortedTitles[out[i].Title], sortedTitles[out[j].Title]; left != right {
				return left < right
			}
		case "category":
			if out[i].Category != out[j].Category {
				return out[i].Category < out[j].Category
			}
		}
		return out[i].ID < out[j].ID
	})
	if f.Reverse {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	if f.Limit > 0 && len(out) > f.Limit {
		out = out[:f.Limit]
	}
	return out, ctx.Err()
}
