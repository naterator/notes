package notebook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/yuin/goldmark/ast"
)

func TestRetitleChangesOnlyTheRecognizedLeadingTitle(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for _, test := range []struct {
		name, source, title, want string
	}{
		{
			"atx lf preserves body and tags",
			"# Old title\n\nTags: #work\n\nBody with #inline tag.\n",
			"Fresh title",
			"# Fresh title\n\nTags: #work\n\nBody with #inline tag.\n",
		},
		{
			"atx crlf bom front matter",
			bom + "---\r\ntitle: Front matter\r\n---\r\n\r\n# Old title\r\n\r\nTags: #work\r\n\r\nBody #body\r\n",
			"Fresh title",
			bom + "---\r\ntitle: Front matter\r\n---\r\n\r\n# Fresh title\r\n\r\nTags: #work\r\n\r\nBody #body\r\n",
		},
		{
			"atx keeps indentation and closing hashes",
			"  # **Old** *title* ##  \n\nBody\n",
			"Fresh title",
			"  # Fresh title ##  \n\nBody\n",
		},
		{
			"atx without final newline",
			"# Old title",
			"Fresh",
			"# Fresh",
		},
		{
			"setext crlf bom",
			bom + "Old title\r\n=====\r\n\r\nBody\r\n",
			"Fresh title",
			bom + "Fresh title\r\n=====\r\n\r\nBody\r\n",
		},
		{
			"multiline setext",
			"Old **bold**\nsecond line\n===\n\nBody\n",
			"Fresh title",
			"Fresh title\n===\n\nBody\n",
		},
		{
			"legacy tags before heading",
			"Tags: #old\n\n# Old\n\nBody\n",
			"New",
			"Tags: #old\n\n# New\n\nBody\n",
		},
		{
			"front matter followed immediately by heading",
			"---\ntitle: x\n---\n# Old\nBody\n",
			"New",
			"---\ntitle: x\n---\n# New\nBody\n",
		},
		{
			"heading after leading prose is not the title",
			"Intro.\n\n# Later\n\nBody\n",
			"Fresh",
			"# Fresh\n\nIntro.\n\n# Later\n\nBody\n",
		},
		{
			"heading after fence is not the title",
			"```md\n# fake\n```\n\n# Later\n\nBody\n",
			"Fresh",
			"# Fresh\n\n```md\n# fake\n```\n\n# Later\n\nBody\n",
		},
		{
			"blockquote heading is not the title",
			"> # Quoted\n> Body\n",
			"Fresh",
			"# Fresh\n\n> # Quoted\n> Body\n",
		},
		{
			"list heading is not the title",
			"- # Listed\n\nBody\n",
			"Fresh",
			"# Fresh\n\n- # Listed\n\nBody\n",
		},
		{
			"indented code heading is not the title",
			"    # Not heading\nBody\n",
			"Fresh",
			"# Fresh\n\n    # Not heading\nBody\n",
		},
		{
			"no heading lf",
			"Body only\n",
			"Fresh",
			"# Fresh\n\nBody only\n",
		},
		{
			"no heading crlf",
			"Body only\r\nSecond\r\n",
			"Fresh",
			"# Fresh\r\n\r\nBody only\r\nSecond\r\n",
		},
		{
			"no heading without final newline",
			"Body only",
			"Fresh",
			"# Fresh\n\nBody only",
		},
		{
			"no heading majority crlf",
			"Body\r\nSecond\r\nThird\n",
			"Fresh",
			"# Fresh\r\n\r\nBody\r\nSecond\r\nThird\n",
		},
		{
			"empty note",
			"",
			"Fresh",
			"# Fresh\n",
		},
		{
			"front matter and blank lines before body",
			"---\r\ntags: x\r\n---\r\n\r\nBody\r\n",
			"Fresh",
			"---\r\ntags: x\r\n---\r\n\r\n# Fresh\r\n\r\nBody\r\n",
		},
		{
			"bom before body",
			bom + "Body\n",
			"Fresh",
			bom + "# Fresh\n\nBody\n",
		},
		{
			"bom only",
			bom,
			"Fresh",
			bom + "# Fresh\n",
		},
		{
			"legacy tags only without newline",
			"Tags: #old",
			"Fresh",
			"Tags: #old\n# Fresh\n",
		},
		{
			"leading blank lines preserved",
			"\n\nBody\n",
			"Fresh",
			"\n\n# Fresh\n\nBody\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := []byte(test.source)
			original := bytes.Clone(source)
			got, err := Retitle(source, test.title)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Fatalf("Retitle = %q, want %q", got, test.want)
			}
			if !bytes.Equal(source, original) {
				t.Fatal("Retitle mutated its input")
			}
			if got := Title(got, "fallback.md"); got != test.title {
				t.Fatalf("retitled note title = %q, want %q", got, test.title)
			}
			if before, after := Tags(source), Tags(got); !reflect.DeepEqual(before, after) {
				t.Fatalf("tags changed from %v to %v", before, after)
			}
		})
	}
}

func TestRetitleTrimsAndValidatesTitle(t *testing.T) {
	got, err := Retitle([]byte("# Old\r\n\r\nBody\r\n"), "  Fresh title \n")
	if err != nil || string(got) != "# Fresh title\r\n\r\nBody\r\n" {
		t.Fatalf("trimmed Retitle = %q, %v", got, err)
	}
	for _, title := range []string{"", "   ", "\n\t", "Bad\nTitle", "Bad\rTitle", "Bad\tTitle", "Bad\x1bTitle", "Bad\x00Title", string([]byte{0xff, 0xfe})} {
		if out, err := Retitle([]byte("# Old\n\nBody\n"), title); !errors.Is(err, ErrInvalidInput) || out != nil {
			t.Errorf("Retitle(%q) = %q, %v; want ErrInvalidInput", title, out, err)
		}
	}
	if _, err := Retitle([]byte("# Old\n\xff"), "Fresh"); err == nil {
		t.Fatal("invalid UTF-8 content was retitled")
	}
}

func TestRetitleConvertsUnsafeSetextTitleLinesToATX(t *testing.T) {
	for _, test := range []struct {
		name, title, wantHeading string
	}{
		{"dash list", "- Draft", "# - Draft\r\n"},
		{"plus list", "+ Draft", "# + Draft\r\n"},
		{"block quote", "> Quote", "# > Quote\r\n"},
		{"ordered list", "1. Project kickoff", "# 1. Project kickoff\r\n"},
		{"atx heading marker", "# Heading", "# # Heading\r\n"},
		{"thematic break", "---", "# ---\r\n"},
		{"backtick code fence", "```go", "# ```go\r\n"},
		{"tilde code fence", "~~~", "# ~~~\r\n"},
		{"managed tags line", "Tags:", "# Tags:\r\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := []byte("Old title\r\n=========\r\n\r\nTags: #work_tag\r\n\r\nBody!\r\n")
			want := test.wantHeading + "\r\nTags: #work_tag\r\n\r\nBody!\r\n"
			got, err := Retitle(source, test.title)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != want {
				t.Fatalf("Retitle = %q, want %q", got, want)
			}
			if gotTitle := Title(got, "fallback.md"); gotTitle != test.title {
				t.Fatalf("retitled note title = %q, want %q", gotTitle, test.title)
			}
			if bytes.Contains(got, []byte("=========")) {
				t.Fatalf("converted heading kept the Setext underline: %q", got)
			}
			if before, after := Tags(source), Tags(got); !reflect.DeepEqual(before, after) {
				t.Fatalf("tags changed from %v to %v", before, after)
			}
		})
	}
}

func TestRetitleConvertsSetextTagsTitleToATX(t *testing.T) {
	source := []byte("Old title\r\n=========\r\n\r\nTags: #work_tag\r\n\r\nBody!\r\n")
	got, err := Retitle(source, "Tags: #x")
	if err != nil {
		t.Fatal(err)
	}
	want := "# Tags: #x\r\n\r\nTags: #work_tag\r\n\r\nBody!\r\n"
	if string(got) != want {
		t.Fatalf("Retitle = %q, want %q", got, want)
	}
	if gotTitle := Title(got, "fallback.md"); gotTitle != "Tags: #x" {
		t.Fatalf("retitled note title = %q, want %q", gotTitle, "Tags: #x")
	}
	if !bytes.Contains(got, []byte("Tags: #work_tag\r\n")) {
		t.Fatalf("managed tags line was not preserved: %q", got)
	}
}

func TestRetitleSetextConversionPreservesPreambleIndentBodyAndFinalNewline(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for _, test := range []struct {
		name, source, title, want string
	}{
		{
			"indented LF heading keeps indentation",
			"  Old title\n  =========\n\nBody\n",
			"- Draft",
			"  # - Draft\n\nBody\n",
		},
		{
			"bom front matter legacy tags blank lines and crlf",
			bom + "---\r\ntitle: Meta\r\n---\r\n\r\nTags: #legacy\r\n\r\nOld title\r\n=========\r\n\r\nBody!\r\n",
			"1. Project kickoff",
			bom + "---\r\ntitle: Meta\r\n---\r\n\r\nTags: #legacy\r\n\r\n# 1. Project kickoff\r\n\r\nBody!\r\n",
		},
		{
			"multiline setext conversion removes every old heading line",
			"Old **bold**\nsecond line\n===\n\nBody\n",
			"1. Project kickoff",
			"# 1. Project kickoff\n\nBody\n",
		},
		{
			"no final newline stays unterminated",
			"Old title\r\n=========",
			"- Draft",
			"# - Draft",
		},
		{
			"final newline stays terminated",
			"Old title\n=====\n",
			"> Quote",
			"# > Quote\n",
		},
		{
			"safe ordinary title preserves Setext",
			"Old title\r\n=========\r\n\r\nBody\r\n",
			"Fresh ordinary title",
			"Fresh ordinary title\r\n=========\r\n\r\nBody\r\n",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := []byte(test.source)
			got, err := Retitle(source, test.title)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != test.want {
				t.Fatalf("Retitle = %q, want %q", got, test.want)
			}
			if gotTitle := Title(got, "fallback.md"); gotTitle != test.title {
				t.Fatalf("retitled note title = %q, want %q", gotTitle, test.title)
			}
		})
	}
}

func duplicateStoreFixture(t *testing.T, source string) (*Store, Note) {
	t.Helper()
	s := fixture(t)
	if err := os.MkdirAll(filepath.Join(s.Repo, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	// Templates must never be applied to a duplicate.
	for _, dir := range []string{s.Repo, filepath.Join(s.Repo, "work")} {
		if err := os.WriteFile(filepath.Join(dir, ".template.md"), []byte("TEMPLATE MUST NOT BE COPIED\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.Repo, "work", "original.md"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	note, err := s.Read(context.Background(), "work/original.md")
	if err != nil {
		t.Fatal(err)
	}
	return s, note
}

func TestDuplicateCreatesRetitledCopyAlongsideSource(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	source := bom + "---\r\ntitle: Original metadata\r\n---\r\n\r\nSetext old\r\n=====\r\n\r\nTags: #keep\r\n\r\nBody #inline stays.\r\n"
	s, note := duplicateStoreFixture(t, source)
	now := time.Date(2026, 12, 27, 21, 30, 15, 0, time.UTC)
	title := "Fresh café copy"
	copyNote, err := s.Duplicate(context.Background(), DuplicateOptions{Source: note.ID, Title: "  " + title + " ", Expected: note.Revision(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	wantID := "work/20261227-213015-fresh-café-copy.md"
	if copyNote.ID != wantID {
		t.Fatalf("duplicate ID = %q, want %q", copyNote.ID, wantID)
	}
	if copyNote.Path != filepath.Join(s.Repo, "work", "20261227-213015-fresh-café-copy.md") {
		t.Fatalf("duplicate path = %q", copyNote.Path)
	}
	if copyNote.Title != title {
		t.Fatalf("duplicate title = %q, want %q", copyNote.Title, title)
	}
	if !reflect.DeepEqual(copyNote.Tags, note.Tags) || !reflect.DeepEqual(copyNote.Tags, []string{"inline", "keep"}) {
		t.Fatalf("duplicate tags = %v, source tags = %v", copyNote.Tags, note.Tags)
	}
	wantContent := bom + "---\r\ntitle: Original metadata\r\n---\r\n\r\n" + title + "\r\n=====\r\n\r\nTags: #keep\r\n\r\nBody #inline stays.\r\n"
	if string(copyNote.Content) != wantContent {
		t.Fatalf("duplicate content = %q, want %q", copyNote.Content, wantContent)
	}
	if bytes.Contains(copyNote.Content, []byte("TEMPLATE MUST NOT BE COPIED")) {
		t.Fatal("duplicate applied a template")
	}
	if got := bytes.Count(copyNote.Content, []byte("Setext old")); got != 0 {
		t.Fatalf("duplicate kept the old title %d times", got)
	}
	if got := countH1Titles(copyNote.Content); !reflect.DeepEqual(got, []string{title}) {
		t.Fatalf("duplicate H1 titles = %v, want [%s]", got, title)
	}
	original, err := os.ReadFile(filepath.Join(s.Repo, "work", "original.md"))
	if err != nil || string(original) != source {
		t.Fatalf("source changed after duplicate: %q, %v", original, err)
	}
	notes, err := s.List(context.Background())
	if err != nil || len(notes) != 2 {
		t.Fatalf("notes after duplicate = %d, %v", len(notes), err)
	}
}

// countH1Titles returns the parsed title text for every top-level H1 so tests
// can assert that a duplicate did not gain a second title heading.
func countH1Titles(content []byte) []string {
	root := parseNotebookMarkdown(content)
	var titles []string
	_ = ast.Walk(root, func(node ast.Node, enter bool) (ast.WalkStatus, error) {
		if enter {
			if heading, ok := node.(*ast.Heading); ok && heading.Level == 1 && heading.Parent() == root {
				titles = append(titles, strings.TrimSpace(string(heading.Text(content))))
			}
		}
		return ast.WalkContinue, nil
	})
	return titles
}

func TestDuplicateNeverOverwritesAnExistingGeneratedName(t *testing.T) {
	source := "# Original\n\nBody\n"
	s, note := duplicateStoreFixture(t, source)
	now := time.Date(2026, 12, 27, 21, 30, 15, 0, time.UTC)
	occupied := filepath.Join(s.Repo, "work", "20261227-213015-new-title.md")
	const sentinel = "# Occupied\n\nKeep me\n"
	if err := os.WriteFile(occupied, []byte(sentinel), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := s.Duplicate(context.Background(), DuplicateOptions{Source: note.ID, Title: "New title", Expected: note.Revision(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	pattern := regexp.MustCompile(`^work/20261227-213015-new-title-[0-9a-f]{6}\.md$`)
	if !pattern.MatchString(first.ID) {
		t.Fatalf("collision duplicate ID = %q, want generated suffix", first.ID)
	}
	if string(first.Content) != "# New title\n\nBody\n" {
		t.Fatalf("collision duplicate content = %q", first.Content)
	}
	if kept, err := os.ReadFile(occupied); err != nil || string(kept) != sentinel {
		t.Fatalf("occupied destination changed: %q, %v", kept, err)
	}
	second, err := s.Duplicate(context.Background(), DuplicateOptions{Source: note.ID, Title: "New title", Expected: note.Revision(), Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID || !pattern.MatchString(second.ID) {
		t.Fatalf("second collision ID = %q, first = %q", second.ID, first.ID)
	}
	if kept, err := os.ReadFile(first.Path); err != nil || string(kept) != "# New title\n\nBody\n" {
		t.Fatalf("first duplicate changed: %q, %v", kept, err)
	}
	if original, err := os.ReadFile(filepath.Join(s.Repo, "work", "original.md")); err != nil || string(original) != source {
		t.Fatalf("source changed: %q, %v", original, err)
	}
}

func TestDuplicateRejectsStaleRevisionMissingSourceAndBadInput(t *testing.T) {
	source := "# Original\n\nBody\n"
	s, note := duplicateStoreFixture(t, source)
	now := time.Date(2026, 12, 27, 21, 30, 15, 0, time.UTC)
	revision := note.Revision()
	if _, err := s.Duplicate(context.Background(), DuplicateOptions{Source: note.ID, Title: "Copy", Expected: revision, Now: now}); err != nil {
		t.Fatal(err)
	}
	before, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	stale := revision
	stale[0] ^= 0xff
	if _, err := s.Duplicate(context.Background(), DuplicateOptions{Source: note.ID, Title: "Stale", Expected: stale, Now: now}); !errors.Is(err, ErrChanged) || !strings.Contains(err.Error(), "changed on disk") {
		t.Fatalf("stale duplicate error = %v, want ErrChanged", err)
	}
	for _, title := range []string{"", "  ", "Bad\nTitle", "Bad\x00Title"} {
		if _, err := s.Duplicate(context.Background(), DuplicateOptions{Source: note.ID, Title: title, Expected: revision, Now: now}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("duplicate title %q error = %v, want ErrInvalidInput", title, err)
		}
	}
	if _, err := s.Duplicate(context.Background(), DuplicateOptions{Source: "work/missing.md", Title: "Copy", Expected: revision, Now: now}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing source error = %v, want os.ErrNotExist", err)
	}
	after, err := s.List(context.Background())
	if err != nil || len(after) != len(before) {
		t.Fatalf("failed duplicates changed notes: before=%d after=%d err=%v", len(before), len(after), err)
	}
	if original, err := os.ReadFile(filepath.Join(s.Repo, "work", "original.md")); err != nil || string(original) != source {
		t.Fatalf("source changed after rejected duplicates: %q, %v", original, err)
	}
}

func TestDuplicateRejectsInvalidUTF8Source(t *testing.T) {
	s, _ := duplicateStoreFixture(t, "# Original\n")
	invalid := []byte("# Invalid \xff\n")
	if err := os.WriteFile(filepath.Join(s.Repo, "work", "invalid.md"), invalid, 0600); err != nil {
		t.Fatal(err)
	}
	rev := sha256.Sum256(invalid)
	if _, err := s.Duplicate(context.Background(), DuplicateOptions{Source: "work/invalid.md", Title: "Copy", Expected: rev}); err == nil || !strings.Contains(err.Error(), "invalid UTF-8") {
		t.Fatalf("invalid UTF-8 duplicate error = %v", err)
	}
	entries, err := os.ReadDir(filepath.Join(s.Repo, "work"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), "-copy.md") {
			t.Fatalf("invalid UTF-8 source created %s", entry.Name())
		}
	}
}

func TestDuplicateRejectsCopyOverEditorLimitBeforePublishing(t *testing.T) {
	const prefix = "# Old\n\n"
	source := prefix + strings.Repeat("x", maxDuplicateBytes-len(prefix))
	s, note := duplicateStoreFixture(t, source)
	_, err := s.Duplicate(context.Background(), DuplicateOptions{Source: note.ID, Title: "A title that no longer fits", Expected: note.Revision(), Now: time.Date(2026, 12, 27, 21, 30, 15, 0, time.UTC)})
	if err == nil || !strings.Contains(err.Error(), "2 MiB") {
		t.Fatalf("over-limit duplicate error = %v, want 2 MiB limit", err)
	}
	notes, listErr := s.List(context.Background())
	if listErr != nil || len(notes) != 1 {
		t.Fatalf("over-limit duplicate created notes: %d, %v", len(notes), listErr)
	}
	if original, readErr := os.ReadFile(filepath.Join(s.Repo, "work", "original.md")); readErr != nil || string(original) != source {
		t.Fatalf("source changed after over-limit duplicate: len %d, %v", len(original), readErr)
	}
}

func TestDuplicateWaitsForRepositoryLock(t *testing.T) {
	s, note := duplicateStoreFixture(t, "# Original\n")
	other := New(s.Repo, s.StateDir)
	release, err := other.Lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = s.Duplicate(ctx, DuplicateOptions{Source: note.ID, Title: "Locked copy", Expected: note.Revision()})
	release()
	if err == nil || (!errors.Is(err, ErrBusy) && !errors.Is(err, context.DeadlineExceeded)) {
		t.Fatalf("locked duplicate error = %v, want ErrBusy/deadline", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatal("locked duplicate did not honor the context deadline")
	}
	notes, listErr := s.List(context.Background())
	if listErr != nil || len(notes) != 1 {
		t.Fatalf("locked duplicate created notes: %d, %v", len(notes), listErr)
	}
}
