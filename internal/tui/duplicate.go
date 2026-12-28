//go:build !plan9

package tui

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

const (
	duplicateOverlay    = "duplicate"
	duplicateTitleLabel = "New title  "
)

// openDuplicateNote saves the active buffer through the normal save-first
// workflow, then prompts for the title of a copy of that active note.
func (m *Model) openDuplicateNote() tea.Cmd {
	if m.Active == nil || m.Editor == nil {
		m.Message = "Open a note first"
		return nil
	}
	sourceID := m.Active.ID
	return m.afterSave("open duplicate form", func() tea.Cmd {
		if m.Active == nil || m.Editor == nil || m.Active.ID != sourceID {
			m.Message = "Notebook action canceled after the active note changed"
			return nil
		}
		m.promptFor(duplicateOverlay, "")
		return nil
	})
}

// duplicateNote validates the new title against the latest buffer and queues
// the revision-checked copy. The source note keeps its own content and title;
// the copy is opened after the queued mutation commits.
func (m *Model) duplicateNote(title string) tea.Cmd {
	if m.Active == nil || m.Editor == nil {
		m.Message = "Open a note first"
		if m.Overlay == duplicateOverlay {
			m.DialogMessage = m.Message
		}
		return nil
	}
	content := []byte(m.Editor.Value())
	if len(content) > maxEditable {
		m.DialogMessage = noteLimitMessage
		return nil
	}
	title = strings.TrimSpace(title)
	duplicated, err := notebook.Retitle(content, title)
	if err != nil {
		m.DialogMessage = termtext.Line(err.Error())
		return nil
	}
	if len(duplicated) > maxEditable {
		m.DialogMessage = noteLimitMessage
		return nil
	}
	store := m.Store
	sourceID := m.Active.ID
	expected := sha256.Sum256(content)
	now := time.Now()
	return m.queueNotebookWrite(notebookAction{
		label: "duplicate note",
		mutate: func(ctx context.Context) notebookWriteResult {
			note, err := store.Duplicate(ctx, notebook.DuplicateOptions{Source: sourceID, Title: title, Expected: expected, Now: now})
			committed := err == nil || errors.Is(err, notebook.ErrCommitted)
			return notebookWriteResult{id: note.ID, note: note, changed: committed, committed: committed, noteLoaded: err == nil, err: err}
		},
		finish: func(note notebook.Note) tea.Cmd {
			m.closeOverlay()
			if err := m.open(note.ID); err != nil {
				m.Message = termtext.Line("Duplicated " + sourceID + " as " + note.ID + ". Could not open it: " + err.Error())
			} else {
				if m.Active != nil {
					m.upsertNoteSnapshot(*m.Active)
				}
				m.focus("editor")
				m.Message = "Duplicated as " + termtext.Line(note.ID)
			}
			return nil
		},
	})
}
