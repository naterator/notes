package notebook

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/naterator/notes/internal/newline"
)

func TestFrontMatterEnd(t *testing.T) {
	tests := []struct {
		name   string
		source string
		want   int
		ok     bool
	}{
		{
			name:   "lf and dash closer",
			source: "---\ntitle: Plan\ncolor: \"#fff\"\n---\nBody\n",
			want:   len("---\ntitle: Plan\ncolor: \"#fff\"\n---\n"),
			ok:     true,
		},
		{
			name:   "crlf and ellipsis closer",
			source: "---\r\ntitle: Plan\r\ncolor: \"#fff\"\r\n...\r\nBody\r\n",
			want:   len("---\r\ntitle: Plan\r\ncolor: \"#fff\"\r\n...\r\n"),
			ok:     true,
		},
		{
			name:   "utf8 bom",
			source: "\xef\xbb\xbf---\nkey: value\n---\nBody\n",
			want:   len("\xef\xbb\xbf---\nkey: value\n---\n"),
			ok:     true,
		},
		{
			name:   "unterminated",
			source: "---\ntitle: Plan\nBody #body\n",
			ok:     false,
		},
		{
			name:   "not at document start",
			source: "\n---\nkey: value\n---\nBody\n",
			ok:     false,
		},
		{
			name:   "indented dash scalar does not close",
			source: "---\nsummary: |\n  ---\n  Tags: #example\ntitle: Draft\n---\n# A\n",
			want:   len("---\nsummary: |\n  ---\n  Tags: #example\ntitle: Draft\n---\n"),
			ok:     true,
		},
		{
			name:   "indented ellipsis scalar with bom and crlf",
			source: "\xef\xbb\xbf---\r\nsummary: |\r\n  ...\r\n  Tags: #example\r\ntitle: Draft\r\n...\r\n# A\r\n",
			want:   len("\xef\xbb\xbf---\r\nsummary: |\r\n  ...\r\n  Tags: #example\r\ntitle: Draft\r\n...\r\n"),
			ok:     true,
		},
		{
			name:   "indented markers with real closer and mixed endings",
			source: "---\nsummary: |\r\n  ---\n  ...\r\n---\r\n# A\n",
			want:   len("---\nsummary: |\r\n  ---\n  ...\r\n---\r\n"),
			ok:     true,
		},
		{
			name:   "only indented markers is unterminated",
			source: "---\nsummary: |\n  ---\n  ...\n",
			ok:     false,
		},
		{
			name:   "indented opener is not front matter",
			source: "  ---\nkey: value\n---\nBody\n",
			ok:     false,
		},
		{
			name:   "tab indented opener and closer are not front matter",
			source: "\t---\nkey: value\n\t---\nBody\n",
			ok:     false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := FrontMatterEnd([]byte(test.source))
			if ok != test.ok {
				t.Fatalf("recognized = %v, want %v (end %d)", ok, test.ok, got)
			}
			if test.ok && got != test.want {
				t.Fatalf("end = %d, want %d", got, test.want)
			}
		})
	}
}

func TestIndentedFrontMatterScalarBoundarySharedByMetadataEdits(t *testing.T) {
	const bom = "\xef\xbb\xbf"
	variants := []struct {
		name, openEOL, eol, closer, prefix string
	}{
		{"lf dash", "\n", "\n", "---", ""},
		{"lf ellipsis", "\n", "\n", "...", ""},
		{"crlf dash bom", "\r\n", "\r\n", "---", bom},
		{"crlf ellipsis bom", "\r\n", "\r\n", "...", bom},
		{"mixed endings bom", "\n", "\r\n", "---", bom},
	}
	for _, v := range variants {
		t.Run(v.name, func(t *testing.T) {
			meta := v.prefix + "---" + v.openEOL +
				"summary: |" + v.eol +
				"  ---" + v.eol +
				"  ..." + v.eol +
				"  Tags: #example" + v.eol +
				"title: Draft" + v.eol +
				v.closer + v.eol
			source := []byte(meta + "# A" + v.eol + v.eol + "Body #body" + v.eol)

			end, ok := FrontMatterEnd(source)
			if !ok || end != len(meta) {
				t.Fatalf("FrontMatterEnd = (%d, %v), want (%d, true)", end, ok, len(meta))
			}
			if got := Tags(source); !reflect.DeepEqual(got, []string{"body"}) {
				t.Fatalf("tags = %q, want [body]", got)
			}
			spans := TagSpans(source)
			wantStart := bytes.Index(source, []byte("#body"))
			if len(spans) != 1 || spans[0].Start != wantStart || spans[0].End != wantStart+len("#body") {
				t.Fatalf("tag spans = %+v, want #body at %d", spans, wantStart)
			}
			if got := Title(source, "fallback.md"); got != "A" {
				t.Fatalf("title = %q, want A", got)
			}
			if got, err := RemoveTags(source, []string{"example"}); err != nil || !bytes.Equal(got, source) {
				t.Fatalf("removing scalar word changed note: %q, %v", got, err)
			}

			added, err := AddTags(source, []string{"urgent"})
			if err != nil {
				t.Fatal(err)
			}
			ending := newline.Detect(source)
			headingEnd := len(meta) + len("# A") + len(v.eol)
			wantAdded := append([]byte{}, source[:headingEnd]...)
			wantAdded = append(wantAdded, []byte(ending+"Tags: #urgent"+ending)...)
			wantAdded = append(wantAdded, source[headingEnd:]...)
			if !bytes.Equal(added, wantAdded) {
				t.Fatalf("AddTags = %q, want %q", added, wantAdded)
			}
			if !bytes.Equal(added[:end], []byte(meta)) {
				t.Fatalf("metadata bytes changed after AddTags: %q", added[:end])
			}
			if got := Tags(added); !reflect.DeepEqual(got, []string{"body", "urgent"}) {
				t.Fatalf("tags after add = %q, want [body urgent]", got)
			}
			removed, err := RemoveTags(added, []string{"urgent"})
			if err != nil || !bytes.Equal(removed, source) {
				t.Fatalf("RemoveTags = %q, %v, want original bytes", removed, err)
			}

			s := fixture(t)
			if err := os.MkdirAll(s.Repo, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(s.Repo, "title.md")
			if err := os.WriteFile(path, source, 0600); err != nil {
				t.Fatal(err)
			}
			changed, err := s.TagsEdit(context.Background(), "title.md", []string{"urgent"}, false)
			if err != nil || !changed {
				t.Fatalf("TagsEdit add = %v, %v", changed, err)
			}
			disk, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(disk, wantAdded) {
				t.Fatalf("saved bytes after add = %q, %v, want %q", disk, err, wantAdded)
			}
			note, err := s.Read(context.Background(), "title.md")
			if err != nil || !reflect.DeepEqual(note.Tags, []string{"body", "urgent"}) {
				t.Fatalf("note after add = %+v, %v", note, err)
			}
			changed, err = s.TagsEdit(context.Background(), "title.md", []string{"urgent"}, false)
			if err != nil || changed {
				t.Fatalf("repeated TagsEdit add = %v, %v", changed, err)
			}
			disk, err = os.ReadFile(path)
			if err != nil || !bytes.Equal(disk, wantAdded) {
				t.Fatalf("repeated add changed bytes = %q, %v", disk, err)
			}
			changed, err = s.TagsEdit(context.Background(), "title.md", []string{"urgent"}, true)
			if err != nil || !changed {
				t.Fatalf("TagsEdit remove = %v, %v", changed, err)
			}
			disk, err = os.ReadFile(path)
			if err != nil || !bytes.Equal(disk, source) {
				t.Fatalf("saved bytes after remove = %q, %v, want original", disk, err)
			}
			note, err = s.Read(context.Background(), "title.md")
			if err != nil || !reflect.DeepEqual(note.Tags, []string{"body"}) {
				t.Fatalf("note after remove = %+v, %v", note, err)
			}
		})
	}
}

func TestTagSpansInTextUsesAbsoluteOffsetsAndStoreGrammar(t *testing.T) {
	source := []byte(`word#joined and #one, (#three) \#escaped and #four/x.`)
	want := []TagSpan{
		{Tag: "one", Start: bytes.Index(source, []byte("#one")), End: bytes.Index(source, []byte("#one")) + len("#one")},
		{Tag: "three", Start: bytes.Index(source, []byte("#three")), End: bytes.Index(source, []byte("#three")) + len("#three")},
		{Tag: "four/x", Start: bytes.Index(source, []byte("#four/x")), End: bytes.Index(source, []byte("#four/x")) + len("#four/x")},
	}

	if got := TagSpansInText(source, 0, len(source)); !reflect.DeepEqual(got, want) {
		t.Fatalf("spans = %#v, want %#v", got, want)
	}

	joined := bytes.Index(source, []byte("#joined"))
	if got := TagSpansInText(source, joined, joined+len("#joined")); len(got) != 0 {
		t.Fatalf("joined word became a tag: %#v", got)
	}

	three := bytes.Index(source, []byte("#three"))
	if got := TagSpansInText(source, three, three+len("#three")); len(got) != 1 || got[0] != want[1] {
		t.Fatalf("range span = %#v, want %#v", got, want[1])
	}
}

func TestTagsSkipFrontMatterAndPreserveBodyOffsets(t *testing.T) {
	source := []byte("\xef\xbb\xbf---\r\ntitle: Plan\r\ncolor: \"#fff\"\r\ntags: [\"#yaml\"]\r\n...\r\n# Plan\r\n\r\nBody #Body/part.\r\n")
	end, ok := FrontMatterEnd(source)
	if !ok {
		t.Fatal("front matter was not recognized")
	}
	if want := bytes.Index(source, []byte("# Plan")); end > want {
		// The boundary must precede the Markdown body, even when the body starts
		// with a heading immediately after the closing delimiter.
		t.Fatalf("front matter end %d is after body heading %d", end, want)
	}

	wantStart := bytes.Index(source, []byte("#Body/part"))
	want := []TagSpan{{Tag: "body/part", Start: wantStart, End: wantStart + len("#Body/part")}}
	if got := TagSpans(source); !reflect.DeepEqual(got, want) {
		t.Fatalf("tags = %#v, want %#v", got, want)
	}
	if got := Tags(source); !reflect.DeepEqual(got, []string{"body/part"}) {
		t.Fatalf("tag names = %#v", got)
	}
}

func TestFrontMatterBoundaryIsSharedByTitleAndManagedTags(t *testing.T) {
	source := []byte("\xef\xbb\xbf---\r\ntitle: Plan\r\ncolor: \"#fff\"\r\n...\r\n\r\n# Real title\r\n\r\nBody\r\n")
	if got := Title(source, "fallback.md"); got != "Real title" {
		t.Fatalf("title = %q", got)
	}

	got, err := AddTags(source, []string{"work"})
	if err != nil {
		t.Fatal(err)
	}
	want := "\xef\xbb\xbf---\r\ntitle: Plan\r\ncolor: \"#fff\"\r\n...\r\n\r\n# Real title\r\n\r\nTags: #work\r\n\r\nBody\r\n"
	if string(got) != want {
		t.Fatalf("managed tags changed the wrong region:\n%q\nwant:\n%q", got, want)
	}
	a, z, ok := ManagedTagRange(got)
	if !ok || string(got[a:z]) != "Tags: #work\r\n" {
		t.Fatalf("managed range = (%d, %d, %v), line %q", a, z, ok, got[a:z])
	}
}

func TestUnterminatedFrontMatterRemainsOrdinaryMarkdown(t *testing.T) {
	source := []byte("---\r\ntitle: \"#notfront\"\r\nBody #body\r\n")
	if _, ok := FrontMatterEnd(source); ok {
		t.Fatal("unterminated front matter was accepted")
	}
	if got := Title(source, "fallback.md"); got != "fallback" {
		t.Fatalf("unterminated block changed title extraction: %q", got)
	}
	if got := Tags(source); !strings.Contains(strings.Join(got, ","), "body") {
		t.Fatalf("ordinary Markdown body tag was lost: %q", got)
	}
}

func TestFrontMatterFenceCannotAbsorbMarkdownBody(t *testing.T) {
	const metadata = "\xef\xbb\xbf---\r\nscript: |\r\n  ```\r\n...\r\n"
	const body = "# Real title\r\nBody #body\r\n"
	source := []byte(metadata + body)
	masked, end := MaskFrontMatter(source)
	if end != len(metadata) || string(masked[end:]) != body || string(source) != metadata+body {
		t.Fatalf("mask changed Markdown body or input: end=%d, mask=%q", end, masked)
	}
	for i, b := range source[:end] {
		want := byte(' ')
		if b == '\r' || b == '\n' {
			want = b
		}
		if masked[i] != want {
			t.Fatalf("mask changed source offset %d to %q, want %q", i, masked[i], want)
		}
	}
	if got := Title(source, "fallback.md"); got != "Real title" {
		t.Fatalf("front matter hid the title: %q", got)
	}
	spans := TagSpans(source)
	if len(spans) != 1 || spans[0].Start != strings.Index(string(source), "#body") {
		t.Fatalf("front matter hid or moved a tag: %+v", spans)
	}
}
func TestNumericAndHexLikeTagSyntax(t *testing.T) {
	source := []byte("---\ncolor: \"#aaa\"\n---\n\nUse #42 and #FFF. Avoid \\#abc or `#123`.\n")
	if got := strings.Join(Tags(source), ","); got != "42,fff" {
		t.Fatalf("tags = %q, want 42,fff", got)
	}
	if err := ValidateTags([]string{"42", "#FFF"}); err != nil {
		t.Fatalf("explicit tags rejected: %v", err)
	}
}
