package notebook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/naterator/notes/internal/newline"
)

func fixture(t *testing.T) *Store {
	t.Helper()
	base := t.TempDir()
	return New(filepath.Join(base, "repo"), filepath.Join(base, "state"))
}
func TestCanonicalRepositoryLockPath(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(s.Repo, alias); err != nil {
		t.Fatal(err)
	}
	actual, err := s.lockPath()
	if err != nil {
		t.Fatal(err)
	}
	other, err := New(alias, s.StateDir).lockPath()
	if err != nil {
		t.Fatal(err)
	}
	if actual != other {
		t.Fatalf("repository aliases have different locks: %q, %q", actual, other)
	}
}
func TestNonRegularMarkdownFailsBeforeReading(t *testing.T) {
	s := fixture(t)
	if err := os.MkdirAll(s.Repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := makeFIFO(filepath.Join(s.Repo, "pipe.md")); err != nil {
		if errors.Is(err, errFIFOUnsupported) {
			t.Skip("FIFO tests are unavailable on this platform")
		}
		t.Fatal(err)
	}
	if _, err := s.Read(context.Background(), "pipe.md"); err == nil || !strings.Contains(err.Error(), "not a regular note") {
		t.Fatalf("FIFO was read or accepted: %v", err)
	}
	if _, err := s.List(context.Background()); err == nil || !strings.Contains(err.Error(), "not a regular note") {
		t.Fatalf("list silently accepted FIFO: %v", err)
	}
}
func TestRecoveryDraftOutsideRepository(t *testing.T) {
	s := fixture(t)
	content := []byte("# Local draft\n\nUnsaved #tag\n")
	path, err := s.SaveRecovery(context.Background(), "notes/external.md", content)
	if err != nil {
		t.Fatal(err)
	}
	if rel, _ := filepath.Rel(s.Repo, path); rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		t.Fatalf("recovery draft is inside Git repository: %s", path)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(content) {
		t.Fatalf("recovery draft lost buffer: %q, %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows does not expose CreateTemp/Chmod ACLs through Unix permission
	// bits; the portable assertions above still verify the private draft's
	// location, existence, and contents.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("recovery permissions: %v", info.Mode().Perm())
	}
}
func TestRoundTripAndContainment(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 9, 28, 10, 30, 0, 0, time.Local)
	n, err := s.Create(context.Background(), NewOptions{Title: "Release checklist", Category: "work", Tags: []string{"work"}, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if n.Title != "Release checklist" || !reflect.DeepEqual(n.Tags, []string{"work"}) {
		t.Fatalf("unexpected note: %+v", n)
	}
	if _, err = s.Create(context.Background(), NewOptions{Title: "duplicate", Path: n.ID}); err == nil {
		t.Fatal("duplicate replaced")
	}
	if _, _, err = s.Resolve("../outside.md"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, _, err = s.Resolve(".git/config.md"); err == nil {
		t.Fatal("control path accepted")
	}
	if err = s.Save(context.Background(), n.ID, sha256.Sum256(n.Content), []byte("# Edited\n")); err != nil {
		t.Fatal(err)
	}
	if err = s.Save(context.Background(), n.ID, sha256.Sum256(n.Content), []byte("# stale\n")); err == nil {
		t.Fatal("stale save overwritten")
	}
	m, err := s.Move(context.Background(), n.ID, "archive/release.md")
	if err != nil {
		t.Fatal(err)
	}
	if m.Title != "Edited" || m.ID != "archive/release.md" {
		t.Fatalf("move: %+v", m)
	}
	if err = s.Delete(context.Background(), m.ID); err != nil {
		t.Fatal(err)
	}
	items, err := s.List(context.Background())
	if err != nil || len(items) != 0 {
		t.Fatalf("remaining: %v, %v", items, err)
	}
}
func TestDeleteRejectsExternalChange(t *testing.T) {
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Keep", Path: "keep.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(n.Path, []byte("# Changed elsewhere\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteIfUnchanged(context.Background(), n.ID, sha256.Sum256(n.Content)); err == nil {
		t.Fatal("deleted a note that changed after confirmation")
	}
	if got, err := os.ReadFile(n.Path); err != nil || string(got) != "# Changed elsewhere\n" {
		t.Fatalf("external note lost: %q, %v", got, err)
	}
}
func TestSaveFailurePreservesOriginal(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permission checks are not reliable on this platform or as root")
	}
	s := fixture(t)
	n, err := s.Create(context.Background(), NewOptions{Title: "Original", Path: "original.md"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(s.Repo, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(s.Repo, 0700)
	if err := s.Save(context.Background(), n.ID, sha256.Sum256(n.Content), []byte("# Replacement\n")); err == nil {
		t.Fatal("save succeeded without permission to stage atomic replacement")
	}
	content, err := os.ReadFile(n.Path)
	if err != nil || !bytes.Equal(content, n.Content) {
		t.Fatalf("failed atomic save damaged original: %q, %v", content, err)
	}
}
func TestTagSourceEdits(t *testing.T) {
	src := []byte("# Note\n\nTags: #work\n\nVisible #ideas and [#linked](https://example.com/#hidden). `#code`\\#escaped\n\n```\n#fence\n```\n")
	if got := Tags(src); !reflect.DeepEqual(got, []string{"ideas", "linked", "work"}) {
		t.Fatalf("tags: %q", got)
	}
	added, err := AddTags(src, []string{"urgent"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(added), "Tags: #work #urgent") {
		t.Fatalf("add: %s", added)
	}
	removed, err := RemoveTags(added, []string{"work", "ideas"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(removed), "#work") || !strings.Contains(string(removed), "Visible ideas") || !strings.Contains(string(removed), "#code") {
		t.Fatalf("remove: %s", removed)
	}
}
func TestUnicodeOpeningPunctuationStartsTag(t *testing.T) {
	src := []byte("# Note\n\nSee «#Café» and word#notatag.\n")
	if got := Tags(src); !reflect.DeepEqual(got, []string{"café"}) {
		t.Fatalf("opening punctuation boundary: %q", got)
	}
}
func TestManagedTagsOnHeadingFreeMarkdown(t *testing.T) {
	source := []byte("Ordinary first line\r\nSecond line with #inline.\r\n")
	withWork, err := AddTags(source, []string{"work"})
	if err != nil {
		t.Fatal(err)
	}
	withTwo, err := AddTags(withWork, []string{"urgent"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(withTwo, []byte("Tags: #work #urgent\r\n\r\n")) || !bytes.HasSuffix(withTwo, source) || bytes.Count(withTwo, []byte("Tags:")) != 1 {
		t.Fatalf("managed line duplicated or source changed: %q", withTwo)
	}
	withoutWork, err := RemoveTags(withTwo, []string{"work"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(withoutWork, []byte("Tags: #urgent\r\n")) || !bytes.HasSuffix(withoutWork, source) {
		t.Fatalf("managed removal on heading-free note: %q", withoutWork)
	}
}
func TestTitleAndManagedTagsUseMarkdownHeading(t *testing.T) {
	for _, test := range []struct {
		name, source, title, want string
	}{
		{"leading atx", "# **Real** title\n\nBody\n", "Real title", "# **Real** title\n\nTags: #work\n\nBody\n"},
		{"setext", "Title\r\n=====\r\n\r\nBody\r\n", "Title", "Title\r\n=====\r\n\r\nTags: #work\r\n\r\nBody\r\n"},
		{"front matter", "---\ntitle: Front matter\n---\n\n# Real title\n\nBody\n", "Real title", "---\ntitle: Front matter\n---\n\n# Real title\n\nTags: #work\n\nBody\n"},
		{"bom atx lf", "\xef\xbb\xbf# Real title\n\nBody\n", "Real title", "\xef\xbb\xbf# Real title\n\nTags: #work\n\nBody\n"},
		{"bom atx crlf", "\xef\xbb\xbf# Real title\r\n\r\nBody\r\n", "Real title", "\xef\xbb\xbf# Real title\r\n\r\nTags: #work\r\n\r\nBody\r\n"},
		{"bom atx immediately followed by body", "\xef\xbb\xbf# Real title\nBody\n", "Real title", "\xef\xbb\xbf# Real title\n\nTags: #work\n\nBody\n"},
		{"bom setext lf", "\xef\xbb\xbfTitle\n=====\n\nBody\n", "Title", "\xef\xbb\xbfTitle\n=====\n\nTags: #work\n\nBody\n"},
		{"bom setext crlf", "\xef\xbb\xbfTitle\r\n=====\r\n\r\nBody\r\n", "Title", "\xef\xbb\xbfTitle\r\n=====\r\n\r\nTags: #work\r\n\r\nBody\r\n"},
		{"bom front matter lf", "\xef\xbb\xbf---\ntitle: Plan\n---\n\n# Real title\n\nBody\n", "Real title", "\xef\xbb\xbf---\ntitle: Plan\n---\n\n# Real title\n\nTags: #work\n\nBody\n"},
		{"bom front matter crlf", "\xef\xbb\xbf---\r\ntitle: Plan\r\n---\r\n\r\n# Real title\r\n\r\nBody\r\n", "Real title", "\xef\xbb\xbf---\r\ntitle: Plan\r\n---\r\n\r\n# Real title\r\n\r\nTags: #work\r\n\r\nBody\r\n"},
		{"top metadata before heading", "Tags: #old\n\n# Real title\n\nBody\n", "Real title", "Tags: #old #work\n\n# Real title\n\nBody\n"},
		{"heading after leading prose", "Introductory prose.\n\n# Later title\n\nBody\n", "fallback", "Tags: #work\n\nIntroductory prose.\n\n# Later title\n\nBody\n"},
		{"heading after fence", "```md\n# fake\n```\n\n# Later title\n\nBody\n", "fallback", "Tags: #work\n\n```md\n# fake\n```\n\n# Later title\n\nBody\n"},
		{"blockquote heading", "> # Quoted title\n> Body\n", "fallback", "Tags: #work\n\n> # Quoted title\n> Body\n"},
		{"list heading", "- # Listed title\n\nBody\n", "fallback", "Tags: #work\n\n- # Listed title\n\nBody\n"},
		{"no heading", "Body only\n", "fallback", "Tags: #work\n\nBody only\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := []byte(test.source)
			if got := Title(input, "fallback.md"); got != test.title {
				t.Fatalf("title = %q", got)
			}
			output, err := AddTags(input, []string{"work"})
			if err != nil {
				t.Fatal(err)
			}
			if string(output) != test.want {
				t.Fatalf("managed tags anchor = %q, want %q", output, test.want)
			}
		})
	}
}
func TestBOMBeforeHeadingPreservesMarkdownSemantics(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for _, eol := range []string{"\n", "\r\n"} {
		eolName := map[string]string{"\n": "lf", "\r\n": "crlf"}[eol]
		for _, indent := range []string{"", " ", "  ", "   "} {
			name := eolName + " indent " + string(rune('0'+len(indent)))
			t.Run("atx "+name, func(t *testing.T) {
				base := indent + "# Titled" + eol + "Body #body" + eol
				source := []byte(bom + base)
				if got := Title(source, "fallback.md"); got != "Titled" {
					t.Fatalf("title = %q, want Titled", got)
				}
				plainAdded, err := AddTags([]byte(base), []string{"work"})
				if err != nil {
					t.Fatal(err)
				}
				added, err := AddTags(source, []string{"work"})
				if err != nil {
					t.Fatal(err)
				}
				if want := bom + string(plainAdded); string(added) != want {
					t.Fatalf("AddTags = %q, want %q", added, want)
				}
				if got := Tags(added); !reflect.DeepEqual(got, []string{"body", "work"}) {
					t.Fatalf("tags = %q, want [body work]", got)
				}
				plainSpans := TagSpans([]byte(base))
				spans := TagSpans(source)
				if len(spans) != len(plainSpans) || len(spans) != 1 {
					t.Fatalf("spans = %+v, plain spans = %+v", spans, plainSpans)
				}
				if spans[0].Start != plainSpans[0].Start+3 || spans[0].End != plainSpans[0].End+3 {
					t.Fatalf("span offsets = %+v, plain = %+v", spans[0], plainSpans[0])
				}
				plainRemoved, err := RemoveTags(plainAdded, []string{"work"})
				if err != nil {
					t.Fatal(err)
				}
				removed, err := RemoveTags(added, []string{"work"})
				if err != nil || string(removed) != bom+string(plainRemoved) {
					t.Fatalf("RemoveTags = %q, %v, want BOM + %q", removed, err, plainRemoved)
				}
			})
		}
		t.Run("four spaces remain indented code "+eolName, func(t *testing.T) {
			base := "    # Not heading" + eol + "Body #body" + eol
			source := []byte(bom + base)
			if got := Title(source, "fallback.md"); got != "fallback" {
				t.Fatalf("four-space prefix changed title extraction: %q", got)
			}
			plainAdded, err := AddTags([]byte(base), []string{"work"})
			if err != nil {
				t.Fatal(err)
			}
			added, err := AddTags(source, []string{"work"})
			if err != nil {
				t.Fatal(err)
			}
			if want := bom + string(plainAdded); string(added) != want {
				t.Fatalf("indented code note = %q, want BOM + %q", added, plainAdded)
			}
		})
		t.Run("setext "+eolName, func(t *testing.T) {
			base := "Setext title" + eol + "=====" + eol + "Body #body" + eol
			source := []byte(bom + base)
			if got := Title(source, "fallback.md"); got != "Setext title" {
				t.Fatalf("setext title = %q", got)
			}
			plainAdded, err := AddTags([]byte(base), []string{"work"})
			if err != nil {
				t.Fatal(err)
			}
			added, err := AddTags(source, []string{"work"})
			if err != nil {
				t.Fatal(err)
			}
			if want := bom + string(plainAdded); string(added) != want {
				t.Fatalf("setext AddTags = %q, want BOM + %q", added, plainAdded)
			}
			if got := Tags(added); !reflect.DeepEqual(got, []string{"body", "work"}) {
				t.Fatalf("setext tags = %q", got)
			}
		})
		for _, indent := range []string{"", " ", "  ", "   "} {
			t.Run("front matter "+eolName+" indent "+string(rune('0'+len(indent))), func(t *testing.T) {
				meta := "---" + eol + "title: Plan" + eol + "---" + eol
				base := meta + indent + "# Real title" + eol + "Body #body" + eol
				source := []byte(bom + base)
				if end, ok := FrontMatterEnd(source); !ok || end != len(bom+meta) {
					t.Fatalf("FrontMatterEnd = (%d, %v), want %d", end, ok, len(bom+meta))
				}
				if got := Title(source, "fallback.md"); got != "Real title" {
					t.Fatalf("front matter title = %q", got)
				}
				plainAdded, err := AddTags([]byte(base), []string{"work"})
				if err != nil {
					t.Fatal(err)
				}
				added, err := AddTags(source, []string{"work"})
				if err != nil {
					t.Fatal(err)
				}
				if want := bom + string(plainAdded); string(added) != want {
					t.Fatalf("front matter AddTags = %q, want BOM + %q", added, plainAdded)
				}
				if !bytes.HasPrefix(added, []byte(bom+meta)) {
					t.Fatalf("front matter bytes changed: %q", added)
				}
			})
		}
	}
	t.Run("tag at first byte after BOM", func(t *testing.T) {
		source := []byte(bom + "#body and #home_office\n")
		if got := Tags(source); !reflect.DeepEqual(got, []string{"body", "home_office"}) {
			t.Fatalf("tags = %q", got)
		}
		spans := TagSpans(source)
		if len(spans) != 2 || spans[0].Start != 3 || spans[0].End != 8 {
			t.Fatalf("spans = %+v, want #body at [3,8)", spans)
		}
	})
}

func TestIndentedCodeIsNotManagedTags(t *testing.T) {
	input := []byte("# Note\n\n    Tags: #example\n\nBody\n")
	output, err := AddTags(input, []string{"work"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(output, []byte("\n\nTags: #work\n\n    Tags: #example\n")) || !reflect.DeepEqual(Tags(output), []string{"work"}) {
		t.Fatalf("indented code modified or parsed as managed tags: %q", output)
	}
}
func TestJournalReuseAndSections(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 9, 28, 10, 30, 0, 0, time.UTC)
	n, err := s.AddJournal(context.Background(), "", "UTC", "actions", "Send update", []string{"work"}, now)
	if err != nil {
		t.Fatal(err)
	}
	if n.ID != "journal/2026/09/2026-09-28.md" {
		t.Fatal(n.ID)
	}
	_, err = s.AddJournal(context.Background(), "", "UTC", "notes", "First line\nSecond line", nil, now)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(b), "# 2026-09-28") != 1 || !strings.Contains(string(b), "- [ ] Send update #work") || !strings.Contains(string(b), "  Second line") {
		t.Fatalf("journal: %s", b)
	}
	if _, _, err = JournalDate("2026-02-30", "UTC", now); err == nil {
		t.Fatal("invalid date accepted")
	}
}

func TestBackdatedJournalUsesWriteTimeAndActionsOmitTime(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 12, 10, 21, 47, 0, 0, time.UTC)
	const date = "2020-01-02"
	if _, err := s.AddJournal(context.Background(), date, "America/Chicago", "notes", "Written later", nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddJournal(context.Background(), date, "America/Chicago", "actions", "Do this", nil, now); err != nil {
		t.Fatal(err)
	}
	n, err := s.Read(context.Background(), "journal/2020/01/2020-01-02.md")
	if err != nil {
		t.Fatal(err)
	}
	content := string(n.Content)
	if !strings.Contains(content, "- 15:47 Written later\n") {
		t.Fatalf("backdated note did not use local write time: %q", content)
	}
	if !strings.Contains(content, "- [ ] Do this\n") || strings.Contains(content, "15:47 Do this") {
		t.Fatalf("actions entry unexpectedly included a time: %q", content)
	}
}

func TestJournalAppendsKeepTightListSpacingAndTrimInputBreaks(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 9, 28, 10, 30, 0, 0, time.UTC)
	if _, err := s.AddJournal(context.Background(), "2026-09-28", "UTC", "activities", "First", nil, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddJournal(context.Background(), "2026-09-28", "UTC", "activities", "Second\r\nDetail\r\n\r\n", nil, now); err != nil {
		t.Fatal(err)
	}
	n, err := s.Read(context.Background(), "journal/2026/09/2026-09-28.md")
	if err != nil {
		t.Fatal(err)
	}
	want := "- 10:30 First\n- 10:30 Second\n  Detail\n"
	if !strings.Contains(string(n.Content), want) {
		t.Fatalf("journal entries were not tightly appended: %q", n.Content)
	}
	if strings.Contains(string(n.Content), "First\n\n- 10:30 Second") || strings.Contains(string(n.Content), "  \n") {
		t.Fatalf("journal entries accumulated blank or continuation lines: %q", n.Content)
	}
}

func TestJournalRepeatedAppendsPreserveSectionBoundary(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 9, 28, 10, 30, 0, 0, time.UTC)
	for _, body := range []string{"First", "Second", "Third"} {
		if _, err := s.AddJournal(context.Background(), "2026-09-28", "UTC", "activities", body, nil, now); err != nil {
			t.Fatal(err)
		}
	}
	n, err := s.Read(context.Background(), "journal/2026/09/2026-09-28.md")
	if err != nil {
		t.Fatal(err)
	}
	want := "# 2026-09-28\n\nTags: #journal\n\n## Activities\n\n- 10:30 First\n- 10:30 Second\n- 10:30 Third\n\n## Actions\n\n## Notes\n\n"
	if string(n.Content) != want {
		t.Fatalf("repeated journal appends = %q, want %q", n.Content, want)
	}
}

func TestJournalMissingSectionPreservesEOFSeparators(t *testing.T) {
	tests := []struct {
		name, source, wantPrefix string
	}{
		{"no final break", "# 2026-11-01", "# 2026-11-01\n\n"},
		{"one LF", "# 2026-11-01\n", "# 2026-11-01\n\n"},
		{"one CRLF", "# 2026-11-01\r\n", "# 2026-11-01\r\n\r\n"},
		{"two LF", "# 2026-11-01\n\n", "# 2026-11-01\n\n"},
		{"two CRLF", "# 2026-11-01\r\n\r\n", "# 2026-11-01\r\n\r\n"},
		{"mixed CRLF then LF", "# 2026-11-01\r\n\n", "# 2026-11-01\r\n\n"},
		{"mixed LF then CRLF", "# 2026-11-01\n\r\n", "# 2026-11-01\n\r\n"},
		{"two CRLF after existing section", "# 2026-11-01\r\n\r\n## Activities\r\n\r\n- Existing\r\n\r\n", "# 2026-11-01\r\n\r\n## Activities\r\n\r\n- Existing\r\n\r\n"},
		{"mixed CRLF majority ending LF", "# 2026-11-01\r\n\r\n## Activities\r\n\r\n- Existing\n", "# 2026-11-01\r\n\r\n## Activities\r\n\r\n- Existing\n\r\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture(t)
			now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
			n, err := s.EnsureJournal(context.Background(), "2026-11-01", "UTC", now)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(n.Path, []byte(tc.source), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AddJournal(context.Background(), "2026-11-01", "UTC", "notes", "New note", nil, now); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(n.Path)
			if err != nil {
				t.Fatal(err)
			}
			ending := newline.Detect([]byte(tc.source))
			want := tc.wantPrefix + "## Notes" + ending + ending + "- 12:00 New note" + ending
			if string(got) != want {
				t.Fatalf("missing section = %q, want %q", got, want)
			}
		})
	}
}

func TestJournalMissingSectionUsesPreferredBreakAtMixedEOF(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	n, err := s.EnsureJournal(context.Background(), "2026-11-01", "UTC", now)
	if err != nil {
		t.Fatal(err)
	}
	content := "# 2026-11-01\r\n\r\n## Activities\r\n\r\n- 12:00 Existing\r\n\r\n## Actions\r\n\r\n- [ ] Existing\n"
	if err := os.WriteFile(n.Path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddJournal(context.Background(), "2026-11-01", "UTC", "notes", "New note", nil, now); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	want := content + "\r\n## Notes\r\n\r\n- 12:00 New note\r\n"
	if string(got) != want {
		t.Fatalf("missing section EOF spacing = %q, want %q", got, want)
	}
}

func TestJournalSectionDetectionPreservesMarkdownAndCRLF(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 11, 1, 1, 30, 0, 0, time.UTC)
	n, err := s.EnsureJournal(context.Background(), "2026-11-01", "America/Chicago", now)
	if err != nil {
		t.Fatal(err)
	}
	content := "# 2026-11-01\r\n\r\n## Activities\r\n\r\nA sentence mentioning ## Actions inline.\r\n\r\n```md\r\n## Actions\r\n```\r\n\r\n<!--\r\n## Actions\r\n-->\r\n\r\n> ## Actions\r\n\r\n## Actions\r\n\r\n- [ ] Existing\r\n\r\n## Notes\r\n\r\nKeep this ending.\r\n"
	if err := os.WriteFile(n.Path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.AddJournal(context.Background(), "2026-11-01", "America/Chicago", "actions", "New action", nil, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(got), "- [ ] New action") != 1 || !strings.Contains(string(got), "- [ ] Existing\r\n- [ ] New action\r\n") {
		t.Fatalf("action landed outside actual section: %q", got)
	}
	if !strings.Contains(string(got), "A sentence mentioning ## Actions inline.\r\n\r\n```md\r\n## Actions\r\n```\r\n\r\n<!--\r\n## Actions\r\n-->\r\n\r\n> ## Actions\r\n") || !strings.Contains(string(got), "## Notes\r\n\r\nKeep this ending.\r\n") {
		t.Fatalf("unrelated Markdown changed: %q", got)
	}
	if strings.Contains(strings.ReplaceAll(string(got), "\r\n", ""), "\n") {
		t.Fatalf("LF introduced into CRLF journal: %q", got)
	}
	runJournalYAMLCommentCases(t)
}

func runJournalYAMLCommentCases(t *testing.T) {
	t.Helper()
	const preambleLines = "---\n" +
		"title: Day\n" +
		"## Activities\n" +
		"## Actions\n" +
		"## Notes\n" +
		"owner: team\n" +
		"---\n"
	sections := []struct {
		name, heading, marker, newEntry string
	}{
		{"activities", "## Activities", "- 10:30 Existing activity", "- 12:00 New activity"},
		{"actions", "## Actions", "- [ ] Existing action", "- [ ] New action"},
		{"notes", "## Notes", "Keep this ending.", "- 12:00 New note"},
	}
	for _, eolName := range []string{"lf", "crlf"} {
		eol := "\n"
		if eolName == "crlf" {
			eol = "\r\n"
		}
		preamble := strings.ReplaceAll(preambleLines, "\n", eol)
		for _, section := range sections {
			t.Run(eolName+" "+section.name, func(t *testing.T) {
				s := fixture(t)
				now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
				n, err := s.EnsureJournal(context.Background(), "2026-11-01", "UTC", now)
				if err != nil {
					t.Fatal(err)
				}
				body := "# 2026-11-01" + eol + eol +
					"## Activities" + eol + eol + "- 10:30 Existing activity" + eol + eol +
					"## Actions" + eol + eol + "- [ ] Existing action" + eol + eol +
					"## Notes" + eol + eol + "Keep this ending." + eol
				source := preamble + body
				if err := os.WriteFile(n.Path, []byte(source), 0600); err != nil {
					t.Fatal(err)
				}
				if _, err := s.AddJournal(context.Background(), "2026-11-01", "UTC", section.name, newEntryBody(section.name), nil, now); err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(n.Path)
				if err != nil {
					t.Fatal(err)
				}
				want := strings.Replace(source, section.marker, section.marker+eol+section.newEntry, 1)
				if string(got) != want {
					t.Fatalf("journal body = %q, want %q", got, want)
				}
				if !bytes.HasPrefix(got, []byte(preamble)) {
					t.Fatalf("preamble changed: %q", got[:len(preamble)])
				}
				if bytes.Count(got, []byte("\n"+section.heading+eol)) < 1 {
					t.Fatalf("heading missing: %q", got)
				}
				// The entry must follow the real body heading, not a YAML
				// comment with the same text inside the preamble.
				realHeading := bytes.LastIndex(got, []byte(section.heading+eol))
				entryAt := bytes.Index(got, []byte(section.newEntry))
				if realHeading < len(preamble) || entryAt <= realHeading {
					t.Fatalf("entry at %d, real heading at %d, preamble %d: %q", entryAt, realHeading, len(preamble), got)
				}
			})
		}
		t.Run(eolName+" missing real section stays in body", func(t *testing.T) {
			s := fixture(t)
			now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
			n, err := s.EnsureJournal(context.Background(), "2026-11-01", "UTC", now)
			if err != nil {
				t.Fatal(err)
			}
			source := preamble +
				"# 2026-11-01" + eol + eol +
				"## Activities" + eol + eol + "- 10:30 Existing activity" + eol + eol +
				"## Actions" + eol + eol + "- [ ] Existing action" + eol
			if err := os.WriteFile(n.Path, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AddJournal(context.Background(), "2026-11-01", "UTC", "notes", "New note", nil, now); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(n.Path)
			if err != nil {
				t.Fatal(err)
			}
			want := source + eol + "## Notes" + eol + eol + "- 12:00 New note" + eol
			if string(got) != want {
				t.Fatalf("missing section appended = %q, want %q", got, want)
			}
			if !bytes.HasPrefix(got, []byte(preamble)) {
				t.Fatalf("preamble changed when section was absent: %q", got[:len(preamble)])
			}
			if bytes.Count(got[len(preamble):], []byte("## Notes")) != 1 {
				t.Fatalf("real Notes heading count wrong: %q", got)
			}
		})
	}
}

func TestJournalHeadingsRespectBOM(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	for _, eolName := range []string{"lf", "crlf"} {
		eol := "\n"
		if eolName == "crlf" {
			eol = "\r\n"
		}
		t.Run(eolName, func(t *testing.T) {
			s := fixture(t)
			now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
			n, err := s.EnsureJournal(context.Background(), "2026-11-01", "UTC", now)
			if err != nil {
				t.Fatal(err)
			}
			source := bom + "# 2026-11-01" + eol + eol +
				"## Activities" + eol + eol + "- 10:30 Existing" + eol + eol +
				"## Notes" + eol + eol + "Keep this."
			if err := os.WriteFile(n.Path, []byte(source), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := s.AddJournal(context.Background(), "2026-11-01", "UTC", "activities", "New activity", nil, now); err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(n.Path)
			if err != nil {
				t.Fatal(err)
			}
			want := strings.Replace(source, "- 10:30 Existing", "- 10:30 Existing"+eol+"- 12:00 New activity", 1)
			if string(got) != want {
				t.Fatalf("BOM journal = %q, want %q", got, want)
			}
			if !bytes.HasPrefix(got, []byte(bom+"# 2026-11-01"+eol)) {
				t.Fatalf("BOM journal prefix changed: %q", got)
			}
		})
	}
}

func newEntryBody(section string) string {
	if section == "notes" {
		return "New note"
	}
	if section == "actions" {
		return "New action"
	}
	return "New activity"
}
func TestMixedLineEndingsUseMajorityForNewLines(t *testing.T) {
	// One stray CRLF in a mostly LF note must not switch new lines to CRLF.
	// The terminal editor uses the same policy (internal/newline).
	source := []byte("# Title\r\n\r\nBody one\nBody two\nBody three\n")
	tagged, err := AddTags(source, []string{"work"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "# Title\r\n\nTags: #work\n\r\nBody one\n"; !bytes.HasPrefix(tagged, []byte(want)) {
		t.Fatalf("managed tags in mixed note = %q, want prefix %q", tagged, want)
	}
	if got := strings.Count(string(tagged), "\r\n"); got != 2 {
		t.Fatalf("CRLF count changed to %d: %q", got, tagged)
	}

	s := fixture(t)
	now := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	n, err := s.EnsureJournal(context.Background(), "2026-11-01", "UTC", now)
	if err != nil {
		t.Fatal(err)
	}
	content := "# 2026-11-01\r\n\n## Actions\n\n- [ ] Existing\n"
	if err := os.WriteFile(n.Path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddJournal(context.Background(), "2026-11-01", "UTC", "actions", "New action", nil, now); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), content) || strings.Count(string(got), "\r\n") != 1 || !strings.Contains(string(got), "- [ ] New action\n") {
		t.Fatalf("journal entry in mixed note: %q", got)
	}
}
func TestAddTagsPreservesBareLFBlankSeparatorAfterMixedFrontMatter(t *testing.T) {
	tests := []struct {
		name, source, want string
	}{
		{
			"crlf front matter with lf blank",
			"---\r\nkey: 42\r\n---\r\n\nBody\r\n",
			"---\r\nkey: 42\r\n---\r\n\nTags: #work\r\n\r\nBody\r\n",
		},
		{
			"lf closer and blank in crlf note",
			"---\r\nkey: 42\r\n---\n\nBody\r\n",
			"---\r\nkey: 42\r\n---\n\nTags: #work\r\n\r\nBody\r\n",
		},
		{
			"bom crlf front matter with lf blank",
			"\xef\xbb\xbf---\r\nkey: 42\r\n---\r\n\nBody\r\n",
			"\xef\xbb\xbf---\r\nkey: 42\r\n---\r\n\nTags: #work\r\n\r\nBody\r\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := AddTags([]byte(tc.source), []string{"work"})
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("AddTags = %q, want %q", got, tc.want)
			}
			if !bytes.HasPrefix(got, []byte(tc.source[:strings.Index(tc.source, "Body")])) {
				t.Fatalf("preamble bytes changed: %q", got)
			}
		})
	}
}

func TestJournalMissingSectionAndTimezoneBoundary(t *testing.T) {
	s := fixture(t)
	now := time.Date(2026, 3, 8, 7, 59, 0, 0, time.UTC)
	beforeMidnight, _, err := JournalDate("", "America/Chicago", time.Date(2026, 3, 8, 5, 59, 0, 0, time.UTC))
	if err != nil || beforeMidnight != "2026-03-07" {
		t.Fatalf("before local midnight: %q, %v", beforeMidnight, err)
	}
	afterMidnight, _, err := JournalDate("", "America/Chicago", time.Date(2026, 3, 8, 6, 1, 0, 0, time.UTC))
	if err != nil || afterMidnight != "2026-03-08" {
		t.Fatalf("after local midnight: %q, %v", afterMidnight, err)
	}
	date, _, err := JournalDate("", "America/Chicago", now)
	if err != nil || date != "2026-03-08" {
		t.Fatalf("before DST date: %q, %v", date, err)
	}
	date, _, err = JournalDate("", "America/Chicago", now.Add(2*time.Minute))
	if err != nil || date != "2026-03-08" {
		t.Fatalf("after DST date: %q, %v", date, err)
	}
	n, err := s.EnsureJournal(context.Background(), "2026-03-08", "America/Chicago", now)
	if err != nil {
		t.Fatal(err)
	}
	content := "# 2026-03-08\n\n## Activities\n\nOriginal text.\n\n\n"
	if err := os.WriteFile(n.Path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.AddJournal(context.Background(), "2026-03-08", "America/Chicago", "notes", "First line\nSecond line", nil, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(n.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), content) || !strings.Contains(string(got), "## Notes\n\n- 01:59 First line\n  Second line\n") {
		t.Fatalf("missing section append changed prior bytes or lost multiline entry: %q", got)
	}
}
func TestSymlinkContainmentAndUnicodeTags(t *testing.T) {
	s := fixture(t)
	outside := t.TempDir()
	if e := os.MkdirAll(s.Repo, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(s.Repo, "link")); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Create(context.Background(), NewOptions{Title: "escape", Path: "link/escape.md"}); e == nil {
		t.Fatal("created note through symlink")
	}
	if _, e := os.Stat(filepath.Join(outside, "escape.md")); !os.IsNotExist(e) {
		t.Fatalf("outside path touched: %v", e)
	}
	n, e := s.Create(context.Background(), NewOptions{Title: "Unicode", Tags: []string{"#Café", "#研究"}})
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(n.Tags, []string{"café", "研究"}) {
		t.Fatalf("unicode tags: %q", n.Tags)
	}
}
