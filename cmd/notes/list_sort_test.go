package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	notebook "github.com/naterator/notes/pkg/notebook"
)

type listFixtureNote struct {
	id       string
	title    string
	tags     []string
	body     string
	modified time.Time
}

func listFixtureDay(day int) time.Time {
	return time.Date(2026, 12, day, 12, 0, 0, 0, time.Local)
}

func writeListFixture(t *testing.T, repo string, notes []listFixtureNote) {
	t.Helper()
	for _, note := range notes {
		path := filepath.Join(repo, filepath.FromSlash(note.id))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		var body strings.Builder
		body.WriteString("# " + note.title + "\n\n")
		if len(note.tags) > 0 {
			body.WriteString("Tags:")
			for _, tag := range note.tags {
				body.WriteString(" #" + tag)
			}
			body.WriteString("\n\n")
		}
		body.WriteString(note.body)
		if err := os.WriteFile(path, []byte(body.String()), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, note.modified, note.modified); err != nil {
			t.Fatal(err)
		}
	}
}

func newListFixture(t *testing.T, notes []listFixtureNote) (args []string, repo string) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	repo = filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	writeListFixture(t, repo, notes)
	return []string{"--config", filepath.Join(base, "config.toml"), "--repo", repo}, repo
}

func fiveProjectNotes() []listFixtureNote {
	return []listFixtureNote{
		{id: "design/api-review.md", title: "API design review and open questions", tags: []string{"projects"}, body: "Document endpoints and open questions.\n", modified: listFixtureDay(19)},
		{id: "work/migration.md", title: "Database migration and rollback plan", tags: []string{"projects"}, body: "Test the rollback procedure before the next release.\n", modified: listFixtureDay(27)},
		{id: "work/desktop-release.md", title: "Release checklist for the desktop app", tags: []string{"projects", "reference"}, body: "Ship desktop build.\n", modified: listFixtureDay(28)},
		{id: "planning/research.md", title: "Research notes for the next planning session", tags: []string{"projects"}, body: "Compare options for next session.\n", modified: listFixtureDay(23)},
		{id: "build/setup.md", title: "Setup guide for the new build server", tags: []string{"projects"}, body: "Install toolchain options.\n", modified: listFixtureDay(26)},
	}
}

var (
	fiveProjectsNewestFirst = []string{
		"work/desktop-release.md",
		"work/migration.md",
		"build/setup.md",
		"planning/research.md",
		"design/api-review.md",
	}
	fiveProjectsPathOrder = []string{
		"build/setup.md",
		"design/api-review.md",
		"planning/research.md",
		"work/desktop-release.md",
		"work/migration.md",
	}
	fiveProjectsOldestFirst = []string{
		"design/api-review.md",
		"planning/research.md",
		"build/setup.md",
		"work/migration.md",
		"work/desktop-release.md",
	}
	fiveProjectsTitleOrder = []string{
		"design/api-review.md",
		"work/migration.md",
		"work/desktop-release.md",
		"planning/research.md",
		"build/setup.md",
	}
)

func reversedList(values []string) []string {
	out := slices.Clone(values)
	slices.Reverse(out)
	return out
}

func listOutputLines(output string) []string {
	output = strings.TrimSuffix(output, "\n")
	if output == "" {
		return nil
	}
	return strings.Split(output, "\n")
}

func requireListOrder(t *testing.T, label, output string, want []string) {
	t.Helper()
	got := listOutputLines(output)
	if !slices.Equal(got, want) {
		t.Fatalf("%s order = %q, want %q", label, got, want)
	}
}

func runListWithStderr(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	app := New(strings.NewReader(""), &out, &errOut)
	err = app.Execute(context.Background(), args)
	return out.String(), errOut.String(), err
}

func TestListDefaultMatchesExplicitModifiedReverseAcrossOutputs(t *testing.T) {
	args, _ := newListFixture(t, fiveProjectNotes())
	relative, err := run(t, "", append(append([]string{}, args...), "list", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	requireListOrder(t, "bare list", relative, fiveProjectsNewestFirst)
	explicitRelative, err := run(t, "", append(append([]string{}, args...), "list", "--sort", "modified", "--reverse", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	requireListOrder(t, "explicit modified reverse", explicitRelative, fiveProjectsNewestFirst)
	if relative != explicitRelative {
		t.Fatalf("bare list %q != explicit %q", relative, explicitRelative)
	}

	for _, tc := range []struct {
		name  string
		extra []string
	}{
		{"pipe absolute paths", nil},
		{"pipe relative paths", []string{"--relative"}},
		{"NUL records", []string{"--print0"}},
		{"relative NUL records", []string{"--print0", "--relative"}},
		{"JSON", []string{"--json"}},
		{"relative JSON", []string{"--json", "--relative"}},
		{"long summaries", []string{"--long"}},
		{"relative long summaries", []string{"--long", "--relative"}},
		{"tag filter", []string{"--tag", "projects"}},
		{"tag filter JSON", []string{"--tag", "projects", "--json"}},
		{"tag filter NUL", []string{"--tag", "projects", "--print0", "--relative"}},
		{"tag prefix filter", []string{"--tag-prefix", "projects", "--relative"}},
		{"category filter", []string{"--category", "work", "--relative"}},
		{"no matches", []string{"--category", "missing", "--relative"}},
		{"empty JSON", []string{"--category", "missing", "--json"}},
		{"limit two", []string{"--limit", "2", "--relative"}},
		{"limit two NUL", []string{"--limit", "2", "--print0", "--relative"}},
		{"limit two JSON", []string{"--limit", "2", "--json", "--relative"}},
		{"limit larger than matches", []string{"--limit", "99", "--relative"}},
		{"limit zero means all", []string{"--limit", "0", "--relative"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := append([]string{}, args...)
			bareArgs := append(append(append([]string{}, base...), "list"), tc.extra...)
			explicitArgs := append(append(append([]string{}, base...), "list", "--sort", "modified", "--reverse"), tc.extra...)
			bare, bareErr := run(t, "", bareArgs...)
			if bareErr != nil {
				t.Fatalf("bare: %v", bareErr)
			}
			explicit, explicitErr := run(t, "", explicitArgs...)
			if explicitErr != nil {
				t.Fatalf("explicit: %v", explicitErr)
			}
			if bare != explicit {
				t.Fatalf("bare list output %q != explicit modified reverse output %q", bare, explicit)
			}
		})
	}

	limitTwo, err := run(t, "", append(append([]string{}, args...), "list", "--limit", "2", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	requireListOrder(t, "limit two", limitTwo, fiveProjectsNewestFirst[:2])

	nul, err := run(t, "", append(append([]string{}, args...), "list", "--print0", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	wantNUL := strings.Join(fiveProjectsNewestFirst, "\x00") + "\x00"
	if nul != wantNUL || strings.Contains(nul, "\n") {
		t.Fatalf("NUL records = %q, want %q", nul, wantNUL)
	}

	jsonOutput, err := run(t, "", append(append([]string{}, args...), "list", "--json", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	var records []map[string]any
	if err := json.Unmarshal([]byte(jsonOutput), &records); err != nil {
		t.Fatalf("JSON list: %q: %v", jsonOutput, err)
	}
	if len(records) != len(fiveProjectsNewestFirst) {
		t.Fatalf("JSON records = %d, want %d: %s", len(records), len(fiveProjectsNewestFirst), jsonOutput)
	}
	for i, record := range records {
		if len(record) != 6 {
			t.Fatalf("JSON record %d fields = %v, want existing six-field shape", i, record)
		}
		for _, key := range []string{"id", "path", "title", "category", "tags", "modified_at"} {
			if _, ok := record[key]; !ok {
				t.Fatalf("JSON record %d missing %q: %v", i, key, record)
			}
		}
		if record["id"] != fiveProjectsNewestFirst[i] || record["path"] != fiveProjectsNewestFirst[i] {
			t.Fatalf("JSON record %d = %v, want id/path %q", i, record, fiveProjectsNewestFirst[i])
		}
	}

	longOutput, err := run(t, "", append(append([]string{}, args...), "list", "--long", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range listOutputLines(longOutput) {
		fields := strings.Split(line, "\t")
		if len(fields) != 4 || fields[0] != fiveProjectsNewestFirst[i] {
			t.Fatalf("long row %d = %q, want 4 fields starting with %q", i, line, fiveProjectsNewestFirst[i])
		}
	}
}

func TestListAliasesUseNewestFirstDefault(t *testing.T) {
	args, _ := newListFixture(t, fiveProjectNotes())
	explicit, err := run(t, "", append(append([]string{}, args...), "list", "--sort", "modified", "--reverse", "--json")...)
	if err != nil {
		t.Fatal(err)
	}
	for _, alias := range []string{"ls", "l", "li", "lis"} {
		t.Run(alias, func(t *testing.T) {
			output, err := run(t, "", append(append([]string{}, args...), alias, "--json")...)
			if err != nil {
				t.Fatal(err)
			}
			if output != explicit {
				t.Fatalf("%s --json = %q, want explicit modified reverse %q", alias, output, explicit)
			}
			relative, err := run(t, "", append(append([]string{}, args...), alias, "--relative", "--limit", "2")...)
			if err != nil {
				t.Fatal(err)
			}
			requireListOrder(t, alias, relative, fiveProjectsNewestFirst[:2])
		})
	}
}

func TestListExplicitSortAndReverseFlagSemantics(t *testing.T) {
	args, _ := newListFixture(t, fiveProjectNotes())
	categoryOrder := []string{
		"build/setup.md",
		"design/api-review.md",
		"planning/research.md",
		"work/desktop-release.md",
		"work/migration.md",
	}
	for _, tc := range []struct {
		name  string
		flags []string
		want  []string
	}{
		{"sort modified oldest first", []string{"--sort", "modified"}, fiveProjectsOldestFirst},
		{"sort modified equals form", []string{"--sort=modified"}, fiveProjectsOldestFirst},
		{"sort modified reverse", []string{"--sort", "modified", "--reverse"}, fiveProjectsNewestFirst},
		{"sort modified reverse equals", []string{"--sort=modified", "--reverse=true"}, fiveProjectsNewestFirst},
		{"sort modified reverse false", []string{"--sort", "modified", "--reverse=false"}, fiveProjectsOldestFirst},
		{"reverse alone keeps reverse path order", []string{"--reverse"}, reversedList(fiveProjectsPathOrder)},
		{"reverse false alone keeps path order", []string{"--reverse=false"}, fiveProjectsPathOrder},
		{"sort path previous default", []string{"--sort", "path"}, fiveProjectsPathOrder},
		{"sort path reverse", []string{"--sort", "path", "--reverse"}, reversedList(fiveProjectsPathOrder)},
		{"sort path reverse false", []string{"--sort", "path", "--reverse=false"}, fiveProjectsPathOrder},
		{"sort title", []string{"--sort", "title"}, fiveProjectsTitleOrder},
		{"sort title reverse", []string{"--sort", "title", "--reverse"}, reversedList(fiveProjectsTitleOrder)},
		{"sort title ignore case", []string{"--sort", "title-ignore-case"}, fiveProjectsTitleOrder},
		{"sort title ignore case reverse", []string{"--sort", "title-ignore-case", "--reverse"}, reversedList(fiveProjectsTitleOrder)},
		{"sort category", []string{"--sort", "category"}, categoryOrder},
		{"sort category reverse", []string{"--sort", "category", "--reverse"}, reversedList(categoryOrder)},
		{"reverse alone with limit", []string{"--reverse", "--limit", "2"}, reversedList(fiveProjectsPathOrder)[:2]},
		{"reverse false with limit", []string{"--reverse=false", "--limit", "2"}, fiveProjectsPathOrder[:2]},
		{"sort modified oldest with limit", []string{"--sort", "modified", "--limit", "2"}, fiveProjectsOldestFirst[:2]},
		{"sort path with limit", []string{"--sort", "path", "--limit", "2"}, fiveProjectsPathOrder[:2]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flags := append([]string{"list", "--relative"}, tc.flags...)
			output, err := run(t, "", append(append([]string{}, args...), flags...)...)
			if err != nil {
				t.Fatalf("list %v: %v", tc.flags, err)
			}
			requireListOrder(t, strings.Join(tc.flags, " "), output, tc.want)
		})
	}
}

func TestListDefaultTiesAndDuplicateTitles(t *testing.T) {
	args, _ := newListFixture(t, []listFixtureNote{
		{id: "b.md", title: "Same", modified: listFixtureDay(20)},
		{id: "a.md", title: "Same", modified: listFixtureDay(20)},
		{id: "c.md", title: "same", modified: listFixtureDay(21)},
		{id: "z.md", title: "Zeta", modified: listFixtureDay(22)},
	})
	for _, tc := range []struct {
		name  string
		flags []string
		want  []string
	}{
		{"bare newest first", nil, []string{"z.md", "c.md", "b.md", "a.md"}},
		{"explicit modified reverse", []string{"--sort", "modified", "--reverse"}, []string{"z.md", "c.md", "b.md", "a.md"}},
		{"modified oldest first breaks ties by ID", []string{"--sort", "modified"}, []string{"a.md", "b.md", "c.md", "z.md"}},
		{"bare limit two newest first", []string{"--limit", "2"}, []string{"z.md", "c.md"}},
		{"modified reverse limit", []string{"--sort", "modified", "--reverse", "--limit", "2"}, []string{"z.md", "c.md"}},
		{"title case sensitive", []string{"--sort", "title"}, []string{"a.md", "b.md", "z.md", "c.md"}},
		{"title case sensitive reverse", []string{"--sort", "title", "--reverse"}, []string{"c.md", "z.md", "b.md", "a.md"}},
		{"title ignore case", []string{"--sort", "title-ignore-case"}, []string{"a.md", "b.md", "c.md", "z.md"}},
		{"title ignore case reverse", []string{"--sort", "title-ignore-case", "--reverse"}, []string{"z.md", "c.md", "b.md", "a.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			flags := append([]string{"list", "--relative"}, tc.flags...)
			output, err := run(t, "", append(append([]string{}, args...), flags...)...)
			if err != nil {
				t.Fatal(err)
			}
			requireListOrder(t, tc.name, output, tc.want)
		})
	}
}

func TestListDefaultSortWithTagAndCategoryFilters(t *testing.T) {
	filterArgs, _ := newListFixture(t, []listFixtureNote{
		{id: "projects/exact.md", title: "Exact Project", tags: []string{"projects"}, modified: listFixtureDay(21)},
		{id: "projects/nested.md", title: "Nested Project", tags: []string{"projects/alpha"}, modified: listFixtureDay(23)},
		{id: "loose/untagged.md", title: "Untagged Note", modified: listFixtureDay(22)},
	})
	for _, tc := range []struct {
		name  string
		flags []string
		want  []string
	}{
		{"untagged", []string{"--untagged"}, []string{"loose/untagged.md"}},
		{"exact tag excludes descendants", []string{"--tag", "projects"}, []string{"projects/exact.md"}},
		{"nested tag", []string{"--tag", "projects/alpha"}, []string{"projects/nested.md"}},
		{"tag prefix includes descendants newest first", []string{"--tag-prefix", "projects"}, []string{"projects/nested.md", "projects/exact.md"}},
		{"category descendant newest first", []string{"--category", "projects"}, []string{"projects/nested.md", "projects/exact.md"}},
		{"untagged with limit", []string{"--untagged", "--limit", "1"}, []string{"loose/untagged.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bareFlags := append([]string{"list", "--relative"}, tc.flags...)
			bare, err := run(t, "", append(append([]string{}, filterArgs...), bareFlags...)...)
			if err != nil {
				t.Fatal(err)
			}
			requireListOrder(t, tc.name, bare, tc.want)
			explicitFlags := append([]string{"list", "--relative", "--sort", "modified", "--reverse"}, tc.flags...)
			explicit, err := run(t, "", append(append([]string{}, filterArgs...), explicitFlags...)...)
			if err != nil {
				t.Fatal(err)
			}
			if bare != explicit {
				t.Fatalf("%s default %q != explicit %q", tc.name, bare, explicit)
			}
		})
	}

	categoryArgs, _ := newListFixture(t, []listFixtureNote{
		{id: "a/two.md", title: "A Two", modified: listFixtureDay(20)},
		{id: "a-b/one.md", title: "AB One", modified: listFixtureDay(23)},
		{id: "a/nested/three.md", title: "A Nested Three", modified: listFixtureDay(21)},
	})
	defaultOut, err := run(t, "", append(append([]string{}, categoryArgs...), "list", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	requireListOrder(t, "category fixture newest first", defaultOut, []string{"a-b/one.md", "a/nested/three.md", "a/two.md"})
	categoryAsc, err := run(t, "", append(append([]string{}, categoryArgs...), "list", "--relative", "--sort", "category")...)
	if err != nil {
		t.Fatal(err)
	}
	requireListOrder(t, "category ascending", categoryAsc, []string{"a/two.md", "a-b/one.md", "a/nested/three.md"})
	categoryDesc, err := run(t, "", append(append([]string{}, categoryArgs...), "list", "--relative", "--sort", "category", "--reverse")...)
	if err != nil {
		t.Fatal(err)
	}
	requireListOrder(t, "category reverse", categoryDesc, []string{"a/nested/three.md", "a-b/one.md", "a/two.md"})
}

func TestListRejectsInvalidSortFlagsWithoutOutput(t *testing.T) {
	args, _ := newListFixture(t, fiveProjectNotes())
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"list empty sort value", []string{"list", "--sort", ""}},
		{"list empty sort equals", []string{"list", "--sort="}},
		{"list unknown sort", []string{"list", "--sort", "newest"}},
		{"list invalid reverse bool", []string{"list", "--reverse=maybe"}},
		{"list negative limit", []string{"list", "--limit", "-1"}},
		{"list missing sort value", []string{"list", "--sort"}},
		{"list find-only matches flag", []string{"list", "--matches"}},
		{"find empty sort equals", []string{"find", "rollback", "--sort="}},
		{"find unknown sort", []string{"find", "rollback", "--sort", "newest"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := run(t, "", append(append([]string{}, args...), tc.args...)...)
			if ExitCode(err) != 2 || out != "" {
				t.Fatalf("args %v: exit %d, stdout %q, error %v; want exit 2 with no stdout", tc.args, ExitCode(err), out, err)
			}
		})
	}
}

func TestFindKeepsPathOrderAndMatchesBehavior(t *testing.T) {
	args, _ := newListFixture(t, fiveProjectNotes())
	runFind := func(extra ...string) string {
		t.Helper()
		command := append(append([]string{}, args...), "find")
		command = append(command, extra...)
		out, err := run(t, "", command...)
		if err != nil {
			t.Fatalf("find %v: %v", extra, err)
		}
		return out
	}
	for _, tc := range []struct {
		name string
		args []string
		want []string
	}{
		{"default path order", []string{"options", "--relative"}, []string{"build/setup.md", "planning/research.md"}},
		{"title matches stay path ordered", []string{"plan", "--relative"}, []string{"planning/research.md", "work/migration.md"}},
		{"limit after path sort", []string{"options", "--relative", "--limit", "1"}, []string{"build/setup.md"}},
		{"reverse alone reverses path", []string{"options", "--relative", "--reverse"}, []string{"planning/research.md", "build/setup.md"}},
		{"reverse false keeps path", []string{"options", "--relative", "--reverse=false"}, []string{"build/setup.md", "planning/research.md"}},
		{"modified oldest first", []string{"options", "--relative", "--sort", "modified"}, []string{"planning/research.md", "build/setup.md"}},
		{"modified reverse newest first", []string{"options", "--relative", "--sort", "modified", "--reverse"}, []string{"build/setup.md", "planning/research.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireListOrder(t, tc.name, runFind(tc.args...), tc.want)
		})
	}

	wantMatches := "work/migration.md:1:# Database migration and rollback plan\nwork/migration.md:5:Test the rollback procedure before the next release.\n"
	for _, extra := range [][]string{
		{"rollback", "--relative", "--matches"},
		{"rollback", "--relative", "--matches", "--limit", "1"},
		{"rollback", "--relative", "--matches", "--sort", "modified", "--reverse"},
		{"rollback", "--relative", "--matches", "--reverse", "--reverse=false"},
	} {
		if got := runFind(extra...); got != wantMatches {
			t.Fatalf("find %v --matches = %q, want %q", extra, got, wantMatches)
		}
	}
	// The anchored regex matches the parsed title but not the "# ..." heading
	// source line, so --matches selects the note and prints no lines.
	if got := runFind("^Research notes for the next planning session$", "--regex", "--relative"); got != "planning/research.md\n" {
		t.Fatalf("title-only regex find = %q", got)
	}
	if got := runFind("^Research notes for the next planning session$", "--regex", "--relative", "--matches"); got != "" {
		t.Fatalf("title-only --matches printed lines: %q", got)
	}
}

func TestListDefaultSurvivesPartialScanAndShortOutput(t *testing.T) {
	args, repo := newListFixture(t, []listFixtureNote{
		{id: "older.md", title: "Older", body: "Healthy.\n", modified: listFixtureDay(20)},
		{id: "newer.md", title: "Newer", body: "Healthy.\n", modified: listFixtureDay(21)},
	})
	badPath := filepath.Join(repo, "bad.md")
	if err := os.WriteFile(badPath, []byte{0xff}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(badPath, listFixtureDay(28), listFixtureDay(28)); err != nil {
		t.Fatal(err)
	}

	bareOut, bareErrOut, err := runListWithStderr(t, append(append([]string{}, args...), "list", "--relative")...)
	if err != nil {
		t.Fatalf("bare list with partial scan: %v", err)
	}
	requireListOrder(t, "partial scan bare list", bareOut, []string{"newer.md", "older.md"})
	if !strings.Contains(bareErrOut, "warning:") || !strings.Contains(bareErrOut, "bad.md") {
		t.Fatalf("partial scan warnings = %q", bareErrOut)
	}
	explicitOut, explicitErrOut, err := runListWithStderr(t, append(append([]string{}, args...), "list", "--sort", "modified", "--reverse", "--relative")...)
	if err != nil {
		t.Fatalf("explicit list with partial scan: %v", err)
	}
	if bareOut != explicitOut || bareErrOut != explicitErrOut {
		t.Fatalf("partial scan bare = (%q, %q), explicit = (%q, %q)", bareOut, bareErrOut, explicitOut, explicitErrOut)
	}

	var errOut bytes.Buffer
	app := New(strings.NewReader(""), &shortListWriter{remaining: 3}, &errOut)
	err = app.Execute(context.Background(), append(append([]string{}, args...), "list", "--relative"))
	if err == nil || !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("short list output error = %v, want io.ErrClosedPipe", err)
	}
}

type shortListWriter struct{ remaining int }

func (w *shortListWriter) Write(p []byte) (int, error) {
	if w.remaining <= 0 {
		return 0, io.ErrClosedPipe
	}
	n := min(len(p), w.remaining)
	w.remaining -= n
	return n, io.ErrClosedPipe
}

func TestListAndFindSortHelp(t *testing.T) {
	listHelp, err := run(t, "", "list", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"List Markdown notes, newest first by default.",
		"--sort modified --reverse",
		"--reverse alone reverses path order",
		"--reverse=false alone sorts by path",
		"--sort path",
		"--sort string",
		"path (previous order), modified (oldest first), title, title-ignore-case, or category",
		"--category string",
		"--json",
		"--limit int",
		"--long",
		"--print0",
		"--relative",
		"--reverse",
		"--tag stringArray",
		"--tag-prefix string",
		"--untagged",
	} {
		if !strings.Contains(listHelp, want) {
			t.Fatalf("list help missing %q:\n%s", want, listHelp)
		}
	}
	for _, unwanted := range []string{`(default "path")`, `(default`, "--matches", "--regex", "--case-sensitive", "--note"} {
		if strings.Contains(listHelp, unwanted) {
			t.Fatalf("list help unexpectedly contains %q:\n%s", unwanted, listHelp)
		}
	}

	findHelp, err := run(t, "", "find", "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`(default "path")`,
		"--matches",
		"--case-sensitive",
		"--regex",
		"--note string",
		"--sort string",
		"--reverse",
	} {
		if !strings.Contains(findHelp, want) {
			t.Fatalf("find help missing %q:\n%s", want, findHelp)
		}
	}
	if strings.Contains(findHelp, "newest first by default") || strings.Contains(findHelp, "previous order") {
		t.Fatalf("find help describes list default:\n%s", findHelp)
	}

	completion, err := run(t, "", "__complete", "list", "--sort", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, sortName := range []string{"path", "modified", "title", "title-ignore-case", "category"} {
		if !strings.Contains(completion, sortName) {
			t.Fatalf("list --sort completion missing %q: %q", sortName, completion)
		}
	}
}

func TestLibraryCallersKeepPathAndZeroValueSort(t *testing.T) {
	_, repo := newListFixture(t, fiveProjectNotes())
	store := notebook.New(repo, filepath.Join(t.TempDir(), "state"))
	ctx := context.Background()

	listed, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	listedIDs := make([]string, 0, len(listed))
	for _, note := range listed {
		listedIDs = append(listedIDs, note.ID)
	}
	if !slices.Equal(listedIDs, fiveProjectsPathOrder) {
		t.Fatalf("Store.List IDs = %q, want path order %q", listedIDs, fiveProjectsPathOrder)
	}

	queried, err := store.Query(ctx, notebook.Query{})
	if err != nil {
		t.Fatal(err)
	}
	queriedIDs := make([]string, 0, len(queried))
	for _, note := range queried {
		queriedIDs = append(queriedIDs, note.ID)
	}
	if !slices.Equal(queriedIDs, fiveProjectsPathOrder) {
		t.Fatalf("Store.Query zero-value IDs = %q, want path order %q", queriedIDs, fiveProjectsPathOrder)
	}

	shuffled := []notebook.Note{
		{ID: "work/desktop-release.md", ModifiedAt: listFixtureDay(28)},
		{ID: "design/api-review.md", ModifiedAt: listFixtureDay(19)},
		{ID: "work/migration.md", ModifiedAt: listFixtureDay(27)},
		{ID: "build/setup.md", ModifiedAt: listFixtureDay(26)},
		{ID: "planning/research.md", ModifiedAt: listFixtureDay(23)},
	}
	zeroSort, err := notebook.FilterNotes(ctx, shuffled, notebook.Query{})
	if err != nil {
		t.Fatal(err)
	}
	zeroIDs := make([]string, 0, len(zeroSort))
	for _, note := range zeroSort {
		zeroIDs = append(zeroIDs, note.ID)
	}
	if !slices.Equal(zeroIDs, fiveProjectsPathOrder) {
		t.Fatalf("FilterNotes zero-value IDs = %q, want path order %q", zeroIDs, fiveProjectsPathOrder)
	}
	mostRecent, err := notebook.FilterNotes(ctx, shuffled, notebook.Query{Sort: "modified", Reverse: true})
	if err != nil {
		t.Fatal(err)
	}
	recentIDs := make([]string, 0, len(mostRecent))
	for _, note := range mostRecent {
		recentIDs = append(recentIDs, note.ID)
	}
	if !slices.Equal(recentIDs, fiveProjectsNewestFirst) {
		t.Fatalf("FilterNotes modified reverse IDs = %q, want %q", recentIDs, fiveProjectsNewestFirst)
	}
	withMissingTime := append(slices.Clone(shuffled), notebook.Note{ID: "missing.md"})
	oldestWithMissing, err := notebook.FilterNotes(ctx, withMissingTime, notebook.Query{Sort: "modified"})
	if err != nil {
		t.Fatal(err)
	}
	oldestIDs := make([]string, 0, len(oldestWithMissing))
	for _, note := range oldestWithMissing {
		oldestIDs = append(oldestIDs, note.ID)
	}
	wantOldestWithMissing := append([]string{"missing.md"}, fiveProjectsOldestFirst...)
	if !slices.Equal(oldestIDs, wantOldestWithMissing) {
		t.Fatalf("FilterNotes modified IDs with missing time = %q, want %q", oldestIDs, wantOldestWithMissing)
	}
	newestWithMissing, err := notebook.FilterNotes(ctx, withMissingTime, notebook.Query{Sort: "modified", Reverse: true})
	if err != nil {
		t.Fatal(err)
	}
	newestIDs := make([]string, 0, len(newestWithMissing))
	for _, note := range newestWithMissing {
		newestIDs = append(newestIDs, note.ID)
	}
	wantNewestWithMissing := append(slices.Clone(fiveProjectsNewestFirst), "missing.md")
	if !slices.Equal(newestIDs, wantNewestWithMissing) {
		t.Fatalf("FilterNotes modified reverse IDs with missing time = %q, want %q", newestIDs, wantNewestWithMissing)
	}
}
