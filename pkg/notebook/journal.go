package notebook

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/naterator/notes/internal/newline"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// journalSection finds top-level Markdown headings. Offsets point to the
// original bytes, so an append leaves unrelated Markdown intact.
func journalSection(b []byte, wanted string) (int, int, bool) {
	start, end := -1, len(b)
	root := markdown.Parser().Parse(text.NewReader(b))
	_ = ast.Walk(root, func(node ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		heading, ok := node.(*ast.Heading)
		if !ok || heading.Lines().Len() == 0 || heading.Level > 2 || heading.Parent() != root {
			return ast.WalkContinue, nil
		}
		lineStart := bytes.LastIndexByte(b[:heading.Lines().At(0).Start], '\n') + 1
		if start >= 0 {
			end = lineStart
			return ast.WalkStop, nil
		}
		if heading.Level == 2 && strings.TrimSpace(string(heading.Text(b))) == wanted {
			start = headingEnd(b, heading)
		}
		return ast.WalkContinue, nil
	})
	if start >= 0 {
		return start, end, true
	}
	return 0, 0, false
}

func location(name string) (*time.Location, error) {
	if name == "" || name == "local" {
		return time.Local, nil
	}
	return time.LoadLocation(name)
}
func JournalDate(date, tz string, now time.Time) (string, time.Time, error) {
	loc, err := location(tz)
	if err != nil {
		return "", time.Time{}, err
	}
	local := now.In(loc)
	if date == "" {
		date = local.Format("2006-01-02")
	}
	parsed, err := time.ParseInLocation("2006-01-02", date, loc)
	if err != nil || parsed.Format("2006-01-02") != date {
		return "", time.Time{}, fmt.Errorf("invalid date %q", date)
	}
	return date, local, nil
}

// JournalID returns the path for a date validated by JournalDate, or empty for an invalid date.
func JournalID(date string) string {
	if parsed, err := time.Parse("2006-01-02", date); err != nil || parsed.Format("2006-01-02") != date {
		return ""
	}
	return filepath.ToSlash(filepath.Join("journal", date[:4], date[5:7], date+".md"))
}
func (s *Store) EnsureJournal(ctx context.Context, date, tz string, now time.Time) (Note, error) {
	date, _, err := JournalDate(date, tz, now)
	if err != nil {
		return Note{}, err
	}
	id := JournalID(date)
	if note, err := s.Read(ctx, id); err == nil {
		return note, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return Note{}, err
	}
	release, err := s.lock(ctx)
	if err != nil {
		return Note{}, err
	}
	defer release()
	_, rel, err := s.Resolve(id)
	if err != nil {
		return Note{}, err
	}
	if err = os.MkdirAll(s.Repo, 0700); err != nil {
		return Note{}, err
	}
	parent, name, err := s.openParentFDCreate(rel, "journal")
	if err != nil {
		return Note{}, err
	}
	defer parent.Close()
	f, err := openAt(parent, name, notebookCreateFlags(), 0600)
	if errors.Is(err, os.ErrExist) {
		return s.Read(ctx, rel)
	}
	if err != nil {
		return Note{}, err
	}
	body := "# " + date + "\n\nTags: #journal\n\n## Activities\n\n## Actions\n\n## Notes\n\n"
	if _, err = f.WriteString(body); err != nil {
		_ = f.Close()
		_ = parent.Remove(name)
		return Note{}, err
	}
	if err = f.Close(); err != nil {
		_ = parent.Remove(name)
		return Note{}, err
	}
	note, readErr := s.Read(context.WithoutCancel(ctx), rel)
	if readErr != nil {
		partial := Note{ID: rel, Path: filepath.Join(s.Repo, filepath.FromSlash(rel))}
		return partial, fmt.Errorf("%w: %w", ErrCommitted, readErr)
	}
	return note, nil
}
func (s *Store) AddJournal(ctx context.Context, date, tz, section, body string, tags []string, now time.Time) (Note, error) {
	if !utf8.ValidString(body) || strings.TrimSpace(body) == "" {
		return Note{}, fmt.Errorf("journal entry is empty or invalid UTF-8")
	}
	if section == "" {
		section = "activities"
	}
	if section != "activities" && section != "actions" && section != "notes" {
		return Note{}, fmt.Errorf("invalid journal section %q", section)
	}
	tagList, err := cleanTags(tags)
	if err != nil {
		return Note{}, err
	}
	note, err := s.EnsureJournal(ctx, date, tz, now)
	if err != nil {
		return Note{}, err
	}
	_, local, err := JournalDate(date, tz, now)
	if err != nil {
		return Note{}, err
	}
	lines := strings.Split(strings.TrimRight(body, "\r\n"), "\n")
	for i := range lines {
		lines[i] = strings.TrimSuffix(lines[i], "\r")
	}
	heading := "## " + strings.ToUpper(section[:1]) + section[1:]
	err = s.Mutate(ctx, note.ID, func(b []byte) ([]byte, error) {
		newline := newline.Detect(b)
		var entry strings.Builder
		entry.Grow(len(body) + len(tagList)*24 + 32)
		entry.WriteString("- ")
		if section == "actions" {
			entry.WriteString("[ ] ")
		} else {
			entry.WriteString(local.Format("15:04"))
			entry.WriteByte(' ')
		}
		entry.WriteString(lines[0])
		if len(tagList) > 0 {
			entry.WriteString(" #")
			entry.WriteString(strings.Join(tagList, " #"))
		}
		entry.WriteString(newline)
		for _, line := range lines[1:] {
			entry.WriteString("  ")
			entry.WriteString(line)
			entry.WriteString(newline)
		}
		start, end, found := journalSection(b, heading[3:])
		if !found {
			out := append([]byte{}, b...)
			if len(out) > 0 {
				trailingBreaks := 0
				for i := len(out) - 1; i >= 0 && out[i] == '\n'; i-- {
					trailingBreaks++
				}
				switch trailingBreaks {
				case 0:
					out = append(out, []byte(newline)...)
					fallthrough
				case 1:
					out = append(out, []byte(newline)...)
				}
			}
			out = append(out, []byte(heading+newline+newline+entry.String())...)
			return out, nil
		}
		insert := end
		for insert > start && (b[insert-1] == '\n' || b[insert-1] == '\r') {
			insert--
		}
		separator := newline
		entryText := entry.String()
		if insert > start && insert < end && (b[insert] == '\n' || b[insert] == '\r') {
			// The existing section boundary already supplies the line ending;
			// keep its exact blank-line run instead of adding one per append.
			entryText = strings.TrimSuffix(entryText, newline)
		}
		out := append([]byte{}, b[:insert]...)
		out = append(out, []byte(separator+entryText)...)
		out = append(out, b[insert:]...)
		return out, nil
	})
	if err != nil {
		return Note{}, err
	}
	return s.Read(context.WithoutCancel(ctx), note.ID)
}
