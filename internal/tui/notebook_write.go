//go:build !plan9

package tui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

const notebookLockAttempt = 500 * time.Millisecond

type notebookAction struct {
	label                  string
	after                  func() tea.Cmd
	mutate                 func(context.Context) notebookWriteResult
	finish                 func(notebook.Note) tea.Cmd
	stopSync               bool
	preserveSourceOnCancel bool
}

type notebookWrite struct {
	action   notebookAction
	store    *notebook.Store
	editor   *Editor
	sourceID string
	dialog   string
	deadline time.Time
	cancel   context.CancelFunc
	waiting  bool
	canceled bool
}

type notebookWriteResult struct {
	note       notebook.Note
	id         string
	revision   [32]byte
	changed    bool
	committed  bool
	noteLoaded bool
	err        error
}

type notebookWriteDone struct {
	request    *notebookWrite
	editorSave bool
	generation uint64
	result     notebookWriteResult
}

func (m *Model) activeID() string {
	if m.Active != nil {
		return m.Active.ID
	}
	return ""
}

func (m *Model) afterSave(label string, run func() tea.Cmd) tea.Cmd {
	return m.queueNotebookWrite(notebookAction{label: label, after: run})
}

func (m *Model) queueNotebookWrite(action notebookAction) tea.Cmd {
	// Never write a provisional Visual Block first row: commit the complete
	// block (or reject it atomically) before any save, quit, sync or open action.
	m.commitVisualBlockInput()
	if pending := m.notebookWrite; pending != nil && pending.action.label != "" {
		m.showNotebookWriteNotice("Already working to "+pending.action.label, m.Overlay)
		return nil
	}
	now := time.Now()
	if m.notebookWrite == nil {
		m.notebookWrite = &notebookWrite{
			store: m.Store, editor: m.Editor, sourceID: m.activeID(),
		}
	}
	pending := m.notebookWrite
	pending.action = action
	pending.dialog = m.Overlay
	if action.label != "" {
		timeout := m.Sync.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		pending.deadline = now.Add(timeout)
	}
	if action.stopSync && m.SyncCancel != nil {
		m.SyncCancel()
	}
	return m.advanceNotebookWrite(now)
}

func (m *Model) notebookWriteCurrent(p *notebookWrite) bool {
	return p.store == m.Store && p.editor == m.Editor && p.sourceID == m.activeID()
}

func (m *Model) advanceNotebookWrite(now time.Time) tea.Cmd {
	p := m.notebookWrite
	if p == nil || p.cancel != nil {
		return nil
	}
	switch {
	case !m.notebookWriteCurrent(p):
		m.notebookWrite = nil
		m.Message = "Notebook action canceled after the active note changed"
		return nil
	case !p.deadline.IsZero() && !now.Before(p.deadline):
		m.notebookWrite = nil
		m.showNotebookWriteNotice("Timed out waiting to "+p.action.label, p.dialog)
		return nil
	case p.action.stopSync && m.SyncRunning:
		p.waiting = true
		return nil
	}
	p.waiting = false
	if m.Editor != nil && m.Editor.blockInput != nil {
		// A Visual Block insert owns the provisional first row until Escape or
		// an explicit action commits it. Defer background write completion so
		// an unrelated sync/tick cannot finish the block or save a partial row.
		return nil
	}
	if m.Dirty && m.Editor != nil && m.Active != nil {
		content := []byte(m.Editor.Value())
		if len(content) > maxEditable {
			m.notebookWrite = nil
			m.saveFailure(fmt.Errorf("note exceeds 2 MiB editor limit"))
			return nil
		}
		expected, generation := m.Saved, m.Editor.Revision()
		store, id := p.store, p.sourceID
		return m.runNotebookWrite(p, now, true, generation, func(ctx context.Context) notebookWriteResult {
			return writeNoteContent(ctx, store, id, expected, content)
		})
	}
	if p.action.mutate != nil {
		return m.runNotebookWrite(p, now, false, 0, p.action.mutate)
	}
	m.notebookWrite = nil
	if p.action.after != nil {
		return p.action.after()
	}
	return nil
}

func (m *Model) runNotebookWrite(p *notebookWrite, now time.Time, editorSave bool, generation uint64, work func(context.Context) notebookWriteResult) tea.Cmd {
	wait := notebookLockAttempt
	if !p.deadline.IsZero() {
		wait = min(wait, p.deadline.Sub(now))
	}
	parent, cancel := context.WithCancel(m.Context)
	p.cancel = cancel
	return func() tea.Msg {
		defer cancel()
		ctx, release := context.WithTimeout(parent, wait)
		defer release()
		return notebookWriteDone{request: p, editorSave: editorSave, generation: generation, result: work(ctx)}
	}
}

func writeNoteContent(ctx context.Context, store *notebook.Store, id string, expected [32]byte, content []byte) notebookWriteResult {
	if err := store.Save(ctx, id, expected, content); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = fmt.Errorf("note or its directory is missing: %w", err)
		}
		return notebookWriteResult{id: id, err: err}
	}
	revision := sha256.Sum256(content)
	result := notebookWriteResult{id: id, revision: revision, changed: revision != expected, committed: true}
	note, err := store.Read(context.WithoutCancel(ctx), id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = fmt.Errorf("note or its directory is missing: %w", err)
		}
		result.err = err
		return result
	}
	result.note, result.noteLoaded = note, true
	if note.Revision() != revision {
		result.err = notebook.ErrChanged
	}
	return result
}

func (m *Model) finishNotebookWrite(msg notebookWriteDone) tea.Cmd {
	p := msg.request
	if m.notebookWrite != p {
		return nil
	}
	p.cancel = nil
	result := msg.result
	current := m.notebookWriteCurrent(p)
	if !current {
		// The write may still have committed to the original store. Record the
		// actual note as pending, but never install its revision or action into
		// the replacement editor/note that superseded this request.
		if result.committed && result.changed && p.store == m.Store {
			m.markChanged(result.id)
			if result.noteLoaded && result.err == nil {
				m.upsertNoteSnapshot(result.note)
			}
		}
		m.notebookWrite = nil
		m.Message = "Notebook action canceled after the active note changed"
		return nil
	}
	if result.committed && result.changed && p.store == m.Store {
		m.markChanged(result.id)
		if result.noteLoaded && result.err == nil {
			m.upsertNoteSnapshot(result.note)
		}
	}
	if msg.editorSave && result.changed {
		m.Saved = result.revision
	}
	if msg.editorSave && result.err == nil {
		m.Active = &result.note
		m.Saved = result.revision
		m.Dirty = m.Editor.Revision() != msg.generation
		m.Message = "Saved " + result.id
	}
	committedMutation := !msg.editorSave && result.committed && result.note.ID != "" && p.action.finish != nil && (result.err == nil || errors.Is(result.err, notebook.ErrCommitted))
	if p.canceled {
		if p.action.preserveSourceOnCancel {
			// Journal creation is a side effect of the action, but the source
			// editor remains the user's active buffer. In particular, do not
			// save newer source edits or switch to the journal after cancellation.
			m.notebookWrite = nil
			if result.committed {
				m.showNotebookWriteNotice("Canceled after writing "+result.id, p.dialog)
			}
			return nil
		}
		if committedMutation {
			// Cancellation can race a mutation that has already reached disk.
			// Finish the UI transition exactly once so a retry cannot create a
			// second note or leave a stale form open.
		} else {
			m.notebookWrite = nil
			if result.committed {
				m.showNotebookWriteNotice("Canceled after writing "+result.id, p.dialog)
			}
			return nil
		}
	}
	if errors.Is(result.err, notebook.ErrBusy) {
		p.waiting = true
		return nil
	}
	if result.err != nil && !committedMutation {
		m.notebookWrite = nil
		if msg.editorSave {
			m.saveFailure(result.err)
		} else if result.committed {
			m.showNotebookWriteNotice("Wrote "+result.id+". Could not reload it: "+result.err.Error(), p.dialog)
		} else {
			m.showNotebookWriteNotice(result.err.Error(), p.dialog)
		}
		return nil
	}
	if msg.editorSave {
		if p.action.label == "" {
			m.notebookWrite = nil
			return nil
		}
		return m.advanceNotebookWrite(time.Now())
	}

	finish := p.action.finish
	p.action.mutate = nil
	p.action.finish = nil
	if finish != nil {
		p.action.after = func() tea.Cmd { return finish(result.note) }
	}
	if m.Dirty {
		return m.advanceNotebookWrite(time.Now())
	}
	m.notebookWrite = nil
	if p.action.after != nil {
		return p.action.after()
	}
	return nil
}

func (m *Model) cancelNotebookWrite() bool {
	p := m.notebookWrite
	if p == nil || p.action.label == "" {
		return false
	}
	p.canceled = true
	if p.cancel != nil {
		p.cancel()
	} else {
		m.notebookWrite = nil
	}
	m.showNotebookWriteNotice("Canceled "+p.action.label, p.dialog)
	return true
}

func (m *Model) showNotebookWriteNotice(message, dialog string) {
	m.Message = termtext.Line(message)
	if dialog != "" && m.Overlay == dialog {
		m.DialogMessage = m.Message
	}
}

func (m *Model) notebookWriteStatus() string {
	p := m.notebookWrite
	if p == nil {
		return ""
	}
	if p.canceled {
		return "Canceling " + p.action.label
	}
	label := p.action.label
	if label == "" {
		label = "save"
	}
	if p.waiting {
		owner := "notebook lock"
		if m.SyncRunning {
			owner = "sync"
		}
		return "Waiting for " + owner + " to " + label
	}
	if p.action.label != "" {
		return "Working to " + label
	}
	return "Saving note"
}

func (m *Model) openAfterSave(id string) tea.Cmd {
	return m.afterSave("open "+termtext.Line(id), func() tea.Cmd {
		if err := m.open(id); err != nil {
			m.Message = termtext.Line(err.Error())
		} else {
			m.focus("editor")
		}
		return nil
	})
}

func (m *Model) openJournal() tea.Cmd {
	now, zone := time.Now(), m.Config.Journal.Timezone
	day, _, err := notebook.JournalDate("", zone, now)
	if err != nil {
		m.Message = termtext.Line(err.Error())
		return nil
	}
	store, id := m.Store, notebook.JournalID(day)
	return m.queueNotebookWrite(notebookAction{
		label:                  "open journal " + day,
		preserveSourceOnCancel: true,
		mutate: func(ctx context.Context) notebookWriteResult {
			_, oldErr := store.Read(ctx, id)
			note, err := store.EnsureJournal(ctx, day, zone, now)
			committed := err == nil || errors.Is(err, notebook.ErrCommitted)
			return notebookWriteResult{id: id, note: note, changed: committed && errors.Is(oldErr, os.ErrNotExist), committed: committed, noteLoaded: err == nil, err: err}
		},
		finish: func(note notebook.Note) tea.Cmd {
			if err := m.open(note.ID); err != nil {
				m.Message = termtext.Line("Could not open " + note.ID + ": " + err.Error())
			} else {
				if m.Active != nil {
					m.upsertNoteSnapshot(*m.Active)
				}
				m.focus("editor")
			}
			return nil
		},
	})
}

func (m *Model) createNote(options notebook.NewOptions) tea.Cmd {
	store := m.Store
	options.Now = time.Now()
	return m.queueNotebookWrite(notebookAction{
		label: "create note",
		mutate: func(ctx context.Context) notebookWriteResult {
			note, err := store.Create(ctx, options)
			committed := err == nil || errors.Is(err, notebook.ErrCommitted)
			return notebookWriteResult{id: note.ID, note: note, changed: committed, committed: committed, noteLoaded: err == nil, err: err}
		},
		finish: func(note notebook.Note) tea.Cmd {
			m.closeOverlay()
			if err := m.open(note.ID); err != nil {
				m.Message = termtext.Line("Created " + note.ID + ". Could not open it: " + err.Error())
			} else {
				if m.Active != nil {
					m.upsertNoteSnapshot(*m.Active)
				}
				m.focus("editor")
				m.startNewNoteBody()
			}
			return nil
		},
	})
}

func (m *Model) notebookWriteOwnsDialog() bool {
	p := m.notebookWrite
	return p != nil && p.action.label != "" && p.dialog != "" && p.dialog == m.Overlay
}
