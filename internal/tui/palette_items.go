//go:build !plan9

package tui

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"time"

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
// in-memory snapshot. It deliberately never scans note content beyond the
// active note's headings; the all-notes search pane remains the full-text
// search surface.
func (m *Model) paletteContentItems() []commandItem {
	var items []commandItem
	recentIDs := m.paletteRecentNoteIDs()
	recentIndex := make(map[string]int, len(recentIDs))
	for i, id := range recentIDs {
		if i >= 5 {
			break
		}
		recentIndex[id] = i
	}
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
			recentIndex = make(map[string]int, len(recentIDs))
			for i, id := range recentIDs {
				if i >= 5 {
					break
				}
				recentIndex[id] = i
			}
		}
	}
	now := time.Now()
	for order, note := range m.Notes {
		item := commandItem{
			kind:       paletteNoteItem,
			label:      note.Title,
			noteID:     note.ID,
			secondary:  paletteNoteSecondary(note, now),
			completion: note.ID,
			group:      paletteNotes,
			order:      order,
			recent:     1,
		}
		if recent, ok := recentIndex[note.ID]; ok {
			item.section = "Recent"
			item.recent = 0
			item.order = recent
		} else {
			item.section = "Notes"
		}
		items = append(items, item)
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
	prefix, _ := palettePrefix(strings.TrimSpace(m.CommandPrompt.Value()))
	if prefix == '@' && m.Active != nil {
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

func paletteNoteSecondary(note notebook.Note, now time.Time) string {
	parts := make([]string, 0, 2)
	if note.Category != "" && note.Category != "." {
		parts = append(parts, note.Category)
	}
	if !note.ModifiedAt.IsZero() {
		parts = append(parts, paletteRelativeTime(now.Sub(note.ModifiedAt)))
	}
	return strings.Join(parts, " · ")
}

func paletteRelativeTime(age time.Duration) string {
	if age < 0 {
		age = 0
	}
	switch {
	case age < time.Minute:
		return "now"
	case age < time.Hour:
		return fmt.Sprintf("%dm ago", int(age/time.Minute))
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(age/time.Hour))
	case age < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(age/(24*time.Hour)))
	case age < 30*24*time.Hour:
		return fmt.Sprintf("%dw ago", int(age/(7*24*time.Hour)))
	case age < 365*24*time.Hour:
		return fmt.Sprintf("%dmo ago", int(age/(30*24*time.Hour)))
	default:
		return fmt.Sprintf("%dy ago", int(age/(365*24*time.Hour)))
	}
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
