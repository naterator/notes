//go:build !plan9

package tui

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

const (
	pickerDebounce         = 150 * time.Millisecond
	pickerStaleMessage     = "Highlighted item is no longer available · select again"
	pickerPendingNotice    = "Updating…"
	pickerLeaderTargetHint = "Open or reveal the note first"
)

type pickerKind uint8

const (
	pickerNotebook pickerKind = iota
	pickerGeneral
)

type pickerResultCause uint8

const (
	pickerCauseQuery pickerResultCause = iota
	pickerCauseOrder
	pickerCauseRefresh
)

type pickerScopeHit struct {
	valid      bool
	row        int
	start, end int
}

// pickerState is the transient state of the command overlay. It holds the
// snapshot revision, picker instance and request generation used to reject
// late or superseded full-text results. No rendered text or dialog state is
// stored here.
type pickerState struct {
	active     bool
	dialog     bool
	kind       pickerKind
	mode       rune
	scope      string
	query      string
	order      string
	typed      string
	empty      string
	pending    bool
	revision   uint64
	instance   uint64
	generation uint64

	cancel       context.CancelFunc
	matches      []notebookMatch
	total        int
	err          error
	matchedQuery string
	matchedScope string
	matchedAtRev uint64
	matched      bool
	// refreshKey is captured before the tree snapshot mutates so a removed
	// recent or note is detected by its real pre-refresh selection key.
	refreshKey        string
	refreshKeyValid   bool
	refreshKeyPending bool
	cause             pickerResultCause
	explicit          bool
	stale             bool

	scopeHit pickerScopeHit
	queued   []tea.Cmd
}

// pickerDueMsg wakes the picker after the debounce interval. It carries no
// results, so a superseded timer can never scan the snapshot.
type pickerDueMsg struct {
	Instance   uint64
	Generation uint64
}

// pickerMatchMsg is the immutable reply from a background matchNotebook call.
type pickerMatchMsg struct {
	Instance, Generation, Revision uint64
	Scope, Query, Order            string
	Matches                        []notebookMatch
	Total                          int
	Err                            error
}

// pickerModeQuery splits an unquoted leading palette marker from its query.
// A leading double quote makes #, >, @ and : literal search text. Dialog
// palettes ignore markers and keep their finite action list.
func pickerModeQuery(raw string) (rune, string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return 0, ""
	}
	first, _ := utf8.DecodeRuneInString(trimmed)
	if first == '"' {
		return 0, trimmed
	}
	switch first {
	case '#', '>', '@', ':':
		return first, strings.TrimSpace(strings.TrimPrefix(trimmed, string(first)))
	}
	return 0, trimmed
}

func (m *Model) cancelPickerWork() {
	if m.picker.cancel != nil {
		m.picker.cancel()
		m.picker.cancel = nil
	}
}

// queuePickerCmd stores a command produced by a state hook (such as a snapshot
// refresh) so Update can batch it before returning to Bubble Tea.
func (m *Model) queuePickerCmd(cmd tea.Cmd) {
	if cmd != nil {
		m.picker.queued = append(m.picker.queued, cmd)
	}
}

func (m *Model) takeQueuedPickerCmds() tea.Cmd {
	if len(m.picker.queued) == 0 {
		return nil
	}
	cmds := m.picker.queued
	m.picker.queued = nil
	return tea.Batch(cmds...)
}

func (m *Model) closePickerState() {
	p := &m.picker
	m.cancelPickerWork()
	p.active = false
	p.dialog = false
	p.pending = false
	p.generation++
	p.instance++
	p.matches = nil
	p.total = 0
	p.err = nil
	p.matched = false
	p.matchedQuery = ""
	p.matchedScope = ""
	p.refreshKey = ""
	p.refreshKeyValid = false
	p.refreshKeyPending = false
	p.stale = false
	p.explicit = false
	p.query = ""
	p.scopeHit = pickerScopeHit{}
}

// capturePickerRefreshSelection records the highlighted item before a
// snapshot mutation. Reconstructing the key afterwards can read shifted Recent
// and Notes rows after the source notes or recents have already changed.
func (m *Model) capturePickerRefreshSelection() {
	p := &m.picker
	if !p.active || m.Overlay != "command" || p.dialog || p.mode != 0 {
		return
	}
	key, ok := m.pickerSelectedItemKey()
	p.refreshKey, p.refreshKeyValid, p.refreshKeyPending = key, ok, true
}

// initPicker resets the transient picker state for a fresh invocation. The
// picker instance changes on every open so replies from an earlier invocation
// can never apply.
func (m *Model) initPicker(kind pickerKind, scope string, dialog bool) {
	p := &m.picker
	m.cancelPickerWork()
	p.instance++
	p.generation++
	p.active = true
	p.dialog = dialog
	p.kind = kind
	p.mode = 0
	p.scope = scope
	p.query = ""
	p.pending = false
	p.matches = nil
	p.total = 0
	p.err = nil
	p.matched = false
	p.matchedQuery = ""
	p.matchedScope = ""
	p.refreshKey = ""
	p.refreshKeyValid = false
	p.refreshKeyPending = false
	p.explicit = false
	p.stale = false
	p.cause = pickerCauseQuery
	p.scopeHit = pickerScopeHit{}
	if kind == pickerNotebook && scope != allGroupKey {
		p.empty = normalizeTreeSort(m.Config.TUI.TreeSort)
	} else if kind == pickerNotebook {
		p.empty = notebookOrderModified
	} else {
		p.empty = normalizeTreeSort(m.Config.TUI.TreeSort)
	}
	p.typed = notebookOrderBest
	p.order = p.empty
}

// openNotebookPicker opens the unified notes picker for an all-notes or group
// scope. scope is a tree group key: allGroupKey, untaggedGroupKey or a tag key.
func (m *Model) openNotebookPicker(scope string) {
	if scope == "" {
		scope = allGroupKey
	}
	m.setOverlay("command")
	m.CommandSelection = 0
	m.DialogMessage = ""
	m.CommandPrompt = textinputPrompt("› ", "Search notes")
	m.initPicker(pickerNotebook, scope, false)
	m.queuePickerCmd(m.requestPickerMatch(false, true, pickerCauseQuery))
}

// openGroupPicker opens the picker scoped to a tree group row.
func (m *Model) openGroupPicker(row treeRow) {
	if !row.Root {
		return
	}
	m.SelectedTag, m.SelectedTagKey = row.Tag, row.Key
	m.openNotebookPicker(row.Key)
}

func (m *Model) pickerScopeChip() string {
	switch m.picker.scope {
	case "", allGroupKey:
		return ""
	case untaggedGroupKey:
		return "[Untagged ×]"
	default:
		return "[#" + strings.TrimPrefix(m.picker.scope, "tag:") + " ×]"
	}
}

// removePickerScope widens a scoped picker back to all notes while keeping the
// typed query. Backspace on an empty query and clicking the × chip both use it.
func (m *Model) removePickerScope() tea.Cmd {
	p := &m.picker
	if !p.active || p.dialog || p.kind != pickerNotebook || p.scope == allGroupKey || p.scope == "" {
		return nil
	}
	p.scope = allGroupKey
	p.empty = notebookOrderModified
	// Keep typed/empty order state for the current picker; the new scope uses
	// the all-notes default when its query is empty.
	return m.requestPickerMatch(false, true, pickerCauseQuery)
}

// pickerSnapshotChanged refreshes the picker after the tree snapshot changes.
// Selection is retained by ID when possible; if a refresh removed the
// highlighted note the picker requires a fresh choice before opening anything.
func (m *Model) pickerSnapshotChanged() {
	p := &m.picker
	if !p.active || m.Overlay != "command" || p.dialog {
		return
	}
	if p.revision == m.snapshotRevision {
		return
	}
	if p.mode != 0 {
		p.revision = m.snapshotRevision
		return
	}
	cmd := m.requestPickerMatch(false, false, pickerCauseRefresh)
	m.queuePickerCmd(cmd)
}

// pickerPromptChanged is called after any edit of the overlay prompt.
func (m *Model) pickerPromptChanged(resetSelection bool) tea.Cmd {
	p := &m.picker
	if !p.active {
		return nil
	}
	if resetSelection {
		m.CommandSelection = 0
		p.explicit = false
		p.stale = false
	}
	if p.dialog {
		m.cancelPickerWork()
		p.generation++
		p.pending = false
		return nil
	}
	mode, _ := pickerModeQuery(m.CommandPrompt.Value())
	wasMode := p.mode
	p.mode = mode
	if resetSelection && !p.stale {
		m.DialogMessage = ""
	}
	if mode != 0 {
		if wasMode != mode || p.pending {
			m.cancelPickerWork()
			p.generation++
		}
		p.pending = false
		p.err = nil
		p.query = ""
		return nil
	}
	return m.requestPickerMatch(true, resetSelection, pickerCauseQuery)
}

// requestPickerMatch starts metadata sorting synchronously for an empty query
// or schedules a debounced background full-text match for a typed query.
func (m *Model) requestPickerMatch(debounce bool, resetSelection bool, cause pickerResultCause) tea.Cmd {
	p := &m.picker
	m.cancelPickerWork()
	p.generation++
	if resetSelection {
		m.CommandSelection = 0
		p.explicit = false
		p.stale = false
		p.refreshKey = ""
		p.refreshKeyValid = false
		p.refreshKeyPending = false
		p.cause = pickerCauseQuery
		if m.DialogMessage != "" {
			m.DialogMessage = ""
		}
		if m.Message == pickerLeaderTargetHint {
			m.Message = ""
		}
	} else if !p.pending {
		// Keep the in-flight request's cause: a sort during a pending query or
		// snapshot refresh must not turn a removed highlight into a silent
		// fallback selection when that reply arrives.
		p.cause = cause
	}
	if !p.active || m.Overlay != "command" || p.dialog {
		p.pending = false
		return nil
	}
	if p.mode != 0 {
		p.pending = false
		p.query = ""
		return nil
	}
	_, rawQuery := pickerModeQuery(m.CommandPrompt.Value())
	query := strings.TrimSpace(rawQuery)
	typed := len(notebookTerms(query)) > 0
	order := p.empty
	if typed {
		order = p.typed
	}
	p.order = order
	p.query = query
	// Changing only the order for the same query and snapshot reuses the
	// cached matches and sorts them with the shared comparators, so Ctrl+R
	// never rescans note bodies.
	if cause == pickerCauseOrder && !p.pending && p.matched && p.matchedQuery == query &&
		p.matchedScope == p.scope && p.matchedAtRev == m.snapshotRevision {
		reordered := append([]notebookMatch(nil), p.matches...)
		sortNotebookMatches(reordered, p.order)
		generation := p.generation
		p.revision = m.snapshotRevision
		m.installPickerResults(p.instance, generation, m.snapshotRevision, reordered, p.total, nil, pickerCauseOrder)
		return nil
	}
	p.revision = m.snapshotRevision
	if !typed {
		p.pending = false
		p.err = nil
		matches, total, err := matchNotebook(m.Context, m.Notes, p.scope, "", p.order)
		m.installPickerResults(p.instance, p.generation, m.snapshotRevision, matches, total, err, p.cause)
		return nil
	}
	p.pending = true
	p.err = nil
	if debounce {
		instance, generation := p.instance, p.generation
		return tea.Tick(pickerDebounce, func(time.Time) tea.Msg {
			return pickerDueMsg{Instance: instance, Generation: generation}
		})
	}
	return m.startPickerWorker()
}

// startPickerWorker launches matchNotebook on an immutable snapshot copy. The
// worker never reads a Model.
func (m *Model) startPickerWorker() tea.Cmd {
	p := &m.picker
	if !p.active || !p.pending {
		return nil
	}
	m.cancelPickerWork()
	ctx, cancel := context.WithCancel(m.Context)
	p.cancel = cancel
	instance, generation, revision := p.instance, p.generation, p.revision
	notes := append([]notebook.Note(nil), m.Notes...)
	scope, query, order := p.scope, p.query, p.order
	return func() tea.Msg {
		matches, total, err := matchNotebook(ctx, notes, scope, query, order)
		return pickerMatchMsg{
			Instance: instance, Generation: generation, Revision: revision,
			Scope: scope, Query: query, Order: order,
			Matches: matches, Total: total, Err: err,
		}
	}
}

func (m *Model) pickerDue(v pickerDueMsg) tea.Cmd {
	p := &m.picker
	if !p.active || m.Overlay != "command" || p.dialog || !p.pending {
		return nil
	}
	if v.Instance != p.instance || v.Generation != p.generation {
		return nil
	}
	return m.startPickerWorker()
}

func (m *Model) pickerReply(v pickerMatchMsg) {
	p := &m.picker
	if !p.active || m.Overlay != "command" || p.dialog || !p.pending {
		return
	}
	if v.Instance != p.instance || v.Generation != p.generation || v.Revision != m.snapshotRevision || v.Revision != p.revision {
		return
	}
	if v.Scope != p.scope || v.Query != p.query || v.Order != p.order {
		return
	}
	if v.Err != nil && errors.Is(v.Err, context.Canceled) {
		return
	}
	m.installPickerResults(v.Instance, v.Generation, v.Revision, v.Matches, v.Total, v.Err, p.cause)
}

// installPickerResults atomically replaces the stored matches and adjusts the
// highlight. prevKey is read from the old list so order changes and refreshes
// retain the highlighted item whenever it still exists.
func (m *Model) installPickerResults(instance, generation, revision uint64, matches []notebookMatch, total int, err error, cause pickerResultCause) {
	p := &m.picker
	if instance != p.instance || generation != p.generation {
		return
	}
	var prevKey string
	var hadSelection bool
	if cause == pickerCauseRefresh && p.refreshKeyPending {
		prevKey, hadSelection = p.refreshKey, p.refreshKeyValid
		p.refreshKey, p.refreshKeyValid, p.refreshKeyPending = "", false, false
	} else {
		prevKey, hadSelection = m.pickerSelectedItemKey()
		if cause == pickerCauseRefresh {
			p.refreshKey, p.refreshKeyValid, p.refreshKeyPending = "", false, false
		}
	}
	if p.cancel != nil {
		// Release the finished worker's derived context and clear it so the
		// next request starts cleanly.
		p.cancel()
		p.cancel = nil
	}
	p.pending = false
	p.revision = revision
	p.total = total
	p.err = err
	p.matched = err == nil
	p.matchedQuery = p.query
	p.matchedScope = p.scope
	p.matchedAtRev = revision
	if err != nil {
		p.matches = nil
		m.CommandSelection = 0
		p.explicit = false
		p.stale = false
		return
	}
	p.matches = matches
	items := m.pickerItems()
	// A stale highlight stays invalid across re-sorts, Tab, refreshes and
	// changes in result count until the user explicitly moves the highlight
	// or changes the query/scope. Only those fresh actions may select again.
	if p.stale && cause != pickerCauseQuery {
		m.CommandSelection = -1
		return
	}
	find := func(key string) int {
		if key == "" {
			return -1
		}
		for i, item := range items {
			if paletteItemKey(item) == key {
				return i
			}
		}
		return -1
	}
	if cause == pickerCauseRefresh {
		if hadSelection {
			if index := find(prevKey); index >= 0 {
				m.CommandSelection = index
				return
			}
			// The highlighted note disappeared, even if the refresh left zero
			// matches. Keep the guard until the next fresh selection.
			m.CommandSelection = -1
			p.stale = true
			p.explicit = false
			m.DialogMessage = pickerStaleMessage
			return
		}
		if len(items) == 0 || m.CommandSelection < 0 || m.CommandSelection >= len(items) {
			m.CommandSelection = 0
		}
		return
	}
	if len(items) == 0 {
		m.CommandSelection = 0
		p.explicit = false
		return
	}
	switch cause {
	case pickerCauseQuery:
		if p.explicit && hadSelection {
			if index := find(prevKey); index >= 0 {
				m.CommandSelection = index
				return
			}
		}
		m.CommandSelection = 0
		p.explicit = false
		p.stale = false
	case pickerCauseOrder:
		if hadSelection {
			if index := find(prevKey); index >= 0 {
				m.CommandSelection = index
				return
			}
		}
		m.CommandSelection = 0
	}
}

// pickerItems returns the ordered items currently shown by the overlay. It
// only reads stored matches; it never scans note bodies.
func (m *Model) pickerItems() []commandItem {
	p := &m.picker
	if m.Overlay != "command" {
		return nil
	}
	if p.dialog || m.paletteOrigin() != "" {
		return m.matchingCommands(m.dialogPaletteCommands(m.paletteOrigin()), m.CommandPrompt.Value())
	}
	if !p.active {
		return m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value())
	}
	if p.kind == pickerNotebook && p.mode == 0 {
		return m.notebookNoteItems()
	}
	if p.kind == pickerGeneral && p.mode == 0 {
		return m.generalPaletteItems()
	}
	return m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value())
}

// generalPaletteItems keeps command, suggestion and tag matching on the
// existing relevance sort while presenting all note hits in one Notes
// section whose order is the matcher's order (Best match, Newest or A–Z).
func (m *Model) generalPaletteItems() []commandItem {
	raw := m.CommandPrompt.Value()
	_, query := pickerModeQuery(raw)
	typed := strings.TrimSpace(query) != ""
	catalog := m.paletteCommands()
	others := make([]commandItem, 0, len(catalog))
	var notes []commandItem
	for _, item := range catalog {
		if item.kind == paletteNoteItem {
			if !item.stale {
				notes = append(notes, item)
			}
			continue
		}
		others = append(others, item)
	}
	matched := m.matchingCommands(others, raw)
	if typed {
		return append(matched, notes...)
	}
	var recent, plainNotes []commandItem
	for _, item := range notes {
		if item.section == "Recent" {
			recent = append(recent, item)
		} else {
			plainNotes = append(plainNotes, item)
		}
	}
	result := append([]commandItem(nil), recent...)
	noteRank := paletteSectionRank(commandItem{section: "Notes"}, false)
	for _, item := range matched {
		if paletteSectionRank(item, false) > noteRank {
			result = append(result, plainNotes...)
			plainNotes = nil
		}
		result = append(result, item)
	}
	return append(result, plainNotes...)
}

func (m *Model) pickerSelectedItemKey() (string, bool) {
	items := m.pickerItems()
	if len(items) == 0 || m.CommandSelection < 0 || m.CommandSelection >= len(items) {
		return "", false
	}
	return paletteItemKey(items[m.CommandSelection]), true
}

// pickerNoteItems converts the stored matches into note rows without touching
// note bodies.
func (m *Model) notebookNoteItems() []commandItem {
	p := &m.picker
	matches := p.matches
	items := make([]commandItem, 0, len(matches))
	for index, match := range matches {
		items = append(items, commandItem{
			kind:       paletteNoteItem,
			label:      match.Note.Title,
			noteID:     match.Note.ID,
			secondary:  match.Snippet,
			completion: match.Note.ID,
			group:      paletteNotes,
			order:      index,
			rank:       match.Rank,
			matchScore: len(matches) - index,
			recent:     1,
			section:    "Notes",
			notebook:   &match,
		})
	}
	return items
}

// pickerSortAllowed reports whether Ctrl+R may reorder the current list.
func (m *Model) pickerSortAllowed() bool {
	p := &m.picker
	if !p.active || p.dialog || m.paletteOrigin() != "" || p.mode != 0 {
		return false
	}
	if p.kind == pickerNotebook {
		return true
	}
	// In the general palette Ctrl+R applies to the notes section only.
	return len(p.matches) > 0 || p.pending || p.query != ""
}

func (m *Model) cyclePickerSort() tea.Cmd {
	p := &m.picker
	if !m.pickerSortAllowed() {
		return nil
	}
	typed := len(notebookTerms(p.query)) > 0
	if typed {
		switch p.typed {
		case notebookOrderBest:
			p.typed = notebookOrderModified
		case notebookOrderModified:
			p.typed = notebookOrderTitle
		default:
			p.typed = notebookOrderBest
		}
	} else {
		if p.empty == notebookOrderModified {
			p.empty = notebookOrderTitle
		} else {
			p.empty = notebookOrderModified
		}
	}
	return m.requestPickerMatch(false, false, pickerCauseOrder)
}

// clearPickerLeaderHint removes the transient safe-target hint once the user
// makes a fresh selection or opens/reveals the highlighted note.
func (m *Model) clearPickerLeaderHint() {
	if m.DialogMessage == pickerLeaderTargetHint {
		m.DialogMessage = ""
	}
	if m.Message == pickerLeaderTargetHint {
		m.Message = ""
	}
}

// setPickerSelection installs the highlight and clears stale-selection or
// safe-target notices because the user has now made a fresh choice.
func (m *Model) setPickerSelection(selection int) {
	m.clearPickerLeaderHint()
	m.CommandSelection = selection
	m.picker.explicit = true
	if m.picker.stale {
		m.picker.stale = false
		if m.DialogMessage == pickerStaleMessage {
			m.DialogMessage = ""
		}
	}
}

// movePickerSelection moves the highlight by delta items. Headings and empty
// rows are not items, so every move skips them. Single-step keys wrap; wheel
// and page movements clamp.
func (m *Model) movePickerSelection(delta int, wrap bool) {
	items := len(m.pickerItems())
	if items == 0 {
		m.setPickerSelection(0)
		return
	}
	selection := m.CommandSelection
	if selection < 0 || selection >= items {
		if delta >= 0 {
			selection = 0
		} else {
			selection = items - 1
		}
	} else if wrap {
		selection = (selection + delta) % items
		if selection < 0 {
			selection += items
		}
	} else {
		selection = min(max(selection+delta, 0), items-1)
	}
	m.setPickerSelection(selection)
}

func (m *Model) pickerMovePage(direction int) {
	if len(m.pickerItems()) == 0 {
		return
	}
	step := max(1, m.commandPaletteHeight()-7)
	if direction < 0 {
		step = -step
	}
	m.movePickerSelection(step, false)
}

// pickerBusy reports whether Enter or Ctrl+T must wait for current results.
func (m *Model) pickerBusy() bool {
	p := &m.picker
	return p.active && (p.pending || p.stale || m.CommandSelection < 0)
}

// pickerSnapshotNote revalidates a selected note ID against the latest
// canonical snapshot.
func (m *Model) pickerSnapshotNote(id string) (notebook.Note, bool) {
	for _, note := range m.Notes {
		if note.ID == id {
			return note, true
		}
	}
	return notebook.Note{}, false
}

// pickerMissingSelection invalidates the highlight when its note vanished from
// the latest snapshot so Enter and reveal cannot act on a stale target.
func (m *Model) pickerMissingSelection(id string) {
	m.picker.pending = false
	m.picker.stale = true
	m.CommandSelection = -1
	m.DialogMessage = "Note is no longer in the notebook: " + termtext.Line(id)
}

// pickerOpenNote handles Enter on a highlighted note row.
func (m *Model) pickerOpenNote(id string) tea.Cmd {
	if m.pickerBusy() || id == "" {
		return nil
	}
	if m.picker.pending {
		return nil
	}
	if _, ok := m.pickerSnapshotNote(id); !ok {
		m.pickerMissingSelection(id)
		return nil
	}
	m.clearPickerLeaderHint()
	if m.Active != nil && m.Active.ID == id {
		m.closeOverlay()
		m.focus("editor")
		return nil
	}
	originFocus := m.Focus
	m.closeOverlay()
	// Revalidate after any nested close (for example from a dialog origin).
	if m.Overlay != "" && m.Overlay != "command" && originFocus == "" {
		return nil
	}
	return m.openAfterSave(id)
}

// pickerRevealNote selects the highlighted note in the tree without opening
// it, expanding the scoped group (or All notes) and focusing the tree.
func (m *Model) pickerRevealNote(id string) tea.Cmd {
	if m.pickerBusy() || m.picker.pending || id == "" {
		return nil
	}
	note, ok := m.pickerSnapshotNote(id)
	if !ok {
		m.pickerMissingSelection(id)
		return nil
	}
	m.clearPickerLeaderHint()
	scope := allGroupKey
	if m.picker.kind == pickerNotebook && m.picker.scope != "" && m.picker.scope != allGroupKey && noteInTagKey(note, m.picker.scope) {
		// Use the scoped group only when it still exists in the tree.
		for _, row := range m.Rows {
			if row.Root && row.Key == m.picker.scope {
				scope = m.picker.scope
				break
			}
		}
	}
	m.closeOverlay()
	if m.Expanded == nil {
		m.Expanded = make(map[string]bool)
	}
	m.Expanded[scope] = true
	m.SelectedTag, m.SelectedTagKey = treeStateTag(scope), scope
	if scope == allGroupKey {
		m.SelectedTag = "all"
	}
	m.rebuildRows()
	found := false
	for i, row := range m.Rows {
		if !row.Root && row.ID == id && row.Key == scope {
			m.Selected = i
			found = true
			break
		}
	}
	if !found {
		// The note may have left the scoped group between snapshot update and
		// reveal. Fall back to All notes rather than selecting a wrong row.
		m.Expanded[allGroupKey] = true
		m.SelectedTag, m.SelectedTagKey = "all", allGroupKey
		m.rebuildRows()
		for i, row := range m.Rows {
			if !row.Root && row.ID == id && row.Key == allGroupKey {
				m.Selected = i
				found = true
				break
			}
		}
	}
	m.focus("tree")
	if !found {
		m.Message = "Could not reveal " + termtext.Line(id)
	}
	return nil
}
