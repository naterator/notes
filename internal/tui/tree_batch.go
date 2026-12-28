//go:build !plan9

package tui

import (
	"bytes"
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
	tagEdits    []treeTagEdit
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
		state.preview, state.requests, state.tagEdits, state.offset = nil, nil, nil, 0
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
			edits, preview, err := proposeTreeTagEdits(state.notes, add, remove)
			if err != nil {
				m.DialogMessage = termtext.Line(err.Error())
				return nil
			}
			state.tagEdits, state.preview = edits, preview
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
			title = "Restore notes"
		}
		prompt := "Destination path or directory"
		if state.operation == "Tags" {
			title = fmt.Sprintf("Tags for %d notes", count)
			prompt = "+tag and -tag"
		} else if state.operation == "Restore" {
			prompt = "Recovery folder, manifest, or draft path"
			if state.restoreID != "" {
				prompt = "Unused destination for " + termtext.Line(state.restoreID)
			}
		}
		body = append(body, prompt, inputView(&m.Prompt, width), "Enter continue · Esc cancel")
		list = state.ids
	}
	visible := max(1, m.Height-len(body)-10)
	offset := min(max(0, state.offset), max(0, len(list)-visible))
	for _, line := range list[offset:min(len(list), offset+visible)] {
		body = append(body, termtext.Line(line))
	}
	if len(list) > visible {
		body = append(body, fmt.Sprintf("%d–%d of %d · ↑/↓", offset+1, min(len(list), offset+visible), len(list)))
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

// validateTreeBatchTargets rechecks the captured targets immediately before a
// batch worker is allowed to write. Targets are note IDs and revisions from
// the reviewed preview; row positions are never consulted, so a reorder or
// refresh cannot redirect a move, tag edit, or deletion to another note.
func validateTreeBatchTargets(operation string, ids []string, notes []notebook.Note, moves []notebook.MoveRequest, tagEdits []treeTagEdit) error {
	if len(ids) == 0 {
		return errors.New("no notes remain for this action")
	}
	if len(notes) != len(ids) {
		return errors.New("reload the note list before applying changes")
	}
	seen := make(map[string]bool, len(ids))
	for i, id := range ids {
		if id == "" || seen[id] {
			return fmt.Errorf("invalid note target %q", id)
		}
		seen[id] = true
		if notes[i].ID != id {
			return fmt.Errorf("note target %q no longer matches %q; reload and review again", notes[i].ID, id)
		}
	}
	switch operation {
	case "Move":
		if len(moves) != len(notes) {
			return errors.New("review the move destinations before applying")
		}
		for i, request := range moves {
			if request.Source != notes[i].ID || request.Expected != notes[i].Revision() {
				return fmt.Errorf("move target for %s changed; review the move again", notes[i].ID)
			}
		}
	case "Tags":
		if len(tagEdits) != len(notes) {
			return errors.New("review the tag changes before applying")
		}
	case "Delete":
	default:
		return fmt.Errorf("unknown note action %q", operation)
	}
	return nil
}

func (m *Model) runTreeBatch(state *treeBatchState) tea.Cmd {
	input, store, operation, notes := strings.TrimSpace(m.Prompt.Value()), state.store, state.operation, state.notes
	moves, alternateID, recoverFrom := state.requests, state.restoreID, state.recoverFrom
	tagEdits := state.tagEdits
	ids := append([]string(nil), state.ids...)
	return m.treeBatchCommand(state, func(ctx context.Context) treeBatchDone {
		if operation != "Restore" {
			if err := validateTreeBatchTargets(operation, ids, notes, moves, tagEdits); err != nil {
				return treeBatchDone{err: err}
			}
		}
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
			// Apply only the proposal the user reviewed; never recompute it
			// from the prompt here.
			if len(notes) == 0 || len(tagEdits) != len(notes) {
				return treeBatchDone{err: errors.New("review the tag changes before applying")}
			}
			return treeBatchDone{result: applyTreeTagEdits(ctx, store, notes, tagEdits)}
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
	state.tagEdits = nil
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
		tag := strings.ToLower(strings.TrimPrefix(token[1:], "#"))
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

// treeTagEdit is the single proposed edit for one note in a bulk tag batch.
// Preview and apply both come from this proposal.
type treeTagEdit struct {
	content []byte
	add     []string
	remove  []string
	skipped bool
}

func proposeTreeTagEdit(note notebook.Note, add, remove []string) (treeTagEdit, error) {
	// note.Tags was parsed when the batch loaded; avoid reparsing Markdown on
	// the UI thread just to compare exact tokens.
	present := make(map[string]bool, len(note.Tags))
	for _, tag := range note.Tags {
		present[tag] = true
	}
	removeSet := make(map[string]bool, len(remove))
	for _, tag := range remove {
		removeSet[tag] = true
	}
	content, err := notebook.RemoveTags(note.Content, remove)
	if err != nil {
		return treeTagEdit{}, err
	}
	content, err = notebook.AddTags(content, add)
	if err != nil {
		return treeTagEdit{}, err
	}
	edit := treeTagEdit{content: content, skipped: bytes.Equal(content, note.Content)}
	if edit.skipped {
		return edit, nil
	}
	seen := make(map[string]bool, len(add))
	for _, tag := range add {
		if (!present[tag] || removeSet[tag]) && !seen[tag] {
			edit.add = append(edit.add, tag)
			seen[tag] = true
		}
	}
	seen = make(map[string]bool, len(remove))
	for _, tag := range remove {
		if present[tag] && !seen[tag] {
			edit.remove = append(edit.remove, tag)
			seen[tag] = true
		}
	}
	return edit, nil
}

func proposeTreeTagEdits(notes []notebook.Note, add, remove []string) ([]treeTagEdit, []string, error) {
	edits := make([]treeTagEdit, 0, len(notes))
	preview := make([]string, 0, len(notes))
	for _, note := range notes {
		edit, err := proposeTreeTagEdit(note, add, remove)
		if err != nil {
			return nil, nil, err
		}
		edits = append(edits, edit)
		parts := []string{termtext.Line(note.ID)}
		if edit.skipped {
			parts = append(parts, "skipped")
		} else {
			for _, tag := range edit.add {
				parts = append(parts, "+"+tag)
			}
			for _, tag := range edit.remove {
				parts = append(parts, "-"+tag)
			}
		}
		preview = append(preview, strings.Join(parts, " "))
	}
	return edits, preview, nil
}

func applyTreeTagEdits(ctx context.Context, store *notebook.Store, notes []notebook.Note, edits []treeTagEdit) notebook.BatchResult {
	var result notebook.BatchResult
	for i, note := range notes {
		edit := edits[i]
		// Save checks the preview revision even when the proposal is unchanged.
		err := store.Save(ctx, note.ID, note.Revision(), edit.content)
		if err != nil {
			result.Items = append(result.Items, batchFailed(note.ID, err, notes[i:]).Items...)
			break
		}
		status := notebook.BatchCompleted
		if edit.skipped {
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
