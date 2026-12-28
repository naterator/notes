//go:build !plan9

package tui

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"github.com/naterator/notes/pkg/notebook"
)

type paletteItemKind uint8

const (
	paletteCommandItem paletteItemKind = iota
	paletteNoteItem
	paletteTagItem
	paletteHeadingItem
)

// paletteContentItems builds the notebook-backed rows from the model's
// snapshot and the picker's stored match results. It never scans note bodies;
// full-text matching runs in the picker worker.
func (m *Model) paletteContentItems() []commandItem {
	var items []commandItem
	recentIDs := m.paletteRecentNoteIDs()
	known := make(map[string]bool, len(m.Notes))
	for _, note := range m.Notes {
		known[note.ID] = true
	}
	if len(recentIDs) > 0 {
		missing := false
		for _, id := range recentIDs {
			if !known[id] {
				missing = true
				break
			}
		}
		if missing {
			if store := m.paletteRecents(); store != nil {
				_ = store.Prune(func(id string) bool { return known[id] })
			}
			recentIDs = storeRecentIDs(m.paletteRecents())
		}
	}
	recentIndex := make(map[string]int, len(recentIDs))
	for i, id := range recentIDs {
		if i >= 5 {
			break
		}
		if _, seen := recentIndex[id]; !seen {
			recentIndex[id] = i
		}
	}

	p := &m.picker
	_, promptQuery := pickerModeQuery(m.CommandPrompt.Value())
	promptQuery = strings.TrimSpace(promptQuery)
	matches := p.matches
	if !p.active {
		// Direct setOverlay("command") callers (tests and previews) still see
		// a metadata-only note list without triggering a body scan.
		order := normalizeTreeSort(m.Config.TUI.TreeSort)
		if computed, _, err := matchNotebook(m.Context, m.Notes, allGroupKey, "", order); err == nil {
			matches = computed
		}
	}
	staleNotes := p.active && (p.kind != pickerGeneral || p.mode != 0 || !p.matched || p.matchedQuery != promptQuery || p.matchedScope != allGroupKey)
	emptyQuery := promptQuery == ""
	noteItem := func(index int, section string, order int) commandItem {
		match := matches[index]
		return commandItem{
			kind:       paletteNoteItem,
			label:      match.Note.Title,
			noteID:     match.Note.ID,
			secondary:  match.Snippet,
			completion: match.Note.ID,
			group:      paletteNotes,
			order:      order,
			rank:       match.Rank,
			matchScore: len(matches) - index,
			recent:     1,
			section:    section,
			notebook:   &matches[index],
			stale:      staleNotes,
		}
	}
	if emptyQuery {
		seen := make(map[string]bool, len(matches))
		byID := make(map[string]int, len(matches))
		for i := range matches {
			byID[matches[i].Note.ID] = i
		}
		limit := min(5, len(recentIDs))
		for _, id := range recentIDs[:limit] {
			index, ok := byID[id]
			if !ok || seen[id] {
				continue
			}
			seen[id] = true
			items = append(items, noteItem(index, "Recent", recentIndex[id]))
		}
		order := 0
		for i := range matches {
			id := matches[i].Note.ID
			if seen[id] {
				continue
			}
			seen[id] = true
			items = append(items, noteItem(i, "Notes", order))
			order++
		}
	} else {
		for i := range matches {
			items = append(items, noteItem(i, "Notes", i))
		}
	}

	counts, _ := notebook.TagTree(m.Notes)
	tags := make([]string, 0, len(counts))
	for tag := range counts {
		tags = append(tags, tag)
	}
	sort.Strings(tags)
	for order, tag := range tags {
		items = append(items, commandItem{
			kind:       paletteTagItem,
			label:      "#" + tag,
			tag:        tag,
			secondary:  fmt.Sprintf("%d notes", counts[tag]),
			completion: "#" + tag,
			group:      paletteNotebook,
			order:      order,
			section:    "Tags",
			recent:     1,
		})
	}
	if prefix, _ := palettePrefix(strings.TrimSpace(m.CommandPrompt.Value())); prefix == '@' && m.Active != nil {
		note := *m.Active
		if m.Editor != nil {
			// The outline follows the live buffer, including unsaved headings,
			// rather than the last disk snapshot.
			note.Content = []byte(m.Editor.Value())
		}
		items = append(items, paletteHeadingItems(note)...)
	}
	return items
}

func (m *Model) paletteRecentNoteIDs() []string {
	return storeRecentIDs(m.paletteRecents())
}

func storeRecentIDs(store *paletteRecentsStore) []string {
	if store == nil {
		return nil
	}
	return store.RecentNotes()
}

func paletteHeadingItems(note notebook.Note) []commandItem {
	content := note.Content
	if bytes.HasPrefix(content, []byte{0xef, 0xbb, 0xbf}) {
		content = content[3:]
	}
	masked, _ := notebook.MaskFrontMatter(content)
	lines := strings.Split(strings.ReplaceAll(string(masked), "\r\n", "\n"), "\n")
	items := make([]commandItem, 0, 8)
	inFence := false
	for i, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		level, title, ok := paletteATXHeading(raw)
		if !ok && i+1 < len(lines) {
			underline := strings.TrimSpace(lines[i+1])
			switch {
			case underline != "" && strings.Trim(underline, "=") == "":
				level, title, ok = 1, strings.TrimSpace(raw), true
			case underline != "" && strings.Trim(underline, "-") == "":
				level, title, ok = 2, strings.TrimSpace(raw), true
			}
		}
		if !ok || title == "" {
			continue
		}
		items = append(items, commandItem{
			kind:       paletteHeadingItem,
			label:      strings.Repeat("#", level) + " " + title,
			noteID:     note.ID,
			secondary:  fmt.Sprintf("line %d", i+1),
			completion: title,
			group:      paletteNotes,
			line:       i + 1,
			section:    "Headings",
			recent:     1,
			searchText: title,
		})
	}
	return items
}

func paletteATXHeading(raw string) (int, string, bool) {
	line := strings.TrimLeft(raw, " \t")
	level := 0
	for level < len(line) && line[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level == len(line) || (line[level] != ' ' && line[level] != '\t') {
		return 0, "", false
	}
	title := strings.TrimSpace(line[level:])
	if cut := strings.LastIndex(title, " #"); cut >= 0 && strings.Trim(title[cut:], " #") == "" {
		title = strings.TrimSpace(title[:cut])
	}
	return level, title, title != ""
}
