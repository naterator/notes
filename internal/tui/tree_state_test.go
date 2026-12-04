//go:build !plan9

package tui

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

func TestTreeStateRestoresNestedExpansionAndSelection(t *testing.T) {
	base := modelFixture(t, "vim")
	if _, err := base.Store.Create(context.Background(), notebook.NewOptions{
		Title: "Project note", Path: "project.md", Tags: []string{"work/project"},
	}); err != nil {
		t.Fatal(err)
	}
	c := base.Config
	c.TUI.TreeExpanded = " group:all, work, work/project "
	c.TUI.TreeSelected = " work/project "
	m, err := NewModel(context.Background(), c, base.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{allGroupKey, "work", "work/project"} {
		if !m.Expanded[key] {
			t.Fatalf("restored expansion missing %q: %#v", key, m.Expanded)
		}
	}
	if m.SelectedTagKey != "work/project" || m.SelectedTag != "work/project" {
		t.Fatalf("restored active tag: key=%q tag=%q", m.SelectedTagKey, m.SelectedTag)
	}
	if row := m.Rows[m.Selected]; !row.Root || row.Key != "work/project" {
		t.Fatalf("restored cursor row: index=%d row=%+v", m.Selected, row)
	}
}

func TestTreeStateSeparatesSyntheticAndRealCollisions(t *testing.T) {
	base := modelFixture(t, "vim")
	for _, note := range []notebook.NewOptions{
		{Title: "Real all", Path: "real-all.md", Tags: []string{"all"}},
		{Title: "Real untagged", Path: "real-untagged.md", Tags: []string{"untagged"}},
	} {
		if _, err := base.Store.Create(context.Background(), note); err != nil {
			t.Fatal(err)
		}
	}
	c := base.Config
	c.TUI.TreeExpanded = "group:all,all,group:untagged,untagged"
	c.TUI.TreeSelected = "all"
	m, err := NewModel(context.Background(), c, base.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{allGroupKey, actualTagKey("all"), untaggedGroupKey, actualTagKey("untagged")} {
		if !m.Expanded[key] {
			t.Fatalf("collision state lost %q: %#v", key, m.Expanded)
		}
	}
	if m.SelectedTagKey != actualTagKey("all") {
		t.Fatalf("plain all should select real tag, got %q", m.SelectedTagKey)
	}
	if row := m.Rows[m.Selected]; !row.Root || row.Key != actualTagKey("all") {
		t.Fatalf("real all row not highlighted: index=%d row=%+v", m.Selected, row)
	}

	c.TUI.TreeSelected = untaggedGroupKey
	m, err = NewModel(context.Background(), c, base.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	if row := m.Rows[m.Selected]; !row.Root || row.Key != untaggedGroupKey {
		t.Fatalf("untagged group not highlighted: index=%d row=%+v", m.Selected, row)
	}
	if m.Selected+1 == len(m.Rows) || m.Rows[m.Selected+1].ID != "question.md" {
		t.Fatal("restored untagged group does not show the untagged note")
	}
	for _, row := range m.Rows {
		if !row.Root && row.ID != "question.md" {
			t.Fatalf("restored untagged filter shows tagged note %q", row.ID)
		}
	}
}

func TestTreeStateIgnoresStalePathsAndHonorsEmptyExpansion(t *testing.T) {
	base := modelFixture(t, "vim")
	c := base.Config
	c.TUI.TreeExpanded = ""
	c.TUI.TreeSelected = "missing/path"
	m, err := NewModel(context.Background(), c, base.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Expanded) != 0 {
		t.Fatalf("explicit empty expansion was not honored: %#v", m.Expanded)
	}
	if m.SelectedTagKey != allGroupKey || m.SelectedTag != "all" {
		t.Fatalf("stale selection did not fall back to all: key=%q tag=%q", m.SelectedTagKey, m.SelectedTag)
	}
	if row := m.Rows[m.Selected]; !row.Root || row.Key != allGroupKey {
		t.Fatalf("fallback all row not highlighted: index=%d row=%+v", m.Selected, row)
	}
}

func TestFreshTreeStateKeepsSearchEnterOpeningFirstNote(t *testing.T) {
	m := modelFixture(t, "vim")
	press(m, tea.KeyEnter, "", 0)
	if m.Active == nil || m.Active.ID != "question.md" {
		t.Fatalf("fresh search Enter opened %v, want question.md", m.Active)
	}
}

func TestTreeStateValuesAreStableAndFilterStaleEntries(t *testing.T) {
	base := modelFixture(t, "vim")
	if _, err := base.Store.Create(context.Background(), notebook.NewOptions{
		Title: "Work note", Path: "work.md", Tags: []string{"work"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := base.refresh(); err != nil {
		t.Fatal(err)
	}
	base.Expanded[allGroupKey] = true
	base.Expanded["work"] = true
	base.Expanded["stale"] = true
	base.SelectedTagKey = "work"
	base.SelectedTag = "work"
	expanded, selected := base.treeStateValues()
	if expanded != "group:all,work" || selected != "work" {
		t.Fatalf("tree state values = %q, %q", expanded, selected)
	}
	if strings.Contains(expanded, "stale") {
		t.Fatalf("stale expansion was persisted: %q", expanded)
	}
}
