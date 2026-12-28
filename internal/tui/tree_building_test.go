//go:build !plan9

package tui

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

func treeTestModel(t *testing.T, files map[string]string) *Model {
	t.Helper()
	m := modelFixture(t, "vim")
	m.Config.Color = "never"
	m.Width, m.Height = 120, 80
	if err := os.Remove(filepath.Join(m.Store.Repo, "question.md")); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		path := filepath.Join(m.Store.Repo, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	return m
}

func treeNote(title, tags, body string) string {
	content := "# " + title + "\n\n"
	if tags != "" {
		content += "Tags: " + tags + "\n\n"
	}
	content += body
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	return content
}

func pressTreeKey(m *Model, name string) {
	k := pressForKeyName(name)
	press(m, k.Code, k.Text, k.Mod)
}

func pressTreeKeys(m *Model, names ...string) {
	for _, name := range names {
		pressTreeKey(m, name)
	}
}

func focusTreeWithTab(t *testing.T, m *Model) {
	t.Helper()
	for i := 0; i < 3 && m.Focus != "tree"; i++ {
		press(m, tea.KeyTab, "", 0)
	}
	if m.Focus != "tree" {
		t.Fatalf("focus = %q, want tree", m.Focus)
	}
}

func selectTreeRow(t *testing.T, m *Model, match func(treeRow) bool) {
	t.Helper()
	pressTreeKeys(m, "g", "g")
	for i := 0; i <= len(m.Rows); i++ {
		if m.Selected >= 0 && m.Selected < len(m.Rows) && match(m.Rows[m.Selected]) {
			return
		}
		if m.Selected >= len(m.Rows)-1 {
			break
		}
		pressTreeKey(m, "j")
	}
	t.Fatalf("tree row not found; selected=%d rows=%+v", m.Selected, m.Rows)
}

func selectTreeRoot(t *testing.T, m *Model, key string) {
	t.Helper()
	selectTreeRow(t, m, func(row treeRow) bool { return row.Root && row.Key == key })
}

func selectedTreeRow(t *testing.T, m *Model) treeRow {
	t.Helper()
	if m.Selected < 0 || m.Selected >= len(m.Rows) {
		t.Fatalf("selected tree index %d out of range for %d rows", m.Selected, len(m.Rows))
	}
	return m.Rows[m.Selected]
}

func treeChildrenByKey(rows []treeRow) map[string][]string {
	children := make(map[string][]string)
	key := ""
	for _, row := range rows {
		if row.Root {
			key = row.Key
			children[key] = []string{}
			continue
		}
		children[key] = append(children[key], row.ID)
	}
	return children
}

func assertTreeChildren(t *testing.T, rows []treeRow, want map[string][]string) {
	t.Helper()
	if got := treeChildrenByKey(rows); !reflect.DeepEqual(got, want) {
		t.Fatalf("tree children = %#v, want %#v", got, want)
	}
}

func assertTreeLabels(t *testing.T, rows []treeRow, want map[string]string) {
	t.Helper()
	labels := make(map[string]string)
	for _, row := range rows {
		if row.Root {
			labels[row.Key] = row.Label
		}
	}
	for key, wantLabel := range want {
		if labels[key] != wantLabel {
			t.Fatalf("%q label = %q, want %q", key, labels[key], wantLabel)
		}
	}
}

// assertExpandedSectionCounts verifies that every expanded root lists exactly
// as many children as its displayed count reports. With a query, the first
// number in "(matches/total)" is the one that must match.
func assertExpandedSectionCounts(t *testing.T, rows []treeRow) {
	t.Helper()
	shown, counts, expanded := make(map[string]int), make(map[string]int), make(map[string]bool)
	key := ""
	for _, row := range rows {
		if !row.Root {
			shown[key]++
			continue
		}
		key = row.Key
		expanded[key] = strings.Contains(row.Label, "▾ ")
		open := strings.LastIndex(row.Label, " (")
		if open < 0 || !strings.HasSuffix(row.Label, ")") {
			t.Fatalf("root %q has no count: %q", key, row.Label)
		}
		count, _, _ := strings.Cut(strings.TrimSuffix(row.Label[open+2:], ")"), "/")
		n, err := strconv.Atoi(count)
		if err != nil {
			t.Fatalf("root %q has invalid count %q: %v", key, row.Label, err)
		}
		counts[key] = n
	}
	for key, open := range expanded {
		if open && shown[key] != counts[key] {
			t.Fatalf("expanded %q shows %d children but label counts %d: %+v", key, shown[key], counts[key], rows)
		}
	}
}

func treeRootRow(t *testing.T, rows []treeRow, key string) treeRow {
	t.Helper()
	for _, row := range rows {
		if row.Root && row.Key == key {
			return row
		}
	}
	t.Fatalf("missing tree root %q in %+v", key, rows)
	return treeRow{}
}

func renderedTree(m *Model) string {
	content := m.View().Content
	frame := m.pointerFrame.tree
	lines := strings.Split(content, "\n")
	rows := make([]string, 0, frame.Dy())
	for y := frame.Min.Y; y < frame.Max.Y && y < len(lines); y++ {
		runes := []rune(lines[y])
		start, end := min(max(frame.Min.X, 0), len(runes)), min(max(frame.Max.X, 0), len(runes))
		rows = append(rows, strings.Join(strings.Fields(string(runes[start:end])), " "))
	}
	return strings.Join(rows, "\n")
}

func assertRenderedTree(t *testing.T, m *Model, want ...string) {
	t.Helper()
	if got := renderedTree(m); got != strings.Join(want, "\n") {
		t.Fatalf("rendered tree = %q, want %q", got, strings.Join(want, "\n"))
	}
}

func TestExpandedUnrelatedTagsKeepChildrenWithSelectedTag(t *testing.T) {
	m := treeTestModel(t, map[string]string{
		"a.md":  treeNote("Alpha only", "#alpha", "alpha body"),
		"b1.md": treeNote("Bravo One", "#bravo", "bravo body one"),
		"b2.md": treeNote("Bravo Two", "#bravo", "bravo body two"),
	})
	focusTreeWithTab(t, m)
	selectTreeRoot(t, m, allGroupKey)
	pressTreeKeys(m, "z", "c")
	selectTreeRoot(t, m, "alpha")
	pressTreeKey(m, "enter")
	selectTreeRoot(t, m, "bravo")
	pressTreeKey(m, "enter")
	if !m.Expanded["alpha"] || !m.Expanded["bravo"] || m.SelectedTagKey != "bravo" {
		t.Fatalf("expanded=%v selected=%q", m.Expanded, m.SelectedTagKey)
	}
	wantOpen := []string{
		"▸ All notes (3)", "▸ Untagged (0)", "▾ #alpha (1)", "Alpha only",
		"› ▾ #bravo (2)", "Bravo One", "Bravo Two",
	}
	assertRenderedTree(t, m, wantOpen...)
	assertExpandedSectionCounts(t, m.Rows)

	// Enter collapses bravo and clears the selected tag; alpha keeps its note.
	pressTreeKey(m, "enter")
	if m.Expanded["bravo"] || m.SelectedTagKey != allGroupKey {
		t.Fatalf("enter collapse: expanded=%v selected=%q", m.Expanded, m.SelectedTagKey)
	}
	wantCollapsed := []string{
		"▸ All notes (3)", "▸ Untagged (0)", "▾ #alpha (1)", "Alpha only", "› ▸ #bravo (2)",
	}
	assertRenderedTree(t, m, wantCollapsed...)
	// Reopen bravo, then h collapses it without clearing the selected tag.
	pressTreeKey(m, "enter")
	pressTreeKey(m, "h")
	if m.Expanded["bravo"] || m.SelectedTagKey != "bravo" {
		t.Fatalf("h collapse: expanded=%v selected=%q", m.Expanded, m.SelectedTagKey)
	}
	assertRenderedTree(t, m, wantCollapsed...)

	// Switching back to alpha closes it while bravo's branch remains complete.
	pressTreeKey(m, "enter")
	selectTreeRoot(t, m, "alpha")
	pressTreeKey(m, "enter")
	assertRenderedTree(t, m,
		"▸ All notes (3)", "▸ Untagged (0)", "› ▸ #alpha (1)", "▾ #bravo (2)", "Bravo One", "Bravo Two",
	)
	pressTreeKey(m, "enter")
	assertRenderedTree(t, m,
		"▸ All notes (3)", "▸ Untagged (0)", "› ▾ #alpha (1)", "Alpha only", "▾ #bravo (2)", "Bravo One", "Bravo Two",
	)
	assertExpandedSectionCounts(t, m.Rows)
}

func TestTreeSearchKeepsPerGroupOrderingCountsAndActiveNote(t *testing.T) {
	m := treeTestModel(t, map[string]string{
		"a-title.md": treeNote("Needle alpha", "#alpha", "calm body"),
		"a-body.md":  treeNote("Alpha body", "#alpha", "needle here"),
		"a-none.md":  treeNote("Alpha other", "#alpha", "plain body"),
		"b-title.md": treeNote("Needle bravo", "#bravo", "calm body"),
		"b-body.md":  treeNote("Bravo body", "#bravo", "needle here"),
		"both.md":    treeNote("Needle both", "#alpha #bravo", "calm body"),
		"u.md":       treeNote("Needle loose", "", "calm body"),
	})
	focusTreeWithTab(t, m)
	selectTreeRow(t, m, func(row treeRow) bool { return !row.Root && row.ID == "a-none.md" && row.Key == allGroupKey })
	pressTreeKey(m, "enter")
	activeBody := m.Editor.Value()
	focusTreeWithTab(t, m)
	// Select bravo, then reopen every branch while bravo stays selected.
	pressTreeKeys(m, "z", "M")
	selectTreeRoot(t, m, "bravo")
	pressTreeKey(m, "enter")
	pressTreeKeys(m, "z", "R")
	wantAll := map[string][]string{
		allGroupKey:      {"a-body.md", "a-none.md", "a-title.md", "b-body.md", "b-title.md", "both.md", "u.md"},
		untaggedGroupKey: {"u.md"},
		"alpha":          {"a-body.md", "a-none.md", "a-title.md", "both.md"},
		"bravo":          {"b-body.md", "b-title.md", "both.md"},
	}
	assertTreeChildren(t, m.Rows, wantAll)
	assertExpandedSectionCounts(t, m.Rows)

	// Type the query through search input and let the debounce rebuild rows.
	press(m, tea.KeyTab, "", 0)
	for _, r := range "needle" {
		press(m, r, string(r), 0)
	}
	m.Update(searchDueMsg{Generation: m.SearchGeneration})
	wantSearch := map[string][]string{
		allGroupKey:      {"a-title.md", "b-title.md", "both.md", "u.md", "a-body.md", "b-body.md"},
		untaggedGroupKey: {"u.md"},
		"alpha":          {"a-title.md", "both.md", "a-body.md"},
		"bravo":          {"b-title.md", "both.md", "b-body.md"},
	}
	assertTreeChildren(t, m.Rows, wantSearch)
	assertTreeLabels(t, m.Rows, map[string]string{
		allGroupKey: "▾ All notes (6/7)", untaggedGroupKey: "▾ Untagged (1/1)",
		"alpha": "▾ #alpha (3/4)", "bravo": "▾ #bravo (3/3)",
	})
	assertExpandedSectionCounts(t, m.Rows)
	if row := selectedTreeRow(t, m); row.Root || row.ID != "a-title.md" || row.Key != allGroupKey {
		t.Fatalf("first search selection = %+v", row)
	}
	if m.Active == nil || m.Active.ID != "a-none.md" || m.Editor.Value() != activeBody {
		t.Fatal("typing a query changed the active note")
	}
	if status := m.footerStatus(); !strings.Contains(status, "match: Needle alpha") {
		t.Fatalf("selected result snippet missing: %q", status)
	}
	rendered := renderedTree(m)
	alphaAt := strings.Index(rendered, "▾ #alpha (3/4)")
	bravoAt := strings.Index(rendered, "▾ #bravo (3/3)")
	if alphaAt < 0 || bravoAt <= alphaAt {
		t.Fatalf("alpha/bravo search sections missing:\n%s", rendered)
	}
	alphaSection := rendered[alphaAt:bravoAt]
	if a, b, c := strings.Index(alphaSection, "Needle alpha"), strings.Index(alphaSection, "Needle both"), strings.Index(alphaSection, "Alpha body"); a < 0 || a >= b || b >= c {
		t.Fatalf("alpha search results not ranked in render: %q", alphaSection)
	}

	// Opening the selected result keeps the query, counts, and per-group order.
	pressTreeKey(m, "enter")
	if m.Active == nil || m.Active.ID != "a-title.md" || m.Query.Value() != "needle" || m.SelectedTagKey != "bravo" {
		t.Fatalf("open result changed state: active=%+v query=%q selected=%q", m.Active, m.Query.Value(), m.SelectedTagKey)
	}
	assertTreeChildren(t, m.Rows, wantSearch)

	// Clearing the query restores full counts and keeps the selected group.
	press(m, tea.KeyTab, "", tea.ModShift)
	for range "needle" {
		press(m, tea.KeyBackspace, "", 0)
	}
	m.Update(searchDueMsg{Generation: m.SearchGeneration})
	if m.Query.Value() != "" || m.Active == nil || m.Active.ID != "a-title.md" {
		t.Fatalf("clearing query state: query=%q active=%+v", m.Query.Value(), m.Active)
	}
	assertTreeChildren(t, m.Rows, wantAll)
	assertTreeLabels(t, m.Rows, map[string]string{
		allGroupKey: "▾ All notes (7)", untaggedGroupKey: "▾ Untagged (1)",
		"alpha": "▾ #alpha (4)", "bravo": "▾ #bravo (3)",
	})
	if row := selectedTreeRow(t, m); row.Root || row.ID != "a-title.md" || row.Key != allGroupKey {
		t.Fatalf("selection after clearing = %+v", row)
	}
	assertExpandedSectionCounts(t, m.Rows)
}

func TestTreeSelectionKeepsGroupAndActiveNoteForRepeatedTitles(t *testing.T) {
	m := treeTestModel(t, map[string]string{
		"a.md":    treeNote("Repeat", "#alpha", "alpha body"),
		"b.md":    treeNote("Repeat", "#bravo", "bravo body"),
		"both.md": treeNote("Repeat", "#alpha #bravo", "shared body"),
		"u.md":    treeNote("Repeat", "", "loose body"),
	})
	focusTreeWithTab(t, m)
	pressTreeKeys(m, "z", "M")
	selectTreeRoot(t, m, "alpha")
	pressTreeKey(m, "enter")
	pressTreeKeys(m, "z", "R")
	assertTreeChildren(t, m.Rows, map[string][]string{
		allGroupKey:      {"a.md", "b.md", "both.md", "u.md"},
		untaggedGroupKey: {"u.md"},
		"alpha":          {"a.md", "both.md"},
		"bravo":          {"b.md", "both.md"},
	})
	selectTreeRow(t, m, func(row treeRow) bool { return !row.Root && row.ID == "both.md" && row.Key == allGroupKey })
	pressTreeKey(m, "enter")
	if m.Active == nil || m.Active.ID != "both.md" || m.Focus != "editor" {
		t.Fatalf("opening both.md = %+v focus=%q", m.Active, m.Focus)
	}
	focusTreeWithTab(t, m)
	for _, key := range []string{allGroupKey, "alpha", "bravo"} {
		selectTreeRow(t, m, func(row treeRow) bool { return !row.Root && row.ID == "both.md" && row.Key == key })
		if err := m.refresh(); err != nil {
			t.Fatal(err)
		}
		if row := selectedTreeRow(t, m); row.ID != "both.md" || row.Key != key || m.Active == nil || m.Active.ID != "both.md" {
			t.Fatalf("refresh moved selection or active note for %q: row=%+v active=%+v", key, row, m.Active)
		}
	}
	selectTreeRow(t, m, func(row treeRow) bool { return !row.Root && row.ID == "b.md" && row.Key == "bravo" })
	if m.Active == nil || m.Active.ID != "both.md" {
		t.Fatalf("moving tree selection changed the active note: %+v", m.Active)
	}
	pressTreeKey(m, "enter")
	if m.Active == nil || m.Active.ID != "b.md" || !strings.Contains(m.Editor.Value(), "bravo body") {
		t.Fatalf("repeated title opened %+v with %q", m.Active, m.Editor.Value())
	}
	focusTreeWithTab(t, m)
	selectTreeRow(t, m, func(row treeRow) bool { return !row.Root && row.ID == "a.md" && row.Key == "alpha" })
	pressTreeKey(m, "enter")
	if m.Active == nil || m.Active.ID != "a.md" || !strings.Contains(m.Editor.Value(), "alpha body") {
		t.Fatalf("repeated title opened %+v with %q", m.Active, m.Editor.Value())
	}
	assertExpandedSectionCounts(t, m.Rows)
}

func TestNestedAndSyntheticGroupChildrenMatchSearchCounts(t *testing.T) {
	notes := []notebook.Note{
		{ID: "d.md", Title: "Deep", Tags: []string{"work/project/deep"}, Content: []byte("needle deep")},
		{ID: "l.md", Title: "Loose", Content: []byte("needle loose")},
		{ID: "o.md", Title: "Other", Tags: []string{"work/other"}, Content: []byte("plain other")},
		{ID: "ra.md", Title: "Real all", Tags: []string{"all"}, Content: []byte("needle real all")},
		{ID: "ru.md", Title: "Real untagged", Tags: []string{"untagged"}, Content: []byte("needle real untagged")},
	}
	expanded := map[string]bool{
		allGroupKey: true, untaggedGroupKey: true,
		actualTagKey("all"): true, actualTagKey("untagged"): true,
		"work": true, "work/project": true, "work/project/deep": true, "work/other": true,
	}
	rows := buildRowsForSelection(notes, "needle", expanded)
	assertTreeChildren(t, rows, map[string][]string{
		allGroupKey:              {"d.md", "l.md", "ra.md", "ru.md"},
		untaggedGroupKey:         {"l.md"},
		actualTagKey("all"):      {"ra.md"},
		actualTagKey("untagged"): {"ru.md"},
		"work":                   {"d.md"},
		"work/project":           {"d.md"},
		"work/project/deep":      {"d.md"},
		"work/other":             {},
	})
	for key, suffix := range map[string]string{
		allGroupKey:              "All notes (4/5)",
		untaggedGroupKey:         "Untagged (1/1)",
		actualTagKey("all"):      "#all (1/1)",
		actualTagKey("untagged"): "#untagged (1/1)",
		"work":                   "#work (1/2)",
		"work/project":           "#work/project (1/1)",
		"work/project/deep":      "#work/project/deep (1/1)",
		"work/other":             "#work/other (0/1)",
	} {
		if row := treeRootRow(t, rows, key); !strings.HasSuffix(row.Label, suffix) {
			t.Fatalf("%q label = %q, want suffix %q", key, row.Label, suffix)
		}
	}
	assertExpandedSectionCounts(t, rows)
}

func TestPaletteTagSelectionRevealsExpandedTag(t *testing.T) {
	m := treeTestModel(t, map[string]string{
		"a.md":  treeNote("Alpha only", "#alpha", "alpha body"),
		"b1.md": treeNote("Bravo One", "#bravo", "bravo body one"),
		"b2.md": treeNote("Bravo Two", "#bravo", "bravo body two"),
	})
	focusTreeWithTab(t, m)
	selectTreeRoot(t, m, allGroupKey)
	m.openCommandPalette("# bravo")
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.Focus != "tree" || m.SelectedTagKey != "bravo" || !m.Expanded["bravo"] {
		t.Fatalf("palette selection: overlay=%q focus=%q key=%q expanded=%v", m.Overlay, m.Focus, m.SelectedTagKey, m.Expanded)
	}
	if row := selectedTreeRow(t, m); !row.Root || row.Key != "bravo" {
		t.Fatalf("palette selection did not highlight bravo row: %+v", row)
	}
	assertTreeChildren(t, m.Rows, map[string][]string{
		allGroupKey: {"a.md", "b1.md", "b2.md"}, untaggedGroupKey: {}, "alpha": {}, "bravo": {"b1.md", "b2.md"},
	})
	assertExpandedSectionCounts(t, m.Rows)
	if got := renderedTree(m); !strings.Contains(got, "› ▾ #bravo (2)") {
		t.Fatalf("palette selection not visible in rendered tree:\n%s", got)
	}

	// Picking a tag while searching keeps the query and reports zero matches.
	press(m, tea.KeyTab, "", 0)
	for _, r := range "two" {
		press(m, r, string(r), 0)
	}
	m.Update(searchDueMsg{Generation: m.SearchGeneration})
	m.openCommandPalette("# alpha")
	press(m, tea.KeyEnter, "", 0)
	if m.SelectedTagKey != "alpha" || !m.Expanded["alpha"] || m.Query.Value() != "two" || m.Focus != "tree" {
		t.Fatalf("palette search selection: key=%q expanded=%v query=%q focus=%q", m.SelectedTagKey, m.Expanded, m.Query.Value(), m.Focus)
	}
	if row := selectedTreeRow(t, m); !row.Root || row.Key != "alpha" {
		t.Fatalf("palette search selection did not highlight alpha row: %+v", row)
	}
	assertTreeChildren(t, m.Rows, map[string][]string{
		allGroupKey: {"b2.md"}, untaggedGroupKey: {}, "alpha": {}, "bravo": {"b2.md"},
	})
	assertTreeLabels(t, m.Rows, map[string]string{
		allGroupKey: "▾ All notes (1/3)", untaggedGroupKey: "▸ Untagged (0/0)",
		"alpha": "▾ #alpha (0/1)", "bravo": "▾ #bravo (1/2)",
	})
	assertExpandedSectionCounts(t, m.Rows)
}
