package notebook

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUnderscoreTagSpansAndMarkdownBoundaries(t *testing.T) {
	source := []byte("# Note\n\n" +
		"Plain #home_office and #work/project_name.\n" +
		"Bold **#bold_tag** and italic _#italic_tag_ and *#star_tag*.\n" +
		"Escaped \\#home_office and \\#work/project_name.\n" +
		"Literal abc_#home_office and name*#work/project_name stay text.\n" +
		"URL https://example.com/#home_office and [label](https://example.com/#work/project_name) and [#link_tag](https://example.com/#ignored).\n" +
		"Code `#home_office` and ``#work/project_name``.\n\n" +
		"```md\n#home_office\n#work/project_name\n```\n")
	wantTags := []string{"bold_tag", "home_office", "italic_tag", "link_tag", "star_tag", "work/project_name"}
	if got := Tags(source); !reflect.DeepEqual(got, wantTags) {
		t.Fatalf("tags = %q, want %q", got, wantTags)
	}
	spans := TagSpans(source)
	if len(spans) != len(wantTags) {
		t.Fatalf("spans = %+v, want %d tags", spans, len(wantTags))
	}
	wantSpans := map[string]TagSpan{}
	for _, span := range spans {
		token := "#" + span.Tag
		if string(source[span.Start:span.End]) != token {
			t.Fatalf("span %+v covers %q, want %q", span, source[span.Start:span.End], token)
		}
		if _, duplicate := wantSpans[span.Tag]; duplicate {
			t.Fatalf("duplicate tag %q in %+v", span.Tag, spans)
		}
		wantSpans[span.Tag] = span
	}
	for _, token := range []string{"#home_office", "#work/project_name", "#bold_tag", "#italic_tag", "#star_tag", "#link_tag"} {
		tag := strings.ToLower(strings.TrimPrefix(token, "#"))
		start := bytes.Index(source, []byte(token))
		if start < 0 {
			t.Fatalf("fixture missing %q", token)
		}
		span, ok := wantSpans[tag]
		if !ok || span.Start != start || span.End != start+len(token) {
			t.Fatalf("span for %q = %+v (present %v), want [%d,%d)", tag, span, ok, start, start+len(token))
		}
	}

	for _, negative := range []string{
		"abc_#home_office",
		"name*#work/project_name",
		"`#home_office`",
		"https://example.com/#home_office",
		"\\#home_office",
		"_abc_#home_office_",
	} {
		if got := Tags([]byte(negative)); len(got) != 0 {
			t.Fatalf("negative case %q indexed %q", negative, got)
		}
	}
}

func TestUnderscoreTagsRoundTripStoreOperations(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	wantTags := []string{"home_office", "work/project_name"}
	n, err := s.Create(ctx, NewOptions{Title: "Tagged", Path: "note.md", Tags: wantTags})
	if err != nil {
		t.Fatal(err)
	}
	const wantContent = "# Tagged\n\nTags: #home_office #work/project_name\n\n"
	if string(n.Content) != wantContent {
		t.Fatalf("created content = %q, want %q", n.Content, wantContent)
	}
	disk, err := os.ReadFile(filepath.Join(s.Repo, "note.md"))
	if err != nil || string(disk) != wantContent {
		t.Fatalf("saved note = %q, %v", disk, err)
	}
	if !reflect.DeepEqual(n.Tags, wantTags) {
		t.Fatalf("created tags = %q, want %q", n.Tags, wantTags)
	}
	read, err := s.Read(ctx, n.ID)
	if err != nil || !reflect.DeepEqual(read.Tags, wantTags) {
		t.Fatalf("read note = %+v, %v", read, err)
	}
	list, err := s.List(ctx)
	if err != nil || len(list) != 1 || !reflect.DeepEqual(list[0].Tags, wantTags) {
		t.Fatalf("list = %+v, %v", list, err)
	}
	for _, tag := range wantTags {
		for _, q := range []Query{
			{Tags: []string{tag}},
			{Tags: []string{"#" + strings.ToUpper(tag)}},
			{TagPrefix: tag},
		} {
			got, err := s.Query(ctx, q)
			if err != nil || len(got) != 1 || got[0].ID != n.ID {
				t.Fatalf("Query(%+v) = %+v, %v", q, got, err)
			}
		}
	}
	if got, err := s.Query(ctx, Query{TagPrefix: "work"}); err != nil || len(got) != 1 {
		t.Fatalf("prefix work query = %+v, %v", got, err)
	}
	if got, err := s.Query(ctx, Query{Tags: wantTags}); err != nil || len(got) != 1 {
		t.Fatalf("combined tag query = %+v, %v", got, err)
	}
	if got := TagCounts([]Note{read}); !reflect.DeepEqual(got, map[string]int{"home_office": 1, "work/project_name": 1}) {
		t.Fatalf("TagCounts = %+v", got)
	}
	tree, untagged := TagTree([]Note{read})
	if untagged != 0 || tree["home_office"] != 1 || tree["work/project_name"] != 1 || tree["work"] != 1 {
		t.Fatalf("TagTree = %+v, untagged %d", tree, untagged)
	}

	changed, err := s.TagsEdit(ctx, n.ID, wantTags, false)
	if err != nil || changed {
		t.Fatalf("repeated add of existing tags changed=%v err=%v", changed, err)
	}
	changed, err = s.TagsEdit(ctx, n.ID, []string{"home_office"}, false)
	if err != nil || changed {
		t.Fatalf("subset add of existing tag changed=%v err=%v", changed, err)
	}
	disk, err = os.ReadFile(n.Path)
	if err != nil || string(disk) != wantContent {
		t.Fatalf("repeated adds changed saved bytes: %q, %v", disk, err)
	}
	setBody, removed, err := ReplaceTags(read.Content, wantTags)
	if err != nil || len(removed) != 0 || !bytes.Equal(setBody, read.Content) {
		t.Fatalf("unchanged set = %q, removed %q, %v", setBody, removed, err)
	}

	changed, err = s.TagsEdit(ctx, n.ID, []string{"urgent"}, false)
	if err != nil || !changed {
		t.Fatalf("add urgent changed=%v err=%v", changed, err)
	}
	read, err = s.Read(ctx, n.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read.Tags, []string{"home_office", "urgent", "work/project_name"}) {
		t.Fatalf("tags after add = %q", read.Tags)
	}
	if !bytes.Contains(read.Content, []byte("Tags: #home_office #work/project_name #urgent\n")) {
		t.Fatalf("managed line after add = %q", read.Content)
	}
	changed, err = s.TagsEdit(ctx, n.ID, []string{"urgent"}, false)
	if err != nil || changed {
		t.Fatalf("repeated urgent add changed=%v err=%v", changed, err)
	}
	setBody, removed, err = ReplaceTags(read.Content, wantTags)
	if err != nil || !reflect.DeepEqual(removed, []string{"urgent"}) {
		t.Fatalf("set back removed=%q err=%v body=%q", removed, err, setBody)
	}
	if got := Tags(setBody); !reflect.DeepEqual(got, wantTags) {
		t.Fatalf("tags after set = %q, want %q (body %q)", got, wantTags, setBody)
	}
	if strings.Count(string(setBody), "#home_office") != 1 || strings.Count(string(setBody), "#work/project_name") != 1 {
		t.Fatalf("set duplicated underscore tags: %q", setBody)
	}
	if err := s.Save(ctx, read.ID, read.Revision(), setBody); err != nil {
		t.Fatal(err)
	}
	read, err = s.Read(ctx, n.ID)
	if err != nil || !reflect.DeepEqual(read.Tags, wantTags) {
		t.Fatalf("read after set = %+v, %v", read, err)
	}

	changed, err = s.TagsEdit(ctx, n.ID, []string{"home_office"}, true)
	if err != nil || !changed {
		t.Fatalf("remove home_office changed=%v err=%v", changed, err)
	}
	read, err = s.Read(ctx, n.ID)
	if err != nil || !reflect.DeepEqual(read.Tags, []string{"work/project_name"}) {
		t.Fatalf("read after remove = %+v, %v", read, err)
	}
	if bytes.Contains(read.Content, []byte("#home_office")) {
		t.Fatalf("removed underscore tag remained: %q", read.Content)
	}
	if got, err := s.Query(ctx, Query{Tags: []string{"home_office"}}); err != nil || len(got) != 0 {
		t.Fatalf("exact filter after remove = %+v, %v", got, err)
	}
	if got, err := s.Query(ctx, Query{TagPrefix: "home_office"}); err != nil || len(got) != 0 {
		t.Fatalf("prefix filter after remove = %+v, %v", got, err)
	}
	if got, err := s.Query(ctx, Query{Tags: []string{"work/project_name"}}); err != nil || len(got) != 1 {
		t.Fatalf("exact work filter after remove = %+v, %v", got, err)
	}
	if got := TagCounts([]Note{read}); !reflect.DeepEqual(got, map[string]int{"work/project_name": 1}) {
		t.Fatalf("TagCounts after remove = %+v", got)
	}
	changed, err = s.TagsEdit(ctx, n.ID, []string{"home_office"}, true)
	if err != nil || changed {
		t.Fatalf("repeated remove home_office changed=%v err=%v", changed, err)
	}

	changed, err = s.TagsEdit(ctx, n.ID, []string{"work/project_name"}, true)
	if err != nil || !changed {
		t.Fatalf("remove work/project_name changed=%v err=%v", changed, err)
	}
	read, err = s.Read(ctx, n.ID)
	if err != nil || len(read.Tags) != 0 {
		t.Fatalf("read after second remove = %+v, %v", read, err)
	}
	if got, err := s.Query(ctx, Query{TagPrefix: "work"}); err != nil || len(got) != 0 {
		t.Fatalf("prefix work after remove = %+v, %v", got, err)
	}
	if got := TagCounts([]Note{read}); len(got) != 0 {
		t.Fatalf("TagCounts after all removes = %+v", got)
	}
	tree, untagged = TagTree([]Note{read})
	if untagged != 1 || len(tree) != 0 {
		t.Fatalf("TagTree after all removes = %+v, untagged %d", tree, untagged)
	}
}

func TestUnderscoreInlineTagsRemovalPreservesIgnoredSpans(t *testing.T) {
	source := []byte("# Note\n\nBody #home_office and **#work/project_name** and _#home_office_ and \\#home_office and `#work/project_name`.\n")
	if got := Tags(source); !reflect.DeepEqual(got, []string{"home_office", "work/project_name"}) {
		t.Fatalf("inline tags = %q", got)
	}
	removed, err := RemoveTags(source, []string{"home_office"})
	if err != nil {
		t.Fatal(err)
	}
	want := "# Note\n\nBody home_office and **#work/project_name** and _home_office_ and \\#home_office and `#work/project_name`.\n"
	if string(removed) != want {
		t.Fatalf("inline removal = %q, want %q", removed, want)
	}
	if got := Tags(removed); !reflect.DeepEqual(got, []string{"work/project_name"}) {
		t.Fatalf("tags after inline removal = %q", got)
	}
	again, err := RemoveTags(removed, []string{"home_office"})
	if err != nil || !bytes.Equal(again, removed) {
		t.Fatalf("repeated inline removal changed bytes: %q, %v", again, err)
	}
	removedWork, err := RemoveTags(removed, []string{"work/project_name"})
	if err != nil {
		t.Fatal(err)
	}
	want = "# Note\n\nBody home_office and **work/project_name** and _home_office_ and \\#home_office and `#work/project_name`.\n"
	if string(removedWork) != want {
		t.Fatalf("second inline removal = %q, want %q", removedWork, want)
	}
	if got := Tags(removedWork); len(got) != 0 {
		t.Fatalf("tags after both inline removals = %q", got)
	}
}
