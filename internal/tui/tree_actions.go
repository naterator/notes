//go:build !plan9

package tui

import (
	"fmt"
	"net/url"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

type treeSelection struct {
	anchor treeRow
	active bool
}

func (m *Model) startTreeSelection() {
	row, ok := m.currentTreeRow()
	if ok {
		m.treeSelection = treeSelection{anchor: row, active: true}
	}
}

func (m *Model) treeSelectionRange() (first, last int, ok bool) {
	if !m.treeSelection.active || len(m.Rows) == 0 || m.Selected < 0 || m.Selected >= len(m.Rows) {
		return 0, 0, false
	}
	anchor := m.treeSelection.anchor
	for i, row := range m.Rows {
		if row.ID == anchor.ID && row.Key == anchor.Key && row.Root == anchor.Root {
			return min(i, m.Selected), max(i, m.Selected), true
		}
	}
	// A missing anchor is never resolved by note ID: the same note can appear
	// under several groups, and falling back to the first match could stretch
	// the range across unrelated rows.
	return 0, 0, false
}

func (m *Model) focusedNoteIDs() []string {
	if m.Focus == "tree" && m.treeSelection.active {
		first, last, ok := m.treeSelectionRange()
		if !ok {
			// A visual selection with a missing anchor must refuse batch work
			// rather than fall back to whatever row the cursor happens to be on.
			return nil
		}
		var ids []string
		seen := make(map[string]bool)
		for _, row := range m.Rows[first : last+1] {
			if !row.Root && !seen[row.ID] {
				ids = append(ids, row.ID)
				seen[row.ID] = true
			}
		}
		return ids
	}
	if id := m.focusedNoteID(); id != "" {
		return []string{id}
	}
	return nil
}

func (m *Model) currentTreeRow() (treeRow, bool) {
	if m.Selected < 0 || m.Selected >= len(m.Rows) {
		return treeRow{}, false
	}
	return m.Rows[m.Selected], true
}

func (m *Model) focusedNoteID() string {
	if m.Focus == "tree" {
		if row, ok := m.currentTreeRow(); ok && !row.Root {
			return row.ID
		}
		return ""
	}
	if m.Active != nil {
		return m.Active.ID
	}
	return ""
}

func (m *Model) revealOpenNote(note notebook.Note) {
	prior, _ := m.currentTreeRow()
	selectRow := func(key string) bool {
		for i, row := range m.Rows {
			if row.ID == note.ID && (key == "" || row.Key == key) {
				m.Selected = i
				return true
			}
		}
		return false
	}
	if selectRow(prior.Key) || selectRow(m.selectedTagKey()) || selectRow("") {
		return
	}
	if !noteInTagKey(note, m.selectedTagKey()) {
		m.SelectedTag, m.SelectedTagKey = "all", allGroupKey
	}
	m.Expanded[m.selectedTagKey()] = true
	m.rebuildRows()
	selectRow(m.selectedTagKey())
}

func (m *Model) treeFold(key string) {
	row, ok := m.currentTreeRow()
	if !ok {
		return
	}
	switch key {
	case "R", "M":
		for _, row := range m.Rows {
			if row.Root {
				m.Expanded[row.Key] = key == "R"
			}
		}
	case "o":
		m.Expanded[row.Key] = true
	case "c":
		m.Expanded[row.Key] = false
	case "a":
		m.Expanded[row.Key] = !m.Expanded[row.Key]
	default:
		return
	}
	m.rebuildRows()
	if !m.Expanded[row.Key] {
		m.highlightTreeRoot(row.Key)
	}
}

func noteMarkdownLink(note notebook.Note) string {
	title := strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`).Replace(termtext.Line(note.Title))
	// Anchor copied links at the notebook root so pasting one into another
	// folder cannot select a same-named note next to the pasted link. Plain
	// relative Markdown links keep their current-directory-first behavior.
	path := strings.NewReplacer("(", "%28", ")", "%29").Replace((&url.URL{Path: "/" + note.ID}).EscapedPath())
	return "[" + title + "](" + path + ")"
}

func (m *Model) copyNoteLink() tea.Cmd {
	ids := m.focusedNoteIDs()
	m.treeSelection = treeSelection{}
	if len(ids) == 0 {
		m.Message = "Select a note first"
		return nil
	}
	if m.Config.TUI.Clipboard == "off" {
		m.Message = "Clipboard is disabled"
		return nil
	}
	var links []string
	for _, id := range ids {
		if m.Active != nil && m.Active.ID == id {
			links = append(links, noteMarkdownLink(*m.Active))
			continue
		}
		for _, note := range m.Notes {
			if note.ID == id {
				links = append(links, noteMarkdownLink(note))
				break
			}
		}
	}
	if len(links) == 0 {
		return nil
	}
	if len(links) == 1 {
		m.Message = "Copied link to " + termtext.Line(ids[0])
	} else {
		m.Message = fmt.Sprintf("Copied %d note links", len(links))
	}
	return copyToClipboard(m.Context, m.Config.TUI.Clipboard, strings.Join(links, "\n"))
}

func (m *Model) startNewNoteBody() {
	editor := m.Editor
	body := editor.nextLine(editor.nextLine(0))
	if strings.HasPrefix(string(editor.Text[body:]), "Tags: #") {
		body = editor.nextLine(editor.nextLine(body))
	}
	editor.Pos = body
	editor.beginInsert()
	editor.render()
}
