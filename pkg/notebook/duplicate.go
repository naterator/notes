package notebook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/naterator/notes/internal/newline"
)

// maxDuplicateBytes matches the TUI editor limit. A duplicate is refused
// before publication when the retitled copy would not fit in the editor.
const maxDuplicateBytes = 2 << 20

// DuplicateOptions describes a title-changed copy of an existing note.
// Expected is the source revision the caller intends to copy; the copy is
// refused when the source no longer matches it. Now defaults to time.Now.
type DuplicateOptions struct {
	Source   string
	Title    string
	Expected [32]byte
	Now      time.Time
}

func cleanDuplicateTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", fmt.Errorf("title is required: %w", ErrInvalidInput)
	}
	if !utf8.ValidString(title) {
		return "", fmt.Errorf("title is not valid UTF-8: %w", ErrInvalidInput)
	}
	if hasControl(title) {
		return "", fmt.Errorf("title contains control characters: %w", ErrInvalidInput)
	}
	return title, nil
}

// Retitle changes only the title of a Markdown note. A recognized leading
// top-level H1 (ATX or Setext, after any BOM, front matter, leading blank
// lines, and a legacy top Tags line) has its heading text replaced in place.
// When there is no recognized title, a leading H1 is inserted at that title
// position. Body bytes, tags, BOM, front matter, and existing line endings
// are preserved.
func Retitle(content []byte, title string) ([]byte, error) {
	title, err := cleanDuplicateTitle(title)
	if err != nil {
		return nil, err
	}
	if !utf8.Valid(content) {
		return nil, fmt.Errorf("note is not UTF-8")
	}
	root := parseNotebookMarkdown(content)
	if heading := leadingTitleHeadingIn(content, root); heading != nil {
		first := heading.Lines().At(0).Start
		last := heading.Lines().At(heading.Lines().Len() - 1).Stop
		originalEnd := headingEnd(content, heading)
		candidate := make([]byte, 0, len(content)-(last-first)+len(title))
		candidate = append(candidate, content[:first]...)
		candidate = append(candidate, title...)
		candidate = append(candidate, content[last:]...)
		if !isSetextHeadingAt(content, first) || setextTitleSurvives(candidate, title, first, last-first, originalEnd) {
			return candidate, nil
		}
		return convertSetextHeadingToATX(content, first, originalEnd, title), nil
	}
	return prependTitleHeading(content, title), nil
}

// isSetextHeadingAt reports whether the recognized heading whose first text
// segment starts at first is a Setext heading. ATX heading text follows its
// opening # marker on the same line; Setext heading text starts the line.
func isSetextHeadingAt(b []byte, first int) bool {
	lineStart := bytes.LastIndexByte(b[:first], '\n') + 1
	return !bytes.HasSuffix(bytes.TrimSpace(b[lineStart:first]), []byte("#"))
}

// setextTitleSurvives reports whether replacing the old Setext title text
// still parses as the recognized leading H1 with the requested title and the
// same heading extent. Unsafe titles can turn the title line into a list,
// blockquote, fence, thematic break, Tags line, or ATX heading instead.
func setextTitleSurvives(candidate []byte, title string, first, oldTitleLen, originalEnd int) bool {
	heading := leadingTitleHeadingIn(candidate, parseNotebookMarkdown(candidate))
	if heading == nil {
		return false
	}
	lines := heading.Lines()
	if lines.At(0).Start != first || lines.At(lines.Len()-1).Stop != first+len(title) {
		return false
	}
	if !isSetextHeadingAt(candidate, first) {
		return false
	}
	if strings.TrimSpace(string(heading.Text(candidate))) != title {
		return false
	}
	return headingEnd(candidate, heading) == originalEnd+len(title)-oldTitleLen
}

// convertSetextHeadingToATX replaces only the recognized old Setext heading
// block (including its underline) with an ATX H1. The heading line's
// indentation, preamble (BOM, front matter, blank lines, legacy Tags lines),
// body, blank lines, line endings, and final-newline state are preserved.
func convertSetextHeadingToATX(b []byte, first, blockEnd int, title string) []byte {
	lineStart := bytes.LastIndexByte(b[:first], '\n') + 1
	if bom := bomLength(b); lineStart < bom {
		lineStart = bom
	}
	indent := b[lineStart:first]
	terminator := ""
	if blockEnd >= 2 && b[blockEnd-2] == '\r' && b[blockEnd-1] == '\n' {
		terminator = "\r\n"
	} else if blockEnd >= 1 && b[blockEnd-1] == '\n' {
		terminator = "\n"
	}
	out := make([]byte, 0, len(b)-(blockEnd-lineStart)+len(indent)+2+len(title)+len(terminator))
	out = append(out, b[:lineStart]...)
	out = append(out, indent...)
	out = append(out, "# "...)
	out = append(out, title...)
	out = append(out, terminator...)
	out = append(out, b[blockEnd:]...)
	return out
}

func prependTitleHeading(b []byte, title string) []byte {
	eol := newline.Detect(b)
	anchor := leadingContentStart(b)
	prefix, suffix := b[:anchor], b[anchor:]
	extra := len(title) + len(eol)*3 + 2
	out := make([]byte, 0, len(b)+extra)
	out = append(out, prefix...)
	if anchor < len(b) {
		out = append(out, "# "...)
		out = append(out, title...)
		out = append(out, eol...)
		out = append(out, eol...)
		out = append(out, suffix...)
		return out
	}
	// The note contains only a preamble (or nothing). Keep a missing final
	// line ending from joining the preamble and the new heading; a BOM by
	// itself shares its first line with the heading.
	if anchor > bomLength(b) && len(out) > 0 && out[len(out)-1] != '\n' {
		out = append(out, eol...)
	}
	out = append(out, "# "...)
	out = append(out, title...)
	out = append(out, eol...)
	return out
}

// Duplicate writes a copy of an existing note beside it with a generated,
// timestamped title slug and a title changed through Retitle. The source is
// revision-checked and never modified, and generated writes use exclusive
// creation so an existing note is never overwritten.
func (s *Store) Duplicate(ctx context.Context, o DuplicateOptions) (Note, error) {
	if err := ctx.Err(); err != nil {
		return Note{}, err
	}
	title, err := cleanDuplicateTitle(o.Title)
	if err != nil {
		return Note{}, err
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	release, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer release()
	_, srcRel, err := s.Resolve(o.Source)
	if err != nil {
		return Note{}, err
	}
	parent, srcName, err := s.openParent(srcRel, "source")
	if err != nil {
		return Note{}, notePathError(srcRel, err)
	}
	defer parent.Close()
	source, _, err := readNotebookLeaf(parent, srcName, "source")
	if err != nil {
		return Note{}, notePathError(srcRel, err)
	}
	if !utf8.Valid(source) {
		return Note{}, fmt.Errorf("invalid UTF-8 note %s", srcRel)
	}
	if sha256.Sum256(source) != o.Expected {
		return Note{}, changedError("source note changed on disk; duplicate was not created")
	}
	content, err := Retitle(source, title)
	if err != nil {
		return Note{}, err
	}
	if len(content) > maxDuplicateBytes {
		return Note{}, fmt.Errorf("note exceeds 2 MiB editor limit")
	}
	stem := generatedNoteStem(title, o.Now)
	rel, err := createGeneratedNote(parent, filepath.ToSlash(filepath.Dir(srcRel)), stem, string(content))
	if err != nil {
		return Note{}, err
	}
	note, readErr := s.Read(context.WithoutCancel(ctx), rel)
	if readErr != nil {
		partial := Note{ID: rel, Path: filepath.Join(s.Repo, filepath.FromSlash(rel))}
		return partial, fmt.Errorf("%w: %w", ErrCommitted, readErr)
	}
	return note, nil
}
