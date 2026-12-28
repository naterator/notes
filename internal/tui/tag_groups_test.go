//go:build !plan9

package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/naterator/notes/pkg/notebook"
)

func TestSyntheticSidebarGroupsDoNotCollideWithActualTags(t *testing.T) {
	m := modelFixture(t, "vim")
	if _, err := m.Store.Create(context.Background(), notebook.NewOptions{Title: "All tag", Path: "all-tag.md", Tags: []string{"all"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Store.Create(context.Background(), notebook.NewOptions{Title: "Untagged tag", Path: "untagged-tag.md", Tags: []string{"untagged"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	var allGroup, allTag int
	var haveAllGroup, haveAllTag bool
	for i, row := range m.Rows {
		if !row.Root || row.Tag != "all" {
			continue
		}
		if row.Key == allGroupKey {
			allGroup = i
			haveAllGroup = true
		} else if row.Key == actualTagKey("all") {
			allTag = i
			haveAllTag = true
		}
	}
	if !haveAllGroup || !haveAllTag || allGroup == allTag || m.Rows[allGroup].Label == m.Rows[allTag].Label || !strings.Contains(m.Rows[allGroup].Label, "All notes (3)") || !strings.Contains(m.Rows[allTag].Label, "#all (1)") {
		t.Fatalf("synthetic and actual all rows collided: %#v %#v", m.Rows[allGroup], m.Rows[allTag])
	}

	m.Selected = allGroup
	m.toggleTreeGroupRow(m.Rows[m.Selected])
	if m.Expanded[allGroupKey] || m.SelectedTagKey != allGroupKey || m.Expanded[actualTagKey("all")] {
		t.Fatalf("closing the All notes group affected the #all group: expanded=%v selected=%q", m.Expanded, m.SelectedTagKey)
	}
	m.toggleTreeGroupRow(m.Rows[m.Selected])
	if !m.Expanded[allGroupKey] || m.SelectedTagKey != allGroupKey {
		t.Fatalf("all group selection: expanded=%v selected=%q", m.Expanded, m.SelectedTagKey)
	}
	m.Selected = 0
	for i, row := range m.Rows {
		if row.Root && row.Key == actualTagKey("all") {
			m.Selected = i
			break
		}
	}
	m.toggleTreeGroupRow(m.Rows[m.Selected])
	if !m.Expanded[actualTagKey("all")] || m.SelectedTagKey != actualTagKey("all") {
		t.Fatalf("actual all selection: expanded=%v selected=%q", m.Expanded, m.SelectedTagKey)
	}
	if len(m.Rows) == 0 || !strings.Contains(m.Rows[m.Selected+1].ID, "all-tag.md") {
		t.Fatalf("actual #all group did not filter to tagged note: %#v", m.Rows)
	}

	haveSyntheticUntagged := false
	for i, row := range m.Rows {
		if row.Root && row.Key == untaggedGroupKey {
			m.Selected = i
			haveSyntheticUntagged = true
			break
		}
	}
	if !haveSyntheticUntagged {
		t.Fatal("synthetic Untagged sidebar row missing")
	}
	m.toggleTreeGroupRow(m.Rows[m.Selected])
	if m.SelectedTagKey != untaggedGroupKey || len(m.Rows) < 2 || m.Rows[m.Selected+1].ID != "question.md" {
		t.Fatalf("untagged group selection: selected=%q rows=%#v", m.SelectedTagKey, m.Rows)
	}

	haveActualUntagged := false
	for i, row := range m.Rows {
		if row.Root && row.Key == actualTagKey("untagged") {
			m.Selected = i
			haveActualUntagged = true
			break
		}
	}
	if !haveActualUntagged {
		t.Fatal("actual #untagged sidebar row missing")
	}
	m.toggleTreeGroupRow(m.Rows[m.Selected])
	if m.SelectedTagKey != actualTagKey("untagged") || len(m.Rows) < 2 || m.Rows[m.Selected+1].ID != "untagged-tag.md" {
		t.Fatalf("actual #untagged selection: selected=%q rows=%#v", m.SelectedTagKey, m.Rows)
	}
}
