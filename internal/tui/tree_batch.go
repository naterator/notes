//go:build !plan9

package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

type treeBatchState struct {
	operation   string
	store       *notebook.Store
	ids         []string
	notes       []notebook.Note
	recoverFrom string
	restoreID   string
	recovery    string
	preview     []string
	requests    []notebook.MoveRequest
	offset      int
	cancel      context.CancelFunc
	confirmed   bool
	finished    bool
}

func (s *treeBatchState) editingPrompt() bool {
	return s != nil && s.cancel == nil && !s.finished && !s.confirmed && s.operation != "Delete"
}

type treeBatchDone struct {
	state        *treeBatchState
	notes        []notebook.Note
	loaded       bool
	result       notebook.BatchResult
	destinations map[string]string
	recovery     string
	err          error
}

func (m *Model) openTreeBatch(operation string, ids []string) tea.Cmd {
	if operation != "Restore" && len(ids) == 0 {
		m.Message = "Select or open a note first"
		return nil
	}
	m.treeSelection = treeSelection{}
	return m.afterSave("prepare "+strings.ToLower(operation), func() tea.Cmd {
		state := &treeBatchState{operation: operation, ids: ids, store: m.Store}
		m.treeBatch = state
		m.promptFor("note-batch", "")
		if operation == "Restore" {
			return nil
		}
		return m.loadTreeBatch(state)
	})
}

func (m *Model) treeBatchCommand(state *treeBatchState, work func(context.Context) treeBatchDone) tea.Cmd {
	timeout := m.Sync.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(m.Context, timeout)
	state.cancel = cancel
	return func() tea.Msg {
		defer cancel()
		result := work(ctx)
		result.state = state
		return result
	}
}

func (m *Model) loadTreeBatch(state *treeBatchState) tea.Cmd {
	ids, store := state.ids, state.store
	return m.treeBatchCommand(state, func(ctx context.Context) treeBatchDone {
		result := treeBatchDone{loaded: true}
		for _, id := range ids {
			note, err := store.Read(ctx, id)
			if err != nil {
				result.err = fmt.Errorf("%s: %w", id, err)
				return result
			}
			result.notes = append(result.notes, note)
		}
		return result
	})
}

func (m *Model) treeBatchKey(k tea.KeyPressMsg) tea.Cmd {
	state := m.treeBatch
	key := keyName(k)
	if state == nil {
		m.closeOverlay()
		return nil
	}
	if key == "esc" || key == "ctrl+c" {
		if state.cancel != nil {
			state.cancel()
			m.DialogMessage = "Canceling"
			return nil
		}
		m.closeOverlay()
		m.treeBatch = nil
		return nil
	}
	if state.cancel != nil {
		return nil
	}
	if state.finished && key == "r" && state.operation == "Restore" && state.restoreID != "" {
		state.finished, state.offset = false, 0
		m.DialogMessage = ""
		m.Prompt.SetValue("")
		m.Prompt.Focus()
		return nil
	}
	if state.finished && key == "r" && len(state.ids) > 0 && state.operation != "Restore" {
		state.finished, state.confirmed = false, false
		state.preview, state.requests, state.offset = nil, nil, 0
		state.recovery = ""
		m.DialogMessage = ""
		return m.loadTreeBatch(state)
	}
	if state.finished || state.confirmed || state.operation == "Delete" {
		switch key {
		case "down", "j":
			state.offset++
		case "up", "k":
			state.offset = max(0, state.offset-1)
		}
	}
	if state.finished {
		return nil
	}
	if key == "enter" {
		m.DialogMessage = ""
		if state.operation == "Restore" {
			if strings.TrimSpace(m.Prompt.Value()) == "" {
				m.DialogMessage = "Enter a recovery path"
				return nil
			}
			return m.runTreeBatch(state)
		}
		if len(state.notes) != len(state.ids) || len(state.notes) == 0 {
			return m.loadTreeBatch(state)
		}
		if state.confirmed || state.operation == "Delete" {
			return m.runTreeBatch(state)
		}
		if state.operation == "Move" {
			requests, preview, err := previewMoves(state.store, state.notes, strings.TrimSpace(m.Prompt.Value()))
			if err != nil {
				m.DialogMessage = termtext.Line(err.Error())
				return nil
			}
			state.requests, state.preview = requests, preview
		} else {
			add, remove, err := treeTagTokens(m.Prompt.Value())
			if err != nil {
				m.DialogMessage = termtext.Line(err.Error())
				return nil
			}
			for _, note := range state.notes {
				parts := []string{termtext.Line(note.ID)}
				for _, tag := range add {
					if !note.HasTagPrefix(tag) {
						parts = append(parts, "+"+tag)
					}
				}
				for _, tag := range remove {
					if note.HasTagPrefix(tag) {
						parts = append(parts, "-"+tag)
					}
				}
				state.preview = append(state.preview, strings.Join(parts, " "))
			}
		}
		state.confirmed = true
		return nil
	}
	if state.confirmed || state.operation == "Delete" {
		return nil
	}
	prompt, cmd := m.Prompt.Update(k)
	m.Prompt = prompt
	return cmd
}

func (m *Model) treeBatchView(width int) (string, string) {
	state := m.treeBatch
	if state == nil {
		return "Note action", ""
	}
	count := len(state.ids)
	title := fmt.Sprintf("%s %d notes", state.operation, count)
	if count == 1 {
		title = state.operation + " 1 note"
	}
	var body, list []string
	switch {
	case state.finished:
		title = state.operation + " results"
		list = state.preview
		body = append(body, "Esc close")
		if count > 0 && state.operation != "Restore" {
			body[0] = "r review remaining notes · Esc close"
		} else if state.operation == "Restore" && state.restoreID != "" {
			body[0] = "r choose an unused destination · Esc close"
		}
		if state.recovery != "" {
			destination := "Recovery folder: " + termtext.Line(state.recovery)
			body = append(body, strings.Split(ansi.Hardwrap(destination, max(1, width), false), "\n")...)
		}
	case state.cancel != nil:
		body = append(body, "Working… · Esc cancel")
		list = state.preview
	case state.operation == "Delete":
		body = append(body, "Enter delete after making recovery copies · Esc cancel")
		destination := "Recovery folder: " + termtext.Line(state.store.RecoveryDirectory())
		body = append(body, strings.Split(ansi.Hardwrap(destination, max(1, width), false), "\n")...)
		list = state.ids
	case state.confirmed:
		body = append(body, "Enter apply · Esc cancel")
		list = state.preview
	default:
		if state.operation == "Restore" {
			title = "Restore deleted notes"
		}
		prompt := "Destination path or directory"
		if state.operation == "Tags" {
			title = fmt.Sprintf("Tags for %d notes", count)
			prompt = "+tag and -tag"
		} else if state.operation == "Restore" {
			prompt = "Recovery folder or manifest path"
			if state.restoreID != "" {
				prompt = "Unused destination for " + termtext.Line(state.restoreID)
			}
		}
		body = append(body, prompt, inputView(&m.Prompt, width), "Enter continue · Esc cancel")
		list = state.ids
	}
	visible := max(1, m.Height-len(body)-10)
	state.offset = min(max(0, state.offset), max(0, len(list)-visible))
	for _, line := range list[state.offset:min(len(list), state.offset+visible)] {
		body = append(body, termtext.Line(line))
	}
	if len(list) > visible {
		body = append(body, fmt.Sprintf("%d–%d of %d · ↑/↓", state.offset+1, min(len(list), state.offset+visible), len(list)))
	}
	if m.DialogMessage != "" {
		body = append(body, termtext.Line(m.DialogMessage))
	}
	return title, strings.Join(body, "\n")
}

func batchFailed(id string, err error, notes []notebook.Note) notebook.BatchResult {
	items := []notebook.BatchItem{{ID: id, Status: notebook.BatchFailed, Err: err}}
	for _, note := range notes {
		if note.ID != id {
			items = append(items, notebook.BatchItem{ID: note.ID, Status: notebook.BatchUnattempted})
		}
	}
	return notebook.BatchResult{Items: items}
}

func (m *Model) runTreeBatch(state *treeBatchState) tea.Cmd {
	input, store, operation, notes := strings.TrimSpace(m.Prompt.Value()), state.store, state.operation, state.notes
	moves, alternateID, recoverFrom := state.requests, state.restoreID, state.recoverFrom
	return m.treeBatchCommand(state, func(ctx context.Context) treeBatchDone {
		switch operation {
		case "Restore":
			manifest := input
			if alternateID != "" {
				manifest = recoverFrom
			}
			bundle, err := notebook.LoadRecoveryBundle(manifest)
			if err != nil {
				return treeBatchDone{err: err}
			}
			if alternateID != "" {
				note, err := store.RestoreRecoveryEntry(ctx, bundle, alternateID, input)
				if note.ID == "" && err != nil {
					return treeBatchDone{err: err}
				}
				return treeBatchDone{
					result:       notebook.BatchResult{Items: []notebook.BatchItem{{ID: alternateID, Status: notebook.BatchCompleted, Err: err}}},
					destinations: map[string]string{alternateID: note.ID}, recovery: bundle.Directory,
				}
			}
			return treeBatchDone{result: store.RestoreRecovery(ctx, bundle), recovery: bundle.Directory}
		case "Delete":
			requests := make([]notebook.DeleteRequest, 0, len(notes))
			for _, note := range notes {
				requests = append(requests, notebook.DeleteRequest{ID: note.ID, Revision: note.Revision()})
			}
			plan, err := store.PrepareDeleteIfUnchanged(ctx, requests)
			if err != nil {
				return treeBatchDone{err: err}
			}
			return treeBatchDone{result: store.DeletePrepared(ctx, plan), recovery: plan.Recovery.Directory}
		case "Move":
			destinations := make(map[string]string, len(moves))
			for _, request := range moves {
				destinations[request.Source] = request.Destination
			}
			return treeBatchDone{result: store.MoveBatch(ctx, moves), destinations: destinations}
		default:
			add, remove, err := treeTagTokens(input)
			if err != nil {
				return treeBatchDone{err: err}
			}
			return treeBatchDone{result: writeBulkTags(ctx, store, notes, add, remove)}
		}
	})
}

func (m *Model) finishTreeBatch(done treeBatchDone) tea.Cmd {
	state := done.state
	if m.treeBatch != state || state.store != m.Store {
		return nil
	}
	state.cancel = nil
	if done.loaded {
		state.notes = done.notes
	}
	if done.err != nil {
		m.DialogMessage = termtext.Line(done.err.Error())
		if state.operation == "Delete" && errors.Is(done.err, notebook.ErrChanged) {
			state.finished = true
			state.preview = nil
			for _, id := range state.ids {
				state.preview = append(state.preview, "unattempted "+termtext.Line(id))
			}
		}
		return nil
	}
	if done.loaded {
		return nil
	}
	state.finished = true
	state.recovery = done.recovery
	state.restoreID = ""
	state.recoverFrom = done.recovery
	state.ids = nil
	state.preview = nil
	changeIDs := done.result.CompletedIDs()
	for _, item := range done.result.Items {
		line := string(item.Status) + " " + item.ID
		if item.Err != nil {
			line += " · " + item.Err.Error()
		}
		if state.operation == "Restore" && errors.Is(item.Err, notebook.ErrRecoveryDestinationOccupied) {
			state.restoreID = item.ID
		}
		state.preview = append(state.preview, termtext.Line(line))
		if item.Status == notebook.BatchFailed || item.Status == notebook.BatchUnattempted {
			state.ids = append(state.ids, item.ID)
		}
	}
	if len(changeIDs) > 0 {
		activeID := m.activeID()
		if state.operation == "Delete" {
			for _, id := range changeIDs {
				if activeID == id {
					m.Active, m.Editor, m.Dirty = nil, nil, false
					m.focus("tree")
				}
			}
		}
		for _, id := range changeIDs {
			if state.operation != "Restore" || done.destinations[id] == "" {
				m.markChanged(id)
			}
			if dst := done.destinations[id]; dst != "" {
				m.markChanged(dst)
				if state.operation == "Move" && activeID == id {
					note, err := m.Store.Read(m.Context, dst)
					if err != nil {
						m.Active, m.Editor, m.Dirty = nil, nil, false
						m.DialogMessage = termtext.Line(err.Error())
					} else {
						m.Active = &note
						m.upsertNoteSnapshot(note)
						m.revealOpenNote(note)
					}
				}
			} else if state.operation == "Tags" && id == activeID && m.Editor != nil {
				note, err := m.Store.Read(m.Context, id)
				if err == nil && note.Revision() != m.Saved {
					width, height := m.layout().editorSize()
					m.Editor = editorAfterTagEdit(m.Editor, string(note.Content), width, height)
					m.Active, m.Saved = &note, note.Revision()
				}
			}
		}
		if err := m.refresh(); err != nil {
			m.DialogMessage = termtext.Line(err.Error())
		}
	}
	m.Message = fmt.Sprintf("%s completed for %d notes", state.operation, len(changeIDs))
	return nil
}

func treeTagTokens(input string) (add, remove []string, err error) {
	for _, token := range strings.Fields(input) {
		if len(token) < 2 || token[0] != '+' && token[0] != '-' {
			return nil, nil, fmt.Errorf("Use +tag and -tag")
		}
		tag := strings.TrimPrefix(token[1:], "#")
		if err := notebook.ValidateTag(tag); err != nil {
			return nil, nil, err
		}
		if token[0] == '+' {
			add = append(add, tag)
		} else {
			remove = append(remove, tag)
		}
	}
	if len(add)+len(remove) == 0 {
		return nil, nil, fmt.Errorf("Use +tag and -tag")
	}
	return add, remove, nil
}

func writeBulkTags(ctx context.Context, store *notebook.Store, notes []notebook.Note, add, remove []string) notebook.BatchResult {
	var result notebook.BatchResult
	for i, note := range notes {
		content, err := notebook.RemoveTags(note.Content, remove)
		if err == nil {
			content, err = notebook.AddTags(content, add)
		}
		if err == nil {
			err = store.Save(ctx, note.ID, note.Revision(), content)
		}
		if err != nil {
			result.Items = append(result.Items, batchFailed(note.ID, err, notes[i:]).Items...)
			break
		}
		status := notebook.BatchCompleted
		if string(content) == string(note.Content) {
			status = notebook.BatchSkipped
		}
		result.Items = append(result.Items, notebook.BatchItem{ID: note.ID, Status: status})
	}
	return result
}

func previewMoves(store *notebook.Store, notes []notebook.Note, input string) ([]notebook.MoveRequest, []string, error) {
	if input == "" {
		return nil, nil, errors.New("Enter a note path or directory")
	}
	if len(notes) > 1 && !strings.HasSuffix(input, "/") {
		input += "/"
	}
	seen := make(map[string]bool)
	requests, preview := make([]notebook.MoveRequest, 0, len(notes)), make([]string, 0, len(notes))
	for _, note := range notes {
		dst, err := store.ResolveMoveDestination(note.ID, input)
		if err != nil {
			return nil, nil, err
		}
		if note.ID == dst || seen[dst] {
			return nil, nil, fmt.Errorf("Conflicting destination %s", termtext.Line(dst))
		}
		seen[dst] = true
		requests = append(requests, notebook.MoveRequest{Source: note.ID, Destination: dst, Expected: note.Revision()})
		preview = append(preview, note.ID+" → "+dst)
	}
	return requests, preview, nil
}
