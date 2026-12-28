//go:build !plan9

package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/internal/theme"
)

type commandItem struct {
	action, label, keys, keyHint, commandHint, completion string
	noteID                                                string
	aliases                                               []string
	group, rank, line                                     int
	kind                                                  paletteItemKind
	secondary, detail, tag, searchText, section           string
	matchPositions                                        []int
	matchScore, recent, order, suggested                  int
	remembered                                            bool
}

func (item commandItem) vimHint() string {
	if len(item.aliases) > 0 {
		return ":" + strings.Join(item.aliases, " / :")
	}
	return item.commandHint
}

func primaryHint(hint string) string {
	primary, _, _ := strings.Cut(hint, " / ")
	return primary
}

func (m *Model) openCommandPalette(initial string) {
	m.setOverlay("command")
	m.CommandSelection = 0
	m.commandNotesOnly = false
	m.CommandPrompt = textinput.New()
	m.CommandPrompt.Prompt = "› "
	m.CommandPrompt.Placeholder = "Find a command"
	m.CommandPrompt.SetValue(initial)
	m.CommandPrompt.CursorEnd()
	m.CommandPrompt.Focus()
}

func (m *Model) openNotePalette() {
	m.openCommandPalette("")
	m.commandNotesOnly = true
}

func (m *Model) parsePaletteEx(filter string) ExParseResult {
	raw := strings.TrimSpace(filter)
	if m.paletteOrigin() != "" || !strings.HasPrefix(raw, ":") || raw == ":" {
		return ExParseResult{Kind: ExParsePlain}
	}
	return ParseEx(raw)
}

func (m *Model) matchingCommands(items []commandItem, filter string) []commandItem {
	raw := strings.TrimSpace(filter)
	prefix, query := palettePrefix(raw)
	explicitVim := prefix == ':'
	parsed := m.parsePaletteEx(filter)
	switch parsed.Kind {
	case ExParseCommand, ExParseAddress, ExParseSubstitute:
		item := exPaletteItem(parsed)
		item.kind = paletteCommandItem
		item.detail = "Enter: " + item.label
		return []commandItem{item}
	case ExParseError, ExParseUnsupported:
		return nil
	}
	if m.paletteOrigin() != "" {
		// Dialog palettes are finite action lists, not notebook palettes. Keep
		// their existing behavior and ignore the content prefixes.
		prefix = 0
	}
	remembered := ""
	queryRunes := foldedRunes(query)
	if query != "" {
		if store := m.paletteRecents(); store != nil {
			remembered, _ = store.RememberedPick(raw)
		}
	}
	matches := make([]commandItem, 0, len(items))
	for _, item := range items {
		if !palettePrefixAllows(item, prefix) {
			continue
		}
		if query == "" {
			item.rank = 3
			item.recent = max(1, item.recent)
			matches = append(matches, item)
			continue
		}
		if matched, ok := matchPaletteItemFast(item, query, queryRunes, explicitVim || prefix == 0); ok {
			item = matched
			if remembered != "" && remembered == paletteItemKey(item) {
				item.remembered = true
				item.recent = 0
			} else {
				item.recent = max(1, item.recent)
			}
			matches = append(matches, item)
		}
	}
	slices.SortStableFunc(matches, func(a, b commandItem) int {
		if query == "" {
			if ar, br := paletteSectionRank(a, m.commandNotesOnly), paletteSectionRank(b, m.commandNotesOnly); ar != br {
				return ar - br
			}
			if a.suggested != b.suggested && a.suggested > 0 && b.suggested > 0 {
				return a.suggested - b.suggested
			}
		}
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		if query != "" && a.remembered != b.remembered {
			if a.remembered {
				return -1
			}
			return 1
		}
		if query != "" && a.matchScore != b.matchScore {
			return b.matchScore - a.matchScore
		}
		if a.recent != b.recent {
			return a.recent - b.recent
		}
		if a.group != b.group {
			return a.group - b.group
		}
		if a.order != b.order {
			return a.order - b.order
		}
		if a.label != b.label {
			return strings.Compare(a.label, b.label)
		}
		return strings.Compare(a.keys, b.keys)
	})
	return matches
}

func palettePrefix(raw string) (rune, string) {
	runes := []rune(raw)
	if len(runes) == 0 {
		return 0, ""
	}
	switch runes[0] {
	case '>', '#', ':', '@':
		return runes[0], strings.TrimSpace(string(runes[1:]))
	default:
		return 0, strings.TrimSpace(raw)
	}
}

func palettePrefixAllows(item commandItem, prefix rune) bool {
	switch prefix {
	case '>':
		return item.kind == paletteCommandItem
	case '#':
		return item.kind == paletteTagItem
	case ':':
		return item.kind == paletteCommandItem
	case '@':
		return item.kind == paletteHeadingItem
	default:
		// Headings are opt-in so the ordinary palette remains notes,
		// commands and tags. Use @ to search the active note's outline.
		return item.kind != paletteHeadingItem
	}
}

func matchPaletteItem(item commandItem, query string, explicitVim bool) (commandItem, bool) {
	matched, ok := matchPaletteItemFast(item, query, foldedRunes(strings.TrimSpace(query)), explicitVim)
	if !ok {
		return commandItem{}, false
	}
	return highlightPaletteLabel(matched, query), true
}

func matchPaletteItemFast(item commandItem, query string, queryRunes []rune, explicitVim bool) (commandItem, bool) {
	bestTier, bestScore := 3, -1
	bestCompletion := ""
	consider := func(value string, completion string) {
		if value == "" {
			return
		}
		score, tier, ok := fuzzyMatchScoreRunes(queryRunes, value)
		if !ok {
			return
		}
		if tier < bestTier || tier == bestTier && score > bestScore {
			bestTier, bestScore, bestCompletion = tier, score, completion
		}
	}
	consider(item.label, "")
	consider(item.searchText, item.completion)
	consider(item.action, "")
	consider(item.noteID, item.completion)
	consider(item.tag, item.completion)
	consider(item.secondary, "")
	consider(item.keyHint, "")
	consider(item.vimHint(), "")
	keyText := strings.ReplaceAll(item.keys, " ", "")
	if keyText != "" {
		if keyText == query {
			// Physical Vim keys are case-sensitive. A folded fuzzy match for
			// `w` must not outrank the literal `W` binding.
			bestTier, bestScore, bestCompletion = 0, 1<<30, ""
		} else if score, tier, ok := fuzzyMatchScoreRunes(queryRunes, keyText); ok {
			tier = max(1, tier)
			if tier < bestTier || tier == bestTier && score > bestScore {
				bestTier, bestScore, bestCompletion = tier, score, ""
			}
		}
	}
	for _, alias := range item.aliases {
		if alias == query && explicitVim {
			bestTier, bestScore, bestCompletion = 0, 1<<30, alias
			break
		}
		if strings.HasPrefix(strings.ToLower(alias), strings.ToLower(query)) && bestTier > 1 {
			bestTier, bestScore, bestCompletion = 1, 1<<29, alias
		}
	}
	if bestTier == 3 {
		return commandItem{}, false
	}
	item.rank, item.matchScore = bestTier, bestScore
	if bestCompletion != "" {
		item.completion = bestCompletion
	}
	item.matchPositions = nil
	return item, true
}

func highlightPaletteLabel(item commandItem, query string) commandItem {
	if strings.TrimSpace(query) == "" || item.label == "" {
		item.matchPositions = nil
		return item
	}
	if match, ok := fuzzyMatch(query, item.label); ok {
		item.matchPositions = match.Positions
	} else {
		item.matchPositions = nil
	}
	return item
}

func paletteSectionRank(item commandItem, notesFirst bool) int {
	if notesFirst {
		switch item.section {
		case "Recent":
			return 0
		case "Notes":
			return 1
		case "Tags":
			return 2
		case "Headings":
			return 3
		case "Suggested":
			return 4
		}
		return 5
	}
	switch item.section {
	case "Recent":
		return 0
	case "Suggested":
		return 1
	case "Notes":
		return 2
	case "Tags":
		return 3
	case "Headings":
		return 4
	default:
		return 5
	}
}

func paletteItemKey(item commandItem) string {
	switch item.kind {
	case paletteNoteItem:
		return "note:" + item.noteID
	case paletteTagItem:
		return "tag:" + item.tag
	case paletteHeadingItem:
		return fmt.Sprintf("heading:%s:%d", item.noteID, item.line)
	default:
		if item.action != "" {
			return "command:" + item.action
		}
		return "command:" + item.label + "|" + item.keys
	}
}

func (m *Model) updateCommandFilter(msg tea.Msg) tea.Cmd {
	before := m.CommandPrompt.Value()
	prompt, cmd := m.CommandPrompt.Update(msg)
	m.CommandPrompt = prompt
	if m.CommandPrompt.Value() != before {
		m.CommandSelection = 0
		m.DialogMessage = ""
	}
	return cmd
}

// paletteSelectionKey identifies the selected palette row so a background
// refresh that adds or removes notes does not move the selection.
func (m *Model) paletteSelectionKey() string {
	if m.Overlay != "command" {
		return ""
	}
	items := m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value())
	if len(items) == 0 {
		return ""
	}
	return paletteItemKey(items[min(m.CommandSelection, len(items)-1)])
}

func (m *Model) restorePaletteSelection(key string) {
	if key == "" {
		return
	}
	for i, item := range m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value()) {
		if paletteItemKey(item) == key {
			m.CommandSelection = i
			return
		}
	}
}

func (m *Model) commandPaletteHeight() int {
	return max(8, m.Height-2)
}

func (m *Model) commandPaletteWidth() int {
	return measurePaletteColumns(m.paletteCommands()).width(m.Width)
}

const (
	paletteMaxLabelWidth   = 36
	paletteMaxKeyWidth     = 12
	paletteMaxCommandWidth = 18
)

type paletteColumns struct {
	label, key, alias, secondary int
}

// Measure the catalog once and keep the column widths stable while filtering.
// A long note title or path can fill its column without widening the dialog.
func measurePaletteColumns(items []commandItem) paletteColumns {
	columns := paletteColumns{label: 8}
	for _, item := range items {
		if columns.label < paletteMaxLabelWidth {
			columns.label = min(paletteMaxLabelWidth, max(columns.label, 2+ansi.StringWidth(item.label)))
		}
		columns.key = min(paletteMaxKeyWidth, max(columns.key, ansi.StringWidth(primaryHint(item.keyHint))))
		columns.alias = min(paletteMaxCommandWidth, max(columns.alias, ansi.StringWidth(item.vimHint())))
		if columns.secondary < paletteMaxCommandWidth {
			columns.secondary = min(paletteMaxCommandWidth, max(columns.secondary, ansi.StringWidth(item.secondary)))
		}
	}
	return columns
}

func (c paletteColumns) suffixWidth() int {
	return max(c.key+c.alias+1, c.secondary)
}

func (c paletteColumns) width(screenWidth int) int {
	maxWidth := max(24, min(screenWidth-8, 100))
	inner := max(c.label+c.suffixWidth()+1, ansi.StringWidth("↑/↓ Move · Enter Run · Esc Close"))
	return min(maxWidth, inner+4)
}

func (m *Model) commandPaletteKey(k tea.KeyPressMsg) tea.Cmd {
	key := keyName(k)
	if key != "up" && key != "ctrl+k" && key != "ctrl+p" &&
		key != "down" && key != "ctrl+j" && key != "ctrl+n" &&
		key != "pgup" && key != "ctrl+u" && key != "pgdown" && key != "ctrl+d" &&
		key != "tab" && key != "ctrl+t" && key != "enter" && key != "ctrl+enter" {
		// Text editing only changes the filter. Avoid rebuilding and matching
		// the full notebook against the pre-edit value first.
		return m.updateCommandFilter(k)
	}
	filter := m.CommandPrompt.Value()
	parsed := m.parsePaletteEx(filter)
	items := m.matchingCommands(m.paletteCommands(), filter)
	if len(items) > 0 {
		m.CommandSelection = min(m.CommandSelection, len(items)-1)
	}
	switch key {
	case "up", "ctrl+k", "ctrl+p":
		if len(items) > 0 {
			m.CommandSelection = (m.CommandSelection + len(items) - 1) % len(items)
		}
	case "down", "ctrl+j", "ctrl+n":
		if len(items) > 0 {
			m.CommandSelection = (m.CommandSelection + 1) % len(items)
		}
	case "pgup", "ctrl+u":
		m.CommandSelection = max(0, m.CommandSelection-max(1, m.commandPaletteHeight()-7))
	case "pgdown", "ctrl+d":
		if len(items) > 0 {
			m.CommandSelection = min(len(items)-1, m.CommandSelection+max(1, m.commandPaletteHeight()-7))
		}
	case "tab":
		if completion := m.paletteCompletion(parsed, items); completion != "" {
			m.CommandPrompt.SetValue(completion)
			m.CommandPrompt.CursorEnd()
			m.CommandSelection = 0
			m.DialogMessage = ""
		}
	case "ctrl+t":
		if len(items) > 0 {
			return m.revealPaletteItem(items[min(m.CommandSelection, len(items)-1)])
		}
	case "enter", "ctrl+enter":
		if parsed.Kind != ExParsePlain {
			return m.runEx(parsed)
		}
		if len(items) == 0 {
			m.DialogMessage = "E492: Not an editor command: " + termtext.Line(strings.TrimPrefix(filter, ":"))
			return nil
		}
		item := items[m.CommandSelection]
		if store := m.paletteRecents(); store != nil {
			_ = store.RecordPick(filter, paletteItemKey(item))
		}
		return m.runPaletteCommand(item)
	}
	return nil
}

func (m *Model) paletteCompletion(ex ExParseResult, items []commandItem) string {
	if ex.Kind == ExParseCommand {
		var options []string
		switch ex.Command {
		case "edit", "find":
			for _, note := range m.Notes {
				options = append(options, note.ID)
			}
		case "colorscheme":
			options = theme.Names()
		}
		for _, option := range options {
			if strings.HasPrefix(option, ex.Args) {
				return ":" + ex.Alias + " " + option
			}
		}
	}
	if len(items) == 0 {
		return ""
	}
	item := items[min(m.CommandSelection, len(items)-1)]
	completion := item.completion
	if completion == "" && len(item.aliases) > 0 {
		completion = item.aliases[0]
	}
	if completion == "" {
		return ""
	}
	if completion != "" && strings.HasPrefix(m.CommandPrompt.Value(), ":") && !strings.HasPrefix(completion, ":") {
		completion = ":" + completion
	} else if prefix, _ := palettePrefix(m.CommandPrompt.Value()); prefix != 0 && prefix != ':' && !strings.HasPrefix(completion, string(prefix)) {
		completion = string(prefix) + completion
	}
	return completion
}

func (m *Model) runPaletteCommand(item commandItem) tea.Cmd {
	if item.action == "line-number" {
		m.CommandPrompt.SetValue(":")
		m.CommandPrompt.CursorEnd()
		m.CommandSelection = 0
		m.DialogMessage = "Type a line number, then press Enter"
		return nil
	}
	origin := m.paletteOrigin()
	m.closeOverlay()
	if m.Overlay != origin {
		return nil
	}
	if item.kind == paletteNoteItem && item.noteID != "" {
		return m.openAfterSave(item.noteID)
	}
	if item.kind == paletteTagItem {
		key := actualTagKey(item.tag)
		m.SelectedTag = item.tag
		m.SelectedTagKey = key
		if m.Expanded == nil {
			m.Expanded = make(map[string]bool)
		}
		m.Expanded[key] = true
		m.rebuildRows()
		m.highlightTreeRoot(key)
		m.focus("tree")
		return nil
	}
	if item.kind == paletteHeadingItem {
		m.gotoLine(item.line)
		return nil
	}
	if item.action == "goto-line" {
		m.gotoLine(item.line)
		return nil
	}
	if item.action != "" {
		return m.action(item.action)
	}

	// Run the same bindings as a physical key press in the restored context.
	var commands []tea.Cmd
	for _, name := range strings.Fields(item.keys) {
		_, cmd := m.handleKey(pressForKeyName(name))
		commands = append(commands, cmd)
	}
	return tea.Batch(commands...)
}

func (m *Model) revealPaletteItem(item commandItem) tea.Cmd {
	if item.kind != paletteNoteItem || item.noteID == "" {
		return nil
	}
	m.closeOverlay()
	m.SelectedTag, m.SelectedTagKey = "all", allGroupKey
	if m.Expanded == nil {
		m.Expanded = make(map[string]bool)
	}
	m.Expanded[allGroupKey] = true
	m.rebuildRows()
	for i, row := range m.Rows {
		if row.ID == item.noteID {
			m.Selected = i
			break
		}
	}
	m.focus("tree")
	return nil
}

type paletteDisplayRow struct {
	itemIndex int
	section   string
	empty     bool
}

func (m *Model) commandPaletteView() string {
	catalog := m.paletteCommands()
	columns := measurePaletteColumns(catalog)
	width, height := columns.width(m.Width), m.commandPaletteHeight()
	inner := width - 4
	prompt := m.CommandPrompt
	prompt.Prompt = "› "
	prompt.Placeholder = "Find a command"
	prompt.SetVirtualCursor(!m.realCursor)
	m.styleInput(&prompt, m.panelBackground())
	filterValue := strings.TrimSpace(prompt.Value())
	filterPrefix, filterQuery := palettePrefix(filterValue)
	filter := m.block(inputView(&prompt, inner), inner, 1, m.panelBackground())
	keyWidth, commandWidth := columns.key, columns.alias
	items := m.matchingCommands(catalog, prompt.Value())
	suffixWidth := columns.suffixWidth()
	labelWidth := min(columns.label, max(8, inner-suffixWidth-1))
	selectedIndex := -1
	if len(items) > 0 {
		selectedIndex = min(m.CommandSelection, len(items)-1)
	}
	emptyQuery := filterQuery == ""
	rows := make([]paletteDisplayRow, 0, len(items)+4)
	lastSection := ""
	selectedRow := 0
	for i, item := range items {
		if emptyQuery {
			section := paletteItemSectionLabel(item)
			if section != "" && section != lastSection {
				lastSection = section
				rows = append(rows, paletteDisplayRow{section: section})
			}
		}
		if i == selectedIndex {
			selectedRow = len(rows)
		}
		rows = append(rows, paletteDisplayRow{itemIndex: i})
	}
	if len(rows) == 0 {
		rows = append(rows, paletteDisplayRow{empty: true})
	}

	background := m.fieldBackground()
	accent := m.textStyle(m.palette().Accent, background)
	text := m.textStyle(m.palette().Text, background)
	muted := m.textStyle(m.palette().Muted, background)
	warning := m.textStyle(m.palette().Warning, background).Bold(true)
	m.paletteMouseRows = make(map[int]int)

	// Estimate the selected detail before choosing the window. Only the
	// selected row's text participates in this calculation; matching and
	// styling the remaining rows is deferred until they are visible.
	details := []string(nil)
	if selectedIndex >= 0 {
		item := items[selectedIndex]
		keys := paletteCell(primaryHint(item.keyHint), keyWidth)
		command := paletteCell(item.vimHint(), commandWidth)
		details = paletteDetails(item, "› "+item.label, keys, command, inner)
	}
	if m.DialogMessage != "" {
		details = []string{termtext.Line(m.DialogMessage)}
	} else if selectedIndex >= 0 && filterPrefix == ':' && m.paletteOrigin() == "" {
		details = append([]string{"Enter: " + items[selectedIndex].label}, details...)
	}
	visible := max(1, height-7-len(details))
	start := min(max(0, selectedRow-visible/2), max(0, len(rows)-visible))
	end := min(len(rows), start+visible)
	bodyLines := []string{filter, ""}
	for display, row := range rows[start:end] {
		if row.section != "" {
			bodyLines = append(bodyLines, accent.Bold(true).Render("  "+row.section))
			continue
		}
		if row.empty {
			bodyLines = append(bodyLines, "No matching commands")
			continue
		}
		item := items[row.itemIndex]
		if filterQuery != "" {
			item = highlightPaletteLabel(item, filterQuery)
		}
		selected := row.itemIndex == selectedIndex
		mark := "  "
		if selected {
			mark = "› "
		}
		label := paletteLabelCell(item, mark, labelWidth, text, warning)
		keys := paletteCell(primaryHint(item.keyHint), keyWidth)
		command := paletteCell(item.vimHint(), commandWidth)
		hints := keys + " " + command
		if item.secondary != "" {
			hints = paletteRightCell(item.secondary, suffixWidth)
		}
		if selected {
			bodyLines = append(bodyLines, m.selectedStyle().Width(inner).Render(label+" "+hints))
		} else {
			bodyLines = append(bodyLines, label+" "+muted.Render(hints))
		}
		// The palette panel's first line is the leading top margin, then
		// title, spacer, filter and spacer. Result rows begin at row 5.
		m.paletteMouseRows[5+display] = row.itemIndex
	}
	for len(bodyLines)+len(details) < height-5 {
		bodyLines = append(bodyLines, "")
	}
	for _, detail := range details {
		bodyLines = append(bodyLines, muted.Render(detail))
	}
	bodyLines = append(bodyLines, "↑/↓ Move · Enter Run · Esc Close", "")
	if m.colored() {
		text = text.Bold(true)
	}
	content := "\n" + text.Render("Command palette") + "\n\n" + strings.Join(bodyLines, "\n")
	return m.paddedBlock(content, width, height, background)
}

func paletteItemSectionLabel(item commandItem) string {
	if item.section != "" {
		return item.section
	}
	if item.group >= 0 && item.group < len(commandGroups) {
		return commandGroups[item.group]
	}
	return "Commands"
}

func paletteLabelCell(item commandItem, mark string, width int, text, warning lipgloss.Style) string {
	if len(item.matchPositions) == 0 {
		return paletteCell(mark+item.label, width)
	}
	positions := make(map[int]bool, len(item.matchPositions))
	for _, position := range item.matchPositions {
		positions[position] = true
	}
	var rendered strings.Builder
	for i, r := range []rune(item.label) {
		if positions[i] {
			rendered.WriteString(warning.Render(string(r)))
		} else {
			rendered.WriteString(text.Render(string(r)))
		}
	}
	return paletteCell(mark+rendered.String(), width)
}

func paletteRightCell(value string, width int) string {
	value = clipText(value, width)
	return strings.Repeat(" ", max(0, width-lipgloss.Width(value))) + value
}

func paletteCell(value string, width int) string {
	value = clipText(value, width)
	return value + strings.Repeat(" ", max(0, width-lipgloss.Width(value)))
}

func paletteDetails(item commandItem, label, keys, command string, width int) []string {
	var parts []string
	if detail := paletteItemDetail(item); detail != "" {
		parts = append(parts, detail)
	}
	if strings.TrimSpace(strings.TrimPrefix(label, "› ")) != item.label {
		parts = append(parts, item.label)
	}
	if strings.TrimSpace(keys) != item.keyHint {
		parts = append(parts, item.keyHint)
	}
	if strings.TrimSpace(command) != item.vimHint() {
		parts = append(parts, item.vimHint())
	}
	if len(parts) == 0 {
		return nil
	}
	return strings.Split(ansi.Wrap(strings.Join(parts, " · "), width, ""), "\n")
}

func paletteItemDetail(item commandItem) string {
	if item.detail != "" {
		return item.detail
	}
	switch item.kind {
	case paletteNoteItem:
		if item.noteID != "" {
			return fmt.Sprintf("Open %s · Enter open · Ctrl+T show in tree", item.noteID)
		}
	case paletteTagItem:
		if item.tag != "" {
			return fmt.Sprintf("Show #%s in the tree · Enter show", item.tag)
		}
	case paletteHeadingItem:
		if item.noteID != "" {
			return fmt.Sprintf("Jump to %s · Enter jump", item.noteID)
		}
	}
	return ""
}
