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
	notebook                                              *notebookMatch
	stale                                                 bool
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

func textinputPrompt(prompt, placeholder string) textinput.Model {
	input := textinput.New()
	input.Prompt = prompt
	input.Placeholder = placeholder
	input.Focus()
	return input
}

func (m *Model) openCommandPalette(initial string) {
	origin := m.paletteOrigin()
	dialog := origin != ""
	m.setOverlay("command")
	m.CommandSelection = 0
	m.DialogMessage = ""
	m.CommandPrompt = textinputPrompt("› ", "Find a command")
	m.CommandPrompt.SetValue(initial)
	m.CommandPrompt.CursorEnd()
	m.CommandPrompt.Focus()
	m.initPicker(pickerGeneral, allGroupKey, dialog)
	if !dialog {
		mode, _ := pickerModeQuery(initial)
		m.picker.mode = mode
		if mode == 0 {
			m.queuePickerCmd(m.requestPickerMatch(false, true, pickerCauseQuery))
		}
	}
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
	queryRunes := foldedRunes(query)
	matches := make([]commandItem, 0, len(items))
	for _, item := range items {
		if item.stale || !palettePrefixAllows(item, prefix) {
			continue
		}
		if query == "" {
			item.rank = 3
			item.recent = max(1, item.recent)
			matches = append(matches, item)
			continue
		}
		if item.kind == paletteNoteItem {
			// Note rows were already matched by matchNotebook. Keep their
			// relevance tier and order instead of running the command matcher
			// over titles a second time.
			item.recent = max(1, item.recent)
			matches = append(matches, item)
			continue
		}
		if matched, ok := matchPaletteItemFast(item, query, queryRunes, explicitVim || prefix == 0); ok {
			item = matched
			item.recent = max(1, item.recent)
			matches = append(matches, item)
		}
	}
	slices.SortStableFunc(matches, func(a, b commandItem) int {
		if query == "" {
			if ar, br := paletteSectionRank(a, m.picker.kind == pickerNotebook), paletteSectionRank(b, m.picker.kind == pickerNotebook); ar != br {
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
	if runes[0] == '"' {
		return 0, strings.TrimSpace(raw)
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
	var pickerCmd tea.Cmd
	if m.CommandPrompt.Value() != before {
		m.CommandSelection = 0
		m.DialogMessage = ""
		pickerCmd = m.pickerPromptChanged(true)
	}
	return tea.Batch(cmd, pickerCmd)
}

func (m *Model) commandPaletteHeight() int {
	return max(8, m.Height-2)
}

// palettePanelWidth is the overlay width used by the active picker layout.
func (m *Model) palettePanelWidth() int {
	p := &m.picker
	if p.active && p.kind == pickerNotebook && !p.dialog && p.mode == 0 {
		return min(max(40, m.Width-4), 120)
	}
	return measurePaletteColumns(m.paletteCommands()).width(m.Width)
}

func (m *Model) commandPaletteWidth() int {
	return m.palettePanelWidth()
}

// palettePromptRow is the overlay-local row of the query input.
func (m *Model) palettePromptRow() int {
	p := &m.picker
	if p.active && p.kind == pickerNotebook && !p.dialog && p.mode == 0 {
		return 2
	}
	return 3
}

// palettePromptWidth is the render width of the query input inside the panel.
func (m *Model) palettePromptWidth() int {
	inner := m.palettePanelWidth() - 4
	if _, logoWidth, ok := m.paletteLogoLayout(inner, m.commandPaletteHeight()); ok {
		inner = max(12, inner-logoWidth)
	}
	return inner
}

// paletteFooter describes only the actions allowed by the current picker
// mode. Prefix modes (#, >, :, @) do not advertise note sort or reveal keys.
func (m *Model) paletteFooter(inner int) string {
	p := &m.picker
	if p.active && !p.dialog {
		if p.kind == pickerNotebook && p.mode == 0 {
			return clipText(pickerFooterText(), inner)
		}
		if p.mode == '#' {
			return clipText("↑/↓ Move · Enter Filter · Esc Close", inner)
		}
		if p.kind == pickerGeneral && p.mode == 0 {
			full := "↑/↓ Move · Enter Run · Ctrl+R Sort · Ctrl+T Reveal · Esc Close"
			if ansi.StringWidth(full) <= inner {
				return full
			}
		}
	}
	return clipText("↑/↓ Move · Enter Run · Esc Close", inner)
}

func (m *Model) palettePlaceholder() string {
	p := &m.picker
	if p.dialog {
		return "Find a command"
	}
	if p.kind == pickerNotebook && p.mode == 0 {
		return "Search notes"
	}
	return "Find a command"
}

func (m *Model) paletteTitle() string {
	p := &m.picker
	if p.dialog || !p.active {
		return "Command palette"
	}
	switch p.mode {
	case '#':
		return "Tags"
	case '>':
		return "Commands"
	case '@':
		return "Headings"
	case ':':
		return "Ex command"
	}
	if p.kind == pickerNotebook {
		return "Notes"
	}
	return "Command palette"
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
	p := &m.picker
	if !p.active {
		return m.updateCommandFilter(k)
	}
	switch key {
	case "up", "ctrl+k", "ctrl+p":
		m.movePickerSelection(-1, true)
		return nil
	case "down", "ctrl+j", "ctrl+n":
		m.movePickerSelection(1, true)
		return nil
	case "pgup", "ctrl+u":
		m.pickerMovePage(-1)
		return nil
	case "pgdown", "ctrl+d":
		m.pickerMovePage(1)
		return nil
	case "tab":
		return m.pickerComplete()
	case "ctrl+r":
		return m.cyclePickerSort()
	case "ctrl+t":
		return m.pickerActivateReveal()
	case "enter", "ctrl+enter":
		return m.pickerActivateEnter()
	}
	if (key == "backspace" || key == "ctrl+h") && strings.TrimSpace(m.CommandPrompt.Value()) == "" &&
		p.kind == pickerNotebook && !p.dialog && p.scope != "" && p.scope != allGroupKey {
		return m.removePickerScope()
	}
	return m.updateCommandFilter(k)
}

func (m *Model) pickerCompletion(parsed ExParseResult, items []commandItem) string {
	if parsed.Kind == ExParseCommand {
		var options []string
		switch parsed.Command {
		case "edit", "find":
			for _, note := range m.Notes {
				options = append(options, note.ID)
			}
		case "colorscheme":
			options = theme.Names()
		}
		for _, option := range options {
			if strings.HasPrefix(option, parsed.Args) {
				return ":" + parsed.Alias + " " + option
			}
		}
	}
	if len(items) == 0 {
		return ""
	}
	item := items[min(max(m.CommandSelection, 0), len(items)-1)]
	completion := item.completion
	if completion == "" && len(item.aliases) > 0 {
		completion = item.aliases[0]
	}
	if completion == "" {
		return ""
	}
	raw := m.CommandPrompt.Value()
	if strings.HasPrefix(raw, ":") && !strings.HasPrefix(completion, ":") {
		completion = ":" + completion
	} else if prefix, _ := palettePrefix(raw); prefix != 0 && prefix != ':' && !strings.HasPrefix(completion, string(prefix)) {
		completion = string(prefix) + completion
	}
	return completion
}

func (m *Model) pickerComplete() tea.Cmd {
	p := &m.picker
	if p.pending || p.stale || m.CommandSelection < 0 {
		// Completion must never act on pending results, a stale highlight, or
		// an earlier query's note rows/commands.
		return nil
	}
	raw := m.CommandPrompt.Value()
	items := m.pickerItems()
	parsed := m.parsePaletteEx(raw)
	completion := ""
	if p.dialog {
		completion = m.pickerCompletion(parsed, items)
	} else {
		mode, _ := pickerModeQuery(raw)
		if p.kind == pickerNotebook && mode == 0 {
			if len(items) > 0 {
				index := min(max(m.CommandSelection, 0), len(items)-1)
				completion = items[index].completion
			}
		} else if mode == ':' {
			completion = m.pickerCompletion(ParseEx(raw), items)
		} else {
			if m.CommandSelection < 0 || m.CommandSelection >= len(items) {
				return nil
			}
			item := items[m.CommandSelection]
			candidate := item.completion
			if candidate == "" && len(item.aliases) > 0 {
				candidate = item.aliases[0]
			}
			if candidate != "" {
				switch {
				case mode == 0:
					completion = candidate
				case strings.HasPrefix(candidate, string(mode)):
					// Tag completions already carry their leading '#'; keep a
					// single marker prefix.
					completion = candidate
				default:
					completion = string(mode) + candidate
				}
			}
		}
	}
	if completion == "" || completion == raw {
		return nil
	}
	m.CommandPrompt.SetValue(completion)
	m.CommandPrompt.CursorEnd()
	m.CommandSelection = 0
	m.DialogMessage = ""
	return m.pickerPromptChanged(true)
}

// enterPickerScope switches the open overlay to the tag picker for key with a
// fresh empty query.
func (m *Model) enterPickerScope(key string) tea.Cmd {
	p := &m.picker
	if !p.active || p.dialog {
		return nil
	}
	m.cancelPickerWork()
	p.kind = pickerNotebook
	p.scope = key
	p.mode = 0
	p.typed = notebookOrderBest
	if key == allGroupKey {
		p.empty = notebookOrderModified
	} else {
		p.empty = normalizeTreeSort(m.Config.TUI.TreeSort)
	}
	p.order = p.empty
	p.matches = nil
	p.total = 0
	p.matched = false
	p.matchedQuery = ""
	p.matchedScope = ""
	p.refreshKey = ""
	p.refreshKeyValid = false
	p.refreshKeyPending = false
	m.CommandPrompt.SetValue("")
	m.CommandPrompt.CursorEnd()
	m.CommandSelection = 0
	p.explicit = false
	p.stale = false
	m.DialogMessage = ""
	return m.requestPickerMatch(false, true, pickerCauseQuery)
}

// pickerActivateEnter opens the highlighted note or runs the highlighted
// command/tag/heading, depending on the current palette mode.
func (m *Model) pickerActivateEnter() tea.Cmd {
	p := &m.picker
	if !p.active {
		return nil
	}
	if p.dialog || m.paletteOrigin() != "" {
		items := m.pickerItems()
		if len(items) == 0 {
			m.DialogMessage = "No matching commands"
			return nil
		}
		index := min(max(m.CommandSelection, 0), len(items)-1)
		return m.runPaletteCommand(items[index])
	}
	raw := strings.TrimSpace(m.CommandPrompt.Value())
	mode, _ := pickerModeQuery(raw)
	if mode == ':' {
		parsed := ParseEx(raw)
		if parsed.Kind != ExParsePlain {
			return m.runEx(parsed)
		}
	}
	items := m.pickerItems()
	if len(items) == 0 {
		if mode == 0 && p.kind == pickerNotebook && !p.pending && !p.stale && len(m.Notes) == 0 && strings.TrimSpace(raw) == "" && p.scope == allGroupKey {
			m.closeOverlay()
			return m.action("new")
		}
		if p.pending || m.CommandSelection < 0 {
			return nil
		}
		if mode == ':' || p.kind == pickerGeneral {
			if mode == 0 && p.kind == pickerNotebook {
				return nil
			}
			m.DialogMessage = "E492: Not an editor command: " + termtext.Line(strings.TrimPrefix(raw, ":"))
		}
		return nil
	}
	if p.stale || m.CommandSelection < 0 || m.CommandSelection >= len(items) {
		return nil
	}
	item := items[m.CommandSelection]
	switch item.kind {
	case paletteNoteItem:
		if p.pending {
			return nil
		}
		return m.pickerOpenNote(item.noteID)
	case paletteTagItem:
		return m.enterPickerScope(actualTagKey(item.tag))
	case paletteHeadingItem:
		m.closeOverlay()
		m.gotoLine(item.line)
		return nil
	}
	return m.runPaletteCommand(item)
}

func (m *Model) pickerActivateReveal() tea.Cmd {
	p := &m.picker
	if !p.active || p.pending || p.stale || m.CommandSelection < 0 {
		return nil
	}
	if p.dialog || m.paletteOrigin() != "" {
		return nil
	}
	items := m.pickerItems()
	if m.CommandSelection >= len(items) {
		return nil
	}
	item := items[m.CommandSelection]
	if item.kind != paletteNoteItem || item.noteID == "" {
		return nil
	}
	return m.pickerRevealNote(item.noteID)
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
		// Tag selection normally happens before reaching this helper; keep a
		// safe fallback that reveals the tag in the tree after the overlay
		// has closed.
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

type paletteDisplayRow struct {
	itemIndex int
	section   string
	empty     bool
}

func (m *Model) commandPaletteView() string {
	p := &m.picker
	if p.active && p.kind == pickerNotebook && !p.dialog && p.mode == 0 {
		return m.notebookPickerView()
	}
	catalog := m.paletteCommands()
	columns := measurePaletteColumns(catalog)
	width, height := columns.width(m.Width), m.commandPaletteHeight()
	inner := width - 4
	prompt := m.CommandPrompt
	prompt.Prompt = "› "
	prompt.Placeholder = m.palettePlaceholder()
	prompt.SetVirtualCursor(!m.realCursor)
	m.styleInput(&prompt, m.panelBackground())
	filterValue := strings.TrimSpace(prompt.Value())
	filterPrefix, filterQuery := palettePrefix(filterValue)
	if m.paletteOrigin() != "" {
		filterPrefix = 0
	}
	logoLines, logoWidth, showLogo := m.paletteLogoLayout(inner, height)
	m.logoOnScreen = showLogo && m.nativeLogo() != ""
	topWidth := inner
	if showLogo {
		topWidth = inner - logoWidth
	}
	filter := m.block(inputView(&prompt, topWidth), topWidth, 1, m.fieldBackground())
	keyWidth, commandWidth := columns.key, columns.alias
	items := m.pickerItems()
	if !p.active {
		items = m.matchingCommands(catalog, prompt.Value())
	}
	suffixWidth := columns.suffixWidth()
	labelWidth := min(columns.label, max(8, inner-suffixWidth-1))
	selectedIndex := -1
	if len(items) > 0 && m.CommandSelection >= 0 {
		selectedIndex = min(m.CommandSelection, len(items)-1)
	}
	emptyQuery := filterQuery == ""
	showSections := emptyQuery || !p.active || p.kind == pickerGeneral
	rows := make([]paletteDisplayRow, 0, len(items)+4)
	lastSection := ""
	selectedRow := 0
	for i, item := range items {
		if showSections && p.kind == pickerGeneral {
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

	details := []string(nil)
	if selectedIndex >= 0 {
		item := items[selectedIndex]
		if item.kind == paletteNoteItem && item.notebook != nil {
			// A note row's path distinguishes duplicate titles, so it comes
			// first with a generous height-based ceiling, followed by excerpt
			// and full title when the row title was clipped.
			details = append(details, wrapPickerDetail(termtext.Line(item.notebook.Note.ID), inner, max(1, height))...)
			snippet := strings.TrimSpace(termtext.Line(item.notebook.Snippet))
			if snippet != "" && snippet != filepathSlash(item.notebook.Note.ID) {
				details = append(details, wrapPickerDetail(snippet, inner, 2)...)
			}
			if noteTitleWidth := max(8, inner-2-1-paletteDateWidth); ansi.StringWidth(termtext.Line(item.label)) > noteTitleWidth {
				details = append(details, wrapPickerDetail(termtext.Line(item.label), inner, 2)...)
			}
		} else {
			keys := paletteCell(primaryHint(item.keyHint), keyWidth)
			command := paletteCell(item.vimHint(), commandWidth)
			details = paletteDetails(item, "› "+item.label, keys, command, inner, labelWidth)
		}
	}
	if m.DialogMessage != "" {
		details = strings.Split(ansi.Wrap(termtext.Line(m.DialogMessage), inner, ""), "\n")
	} else if selectedIndex >= 0 && filterPrefix == ':' && m.paletteOrigin() == "" {
		details = append([]string{"Enter: " + items[selectedIndex].label}, details...)
	}
	// Build the panel line by line so mouse rows and footer stay anchored.
	titleText := m.paletteTitle()
	if p.active && !p.dialog && p.kind == pickerGeneral && p.mode == 0 {
		titleText += " · " + pickerOrderLabel(p.order)
	}
	renderedTitle := clipText(text.Render(titleText), topWidth)
	headerLines := []string{"", renderedTitle, "", filter, ""}
	if height < 12 {
		// Tiny frames fold the decorative blank rows so the active row and at
		// least the first detail line still fit above the footer.
		headerLines = []string{renderedTitle, filter}
	}
	// Reserve header, at least one list/active row, and the two footer rows.
	// Details are already ordered with the note ID first, so a tight budget
	// keeps its leading lines and drops trailing extras.
	avail := max(1, height-len(headerLines)-2)
	detailBudget := max(0, avail-1)
	if len(details) > detailBudget {
		details = details[:detailBudget]
	}
	visible := max(1, avail-len(details))
	start := min(max(0, selectedRow-visible/2), max(0, len(rows)-visible))
	end := min(len(rows), start+visible)

	lines := make([]string, 0, height)
	lines = append(lines, headerLines...)
	for _, row := range rows[start:end] {
		if row.section != "" {
			label := clipText("  "+row.section, inner)
			if (row.section == "Recent" || row.section == "Notes") && inner >= 24 {
				// Put the Modified heading on the section row directly above
				// its date column; always a 10-cell right-aligned block.
				label = clipText("  "+row.section, max(1, inner-paletteDateWidth-1))
				pad := max(1, inner-paletteDateWidth-lipgloss.Width(label))
				lines = append(lines, accent.Bold(true).Render(label)+strings.Repeat(" ", pad)+muted.Render(paletteRightCell("Modified", paletteDateWidth)))
			} else {
				lines = append(lines, accent.Bold(true).Render(label))
			}
			continue
		}
		if row.empty {
			message := "No matching commands"
			if p.active && p.pending {
				message = pickerPendingNotice
			} else if p.active && p.kind == pickerNotebook && p.mode == 0 {
				message = "No matching notes"
			}
			lines = append(lines, muted.Render(message))
			continue
		}
		item := items[row.itemIndex]
		if filterQuery != "" && item.kind != paletteNoteItem {
			item = highlightPaletteLabel(item, filterQuery)
		}
		selected := row.itemIndex == selectedIndex
		mark := "  "
		if selected {
			mark = "› "
		}
		var line string
		if item.kind == paletteNoteItem && item.notebook != nil {
			noteTitleWidth := max(8, inner-2-1-paletteDateWidth)
			label := paletteCell(mark+clipText(termtext.Line(item.notebook.Note.Title), noteTitleWidth), 2+noteTitleWidth)
			date := paletteDateCell(item.notebook.Note.ModifiedAt, paletteDateWidth)
			line = label + " " + date
		} else {
			label := paletteLabelCell(item, mark, labelWidth, text, warning)
			keys := paletteCell(primaryHint(item.keyHint), keyWidth)
			command := paletteCell(item.vimHint(), commandWidth)
			hints := keys + " " + command
			if item.secondary != "" {
				hints = paletteRightCell(item.secondary, suffixWidth)
			}
			line = label + " " + hints
		}
		if selected {
			lines = append(lines, m.selectedStyle().Width(inner).Render(line))
		} else {
			lines = append(lines, line)
		}
		m.paletteMouseRows[len(lines)-1] = row.itemIndex
	}
	// Pad the list area so details and the footer stay anchored at the bottom.
	footerRow := height - 2
	detailsStart := footerRow - len(details)
	for len(lines) < detailsStart {
		lines = append(lines, "")
	}
	if len(lines) > detailsStart {
		lines = lines[:detailsStart]
	}
	for _, detail := range details {
		lines = append(lines, muted.Render(detail))
	}
	lines = append(lines, muted.Render(m.paletteFooter(inner)))
	if len(lines) < height {
		lines = append(lines, "")
	}
	lines = lines[:height]
	if showLogo {
		for i := 0; i < len(logoLines) && i < len(lines); i++ {
			base := clipText(lines[i], topWidth)
			if pad := topWidth - lipgloss.Width(ansi.Strip(base)); pad > 0 {
				base += strings.Repeat(" ", pad)
			}
			lines[i] = base + logoLines[i]
		}
	}
	content := strings.Join(lines, "\n")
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

func paletteDetails(item commandItem, label, keys, command string, width, labelWidth int) []string {
	var parts []string
	if detail := paletteItemDetail(item); detail != "" {
		parts = append(parts, detail)
	}
	if strings.TrimSpace(strings.TrimPrefix(label, "› ")) != item.label {
		parts = append(parts, item.label)
	} else if item.kind == paletteNoteItem && ansi.StringWidth(item.label)+2 > labelWidth+2 && labelWidth > 0 {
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
		if item.notebook != nil {
			parts := []string{termtext.Line(item.notebook.Note.ID)}
			snippet := strings.TrimSpace(termtext.Line(item.notebook.Snippet))
			if snippet != "" && snippet != filepathSlash(item.notebook.Note.ID) {
				parts = append(parts, snippet)
			}
			return strings.Join(parts, " · ")
		}
		if item.noteID != "" {
			return fmt.Sprintf("Open %s · Enter open · Ctrl+T show in tree", item.noteID)
		}
	case paletteTagItem:
		if item.tag != "" {
			return fmt.Sprintf("Show #%s in the picker · Enter filter", item.tag)
		}
	case paletteHeadingItem:
		if item.noteID != "" {
			return fmt.Sprintf("Jump to %s · Enter jump", item.noteID)
		}
	}
	return ""
}

func filepathSlash(path string) string {
	return strings.ReplaceAll(path, "\\", "/")
}
