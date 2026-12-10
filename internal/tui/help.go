//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
)

// shortcutHelpRow is the renderer-neutral representation of one help row.
// Action rows are generated from the registry; reference, difference and
// settings rows use the same shape so the filter and column layout do not
// need a second path.
type shortcutHelpRow struct {
	ActionID    string
	Group       string
	Keys        string
	Label       string
	Description string
	Aliases     string
	Available   bool
}

type shortcutHelpSection struct {
	Title string
	Rows  []shortcutHelpRow
}

type shortcutHelpDocument struct {
	Legend   string
	Footer   string
	Empty    string
	Sections []shortcutHelpSection
}

// shortcutHelpCell is ready for a view to style and join. Heading cells are
// never dimmed; unavailable action rows are rendered with the muted/dim style
// by the caller.
type shortcutHelpCell struct {
	Text      string
	Heading   bool
	Available bool
}

// shortcutHelpState is the small state machine needed by the help overlay.
// Filtering becomes active after `/`; normal navigation remains available
// before and after a filter.
type shortcutHelpState struct {
	Query     string
	Offset    int
	Filtering bool
}

type shortcutHelpEvent uint8

const (
	shortcutHelpNoop shortcutHelpEvent = iota
	shortcutHelpChanged
	shortcutHelpClose
)

// update consumes the normalized key name and the key's text. It deliberately
// does not know about Model or tea messages, so the same behavior is usable by
// the overlay, headless tests and future mouse/search integration.
func (s shortcutHelpState) update(key, text string, total, window int) (shortcutHelpState, shortcutHelpEvent) {
	if window < 1 {
		window = 1
	}
	s.Offset = clampHelpOffset(s.Offset, total, window)
	if s.Filtering {
		switch key {
		case "esc", "ctrl+c":
			if s.Query != "" {
				s.Query = ""
				s.Filtering = false
				s.Offset = 0
				return s, shortcutHelpChanged
			}
			return s, shortcutHelpClose
		case "enter":
			s.Filtering = false
			return s, shortcutHelpChanged
		case "backspace", "ctrl+h":
			if s.Query == "" {
				return s, shortcutHelpNoop
			}
			_, size := utf8.DecodeLastRuneInString(s.Query)
			s.Query = s.Query[:len(s.Query)-size]
			s.Offset = 0
			return s, shortcutHelpChanged
		case "up", "ctrl+k":
			s.Offset = max(0, s.Offset-1)
			return s, shortcutHelpChanged
		case "down", "ctrl+j":
			s.Offset = min(max(0, total-window), s.Offset+1)
			return s, shortcutHelpChanged
		}
		if text != "" && !strings.ContainsRune("\x00\x1b\r\n", []rune(text)[0]) {
			s.Query += text
			s.Offset = 0
			return s, shortcutHelpChanged
		}
		return s, shortcutHelpNoop
	}

	switch key {
	case "/":
		s.Filtering = true
		s.Offset = 0
		return s, shortcutHelpChanged
	case "esc", "ctrl+c", "enter", "?":
		return s, shortcutHelpClose
	case "j", "down":
		s.Offset = min(max(0, total-window), s.Offset+1)
		return s, shortcutHelpChanged
	case "k", "up":
		s.Offset = max(0, s.Offset-1)
		return s, shortcutHelpChanged
	case "ctrl+f", "pgdn":
		s.Offset = min(max(0, total-window), s.Offset+max(1, window))
		return s, shortcutHelpChanged
	case "ctrl+b", "pgup":
		s.Offset = max(0, s.Offset-max(1, window))
		return s, shortcutHelpChanged
	case "g", "home":
		s.Offset = 0
		return s, shortcutHelpChanged
	case "G", "end":
		s.Offset = max(0, total-window)
		return s, shortcutHelpChanged
	}
	return s, shortcutHelpNoop
}

func clampHelpOffset(offset, total, window int) int {
	return min(max(0, offset), max(0, total-max(1, window)))
}

// shortcutHelpDocument builds the generated action sections followed by the
// intentionally hand-written Vim grammar, the planned differences table and
// the settings bindings. Actions remain in registry order, with groups kept
// in first-seen order so help is deterministic and easy to compare in tests.
func (m *Model) shortcutHelpDocument() shortcutHelpDocument {
	doc := shortcutHelpDocument{
		Legend: "Dimmed actions are unavailable in the current pane or mode.",
		Footer: "Esc closes help · j/k scroll · Ctrl+F/B page · / filter",
	}
	context, flavor := shortcutHelpContext(m)
	groupIndex := map[string]int{}
	for _, action := range Actions() {
		index, ok := groupIndex[action.Group]
		if !ok {
			index = len(doc.Sections)
			groupIndex[action.Group] = index
			doc.Sections = append(doc.Sections, shortcutHelpSection{Title: action.Group})
		}
		row := shortcutHelpRow{
			ActionID:    action.ID,
			Group:       action.Group,
			Keys:        KeyLabels(action.Keys),
			Label:       action.Label,
			Description: action.Description,
			Available:   actionAvailableForHelp(action, m, context, flavor),
		}
		if len(action.Commands) > 0 {
			aliases := make([]string, len(action.Commands))
			for i, command := range action.Commands {
				aliases[i] = ":" + command
			}
			row.Aliases = strings.Join(aliases, " / ")
		}
		doc.Sections[index].Rows = append(doc.Sections[index].Rows, row)
	}
	doc.Sections = append(doc.Sections, shortcutHelpReferenceSections()...)
	doc.Sections = append(doc.Sections, shortcutHelpDifferences(), shortcutHelpSettings())
	return doc
}

func shortcutHelpContext(m *Model) (ActionContext, string) {
	if m == nil {
		return ContextNormal, FlavorVim
	}
	focus, searchMode, flavor := m.Focus, m.SearchMode, m.Flavor
	mode := ""
	if m.Editor != nil {
		mode = m.Editor.Mode
	}
	// Opening help preserves the context underneath it in OverlayStack. This
	// avoids dimming every action merely because the help dialog itself is open.
	if m.Overlay == "help" && len(m.OverlayStack) > 0 {
		frame := m.OverlayStack[len(m.OverlayStack)-1]
		if frame.Overlay == "" || frame.Overlay == "help" {
			focus, searchMode, flavor, mode = frame.Focus, frame.SearchMode, frame.Flavor, frame.EditorMode
		} else {
			return ContextDialog, frame.Flavor
		}
	}
	switch focus {
	case "tree":
		return ContextTree, flavor
	case "search":
		if searchMode == "INPUT" {
			return ContextSearchInput, flavor
		}
		return ContextSearchNavigation, flavor
	case "editor":
		switch mode {
		case "INSERT":
			return ContextInsert, flavor
		case "ENTRY":
			return ContextEntry, flavor
		case "COMMAND":
			return ContextCommand, flavor
		case "VISUAL", "VISUAL_LINE", "VISUAL_BLOCK":
			return ContextVisual, flavor
		default:
			return ContextNormal, flavor
		}
	default:
		return ContextNormal, flavor
	}
}

func actionAvailableForHelp(action Action, m *Model, context ActionContext, flavor string) bool {
	if action.Available != nil && !action.Available(m) {
		return false
	}
	for _, binding := range action.Keys {
		if binding.Contexts&context == 0 {
			continue
		}
		if binding.Flavor != "" && binding.Flavor != flavor {
			continue
		}
		return true
	}
	return context == ContextCommand && len(action.Commands) > 0
}

// filterShortcutHelp keeps action/reference rows whose combined searchable
// text matches the same fuzzy ranking used by the palette. Section headings
// survive only when their rows do, and empty queries preserve source order.
func filterShortcutHelp(doc shortcutHelpDocument, query string) shortcutHelpDocument {
	query = strings.TrimSpace(query)
	if query == "" {
		return doc
	}
	filtered := doc
	filtered.Sections = nil
	for _, section := range doc.Sections {
		items := make([]paletteMatchItem, 0, len(section.Rows))
		byKey := make(map[string]shortcutHelpRow, len(section.Rows))
		for i, row := range section.Rows {
			key := row.ActionID
			if key == "" {
				key = fmt.Sprintf("%s:%d", section.Title, i)
			}
			items = append(items, paletteMatchItem{Key: key, Text: strings.Join([]string{row.Keys, row.Label, row.Description, row.Aliases}, " "), Order: i})
			byKey[key] = row
		}
		matches := rankPaletteMatches(query, items)
		if len(matches) == 0 {
			continue
		}
		rows := make([]shortcutHelpRow, 0, len(matches))
		for _, match := range matches {
			rows = append(rows, byKey[match.Item.Key])
		}
		filtered.Sections = append(filtered.Sections, shortcutHelpSection{Title: section.Title, Rows: rows})
	}
	if len(filtered.Sections) == 0 {
		filtered.Empty = "No shortcuts match " + query
	}
	return filtered
}

func shortcutHelpCells(doc shortcutHelpDocument) []shortcutHelpCell {
	cells := []shortcutHelpCell{}
	for _, section := range doc.Sections {
		cells = append(cells, shortcutHelpCell{Text: section.Title, Heading: true, Available: true})
		for _, row := range section.Rows {
			cells = append(cells, shortcutHelpCell{Text: formatShortcutHelpRow(row), Available: row.Available})
		}
	}
	if doc.Empty != "" {
		cells = append(cells, shortcutHelpCell{Text: doc.Empty, Heading: true, Available: true})
	}
	return cells
}

// renderShortcutHelp is the small view hook for the generated help body. The
// legend is kept outside the columns so it appears once above every column;
// terminalWidth controls the plan's 120/170 column breakpoints while
// contentWidth is the actual width available inside the centered panel.
func (m *Model) renderShortcutHelp(doc shortcutHelpDocument, terminalWidth, contentWidth int) string {
	legend := m.textStyle(m.palette().Muted, m.panelBackground()).Render(doc.Legend)
	cells := shortcutHelpCells(doc)
	columns := shortcutHelpColumns(cells, terminalWidth)
	if len(columns) == 0 {
		return legend
	}
	columnWidth := max(1, (contentWidth-2*(len(columns)-1))/len(columns))
	columnViews := make([]string, 0, len(columns))
	for _, column := range columns {
		lines := make([]string, 0, len(column))
		for _, cell := range column {
			style := m.textStyle(m.palette().Text, m.panelBackground())
			if cell.Heading {
				style = m.textStyle(m.palette().Accent, m.panelBackground())
				if m.colored() {
					style = style.Bold(true)
				}
			} else if !cell.Available && m.colored() {
				style = style.Faint(true)
			}
			text := clipText(style.Render(cell.Text), columnWidth)
			text += strings.Repeat(" ", max(0, columnWidth-lipgloss.Width(text)))
			lines = append(lines, text)
		}
		columnViews = append(columnViews, strings.Join(lines, "\n"))
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, columnViews...)
	if body == "" {
		return legend
	}
	return legend + "\n\n" + body
}

func formatShortcutHelpRow(row shortcutHelpRow) string {
	text := row.Keys + "  " + row.Label
	if row.Aliases != "" {
		text += "  " + row.Aliases
	}
	if row.Description != "" && row.Description != row.Label {
		text += " — " + row.Description
	}
	return text
}

// shortcutHelpColumns performs column-major layout, as required by the help
// plan. A view can render each returned slice independently and join them
// horizontally without splitting a row between columns.
func shortcutHelpColumns(cells []shortcutHelpCell, width int) [][]shortcutHelpCell {
	columns := 1
	if width >= 170 {
		columns = 3
	} else if width >= 120 {
		columns = 2
	}
	if len(cells) == 0 {
		return [][]shortcutHelpCell{nil}
	}
	rowsPerColumn := (len(cells) + columns - 1) / columns
	result := make([][]shortcutHelpCell, columns)
	for column := range result {
		start := column * rowsPerColumn
		if start >= len(cells) {
			break
		}
		end := min(len(cells), start+rowsPerColumn)
		result[column] = append([]shortcutHelpCell(nil), cells[start:end]...)
	}
	return result
}

func helpKeyAlternatives(keys ...string) string {
	labels := make([]string, 0, len(keys))
	for _, key := range keys {
		labels = append(labels, keyLabel(key))
	}
	return strings.Join(labels, " / ")
}

func shortcutHelpReferenceSections() []shortcutHelpSection {
	row := func(keys []string, label string) shortcutHelpRow {
		return shortcutHelpRow{Keys: helpKeyAlternatives(keys...), Label: label, Available: true}
	}
	return []shortcutHelpSection{
		{Title: "Vim NORMAL", Rows: []shortcutHelpRow{
			row([]string{"h", "j", "k", "l", "w", "b", "e", "W", "B", "E", "0", "^", "$", "gg", "G"}, "motions and line edges"),
			row([]string{"ctrl+f", "ctrl+b", "ctrl+d", "ctrl+u"}, "page and half-page scrolling"),
			row([]string{"zz", "zt", "zb"}, "center, top, or bottom"),
			row([]string{"ctrl+e", "ctrl+y"}, "scroll one row"),
			row([]string{"H", "M", "L"}, "move within the viewport"),
			row([]string{"%", "ge", "gE"}, "match bracket or go to previous word end"),
			row([]string{"{", "}", "+", "-", "_", "enter"}, "paragraph and line starts"),
			row([]string{"ma", "'a", "`a"}, "set or jump to mark a"),
			row([]string{"ctrl+o", "tab"}, "older or newer jump"),
			row([]string{"g;", "g,", "gi"}, "change list and last insert"),
			row([]string{"qa", "q", "@a", "@@"}, "record, stop, or play a macro"),
		}},
		{Title: "Vim EDITS", Rows: []shortcutHelpRow{
			row([]string{"x", "X", "s", "S", "r", "~", "J", "D", "C", "Y", "dd", "dw", "d$", "cc", "cw", "c$", "yy", "yw", "p", "P", "u", "ctrl+r", "."}, "delete, change, yank, put and repeat"),
			row([]string{"i", "a", "I", "A", "o", "O"}, "insert around the cursor"),
			row([]string{"R"}, "enter Replace mode"),
			row([]string{"ciw", "di\"", "dap"}, "edit words, quotes, or paragraphs"),
			row([]string{"gu", "gU", "g~"}, "change case over a motion"),
			row([]string{"ctrl+a", "ctrl+x"}, "increment or decrement a number"),
			row([]string{"gJ"}, "join without adding a space"),
			row([]string{">>", "<<", ">", "<"}, "indent operators and motions"),
		}},
		{Title: "Vim INSERT", Rows: []shortcutHelpRow{
			row([]string{"ctrl+n", "ctrl+p"}, "complete a word"),
			row([]string{"ctrl+v", "ctrl+q"}, "insert the next key literally"),
		}},
		{Title: "Vim VISUAL", Rows: []shortcutHelpRow{
			row([]string{"v", "V", "y", "d", "c", ">", "<", "J", "u", "U", "~", "p", "r", "gv"}, "select, edit and reselect"),
			row([]string{"ctrl+v", "ctrl+q"}, "select a block"),
			row([]string{"I", "A"}, "insert or append across the block"),
		}},
		{Title: "Search and Ex", Rows: []shortcutHelpRow{
			row([]string{"/", "?", "n", "N", "*", "#"}, "search, repeat and search the word"),
			row([]string{"g*", "g#"}, "search for a substring"),
			row([]string{`\zs`, `\ze`}, "set match boundaries"),
			row([]string{"/plan/e"}, "place the cursor at the match end"),
			row([]string{"f", "F", "t", "T", ";", ",", "gf", "gx"}, "character find, repeat and follow links"),
			row([]string{"ex", ":42", ":$", ":e", ":s", ":noh", ":wq", ":q!"}, "Ex commands and ranges"),
		}},
		{Title: "Traditional", Rows: []shortcutHelpRow{
			row([]string{"ctrl+a", "ctrl+e", "ctrl+k", "ctrl+u"}, "line edges and cut/uncut"),
			row([]string{"esc", "i", "enter"}, "switch between ENTRY and COMMAND"),
			row([]string{"ctrl+v", "tab", "ctrl+c"}, "quote a key, insert a tab or cancel"),
		}},
	}
}

func shortcutHelpDifferences() shortcutHelpSection {
	rows := []shortcutHelpRow{
		{Keys: keyLabel("ctrl+g"), Label: "Leader in every mode", Description: "Vim uses Ctrl+G for position and undo commands; Notes keeps one leader key everywhere", Available: true},
		{Keys: keyLabel("ctrl+s"), Label: "Save", Description: "Vim leaves this key unused or reserves it for LSP signature help", Available: true},
		{Keys: helpKeyAlternatives("tab", "shift+tab"), Label: "Pane shortcuts outside the editor", Description: "Vim Normal uses Tab to jump forward. Use Ctrl+W w to change panes.", Available: true},
		{Keys: helpKeyAlternatives(":new", ":tags", ":find"), Label: "Notes actions", Description: "These commands are useful Notes actions instead of Vim's new window, tag stack and error", Available: true},
	}
	return shortcutHelpSection{Title: "Differences from Vim", Rows: rows}
}

func shortcutHelpSettings() shortcutHelpSection {
	rows := make([]shortcutHelpRow, 0, len(settingsBindings))
	for _, binding := range settingsBindings {
		keys := strings.Split(binding.Sequence, ",")
		for i := range keys {
			keys[i] = keyLabel(strings.TrimSpace(keys[i]))
		}
		rows = append(rows, shortcutHelpRow{Keys: strings.Join(keys, " / "), Label: binding.Action, Description: binding.Description, Available: true})
	}
	return shortcutHelpSection{Title: "Settings", Rows: rows}
}
