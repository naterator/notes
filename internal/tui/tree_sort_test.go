//go:build !plan9

package tui

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/pkg/notebook"
)

// dismissStartupPicker closes the transient startup note picker so a test can
// operate on the tree directly. Models that never opened a picker are unchanged.
func dismissStartupPicker(m *Model) {
	for m.Overlay != "" && m.Overlay != "choose" {
		m.closeOverlay()
	}
	if m.Overlay == "" && m.Focus != "editor" {
		m.Focus = "tree"
	}
}

// plainModelFixture is modelFixture without the startup picker overlay, for
// tests that drive the tree with key presses immediately.
func plainModelFixture(t *testing.T, mode string) *Model {
	t.Helper()
	m := modelFixture(t, mode)
	dismissStartupPicker(m)
	return m
}

func planTreeTime(day int) time.Time {
	return time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC)
}

var planTreeTimes = map[string]time.Time{
	"design/api-review.md":    planTreeTime(19),
	"work/migration.md":       planTreeTime(27),
	"work/desktop-release.md": planTreeTime(28),
	"planning/research.md":    planTreeTime(23),
	"build/setup.md":          planTreeTime(26),
}

const planMigrationBody = "Test the rollback procedure before the next release.\n"

// planTreeNotes returns the plan's five #projects notes in deliberately
// different path order, with the release checklist also tagged #reference.
func planTreeNotes() []notebook.Note {
	return []notebook.Note{
		{ID: "work/desktop-release.md", Title: "Release checklist for the desktop app", Tags: []string{"reference", "projects"}, ModifiedAt: planTreeTimes["work/desktop-release.md"]},
		{ID: "planning/research.md", Title: "Research notes for the next planning session", Tags: []string{"projects"}, ModifiedAt: planTreeTimes["planning/research.md"]},
		{ID: "build/setup.md", Title: "Setup guide for the new build server", Tags: []string{"projects"}, ModifiedAt: planTreeTimes["build/setup.md"]},
		{ID: "design/api-review.md", Title: "API design review and open questions", Tags: []string{"projects"}, ModifiedAt: planTreeTimes["design/api-review.md"]},
		{ID: "work/migration.md", Title: "Database migration and rollback plan", Tags: []string{"projects"}, Content: []byte(planMigrationBody), ModifiedAt: planTreeTimes["work/migration.md"]},
	}
}

func planTreeTitleIDs() []string {
	return []string{
		"design/api-review.md",
		"work/migration.md",
		"work/desktop-release.md",
		"planning/research.md",
		"build/setup.md",
	}
}

func planTreeModifiedIDs() []string {
	return []string{
		"work/desktop-release.md",
		"work/migration.md",
		"build/setup.md",
		"planning/research.md",
		"design/api-review.md",
	}
}

func noteIDs(notes []notebook.Note) []string {
	ids := make([]string, len(notes))
	for i, note := range notes {
		ids[i] = note.ID
	}
	return ids
}

// sortedNoteIDs sorts a copy with noteLess so comparator tests also verify
// that the caller's canonical slice is left untouched.
func sortedNoteIDs(notes []notebook.Note, order string) []string {
	sorted := append([]notebook.Note(nil), notes...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return noteLess(sorted[i], sorted[j], order)
	})
	return noteIDs(sorted)
}

func planTreeFiles() map[string]string {
	return map[string]string{
		"design/api-review.md":    treeNote("API design review and open questions", "#projects", "api body"),
		"work/migration.md":       treeNote("Database migration and rollback plan", "#projects", planMigrationBody),
		"work/desktop-release.md": treeNote("Release checklist for the desktop app", "#projects #reference", "release body"),
		"planning/research.md":    treeNote("Research notes for the next planning session", "#projects", "research body"),
		"build/setup.md":          treeNote("Setup guide for the new build server", "#projects", "setup body"),
	}
}

// treeSortModel creates a disposable notebook with the plan fixture, explicit
// mtimes, and a config file that stores stored when non-empty.
func treeSortModel(t *testing.T, stored string) *Model {
	t.Helper()
	m := treeTestModel(t, planTreeFiles())
	for id, when := range planTreeTimes {
		path := filepath.Join(m.Store.Repo, filepath.FromSlash(id))
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	if stored != "" {
		if err := config.Set(m.Config.Path, "tui.tree_sort", stored); err != nil {
			t.Fatal(err)
		}
	}
	c, err := config.Load(m.Config.Path)
	if err != nil {
		t.Fatal(err)
	}
	c.Repo, c.StateDir = m.Store.Repo, m.Store.StateDir
	c.Git.AutoSync = false
	c.TUI.EditorMode = "vim"
	c.Color = "never"
	restarted, err := NewModel(context.Background(), c, m.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	dismissStartupPicker(restarted)
	restarted.Config.Color = "never"
	restarted.Width, restarted.Height = 120, 80
	restarted.Expanded[allGroupKey] = true
	restarted.Expanded["projects"] = true
	restarted.rebuildRows()
	return restarted
}

func selectTreeIdentity(t *testing.T, m *Model, key, id string) {
	t.Helper()
	index := treeRowIndex(m.Rows, treeRow{Key: key, ID: id})
	if index < 0 {
		t.Fatalf("missing tree row key=%q id=%q in %+v", key, id, m.Rows)
	}
	m.Selected = index
}

func runTreeSortToggle(t *testing.T, m *Model) treeSortSavedMsg {
	t.Helper()
	cmd := m.toggleTreeSort()
	if cmd == nil {
		t.Fatalf("toggleTreeSort returned no command; message=%q selection=%+v", m.Message, m.treeSelection)
	}
	result := cmd()
	msg, ok := result.(treeSortSavedMsg)
	if !ok {
		t.Fatalf("toggle command returned %T, want treeSortSavedMsg", result)
	}
	m.treeSortSaved(msg)
	return msg
}

func TestNoteLessTitleAndModifiedOrders(t *testing.T) {
	notes := planTreeNotes()
	original := noteIDs(notes)
	if got := sortedNoteIDs(notes, "title"); !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("title order = %v, want %v", got, planTreeTitleIDs())
	}
	if got := sortedNoteIDs(notes, "modified"); !reflect.DeepEqual(got, planTreeModifiedIDs()) {
		t.Fatalf("modified order = %v, want %v", got, planTreeModifiedIDs())
	}
	// Unknown or empty order strings retain the default A–Z title order.
	for _, order := range []string{"", "newest", "Title", "az"} {
		if got := sortedNoteIDs(notes, order); !reflect.DeepEqual(got, planTreeTitleIDs()) {
			t.Fatalf("order %q = %v, want title order", order, got)
		}
	}
	if got := noteIDs(notes); !reflect.DeepEqual(got, original) {
		t.Fatalf("sorting mutated the canonical snapshot: %v, want %v", got, original)
	}

	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tied := []notebook.Note{
		{ID: "b.md", Title: "beta", ModifiedAt: base},
		{ID: "a.md", Title: "Alpha", ModifiedAt: base.In(time.FixedZone("offset", 3600))},
		{ID: "z.md", Title: "alpha", ModifiedAt: base},
		{ID: "new.md", Title: "Zulu", ModifiedAt: base.Add(time.Hour)},
		{ID: "old.md", Title: "Aardvark", ModifiedAt: base.Add(-time.Hour)},
		{ID: "missing-b.md", Title: "Beta", ModifiedAt: time.Time{}},
		{ID: "missing-a.md", Title: "alpha", ModifiedAt: time.Time{}},
	}
	wantTitle := []string{"old.md", "a.md", "missing-a.md", "z.md", "b.md", "missing-b.md", "new.md"}
	if got := sortedNoteIDs(tied, "title"); !reflect.DeepEqual(got, wantTitle) {
		t.Fatalf("folded title tie order = %v, want %v", got, wantTitle)
	}
	wantModified := []string{"new.md", "a.md", "z.md", "b.md", "old.md", "missing-a.md", "missing-b.md"}
	if got := sortedNoteIDs(tied, "modified"); !reflect.DeepEqual(got, wantModified) {
		t.Fatalf("modified tie order = %v, want %v", got, wantModified)
	}
	if noteLess(tied[1], tied[2], "title") != true || noteLess(tied[2], tied[1], "title") != false {
		t.Fatal("equal folded titles did not break ties by ascending ID")
	}
	if noteLess(tied[5], tied[0], "modified") || !noteLess(tied[0], tied[5], "modified") {
		t.Fatal("missing timestamp did not sort last")
	}
	if noteLess(tied[5], tied[6], "modified") || !noteLess(tied[6], tied[5], "modified") {
		t.Fatal("two missing timestamps did not order by folded title and ID")
	}
}

func TestBuildSortedTreeRowsGroupsMembershipAndOrder(t *testing.T) {
	notes := planTreeNotes()
	original := append([]notebook.Note(nil), notes...)
	expanded := map[string]bool{allGroupKey: true, untaggedGroupKey: true, "projects": true, "reference": true}
	expandedBefore := map[string]bool{}
	for key, value := range expanded {
		expandedBefore[key] = value
	}

	rows := buildSortedTreeRows(notes, expanded, "title")
	var rootOrder []string
	for _, row := range rows {
		if row.Root {
			rootOrder = append(rootOrder, row.Key)
		}
	}
	wantRoots := []string{allGroupKey, untaggedGroupKey, "projects", "reference"}
	if !reflect.DeepEqual(rootOrder, wantRoots) {
		t.Fatalf("root order = %v, want %v", rootOrder, wantRoots)
	}
	assertTreeLabels(t, rows, map[string]string{
		allGroupKey:      "▾ All notes (5)",
		untaggedGroupKey: "▾ Untagged (0)",
		"projects":       "▾ #projects (5)",
		"reference":      "▾ #reference (1)",
	})
	children := treeChildrenByKey(rows)
	if !reflect.DeepEqual(children[allGroupKey], planTreeTitleIDs()) {
		t.Fatalf("title children (all) = %v, want %v", children[allGroupKey], planTreeTitleIDs())
	}
	if !reflect.DeepEqual(children["projects"], planTreeTitleIDs()) {
		t.Fatalf("title children (#projects) = %v, want %v", children["projects"], planTreeTitleIDs())
	}
	if !reflect.DeepEqual(children["reference"], []string{"work/desktop-release.md"}) {
		t.Fatalf("reference children = %v", children["reference"])
	}
	if len(children[untaggedGroupKey]) != 0 {
		t.Fatalf("untagged children = %v, want none", children[untaggedGroupKey])
	}

	modified := buildSortedTreeRows(notes, expanded, "modified")
	modifiedChildren := treeChildrenByKey(modified)
	if !reflect.DeepEqual(modifiedChildren[allGroupKey], planTreeModifiedIDs()) || !reflect.DeepEqual(modifiedChildren["projects"], planTreeModifiedIDs()) {
		t.Fatalf("modified children = all %v, projects %v; want %v", modifiedChildren[allGroupKey], modifiedChildren["projects"], planTreeModifiedIDs())
	}

	collapsed := buildSortedTreeRows(notes, map[string]bool{allGroupKey: true}, "title")
	assertTreeLabels(t, collapsed, map[string]string{
		allGroupKey:      "▾ All notes (5)",
		untaggedGroupKey: "▸ Untagged (0)",
		"projects":       "▸ #projects (5)",
		"reference":      "▸ #reference (1)",
	})
	collapsedChildren := treeChildrenByKey(collapsed)
	if !reflect.DeepEqual(collapsedChildren[allGroupKey], planTreeTitleIDs()) {
		t.Fatalf("collapsed fixture all children = %v", collapsedChildren[allGroupKey])
	}
	for _, key := range []string{untaggedGroupKey, "projects", "reference"} {
		if len(collapsedChildren[key]) != 0 {
			t.Fatalf("collapsed group %q listed children %v", key, collapsedChildren[key])
		}
	}
	if nilRows := buildSortedTreeRows(notes, nil, "title"); len(nilRows) != 4 {
		t.Fatalf("nil expanded map rows = %+v", nilRows)
	}
	if !reflect.DeepEqual(notes, original) {
		t.Fatal("buildSortedTreeRows mutated the canonical snapshot")
	}
	if !reflect.DeepEqual(expanded, expandedBefore) {
		t.Fatal("buildSortedTreeRows mutated the expanded map")
	}

	extra := []notebook.Note{
		{ID: "deep.md", Title: "Deep", Tags: []string{"work/project/deep"}, ModifiedAt: planTreeTime(1)},
		{ID: "loose.md", Title: "Loose", ModifiedAt: planTreeTime(2)},
		{ID: "real-all.md", Title: "Real all", Tags: []string{"all"}, ModifiedAt: planTreeTime(3)},
		{ID: "real-untagged.md", Title: "Real untagged", Tags: []string{"untagged"}, ModifiedAt: planTreeTime(4)},
		{ID: "shared.md", Title: "Shared", Tags: []string{"work", "work/project", "shared"}, ModifiedAt: planTreeTime(5)},
	}
	allExpanded := map[string]bool{
		allGroupKey: true, untaggedGroupKey: true, actualTagKey("all"): true, actualTagKey("untagged"): true,
		"work": true, "work/project": true, "work/project/deep": true, "shared": true,
	}
	extraRows := buildSortedTreeRows(extra, allExpanded, "title")
	assertTreeChildren(t, extraRows, map[string][]string{
		allGroupKey:              {"deep.md", "loose.md", "real-all.md", "real-untagged.md", "shared.md"},
		untaggedGroupKey:         {"loose.md"},
		actualTagKey("all"):      {"real-all.md"},
		actualTagKey("untagged"): {"real-untagged.md"},
		"work":                   {"deep.md", "shared.md"},
		"work/project":           {"deep.md", "shared.md"},
		"work/project/deep":      {"deep.md"},
		"shared":                 {"shared.md"},
	})
	if row := treeRootRow(t, extraRows, "work/project"); row.Label != "▾     #work/project (2)" {
		t.Fatalf("nested tag label = %q", row.Label)
	}
	if row := treeRootRow(t, extraRows, actualTagKey("all")); row.Label != "▾ #all (1)" || row.Tag != "all" {
		t.Fatalf("literal #all root = %+v", row)
	}
}

func TestApplyTreeRowsKeepsGroupAndNoteSelection(t *testing.T) {
	notes := planTreeNotes()
	expanded := map[string]bool{allGroupKey: true, "projects": true, "reference": true}
	titleRows := buildSortedTreeRows(notes, expanded, "title")
	modifiedRows := buildSortedTreeRows(notes, expanded, "modified")

	m := &Model{Focus: "tree"}
	m.applyTreeRows(titleRows)
	// API is first in title order and last in modified order within both
	// expanded groups, so its index must change on reorder.
	selectTreeIdentity(t, m, "projects", "design/api-review.md")
	oldIndex := m.Selected
	if oldIndex < 0 || oldIndex >= len(titleRows) {
		t.Fatalf("invalid title selection index %d", oldIndex)
	}
	m.applyTreeRows(modifiedRows)
	row := m.Rows[m.Selected]
	if row.Root || row.Key != "projects" || row.ID != "design/api-review.md" {
		t.Fatalf("selection after reorder = %+v, want projects/design/api-review.md", row)
	}
	if m.Selected == oldIndex {
		t.Fatalf("fixture did not move the selected row: index %d", oldIndex)
	}

	// A selected root row stays on the same key when headings move.
	m.Selected = treeRowIndex(m.Rows, treeRow{Key: "reference", Root: true})
	if m.Selected < 0 {
		t.Fatalf("missing reference root in %+v", m.Rows)
	}
	m.applyTreeRows(titleRows)
	if row := m.Rows[m.Selected]; !row.Root || row.Key != "reference" {
		t.Fatalf("root selection after reorder = %+v, want reference root", row)
	}

	empty := &Model{Focus: "tree"}
	empty.Selected = 4
	empty.applyTreeRows(nil)
	if empty.Selected != 0 {
		t.Fatalf("empty rows selected index = %d, want 0", empty.Selected)
	}
}

func TestApplyTreeRowsFallsBackToHeadingThenClosestRow(t *testing.T) {
	notes := []notebook.Note{
		{ID: "a.md", Title: "Alpha", Tags: []string{"zeta"}},
		{ID: "b.md", Title: "Bravo", Tags: []string{"projects"}},
		{ID: "c.md", Title: "Charlie", Tags: []string{"projects"}},
	}
	expanded := map[string]bool{allGroupKey: true, "projects": true, "zeta": true}
	rows := buildSortedTreeRows(notes, expanded, "title")
	m := &Model{Focus: "tree"}
	m.applyTreeRows(rows)
	selectTreeIdentity(t, m, "projects", "b.md")

	// b.md leaves #projects while the group still exists: prefer its heading.
	withoutB := []notebook.Note{
		{ID: "a.md", Title: "Alpha", Tags: []string{"zeta"}},
		{ID: "b.md", Title: "Bravo"},
		{ID: "c.md", Title: "Charlie", Tags: []string{"projects"}},
	}
	m.applyTreeRows(buildSortedTreeRows(withoutB, expanded, "title"))
	if row := m.Rows[m.Selected]; !row.Root || row.Key != "projects" {
		t.Fatalf("left-group fallback = %+v, want #projects heading", row)
	}

	// The whole #projects group disappears: keep the closest surviving row
	// rather than jumping to the same note under another group.
	selectTreeIdentity(t, m, "projects", "c.md")
	oldIndex := m.Selected
	noProjects := []notebook.Note{
		{ID: "a.md", Title: "Alpha", Tags: []string{"zeta"}},
		{ID: "b.md", Title: "Bravo"},
		{ID: "c.md", Title: "Charlie"},
	}
	shrunk := buildSortedTreeRows(noProjects, expanded, "title")
	m.applyTreeRows(shrunk)
	wantIndex := min(oldIndex, len(shrunk)-1)
	if m.Selected != wantIndex {
		t.Fatalf("missing-group fallback index = %d, want closest %d (row %+v)", m.Selected, wantIndex, m.Rows[m.Selected])
	}
	if row := m.Rows[m.Selected]; row.ID == "c.md" || row.ID == "b.md" {
		t.Fatalf("missing-group fallback jumped to a detached note row: %+v", row)
	}

	// A disappeared root row falls back to the nearest index as well.
	m.applyTreeRows(rows)
	m.Selected = treeRowIndex(m.Rows, treeRow{Key: "projects", Root: true})
	rootIndex := m.Selected
	if rootIndex < 0 {
		t.Fatalf("missing projects root in %+v", m.Rows)
	}
	m.applyTreeRows(shrunk)
	if want := min(rootIndex, len(shrunk)-1); m.Selected != want {
		t.Fatalf("missing-root fallback index = %d, want %d", m.Selected, want)
	}
}

func TestApplyTreeRowsVisualRangeSafety(t *testing.T) {
	notes := []notebook.Note{
		{ID: "a.md", Title: "Alpha", Tags: []string{"projects"}, ModifiedAt: planTreeTime(19)},
		{ID: "b.md", Title: "Bravo", Tags: []string{"projects"}, ModifiedAt: planTreeTime(23)},
		{ID: "c.md", Title: "Charlie", Tags: []string{"projects"}, ModifiedAt: planTreeTime(27)},
		{ID: "d.md", Title: "Delta", Tags: []string{"projects"}, ModifiedAt: planTreeTime(28)},
	}
	expanded := map[string]bool{allGroupKey: true, "projects": true}
	setup := func(titleRows []treeRow, anchor, current treeRow) *Model {
		m := &Model{Focus: "tree"}
		m.applyTreeRows(titleRows)
		m.treeSelection = treeSelection{anchor: anchor, active: true}
		m.Selected = treeRowIndex(titleRows, current)
		if m.Selected < 0 {
			t.Fatalf("missing current row %+v", current)
		}
		return m
	}
	rowOf := func(rows []treeRow, key, id string) treeRow {
		index := treeRowIndex(rows, treeRow{Key: key, ID: id})
		if index < 0 {
			t.Fatalf("missing row key=%q id=%q in %+v", key, id, rows)
		}
		return rows[index]
	}

	titleRows := buildSortedTreeRows(notes, expanded, "title")
	modifiedRows := buildSortedTreeRows(notes, expanded, "modified")
	// Title projects order: a,b,c,d. Modified projects order: d,c,b,a.

	// A range whose highlighted rows stay contiguous and identical survives
	// the reorder, even when their internal order changes.
	m := setup(titleRows, rowOf(titleRows, "projects", "b.md"), rowOf(titleRows, "projects", "c.md"))
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{"b.md", "c.md"}) {
		t.Fatalf("fixture range = %v", got)
	}
	m.applyTreeRows(modifiedRows)
	if !m.treeSelection.active {
		t.Fatalf("range was canceled even though exact rows survived: %q", m.Message)
	}
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{"c.md", "b.md"}) {
		t.Fatalf("preserved range IDs = %v, want c.md,b.md", got)
	}
	if row := m.Rows[m.Selected]; row.Key != "projects" || row.ID != "c.md" {
		t.Fatalf("preserved range current row = %+v, want projects/c.md", row)
	}
	if row := m.treeSelection.anchor; row.Key != "projects" || row.ID != "b.md" {
		t.Fatalf("preserved range anchor = %+v, want projects/b.md", row)
	}
	if m.Message != "" {
		t.Fatalf("preserved range set message %q", m.Message)
	}

	// A new row sorting inside the old interval would change the selected
	// notes, so the range is canceled with a visible notice.
	added := append(append([]notebook.Note(nil), notes...), notebook.Note{ID: "bb.md", Title: "Bravo Two", Tags: []string{"projects"}, ModifiedAt: planTreeTime(24)})
	m = setup(titleRows, rowOf(titleRows, "projects", "b.md"), rowOf(titleRows, "projects", "c.md"))
	m.applyTreeRows(buildSortedTreeRows(added, expanded, "title"))
	if m.treeSelection.active {
		t.Fatal("range stayed active after a new row entered the interval")
	}
	if !strings.Contains(m.Message, "Visual selection cleared") {
		t.Fatalf("canceled range message = %q", m.Message)
	}
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{"c.md"}) {
		t.Fatalf("canceled range targets = %v, want only the restored current note", got)
	}
	if row := m.Rows[m.Selected]; row.Key != "projects" || row.ID != "c.md" {
		t.Fatalf("canceled range lost current selection: %+v", row)
	}

	// Four rows where the reorder inserts another previously selected-group
	// row between the endpoints also cancels instead of shifting the range.
	m = setup(titleRows, rowOf(titleRows, "projects", "b.md"), rowOf(titleRows, "projects", "c.md"))
	split := []notebook.Note{
		{ID: "a.md", Title: "Alpha", Tags: []string{"projects"}, ModifiedAt: planTreeTime(24)},
		{ID: "b.md", Title: "Bravo", Tags: []string{"projects"}, ModifiedAt: planTreeTime(23)},
		{ID: "c.md", Title: "Charlie", Tags: []string{"projects"}, ModifiedAt: planTreeTime(28)},
		{ID: "d.md", Title: "Delta", Tags: []string{"projects"}, ModifiedAt: planTreeTime(19)},
	}
	m.applyTreeRows(buildSortedTreeRows(split, expanded, "modified"))
	if m.treeSelection.active || !strings.Contains(m.Message, "Visual selection cleared") {
		t.Fatalf("split range state active=%t message=%q", m.treeSelection.active, m.Message)
	}
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{"c.md"}) {
		t.Fatalf("split range targets = %v, want only c.md", got)
	}

	// Collapsing the group removes the anchor; the range cancels and the
	// current note falls back to its group heading.
	m = setup(titleRows, rowOf(titleRows, "projects", "b.md"), rowOf(titleRows, "projects", "c.md"))
	m.applyTreeRows(buildSortedTreeRows(notes, map[string]bool{allGroupKey: true}, "title"))
	if m.treeSelection.active || !strings.Contains(m.Message, "Visual selection cleared") {
		t.Fatalf("collapsed range state active=%t message=%q", m.treeSelection.active, m.Message)
	}
	if row := m.Rows[m.Selected]; !row.Root || row.Key != "projects" {
		t.Fatalf("collapsed range fallback = %+v, want #projects heading", row)
	}

	// Unchanged identities whose labels changed keep the range and refresh
	// the stored anchor row.
	renamed := append([]notebook.Note(nil), notes...)
	renamed[1].Title = "Bravo Renamed"
	m = setup(titleRows, rowOf(titleRows, "projects", "b.md"), rowOf(titleRows, "projects", "c.md"))
	m.applyTreeRows(buildSortedTreeRows(renamed, expanded, "title"))
	if !m.treeSelection.active || m.treeSelection.anchor.Label != "  Bravo Renamed" || m.treeSelection.anchor.Key != "projects" || m.treeSelection.anchor.ID != "b.md" {
		t.Fatalf("renamed range active=%t anchor=%+v", m.treeSelection.active, m.treeSelection.anchor)
	}

	// A range that spans duplicate groups compares row identities, not just
	// note IDs, so reordering both groups cancels it.
	duplicateRows := buildSortedTreeRows(notes, expanded, "title")
	m = setup(duplicateRows, rowOf(duplicateRows, allGroupKey, "b.md"), rowOf(duplicateRows, "projects", "b.md"))
	m.applyTreeRows(buildSortedTreeRows(notes, expanded, "modified"))
	if m.treeSelection.active || !strings.Contains(m.Message, "Visual selection cleared") {
		t.Fatalf("duplicate-group range active=%t message=%q", m.treeSelection.active, m.Message)
	}
}

func TestApplyTreeRowsClearsInvalidVisualSelection(t *testing.T) {
	notes := planTreeNotes()
	expanded := map[string]bool{allGroupKey: true, "projects": true}
	rows := buildSortedTreeRows(notes, expanded, "title")

	// Active selection with the cursor index outside the previous rows.
	m := &Model{Focus: "tree"}
	m.applyTreeRows(rows)
	m.treeSelection = treeSelection{anchor: rows[1], active: true}
	m.Selected = len(m.Rows) + 3
	m.Message = ""
	m.applyTreeRows(rows)
	if m.treeSelection.active || m.treeSelection != (treeSelection{}) {
		t.Fatalf("invalid selection index left active range: %+v", m.treeSelection)
	}
	if m.Message != treeSelectionCleared {
		t.Fatalf("invalid selection message = %q, want %q", m.Message, treeSelectionCleared)
	}
	if m.Selected < 0 || m.Selected >= len(m.Rows) {
		t.Fatalf("invalid selection index restored to %d for %d rows", m.Selected, len(m.Rows))
	}
	if got, want := m.focusedNoteIDs(), []string{m.Rows[m.Selected].ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("focused IDs after invalid range = %v, want focused row %v", got, want)
	}

	// Active selection whose anchor is absent from the previous rows while
	// the cursor is on a valid note row.
	m = &Model{Focus: "tree"}
	m.applyTreeRows(rows)
	m.Selected = treeRowIndex(m.Rows, treeRow{Key: "projects", ID: "work/migration.md"})
	if m.Selected < 0 {
		t.Fatal("missing migration row in fixture")
	}
	m.treeSelection = treeSelection{anchor: treeRow{Key: "projects", ID: "gone.md"}, active: true}
	m.Message = ""
	m.applyTreeRows(rows)
	if m.treeSelection.active || m.treeSelection != (treeSelection{}) {
		t.Fatalf("missing-anchor selection left active range: %+v", m.treeSelection)
	}
	if m.Message != treeSelectionCleared {
		t.Fatalf("missing-anchor message = %q, want %q", m.Message, treeSelectionCleared)
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("missing-anchor selection = %+v, want projects/work/migration.md", row)
	}

	// Active selection with no previous rows at all.
	empty := &Model{Focus: "tree"}
	empty.treeSelection = treeSelection{anchor: treeRow{Key: "projects", ID: "design/api-review.md"}, active: true}
	empty.applyTreeRows(rows)
	if empty.treeSelection.active || empty.treeSelection != (treeSelection{}) {
		t.Fatalf("empty-rows selection left active range: %+v", empty.treeSelection)
	}
	if empty.Message != treeSelectionCleared {
		t.Fatalf("empty-rows message = %q, want %q", empty.Message, treeSelectionCleared)
	}
	if row := empty.Rows[empty.Selected]; row.Root || row.ID != "design/api-review.md" || row.Key != allGroupKey {
		t.Fatalf("empty-rows selection = %+v, want first note under All notes", row)
	}
}

func TestDisappearingVisualAnchorNeverRedirectsBatch(t *testing.T) {
	m := treeSortModel(t, "")
	m.Focus = "tree"
	selectTreeIdentity(t, m, "projects", "design/api-review.md")
	m.startTreeSelection()
	if !m.treeSelection.active {
		t.Fatal("fixture did not start a visual range")
	}
	m.Selected = treeRowIndex(m.Rows, treeRow{Key: "projects", ID: "work/migration.md"})
	if m.Selected < 0 {
		t.Fatal("missing migration row in fixture")
	}
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{"design/api-review.md", "work/migration.md"}) {
		t.Fatalf("fixture range targets = %v", got)
	}

	// Simulate rows changing out of band: #projects disappears, the anchor
	// note remains under All notes, and the cursor rests on another note row.
	// Resolving the anchor by ID alone would stretch the range under All notes
	// onto unrelated rows; the focused row must not become a replacement target.
	staleRows := buildSortedTreeRows(m.Notes, map[string]bool{allGroupKey: true}, "title")
	m.Rows = staleRows
	m.Selected = treeRowIndex(m.Rows, treeRow{Key: allGroupKey, ID: "work/desktop-release.md"})
	if m.Selected < 0 {
		t.Fatal("missing release row in stale snapshot")
	}
	if !m.treeSelection.active {
		t.Fatal("fixture expected a stale active visual selection")
	}
	if first, last, ok := m.treeSelectionRange(); ok {
		t.Fatalf("disappearing anchor resolved to range %d..%d", first, last)
	}
	if got := m.focusedNoteIDs(); got != nil {
		t.Fatalf("disappearing anchor redirected targets to %v", got)
	}
	releasePath := filepath.Join(m.Store.Repo, filepath.FromSlash("work/desktop-release.md"))
	before, err := os.ReadFile(releasePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"delete-note", "move-note"} {
		m.Message = ""
		if cmd := m.action(action); cmd != nil {
			t.Fatalf("%s started with an unresolved visual anchor", action)
		}
		if m.Overlay != "" || m.treeBatch != nil {
			t.Fatalf("%s opened a batch dialog: overlay=%q state=%+v", action, m.Overlay, m.treeBatch)
		}
		if !strings.Contains(m.Message, "Select or open a note first") {
			t.Fatalf("%s refusal message = %q", action, m.Message)
		}
	}
	after, err := os.ReadFile(releasePath)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("refused batch changed the cursor note: %v", err)
	}
	if _, err := m.Store.Read(m.Context, "work/desktop-release.md"); err != nil {
		t.Fatalf("refused batch removed the cursor note: %v", err)
	}
	if _, err := m.Store.Read(m.Context, "work/migration.md"); err != nil {
		t.Fatalf("refused batch changed the original endpoint: %v", err)
	}

	// Applying the new rows afterward clears the stale range visibly and
	// restores ordinary cursor selection on the same note.
	m.applyTreeRows(staleRows)
	if m.treeSelection.active || m.treeSelection != (treeSelection{}) {
		t.Fatalf("stale selection survived row apply: %+v", m.treeSelection)
	}
	if m.Message != treeSelectionCleared {
		t.Fatalf("stale selection message = %q, want %q", m.Message, treeSelectionCleared)
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != allGroupKey || row.ID != "work/desktop-release.md" {
		t.Fatalf("restored selection = %+v, want all/work/desktop-release.md", row)
	}
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{"work/desktop-release.md"}) {
		t.Fatalf("ordinary selection targets after cancel = %v", got)
	}
}

func TestRefreshReordersByTreeSortAndKeepsLogicalSelection(t *testing.T) {
	m := treeSortModel(t, "modified")
	children := treeChildrenByKey(m.Rows)
	if !reflect.DeepEqual(children[allGroupKey], planTreeModifiedIDs()) || !reflect.DeepEqual(children["projects"], planTreeModifiedIDs()) {
		t.Fatalf("restarted rows = all %v, projects %v; want modified %v", children[allGroupKey], children["projects"], planTreeModifiedIDs())
	}
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.Focus = "tree"
	selectedBefore := m.Selected

	// Touch the API note to become the newest; refresh reorders rows and the
	// selected migration note stays in the same group.
	newest := planTreeTime(29)
	apiPath := filepath.Join(m.Store.Repo, filepath.FromSlash("design/api-review.md"))
	if err := os.Chtimes(apiPath, newest, newest); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("refresh selection = %+v, want projects/work/migration.md", row)
	}
	if m.Selected == selectedBefore {
		t.Fatalf("fixture refresh did not move the selected row: index %d", selectedBefore)
	}
	wantModified := []string{"design/api-review.md", "work/desktop-release.md", "work/migration.md", "build/setup.md", "planning/research.md"}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, wantModified) {
		t.Fatalf("refresh modified children = %v, want %v", got, wantModified)
	}

	// A refresh that would change which notes a visual range covers cancels
	// the range visibly instead of redirecting batch targets.
	selectTreeIdentity(t, m, "projects", "work/desktop-release.md")
	m.Focus = "tree"
	m.startTreeSelection()
	m.Selected = treeRowIndex(m.Rows, treeRow{Key: "projects", ID: "work/migration.md"})
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{"work/desktop-release.md", "work/migration.md"}) {
		t.Fatalf("fixture visual range = %v", got)
	}
	// Move API between the range endpoints so the old interval would now
	// include a third note. The range must cancel visibly instead of
	// silently redirecting a batch action to that note.
	between := time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)
	if err := os.Chtimes(apiPath, between, between); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	wantRangeOrder := []string{"work/desktop-release.md", "design/api-review.md", "work/migration.md", "build/setup.md", "planning/research.md"}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, wantRangeOrder) {
		t.Fatalf("refresh split order = %v, want %v", got, wantRangeOrder)
	}
	if m.treeSelection.active {
		t.Fatal("range stayed active after a refresh inserted a new row inside it")
	}
	if !strings.Contains(m.Message, "Visual selection cleared") {
		t.Fatalf("canceled range message = %q", m.Message)
	}
	if m.treeSelection.anchor != (treeRow{}) {
		t.Fatalf("canceled range retained anchor %+v", m.treeSelection.anchor)
	}
	if got := m.focusedNoteIDs(); !reflect.DeepEqual(got, []string{"work/migration.md"}) {
		t.Fatalf("canceled range targets = %v, want the current note only", got)
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("canceled range current row = %+v, want projects/work/migration.md", row)
	}
}

func TestToggleTreeSortPersistsKeepsSelectionAndRestarts(t *testing.T) {
	m := treeSortModel(t, "")
	if m.Config.TUI.TreeSort != "title" {
		t.Fatalf("fresh tree sort = %q, want title", m.Config.TUI.TreeSort)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("initial projects order = %v, want %v", got, planTreeTitleIDs())
	}
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.Focus = "tree"
	msg := runTreeSortToggle(t, m)
	if msg.Err != nil || msg.From != "title" || msg.Target != "modified" {
		t.Fatalf("toggle message = %+v", msg)
	}
	if m.Config.TUI.TreeSort != "modified" {
		t.Fatalf("active tree sort = %q, want modified", m.Config.TUI.TreeSort)
	}
	if !strings.Contains(m.Message, "Newest") {
		t.Fatalf("toggle message = %q, want Newest", m.Message)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeModifiedIDs()) {
		t.Fatalf("toggled projects order = %v, want %v", got, planTreeModifiedIDs())
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("selection after toggle = %+v, want projects/work/migration.md", row)
	}
	loaded, err := config.Load(m.Config.Path)
	if err != nil || loaded.TUI.TreeSort != "modified" {
		t.Fatalf("saved tree sort = %q, error %v", loaded.TUI.TreeSort, err)
	}

	// Restart: the saved preference produces the modified order immediately.
	restarted := treeSortModel(t, "modified")
	if restarted.Config.TUI.TreeSort != "modified" {
		t.Fatalf("restarted tree sort = %q", restarted.Config.TUI.TreeSort)
	}
	if got := treeChildrenByKey(restarted.Rows)["projects"]; !reflect.DeepEqual(got, planTreeModifiedIDs()) {
		t.Fatalf("restarted projects order = %v, want %v", got, planTreeModifiedIDs())
	}

	// Toggling back saves title explicitly and restores A–Z order.
	selectTreeIdentity(t, restarted, "projects", "work/migration.md")
	back := runTreeSortToggle(t, restarted)
	if back.Err != nil || back.From != "modified" || back.Target != "title" {
		t.Fatalf("toggle back message = %+v", back)
	}
	if restarted.Config.TUI.TreeSort != "title" || !strings.Contains(restarted.Message, "Title A–Z") {
		t.Fatalf("toggle back state = %q, message %q", restarted.Config.TUI.TreeSort, restarted.Message)
	}
	if got := treeChildrenByKey(restarted.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("toggle back projects order = %v, want %v", got, planTreeTitleIDs())
	}
	if row := restarted.Rows[restarted.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("selection after toggle back = %+v", row)
	}
	loaded, err = config.Load(restarted.Config.Path)
	if err != nil || loaded.TUI.TreeSort != "title" {
		t.Fatalf("saved tree sort after toggle back = %q, error %v", loaded.TUI.TreeSort, err)
	}
}

func TestToggleTreeSortDefersDuringVisualSelection(t *testing.T) {
	m := treeSortModel(t, "")
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.Focus = "tree"
	m.startTreeSelection()
	if !m.treeSelection.active {
		t.Fatal("fixture did not start a visual range")
	}
	if cmd := m.toggleTreeSort(); cmd != nil {
		t.Fatal("toggle started a write during an active visual range")
	}
	if m.Message != treeSortFinishSelection {
		t.Fatalf("visual range hint = %q, want %q", m.Message, treeSortFinishSelection)
	}
	if m.Config.TUI.TreeSort != "title" {
		t.Fatalf("deferred toggle changed active order: %q", m.Config.TUI.TreeSort)
	}
	if _, err := os.Stat(m.Config.Path); !os.IsNotExist(err) {
		t.Fatalf("deferred toggle wrote config: %v", err)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("deferred toggle reordered rows: %v", got)
	}
	m.treeSelection = treeSelection{}
	if msg := runTreeSortToggle(t, m); msg.Err != nil {
		t.Fatalf("toggle after finishing range: %v", msg.Err)
	}
	if m.Config.TUI.TreeSort != "modified" {
		t.Fatalf("toggle after range = %q, want modified", m.Config.TUI.TreeSort)
	}
}

func TestToggleTreeSortWriteFailureRetainsOrder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permission checks are not reliable on this platform or as root")
	}
	m := treeSortModel(t, "")
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.Focus = "tree"
	dir := filepath.Dir(m.Config.Path)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	msg := runTreeSortToggle(t, m)
	if msg.Err == nil {
		t.Fatal("toggle succeeded in a read-only config directory")
	}
	if !strings.Contains(m.Message, "Sort change not saved") {
		t.Fatalf("failed write message = %q", m.Message)
	}
	if m.Config.TUI.TreeSort != "title" {
		t.Fatalf("failed write changed active order: %q", m.Config.TUI.TreeSort)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("failed write reordered rows: %v", got)
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("failed write moved selection: %+v", row)
	}
	if _, err := os.Stat(m.Config.Path); !os.IsNotExist(err) {
		t.Fatalf("failed write created config: %v", err)
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if msg := runTreeSortToggle(t, m); msg.Err != nil {
		t.Fatalf("retry after restoring permissions: %v", msg.Err)
	}
	if m.Config.TUI.TreeSort != "modified" {
		t.Fatalf("retry order = %q, want modified", m.Config.TUI.TreeSort)
	}
	loaded, err := config.Load(m.Config.Path)
	if err != nil || loaded.TUI.TreeSort != "modified" {
		t.Fatalf("retry saved config = %q, error %v", loaded.TUI.TreeSort, err)
	}
}

func TestToggleTreeSortExternalAndMalformedConfigRetainOrder(t *testing.T) {
	m := treeSortModel(t, "")
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.Focus = "tree"

	// An external writer changes the saved order after startup.
	if err := config.Set(m.Config.Path, "tui.tree_sort", "modified"); err != nil {
		t.Fatal(err)
	}
	msg := runTreeSortToggle(t, m)
	if msg.Err == nil || !strings.Contains(msg.Err.Error(), "changed outside Notes") {
		t.Fatalf("external change error = %v", msg.Err)
	}
	if !strings.Contains(m.Message, "Sort change not saved") || !strings.Contains(m.Message, "changed outside Notes") {
		t.Fatalf("external change message = %q", m.Message)
	}
	if m.Config.TUI.TreeSort != "title" {
		t.Fatalf("external change changed active order: %q", m.Config.TUI.TreeSort)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("external change reordered rows: %v", got)
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("external change moved selection: %+v", row)
	}
	loaded, err := config.Load(m.Config.Path)
	if err != nil || loaded.TUI.TreeSort != "modified" {
		t.Fatalf("external stored value was overwritten: %q, %v", loaded.TUI.TreeSort, err)
	}

	// A malformed external value fails inspection; the error is shown and the
	// previous order and file bytes are retained.
	fresh := treeSortModel(t, "")
	selectTreeIdentity(t, fresh, "projects", "work/migration.md")
	fresh.Focus = "tree"
	malformed := []byte("# external edit\ntheme = 'nord'\n\n[tui]\ntree_sort = 'sideways'\n")
	if err := os.WriteFile(fresh.Config.Path, malformed, 0600); err != nil {
		t.Fatal(err)
	}
	msg = runTreeSortToggle(t, fresh)
	if msg.Err == nil || !strings.Contains(msg.Err.Error(), "invalid tui.tree_sort") {
		t.Fatalf("malformed config error = %v", msg.Err)
	}
	if !strings.Contains(fresh.Message, "Sort change not saved") {
		t.Fatalf("malformed config message = %q", fresh.Message)
	}
	if fresh.Config.TUI.TreeSort != "title" {
		t.Fatalf("malformed config changed active order: %q", fresh.Config.TUI.TreeSort)
	}
	if got := treeChildrenByKey(fresh.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("malformed config reordered rows: %v", got)
	}
	after, err := os.ReadFile(fresh.Config.Path)
	if err != nil || !reflect.DeepEqual(after, malformed) {
		t.Fatalf("malformed config was rewritten: %q, %v", after, err)
	}
}

func TestTreeSortSavedIgnoresStaleRepliesAndConflicts(t *testing.T) {
	m := treeSortModel(t, "modified")
	if err := m.open("work/migration.md"); err != nil {
		t.Fatal(err)
	}
	m.Focus = "tree"
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.Message = "keep"
	snapshot := config.Snapshot{Effective: m.Config}
	snapshot.Effective.TUI.TreeSort = "title"
	// A late success from an older title→modified toggle must not overwrite
	// the newer active modified order.
	m.treeSortSaved(treeSortSavedMsg{From: "title", Target: "modified", Snapshot: snapshot})
	if m.Config.TUI.TreeSort != "modified" || m.Message != "keep" {
		t.Fatalf("stale success applied: order=%q message=%q", m.Config.TUI.TreeSort, m.Message)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeModifiedIDs()) {
		t.Fatalf("stale success reordered rows: %v", got)
	}
	// A late failure from an older order is ignored as well.
	m.treeSortSaved(treeSortSavedMsg{From: "title", Target: "modified", Err: config.ErrChanged})
	if m.Message != "keep" || m.Config.TUI.TreeSort != "modified" {
		t.Fatalf("stale failure reported: order=%q message=%q", m.Config.TUI.TreeSort, m.Message)
	}
	// A conflict for the current order is reported and retains the order.
	m.Config.TUI.TreeSort = "title"
	m.Rows = buildSortedTreeRows(m.Notes, m.Expanded, "title")
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.treeSortSaved(treeSortSavedMsg{From: "title", Target: "modified", Err: config.ErrChanged})
	if m.Config.TUI.TreeSort != "title" {
		t.Fatalf("conflict changed active order: %q", m.Config.TUI.TreeSort)
	}
	if !strings.Contains(m.Message, "Sort change not saved") || !strings.Contains(m.Message, config.ErrChanged.Error()) {
		t.Fatalf("conflict message = %q", m.Message)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("conflict reordered rows: %v", got)
	}
	// No config path cannot save and leaves the active order untouched.
	empty := treeSortModel(t, "")
	empty.Config.Path = ""
	if cmd := empty.toggleTreeSort(); cmd != nil {
		t.Fatal("toggle without a config path returned a command")
	}
	if empty.Config.TUI.TreeSort != "title" || !strings.Contains(empty.Message, "config path unavailable") {
		t.Fatalf("missing config path state = %q, %q", empty.Config.TUI.TreeSort, empty.Message)
	}
}

func TestUpdateRoutesTreeSortSavedMessage(t *testing.T) {
	m := treeSortModel(t, "")
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.Focus = "tree"
	cmd := m.action("sort-tree")
	if cmd == nil {
		t.Fatalf("sort-tree action returned nil: %q", m.Message)
	}
	_, next := m.update(cmd())
	if next != nil {
		finishTreeCommands(m, next)
	}
	if m.Config.TUI.TreeSort != "modified" || !strings.Contains(m.Message, "Newest") {
		t.Fatalf("Update did not apply treeSortSavedMsg: order=%q message=%q", m.Config.TUI.TreeSort, m.Message)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeModifiedIDs()) {
		t.Fatalf("Update did not reorder rows: %v", got)
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("Update lost selection: %+v", row)
	}
}

func TestSettingsTreeSortPickerAppliesResetsAndDefersForRange(t *testing.T) {
	m := treeSortModel(t, "")
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.Focus = "tree"
	settingsCmd(t, m, m.openSettings(false))
	home := m.Settings.rows()
	var homeRow *settingRow
	for i := range home {
		if home[i].Key == "tui.tree_sort" {
			homeRow = &home[i]
			break
		}
	}
	if homeRow == nil || homeRow.Value != "title" || homeRow.Label != "Sort notes in tree" {
		t.Fatalf("settings home tree sort row = %+v", homeRow)
	}
	m.Settings.Filter.SetValue("Sort notes in tree")
	if view := m.settingsView(); !strings.Contains(view, "Sort notes in tree") || !strings.Contains(view, "Title A–Z") {
		t.Fatalf("settings home did not show tree sort label/value:\n%s", view)
	}
	m.Settings.Filter.SetValue("")

	m.beginSetting("tui.tree_sort")
	if m.Settings.View != "picker" || m.Settings.Key != "tui.tree_sort" {
		t.Fatalf("tree sort edit opened view=%q key=%q", m.Settings.View, m.Settings.Key)
	}
	labels := map[string]string{}
	for _, row := range m.Settings.rows() {
		labels[row.Key] = row.Label
	}
	if !reflect.DeepEqual(labels, map[string]string{"title": "Title A–Z", "modified": "Newest"}) {
		t.Fatalf("tree sort picker labels = %v", labels)
	}

	// An active visual range defers a Settings save before any write.
	m.treeSelection = treeSelection{anchor: m.Rows[m.Selected], active: true}
	settingsSelect(m, "modified")
	settingsPress(t, m, tea.KeyEnter, "", 0)
	if m.Settings.Error != treeSortFinishSelection || m.Settings.View != "picker" {
		t.Fatalf("range deferral state error=%q view=%q", m.Settings.Error, m.Settings.View)
	}
	if m.Config.TUI.TreeSort != "title" {
		t.Fatalf("deferred settings save changed order: %q", m.Config.TUI.TreeSort)
	}
	if _, err := os.Stat(m.Config.Path); !os.IsNotExist(err) {
		t.Fatalf("deferred settings save created config: %v", err)
	}
	m.treeSelection = treeSelection{}

	settingsPress(t, m, tea.KeyEnter, "", 0)
	loaded, err := config.Load(m.Config.Path)
	if err != nil || loaded.TUI.TreeSort != "modified" {
		t.Fatalf("settings saved tree sort = %q, error %v", loaded.TUI.TreeSort, err)
	}
	if m.Config.TUI.TreeSort != "modified" || m.Settings == nil || m.Settings.View != "home" {
		t.Fatalf("settings apply state order=%q settings=%+v", m.Config.TUI.TreeSort, m.Settings)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeModifiedIDs()) {
		t.Fatalf("settings apply projects order = %v, want %v", got, planTreeModifiedIDs())
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("settings apply moved selection: %+v", row)
	}
	for i, row := range m.Settings.rows() {
		if row.Key == "tui.tree_sort" {
			m.Settings.Selected = i
		}
	}
	press(m, 'r', "", tea.ModCtrl)
	if m.Settings.View != "reset" {
		t.Fatal("missing reset confirmation for tree sort")
	}
	settingsPress(t, m, tea.KeyEnter, "", 0)
	snapshot, err := config.Inspect(m.Config.Path, nil)
	if err != nil || snapshot.Stored["tui.tree_sort"].Present || snapshot.Effective.TUI.TreeSort != "title" {
		t.Fatalf("reset tree sort snapshot = %+v, error %v", snapshot, err)
	}
	if m.Config.TUI.TreeSort != "title" {
		t.Fatalf("reset tree sort active = %q, want title", m.Config.TUI.TreeSort)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("reset tree sort projects order = %v, want %v", got, planTreeTitleIDs())
	}
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != "work/migration.md" {
		t.Fatalf("reset moved selection: %+v", row)
	}
}

func TestStartupTreeSortWritesNothingAndDefaultsToTitle(t *testing.T) {
	m := treeSortModel(t, "")
	if m.Config.TUI.TreeSort != "title" {
		t.Fatalf("default startup order = %q, want title", m.Config.TUI.TreeSort)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeTitleIDs()) {
		t.Fatalf("default startup projects order = %v, want %v", got, planTreeTitleIDs())
	}
	if _, err := os.Stat(m.Config.Path); !os.IsNotExist(err) {
		t.Fatalf("startup materialized config: %v", err)
	}
	lock := filepath.Join(filepath.Dir(m.Config.Path), ".config.lock")
	if _, err := os.Stat(lock); !os.IsNotExist(err) {
		t.Fatalf("startup created config lock: %v", err)
	}
}

func TestValidateTreeBatchTargetsRejectsMismatchedTargets(t *testing.T) {
	noteA := notebook.Note{ID: "a.md", Title: "Alpha", Content: []byte("# Alpha\n")}
	noteB := notebook.Note{ID: "b.md", Title: "Bravo", Content: []byte("# Bravo\n")}
	validTagEdit := treeTagEdit{skipped: true}
	validMove := notebook.MoveRequest{Source: "a.md", Destination: "moved/a.md", Expected: noteA.Revision()}

	check := func(name, operation string, ids []string, notes []notebook.Note, moves []notebook.MoveRequest, edits []treeTagEdit, wantErr string) {
		t.Helper()
		err := validateTreeBatchTargets(operation, ids, notes, moves, edits)
		if wantErr == "" {
			if err != nil {
				t.Fatalf("%s: unexpected error %v", name, err)
			}
			return
		}
		if err == nil || !strings.Contains(err.Error(), wantErr) {
			t.Fatalf("%s: error = %v, want %q", name, err, wantErr)
		}
	}
	check("valid tags", "Tags", []string{"a.md"}, []notebook.Note{noteA}, nil, []treeTagEdit{validTagEdit}, "")
	check("valid move", "Move", []string{"a.md"}, []notebook.Note{noteA}, []notebook.MoveRequest{validMove}, nil, "")
	check("valid delete", "Delete", []string{"a.md"}, []notebook.Note{noteA}, nil, nil, "")
	check("empty targets", "Tags", nil, nil, nil, nil, "no notes remain")
	check("unaligned notes", "Tags", []string{"a.md"}, nil, nil, []treeTagEdit{validTagEdit}, "reload the note list")
	check("duplicate target", "Tags", []string{"a.md", "a.md"}, []notebook.Note{noteA, noteA}, nil, []treeTagEdit{validTagEdit, validTagEdit}, "invalid note target")
	check("swapped note", "Tags", []string{"a.md"}, []notebook.Note{noteB}, nil, []treeTagEdit{validTagEdit}, "no longer matches")
	check("missing tag review", "Tags", []string{"a.md"}, []notebook.Note{noteA}, nil, nil, "review the tag changes")
	check("missing move review", "Move", []string{"a.md"}, []notebook.Note{noteA}, nil, nil, "review the move destinations")
	check("move source mismatch", "Move", []string{"a.md"}, []notebook.Note{noteA}, []notebook.MoveRequest{{Source: "b.md", Destination: "moved/a.md", Expected: noteA.Revision()}}, nil, "move target for a.md changed")
	check("move revision mismatch", "Move", []string{"a.md"}, []notebook.Note{noteA}, []notebook.MoveRequest{{Source: "a.md", Destination: "moved/a.md", Expected: noteB.Revision()}}, nil, "move target for a.md changed")
	check("unknown action", "Explode", []string{"a.md"}, []notebook.Note{noteA}, nil, nil, "unknown note action")
}

func TestBatchTargetsSurviveRowReorderAndRejectMismatchBeforeWrite(t *testing.T) {
	m := treeSortModel(t, "")
	m.Focus = "tree"
	selectTreeIdentity(t, m, "projects", "work/migration.md")
	m.startTreeSelection()
	m.Selected = treeRowIndex(m.Rows, treeRow{Key: "projects", ID: "work/desktop-release.md"})
	ids := m.focusedNoteIDs()
	if !reflect.DeepEqual(ids, []string{"work/migration.md", "work/desktop-release.md"}) {
		t.Fatalf("fixture targets = %v", ids)
	}
	finishTreeCommands(m, m.openTreeBatch("Move", ids))
	if m.treeBatch == nil || !reflect.DeepEqual(m.treeBatch.ids, ids) || m.treeSelection.active {
		t.Fatalf("batch did not capture exact targets: %+v, selection=%+v", m.treeBatch, m.treeSelection)
	}
	// Reorder the sidebar underneath the open dialog (as a refresh in a
	// different order would). Row numbers change; captured IDs must not.
	m.applyTreeRows(buildSortedTreeRows(m.Notes, m.Expanded, "modified"))
	m.Prompt.SetValue("moved")
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
	if m.treeBatch == nil || !m.treeBatch.finished {
		t.Fatalf("reordered batch did not finish: %+v", m.treeBatch)
	}
	for _, id := range []string{"moved/migration.md", "moved/desktop-release.md"} {
		if _, err := m.Store.Read(m.Context, id); err != nil {
			t.Fatalf("expected captured note at %s: %v", id, err)
		}
	}
	for _, id := range []string{"work/migration.md", "work/desktop-release.md"} {
		if _, err := os.Stat(filepath.Join(m.Store.Repo, filepath.FromSlash(id))); !os.IsNotExist(err) {
			t.Fatalf("moved source still exists at %s: %v", id, err)
		}
	}
	for _, id := range []string{"design/api-review.md", "build/setup.md", "planning/research.md"} {
		if _, err := m.Store.Read(m.Context, id); err != nil {
			t.Fatalf("unrelated note %s was moved: %v", id, err)
		}
	}
	m.treeBatchKey(pressForKeyName("esc"))

	// A mismatched captured note list is rejected inside the worker before
	// any write can reach the notebook.
	other := treeSortModel(t, "")
	wrong := notebook.Note{ID: "build/setup.md", Title: "Wrong", Content: []byte("# Wrong\n")}
	state := &treeBatchState{
		operation: "Move",
		store:     other.Store,
		ids:       []string{"work/migration.md"},
		notes:     []notebook.Note{wrong},
		requests:  []notebook.MoveRequest{{Source: wrong.ID, Destination: "moved/setup.md", Expected: wrong.Revision()}},
	}
	other.treeBatch = state
	cmd := other.runTreeBatch(state)
	if cmd == nil {
		t.Fatal("runTreeBatch returned nil")
	}
	done, ok := cmd().(treeBatchDone)
	if !ok || done.err == nil || !strings.Contains(done.err.Error(), "no longer matches") {
		t.Fatalf("mismatched batch result = %+v", done)
	}
	before, err := os.ReadFile(filepath.Join(other.Store.Repo, filepath.FromSlash("work/migration.md")))
	if err != nil {
		t.Fatal(err)
	}
	if next := other.finishTreeBatch(done); next != nil {
		t.Fatalf("rejected batch returned follow-up command %v", next)
	}
	if !strings.Contains(other.DialogMessage, "no longer matches") {
		t.Fatalf("mismatched batch dialog = %q", other.DialogMessage)
	}
	after, _ := os.ReadFile(filepath.Join(other.Store.Repo, filepath.FromSlash("work/migration.md")))
	if !reflect.DeepEqual(before, after) {
		t.Fatal("mismatched batch wrote to the notebook")
	}
	if _, err := os.Stat(filepath.Join(other.Store.Repo, filepath.FromSlash("moved/migration.md"))); !os.IsNotExist(err) {
		t.Fatalf("mismatched batch moved a note: %v", err)
	}
}

func TestRevealOpenNoteKeepsTreeWithoutGlobalQueryFiltering(t *testing.T) {
	notes := planTreeNotes()
	expanded := map[string]bool{allGroupKey: true, "projects": true}
	rows := buildSortedTreeRows(notes, expanded, "modified")
	m := &Model{Focus: "tree", Expanded: expanded, Config: config.Config{TUI: config.TUI{TreeSort: "modified"}}}
	m.applyTreeRows(rows)
	m.Selected = treeRowIndex(m.Rows, treeRow{Key: "projects", ID: "work/desktop-release.md"})
	note := notes[4] // work/migration.md
	m.revealOpenNote(note)
	if row := m.Rows[m.Selected]; row.Root || row.Key != "projects" || row.ID != note.ID {
		t.Fatalf("reveal did not select the grouped note: %+v", row)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeModifiedIDs()) {
		t.Fatalf("reveal changed the sorted branch: %v", got)
	}
	// Opening to a note outside the current group falls back to All notes
	// without changing the saved sort order.
	untagged := notebook.Note{ID: "loose.md", Title: "Loose", ModifiedAt: planTreeTime(1)}
	m.Notes = append(append([]notebook.Note(nil), notes...), untagged)
	m.SelectedTag = "projects"
	m.SelectedTagKey = "projects"
	m.revealOpenNote(untagged)
	row := m.Rows[m.Selected]
	if row.Root || row.Key != allGroupKey || row.ID != untagged.ID {
		t.Fatalf("reveal for another group selected %+v", row)
	}
	if got := treeChildrenByKey(m.Rows)["projects"]; !reflect.DeepEqual(got, planTreeModifiedIDs()) {
		t.Fatalf("reveal reset expanded branch order: %v", got)
	}
}
