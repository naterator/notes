//go:build !plan9

package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
)

const unsavedExMessage = "No write since last change (add ! to override)"

func (m *Model) exQuit(force, save bool) tea.Cmd {
	if force && !save {
		return m.discardAfterNotebookWrite(func() tea.Cmd { return tea.Quit })
	}
	if !save && m.Dirty {
		m.Message = unsavedExMessage
		return nil
	}
	return m.quitAfterSave()
}

func (m *Model) exEdit(argument string, force bool) tea.Cmd {
	if argument != "" {
		return m.openAfterSave(argument)
	}
	if m.Active == nil {
		m.Message = "Open a note first"
		return nil
	}
	if m.Dirty && !force {
		m.Message = unsavedExMessage
		return nil
	}
	id := m.activeID()
	reload := func() tea.Cmd {
		note, err := m.Store.Read(m.Context, id)
		if err == nil {
			err = m.replaceActive(note)
		}
		if err != nil {
			m.Message = termtext.Line(err.Error())
		} else {
			m.Message = "Reloaded " + termtext.Line(note.ID)
		}
		return nil
	}
	if force {
		return m.discardAfterNotebookWrite(reload)
	}
	return m.afterSave("reload "+termtext.Line(id), reload)
}

func (m *Model) discardAfterNotebookWrite(run func() tea.Cmd) tea.Cmd {
	if write := m.notebookWrite; write != nil && write.cancel != nil {
		// A write that has crossed the store's commit point still needs to be
		// accounted for before reloading or exiting. Cancel the rest of the job.
		m.afterWriteDiscard = run
		write.canceled = true
		write.cancel()
		return nil
	}
	m.notebookWrite = nil
	return run()
}
