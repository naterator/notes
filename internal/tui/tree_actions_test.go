//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

func TestTreeFollowsOpenNoteAndActionsFollowFocus(t *testing.T) {
	m := plainModelFixture(t, "vim")
	note, err := m.Store.Create(m.Context, notebook.NewOptions{Title: "Release [checklist]", Path: "work/release checklist (a).md", Tags: []string{"work/plan"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if row, _ := m.currentTreeRow(); row.ID != "question.md" {
		t.Fatalf("tree did not follow the open note: %+v", row)
	}
	m.focus("tree")
	for i, row := range m.Rows {
		if row.ID == note.ID {
			m.Selected = i
			break
		}
	}
	pressLeaderKey(m, 't')
	if m.tagTarget.ID != note.ID || m.Active.ID != "question.md" || m.Overlay != "tags" {
		t.Fatal("tree tags did not target the selected note")
	}
	m.Prompt.SetValue("work/plan extra")
	press(m, tea.KeyEnter, "", 0)
	got, err := m.Store.Read(m.Context, note.ID)
	if err != nil || !got.HasTagPrefix("extra") || m.Active.ID != "question.md" {
		t.Fatalf("tag edit did not preserve the open note: %+v, %v", got.Tags, err)
	}
	m.Config.TUI.Clipboard = "osc52"
	_, _ = m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"})
	if cmd == nil || !strings.Contains(m.Message, note.ID) {
		t.Fatal("tree copy did not target the selected note")
	}
	if got := noteMarkdownLink(note); got != `[Release \[checklist\]](/work/release%20checklist%20%28a%29.md)` {
		t.Fatalf("Markdown link = %q", got)
	}
	press(m, 'o', "o", 0)
	if m.Active.ID != note.ID || m.Focus != "editor" {
		t.Fatal("o did not open the selected note")
	}
	pressLeaderKey(m, 't')
	if m.tagTarget.ID != note.ID {
		t.Fatal("editor tags did not target the open note")
	}
}

func TestTreeFoldsAndNewNoteStartsInBody(t *testing.T) {
	for _, mode := range []string{"vim", "traditional"} {
		m := plainModelFixture(t, mode)
		m.focus("tree")
		for _, entry := range []struct {
			key  rune
			open bool
		}{{'M', false}, {'R', true}, {'c', false}, {'o', true}, {'a', false}} {
			press(m, 'z', "z", 0)
			press(m, entry.key, string(entry.key), 0)
			if m.Expanded[allGroupKey] != entry.open {
				t.Fatalf("z%c: All notes open = %t, want %t", entry.key, m.Expanded[allGroupKey], entry.open)
			}
		}
		for _, key := range "qxdmtn" {
			press(m, key, string(key), 0)
			if m.Overlay != "" {
				t.Fatalf("bare %c unexpectedly opened %q", key, m.Overlay)
			}
		}
		finishNoteWrites(m, m.createNote(notebook.NewOptions{Title: "Ready", Path: "ready.md", Tags: []string{"todo"}}))
		wantMode := "INSERT"
		if mode == "traditional" {
			wantMode = "ENTRY"
		}
		if m.Editor.Mode != wantMode || m.Focus != "editor" {
			t.Fatalf("new %s note entered %s/%s", mode, m.Focus, m.Editor.Mode)
		}
		press(m, 'x', "x", 0)
		press(m, 'q', "q", 0)
		if got := m.Editor.Value(); got != "# Ready\n\nTags: #todo\n\nxq" {
			t.Fatalf("new note text = %q", got)
		}
		if row, _ := m.currentTreeRow(); row.ID != "ready.md" {
			t.Fatalf("tree did not follow the created note: %+v", row)
		}
	}
}
