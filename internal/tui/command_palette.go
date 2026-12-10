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
		if matched, ok := matchPaletteItem(item, query, explicitVim || prefix == 0); ok {
			item = matched
			if remembered != "" && remembered == paletteItemKey(item) {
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
		return true
	}
}

func matchPaletteItem(item commandItem, query string, explicitVim bool) (commandItem, bool) {
	bestTier, bestScore := 3, -1
	var bestPositions []int
	var labelPositions []int
	bestCompletion := ""
	consider := func(value string, positionsForLabel bool, completion string) {
		if value == "" {
			return
		}
		match, ok := fuzzyMatch(query, value)
		if !ok {
			return
		}
		if match.Tier < bestTier || match.Tier == bestTier && match.Score > bestScore {
			bestTier, bestScore = match.Tier, match.Score
			bestCompletion = completion
			if positionsForLabel {
				labelPositions = match.Positions
				bestPositions = match.Positions
			} else {
				bestPositions = nil
			}
		} else if positionsForLabel {
			// Keep label highlights even when a secondary field (such as a
			// note ID or tag key) gives the item a stronger score.
			labelPositions = match.Positions
		}
	}
	consider(item.label, true, "")
	consider(item.searchText, false, item.completion)
	consider(item.action, false, "")
	consider(item.noteID, false, item.completion)
	consider(item.tag, false, item.completion)
	consider(item.secondary, false, "")
	consider(item.keyHint, false, "")
	consider(item.vimHint(), false, "")
	keyText := strings.ReplaceAll(item.keys, " ", "")
	if keyText != "" {
		if keyText == query {
			// Physical Vim keys are case-sensitive. A folded fuzzy match for
			// `w` must not outrank the literal `W` binding.
			bestTier, bestScore, bestCompletion = 0, 1<<30, ""
		} else if keyMatch, ok := fuzzyMatch(query, keyText); ok {
			keyMatch.Tier = max(1, keyMatch.Tier)
			if keyMatch.Tier < bestTier || keyMatch.Tier == bestTier && keyMatch.Score > bestScore {
				bestTier, bestScore = keyMatch.Tier, keyMatch.Score
				bestCompletion, bestPositions = "", nil
			}
		}
	}
	for _, alias := range item.aliases {
		if alias == query && explicitVim {
			bestTier, bestScore, bestCompletion, bestPositions = 0, 1<<30, alias, nil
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
	if len(labelPositions) > 0 {
		item.matchPositions = labelPositions
	} else {
		item.matchPositions = bestPositions
	}
	if bestCompletion != "" {
		item.completion = bestCompletion
	}
	return item, true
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

func (m *Model) commandPaletteHeight() int {
	return max(8, m.Height-2)
}

func (m *Model) commandPaletteWidth() int {
	return max(24, min(m.Width-8, 100))
}

func (m *Model) commandPaletteKey(k tea.KeyPressMsg) tea.Cmd {
	filter := m.CommandPrompt.Value()
	parsed := m.parsePaletteEx(filter)
	items := m.matchingCommands(m.paletteCommands(), filter)
	if len(items) > 0 {
		m.CommandSelection = min(m.CommandSelection, len(items)-1)
	}
	switch keyName(k) {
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
			m.DialogMessage = "Not an editor command: " + termtext.Line(strings.TrimPrefix(filter, ":"))
			return nil
		}
		item := items[m.CommandSelection]
		if store := m.paletteRecents(); store != nil {
			_ = store.RecordPick(filter, paletteItemKey(item))
		}
		return m.runPaletteCommand(item)
	default:
		return m.updateCommandFilter(k)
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
		m.SelectedTag = item.tag
		m.SelectedTagKey = actualTagKey(item.tag)
		m.rebuildRows()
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

func (m *Model) commandPaletteView() string {
	width, height := m.commandPaletteWidth(), m.commandPaletteHeight()
	inner := width - 4
	m.CommandPrompt.Prompt = "› "
	m.CommandPrompt.Placeholder = "Find a command"
	filter := m.block(inputView(&m.CommandPrompt, inner), inner, 1, m.panelBackground())
	catalog := m.paletteCommands()
	keyWidth, commandWidth := commandPaletteColumns(catalog)
	items := m.matchingCommands(catalog, m.CommandPrompt.Value())
	rows := []string{}
	rowItems := []int{}
	selectedRow := 0
	lastGroup := ""
	secondaryWidth := 0
	for _, item := range items {
		secondaryWidth = max(secondaryWidth, lipgloss.Width(item.secondary))
	}
	suffixWidth := max(keyWidth+commandWidth+1, secondaryWidth)
	labelWidth := max(8, inner-suffixWidth-1)
	var details []string
	m.paletteMouseRows = make(map[int]int)
	background := m.fieldBackground()
	accent := m.textStyle(m.palette().Accent, background)
	text := m.textStyle(m.palette().Text, background)
	muted := m.textStyle(m.palette().Muted, background)
	warning := m.textStyle(m.palette().Warning, background).Bold(true)
	emptyQuery := strings.TrimSpace(m.CommandPrompt.Value()) == ""
	for i, item := range items {
		if emptyQuery {
			section := paletteItemSectionLabel(item)
			if section != "" && section != lastGroup {
				lastGroup = section
				rows = append(rows, accent.Bold(true).Render("  "+section))
				rowItems = append(rowItems, -1)
			}
		}
		mark := "  "
		selected := i == min(m.CommandSelection, len(items)-1)
		if selected {
			mark = "› "
			selectedRow = len(rows)
		}
		label := paletteLabelCell(item, mark, labelWidth, text, warning)
		keys := paletteCell(primaryHint(item.keyHint), keyWidth)
		command := paletteCell(primaryHint(item.vimHint()), commandWidth)
		hints := keys + " " + command
		if item.secondary != "" {
			hints = paletteRightCell(item.secondary, suffixWidth)
		}
		if selected {
			rows = append(rows, m.selectedStyle().Width(inner).Render(label+" "+hints))
			details = paletteDetails(item, label, keys, command, inner)
		} else {
			rows = append(rows, label+" "+muted.Render(hints))
		}
		rowItems = append(rowItems, i)
	}
	if len(rows) == 0 {
		rows = append(rows, "No matching commands")
		rowItems = append(rowItems, -1)
	}
	if m.DialogMessage != "" {
		details = []string{termtext.Line(m.DialogMessage)}
	} else if len(items) > 0 && strings.HasPrefix(m.CommandPrompt.Value(), ":") && m.paletteOrigin() == "" {
		item := items[min(m.CommandSelection, len(items)-1)]
		details = append([]string{"Enter: " + item.label}, details...)
	}
	visible := max(1, height-7-len(details))
	start := min(max(0, selectedRow-visible/2), max(0, len(rows)-visible))
	end := min(len(rows), start+visible)
	bodyLines := []string{filter, ""}
	bodyLines = append(bodyLines, rows[start:end]...)
	for display, resultIndex := range rowItems[start:end] {
		if resultIndex >= 0 {
			// The palette panel's first line is the leading top margin, then
			// title, spacer, filter and spacer. Result rows begin at row 5.
			m.paletteMouseRows[5+display] = resultIndex
		}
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
	if item.detail != "" {
		parts = append(parts, item.detail)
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

func commandPaletteColumns(items []commandItem) (int, int) {
	var keyboard, vim int
	for _, item := range items {
		keyboard = max(keyboard, lipgloss.Width(primaryHint(item.keyHint)))
		vim = max(vim, lipgloss.Width(primaryHint(item.vimHint())))
	}
	return min(10, keyboard), min(9, vim)
}
