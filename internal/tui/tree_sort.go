//go:build !plan9

package tui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

const (
	treeSortTitle    = "title"
	treeSortModified = "modified"

	// treeSortFinishSelection is shown when a sort is requested while a
	// positional tree range is active; reordering then would change its notes.
	treeSortFinishSelection = "Finish the visual selection before sorting (Esc cancels)"
	// treeSelectionCleared is shown when a refresh/reorder cannot keep the
	// exact rows a visual range covered, or the range no longer resolves.
	treeSelectionCleared = "Visual selection cleared after tree rows changed"
)

// normalizeTreeSort maps saved and picker order strings onto the two sidebar
// orders. Anything other than "modified" uses the default A–Z title order.
func normalizeTreeSort(order string) string {
	if order == treeSortModified {
		return treeSortModified
	}
	return treeSortTitle
}

// treeSortLabel is the user-facing name of a sidebar order.
func treeSortLabel(order string) string {
	if normalizeTreeSort(order) == treeSortModified {
		return "Newest"
	}
	return "Title A–Z"
}

// noteLess is the single comparator for sidebar groups and the picker's
// explicit A–Z and Newest orders. A–Z compares case-folded titles and then
// stable note IDs. Newest compares the full modification instant descending,
// then folded title and ID ascending; missing timestamps sort last.
func noteLess(a, b notebook.Note, order string) bool {
	if normalizeTreeSort(order) == treeSortModified {
		aMissing, bMissing := a.ModifiedAt.IsZero(), b.ModifiedAt.IsZero()
		if aMissing != bMissing {
			return !aMissing
		}
		if !aMissing && !a.ModifiedAt.Equal(b.ModifiedAt) {
			return a.ModifiedAt.After(b.ModifiedAt)
		}
	}
	if left, right := strings.ToLower(a.Title), strings.ToLower(b.Title); left != right {
		return left < right
	}
	return a.ID < b.ID
}

// buildSortedTreeRows builds the sidebar without any global query filter.
// Built-in groups come first, followed by alphabetical tag paths with the
// existing nested indentation. Expanded branches list notes from one sorted
// copy, leaving the canonical snapshot untouched so a note in several
// expanded groups appears under each without consuming it in another branch.
func buildSortedTreeRows(notes []notebook.Note, expanded map[string]bool, order string) []treeRow {
	counts, untagged := notebook.TagTree(notes)
	keys := make([]string, 0, len(counts))
	for tag := range counts {
		keys = append(keys, tag)
	}
	sort.Strings(keys)
	sorted := make([]notebook.Note, len(notes))
	copy(sorted, notes)
	sort.SliceStable(sorted, func(i, j int) bool {
		return noteLess(sorted[i], sorted[j], order)
	})
	rows := make([]treeRow, 0, len(sorted)+len(keys)+2)
	addRoot := func(tag, key, label string) {
		if expanded[key] {
			label = "▾ " + label
		} else {
			label = "▸ " + label
		}
		rows = append(rows, treeRow{Label: label, Tag: tag, Key: key, Root: true})
		if !expanded[key] {
			return
		}
		for _, note := range sorted {
			if noteInTagKey(note, key) {
				rows = append(rows, treeRow{Label: "  " + note.Title, ID: note.ID, Tag: tag, Key: key})
			}
		}
	}
	addRoot("all", allGroupKey, fmt.Sprintf("All notes (%d)", len(notes)))
	addRoot("untagged", untaggedGroupKey, fmt.Sprintf("Untagged (%d)", untagged))
	for _, tag := range keys {
		label := fmt.Sprintf("#%s (%d)", tag, counts[tag])
		if strings.Contains(tag, "/") {
			label = strings.Repeat("  ", strings.Count(tag, "/")+1) + label
		}
		addRoot(tag, actualTagKey(tag), label)
	}
	return rows
}

func treeRowIdentity(row treeRow) string {
	if row.Root {
		return "root\x00" + row.Key
	}
	return "note\x00" + row.Key + "\x00" + row.ID
}

func treeRowIdentityCounts(rows []treeRow) map[string]int {
	counts := make(map[string]int, len(rows))
	for _, row := range rows {
		counts[treeRowIdentity(row)]++
	}
	return counts
}

func treeRowIndex(rows []treeRow, target treeRow) int {
	for i, row := range rows {
		if row.ID == target.ID && row.Key == target.Key && row.Root == target.Root {
			return i
		}
	}
	return -1
}

// applyTreeRows installs a new sidebar snapshot while keeping logical
// selection. A selected note stays in the same group when it is still listed
// there; when it leaves the group its heading is preferred, then the closest
// surviving row. An active visual range is positional, so it is kept only
// when the same rows remain highlighted; otherwise it is canceled with a
// visible notice instead of silently including different notes.
func (m *Model) applyTreeRows(rows []treeRow) {
	priorIndex := m.Selected
	hadPrior := priorIndex >= 0 && priorIndex < len(m.Rows)
	var prior treeRow
	if hadPrior {
		prior = m.Rows[priorIndex]
	}
	selection := m.treeSelection
	var priorRange map[string]int
	rangeValid := false
	if selection.active {
		if first, last, ok := m.treeSelectionRange(); ok {
			priorRange = treeRowIdentityCounts(m.Rows[first : last+1])
			rangeValid = true
		} else {
			// The active range no longer resolves to its anchor. Clear it here
			// so a stale m.treeSelection can never outlive the rows it covered.
			m.treeSelection = treeSelection{}
			m.Message = treeSelectionCleared
		}
	}

	m.Rows = rows

	if rangeValid {
		anchorIndex := treeRowIndex(rows, selection.anchor)
		currentIndex := -1
		if hadPrior {
			currentIndex = treeRowIndex(rows, prior)
		}
		if anchorIndex >= 0 && currentIndex >= 0 {
			first, last := min(anchorIndex, currentIndex), max(anchorIndex, currentIndex)
			if maps.Equal(priorRange, treeRowIdentityCounts(rows[first:last+1])) {
				m.Selected = currentIndex
				m.treeSelection = treeSelection{anchor: rows[anchorIndex], active: true}
				return
			}
		}
		// Rows moved apart, disappeared, or changed inside the range. Cancel
		// rather than let the same row numbers select different notes.
		m.treeSelection = treeSelection{}
		m.Message = treeSelectionCleared
	}

	if len(rows) == 0 {
		m.Selected = 0
		return
	}
	if hadPrior {
		if index := treeRowIndex(rows, prior); index >= 0 {
			m.Selected = index
			return
		}
		if !prior.Root && prior.Key != "" {
			for i, row := range rows {
				if row.Root && row.Key == prior.Key {
					m.Selected = i
					return
				}
			}
		}
	} else {
		// A fresh sidebar keeps the historic launch cursor on the first note
		// under the built-in all-notes state instead of its heading.
		for i, row := range rows {
			if !row.Root {
				m.Selected = i
				return
			}
		}
	}
	m.Selected = min(max(0, priorIndex), len(rows)-1)
}

// treeSortSavedMsg reports the outcome of a sidebar sort toggle's background
// config write. From and Target carry the order the user toggled between so a
// late reply cannot overwrite a newer choice.
type treeSortSavedMsg struct {
	From, Target string
	Snapshot     config.Snapshot
	Err          error
}

var errTreeSortChangedOutside = errors.New("tui.tree_sort changed outside Notes; reopen Notes or edit it in Settings")

// toggleTreeSort flips the saved tui.tree_sort preference between title A–Z
// and newest modified first. The write is validated and guarded by the stored
// value snapshot; the active order changes only after a successful save, so a
// conflict or failed write retains the previous order and shows the error.
func (m *Model) toggleTreeSort() tea.Cmd {
	if m.treeSelection.active {
		m.Message = treeSortFinishSelection
		return nil
	}
	path := m.Config.Path
	if path == "" {
		m.Message = "Sort change not saved: config path unavailable"
		return nil
	}
	from := normalizeTreeSort(m.Config.TUI.TreeSort)
	target := treeSortModified
	if from == treeSortModified {
		target = treeSortTitle
	}
	ctx := m.Context
	if ctx == nil {
		ctx = context.Background()
	}
	overrides := append([]config.Override(nil), m.Config.Launch...)
	return func() tea.Msg {
		snapshot, err := config.Inspect(path, overrides)
		if err != nil {
			return treeSortSavedMsg{From: from, Target: target, Err: err}
		}
		if normalizeTreeSort(snapshot.Effective.TUI.TreeSort) != from {
			return treeSortSavedMsg{From: from, Target: target, Err: errTreeSortChangedOutside}
		}
		if err := config.ValidateText(path, "tui.tree_sort", target); err != nil {
			return treeSortSavedMsg{From: from, Target: target, Err: err}
		}
		expected := snapshot.Stored["tui.tree_sort"]
		saved, err := config.ChangeContext(ctx, path, "tui.tree_sort", target, false, &expected, overrides)
		return treeSortSavedMsg{From: from, Target: target, Snapshot: saved, Err: err}
	}
}

// treeSortSaved applies a completed toggle. Replies that belong to an older
// order are ignored, and failures keep the current order while showing why.
func (m *Model) treeSortSaved(msg treeSortSavedMsg) tea.Cmd {
	from, target := normalizeTreeSort(msg.From), normalizeTreeSort(msg.Target)
	// A newer result (for example a second toggle or a Settings edit) already
	// moved the active order; never let an earlier reply overwrite it.
	if normalizeTreeSort(m.Config.TUI.TreeSort) != from {
		return nil
	}
	if msg.Err != nil {
		m.Message = "Sort change not saved: " + termtext.Line(msg.Err.Error())
		return nil
	}
	m.applySetting(msg.Snapshot.Effective, "tui.tree_sort")
	m.Message = "Tree sort: " + treeSortLabel(target)
	return nil
}
