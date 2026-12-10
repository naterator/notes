package notebook

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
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
