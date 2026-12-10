//go:build !plan9

package tui

import (
	"fmt"
	"slices"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
)

const maxNoteSearchHistory = 50

type noteSearchInput struct {
	field         textinput.Model
	direction     searchDirection
	start, scroll int
	historyAt     int
	draft, status string
	pasteWord     bool
	cache         noteSearchCache
	current       int // index into cache.matches, or -1
}

type noteSearchCache struct {
	query, caseMode string
	word            bool
	literal         bool
	revision        uint64
	valid           bool
	matches         []searchMatch
	err             error
}

type searchLanding struct {
	valid      bool
	start, pos int
	revision   uint64
}

func (m *Model) find(direction searchDirection) {
	if m.Active == nil || m.Editor == nil {
		m.Message = "Open a note to search within it"
		return
	}
	input := textinput.New()
	input.Prompt = searchPrompt(direction)
	input.Focus()
	m.noteSearchInput = &noteSearchInput{
		field: input, direction: direction, start: m.Editor.Pos, scroll: m.Editor.Area.ScrollYOffset(),
		historyAt: len(m.noteSearchHistory), current: -1,
	}
	m.setOverlay("find")
}

func (m *Model) collectSearchMatches(cache *noteSearchCache, query string, word, literal bool) {
	caseMode, revision := m.Config.TUI.SearchCase, m.Editor.Revision()
	if cache.valid && cache.query == query && cache.word == word && cache.literal == literal && cache.caseMode == caseMode && cache.revision == revision {
		return
	}
	*cache = noteSearchCache{query: query, word: word, literal: literal, caseMode: caseMode, revision: revision, valid: true}
	if literal {
		cache.matches, cache.err = findLiteralSearchMatches(m.Editor.Value(), query, caseMode)
	} else {
		cache.matches, cache.err = findVimPatternMatches(m.Editor.Value(), query, caseMode, word)
	}
}

func searchPrompt(direction searchDirection) string {
	if direction == searchBackward {
		return "?"
	}
	return "/"
}

func (m *Model) cancelNoteSearch() {
	if input := m.noteSearchInput; input != nil && m.Editor != nil {
		m.Editor.restoreSearchPosition(input.start, input.scroll)
	}
	m.noteSearchInput = nil
}

func (e *Editor) restoreSearchPosition(pos, top int) {
	e.Pos = pos
	e.render()
	if e.Area.ScrollYOffset() == top {
		return
	}
	// Bubbles keeps its viewport private. Resize it around the current cursor
	// to reestablish the saved top, including when it was inside a wrapped row.
	height := e.Area.Height()
	display := e.Area.Value()
	e.Area.SetHeight(height + len(display) + 1)
	e.Area.View() // ensure the viewport has content before repositioning it
	area := e.Area
	area.SetVirtualCursor(false)
	area.Focus()
	cursor := area.Cursor()
	e.Area.SetHeight(max(1, cursor.Position.Y-top+1))
	e.Area.SetHeight(height)
}

func (m *Model) noteSearchKey(k tea.KeyPressMsg) tea.Cmd {
	input := m.noteSearchInput
	if input == nil {
		m.closeOverlay()
		return nil
	}
	key := keyName(k)
	if input.pasteWord {
		input.pasteWord = false
		if key == "ctrl+w" {
			word, _ := m.Editor.searchWordAt(input.start)
			return m.updateNoteSearchInput(tea.PasteMsg{Content: word})
		}
	}
	switch key {
	case "ctrl+r":
		input.pasteWord = true
	case "backspace":
		if input.field.Value() == "" {
			m.closeOverlay()
			return nil
		}
		return m.updateNoteSearchInput(k)
	case "up", "down":
		if len(m.noteSearchHistory) == 0 {
			return nil
		}
		if input.historyAt == len(m.noteSearchHistory) && key == "up" {
			input.draft = input.field.Value()
		}
		if key == "up" {
			input.historyAt = max(0, input.historyAt-1)
		} else {
			input.historyAt = min(len(m.noteSearchHistory), input.historyAt+1)
		}
		value := input.draft
		if input.historyAt < len(m.noteSearchHistory) {
			value = m.noteSearchHistory[input.historyAt]
		}
		input.field.SetValue(value)
		input.field.CursorEnd()
		m.previewNoteSearch(input)
	case "enter":
		m.acceptNoteSearch(input)
	case "ctrl+u":
		input.field.SetValue("")
		m.previewNoteSearch(input)
	default:
		return m.updateNoteSearchInput(k)
	}
	return nil
}

func (m *Model) updateNoteSearchInput(msg tea.Msg) tea.Cmd {
	input := m.noteSearchInput
	if input == nil {
		return nil
	}
	before := input.field.Value()
	field, cmd := input.field.Update(msg)
	input.field = field
	if input.field.Value() != before {
		m.previewNoteSearch(input)
	}
	return cmd
}

func (e *Editor) searchWordAt(pos int) (string, int) {
	previous := e.Pos
	e.Pos = pos
	word, start := e.SearchWord()
	e.Pos = previous
	return word, start
}

func (m *Model) previewNoteSearch(input *noteSearchInput) {
	raw := input.field.Value()
	input.current, input.status = -1, ""
	if raw == "" {
		m.Editor.restoreSearchPosition(input.start, input.scroll)
		return
	}
	command, err := parseSearchCommand(searchPrompt(input.direction) + raw)
	if err == nil {
		m.collectInputSearch(input, command)
		input.current, input.status = noteSearchResult(input.cache, input.start, input.direction, m.searchOffsets(command.Offset))
	} else {
		input.status = err.Error()
	}
	if input.current == -1 {
		m.Editor.restoreSearchPosition(input.start, input.scroll)
		return
	}
	m.Editor.Pos = m.Editor.positionForSearch(input.cache.matches[input.current], command.Offset)
	m.Editor.render()
}

func (m *Model) acceptNoteSearch(input *noteSearchInput) {
	raw := input.field.Value()
	command, err := parseSearchCommand(searchPrompt(input.direction) + raw)
	if err != nil {
		input.status = err.Error()
		return
	}
	if command.Pattern == "" && m.NoteSearch == "" {
		m.closeOverlay()
		m.Message = "No previous search pattern"
		return
	}
	if raw != "" {
		m.collectInputSearch(input, command)
		if input.cache.err != nil {
			input.status = input.cache.err.Error()
			return
		}
		m.rememberNoteSearch(raw)
		if command.Pattern != "" {
			m.NoteSearch, m.NoteSearchWord, m.noteSearchLiteral = command.Pattern, false, false
		}
		m.noteSearchOffset = command.Offset
		m.noteSearchCache = input.cache
	}
	// Use the original cursor even if an incremental match is visible.
	m.Editor.restoreSearchPosition(input.start, input.scroll)
	m.noteSearchInput = nil
	m.closeOverlay()
	m.focus("editor")
	if !m.Editor.inVisual() {
		m.Editor.Escape()
	}
	m.Editor.Pos = input.start
	m.noteSearchDirection = input.direction
	m.match(input.direction)
}

func (m *Model) collectInputSearch(input *noteSearchInput, command searchCommand) {
	if command.Pattern == "" && m.NoteSearch != "" {
		m.collectSearchMatches(&input.cache, m.NoteSearch, m.NoteSearchWord, m.noteSearchLiteral)
		return
	}
	m.collectSearchMatches(&input.cache, command.Pattern, false, false)
}

func (m *Model) rememberNoteSearch(query string) {
	if index := slices.Index(m.noteSearchHistory, query); index >= 0 {
		m.noteSearchHistory = slices.Delete(m.noteSearchHistory, index, index+1)
	}
	if len(m.noteSearchHistory) == maxNoteSearchHistory {
		m.noteSearchHistory = slices.Delete(m.noteSearchHistory, 0, 1)
	}
	m.noteSearchHistory = append(m.noteSearchHistory, query)
}

func (m *Model) match(direction searchDirection) {
	if m.Editor == nil || m.NoteSearch == "" {
		return
	}
	m.collectSearchMatches(&m.noteSearchCache, m.NoteSearch, m.NoteSearchWord, m.noteSearchLiteral)
	index, status := noteSearchResult(m.noteSearchCache, m.Editor.Pos, direction, m.searchOffsets(m.noteSearchOffset))
	m.Message = status
	m.noteSearchHighlighted = index >= 0
	if index >= 0 {
		from := m.Editor.jumpPosition()
		match := m.noteSearchCache.matches[index]
		m.Editor.Pos = m.Editor.positionForSearch(match, m.noteSearchOffset)
		m.noteSearchLanding = searchLanding{true, match.Start, m.Editor.Pos, m.Editor.Revision()}
		m.Editor.render()
		m.Editor.recordJumpFrom(from)
	}
}

func (m *Model) searchWord(direction searchDirection) {
	m.searchWordKind(direction, false)
}

func (m *Model) searchWordKind(direction searchDirection, literal bool) {
	word, start := m.Editor.SearchWord()
	if word == "" {
		m.Message = "No word under cursor"
		return
	}
	m.NoteSearch, m.NoteSearchWord, m.noteSearchLiteral = word, !literal, literal
	m.noteSearchOffset = searchOffset{}
	m.noteSearchDirection = direction
	m.Editor.Pos = start
	m.match(direction)
}

func (m *Model) searchOffsets(offset searchOffset) func(searchMatch) int {
	return func(match searchMatch) int { return m.Editor.positionForSearch(match, offset) }
}

func (e *Editor) positionForSearch(match searchMatch, offset searchOffset) int {
	pos := match.Start
	if offset.Kind == searchOffsetNone {
		return pos
	}
	if offset.Kind == searchOffsetLine {
		line, _ := e.lineCol(match.Start)
		delta := min(len(e.Text), max(-len(e.Text), offset.Delta))
		return e.firstNonblank(e.lineStartAt(max(1, line+1+delta)))
	}
	if offset.Kind == searchOffsetEnd && match.End > match.Start {
		pos = e.stepBackward(match.End)
	}
	for delta := offset.Delta; delta > 0 && pos < len(e.Text); delta-- {
		pos = e.stepForward(pos)
	}
	for delta := offset.Delta; delta < 0 && pos > 0; delta++ {
		pos = e.stepBackward(pos)
	}
	return e.clampPos(pos)
}

func noteSearchResult(cache noteSearchCache, pos int, direction searchDirection, position func(searchMatch) int) (int, string) {
	if cache.err != nil {
		return -1, cache.err.Error()
	}
	if len(cache.matches) == 0 {
		return -1, "Pattern not found: " + cache.query
	}
	index, _ := slices.BinarySearchFunc(cache.matches, pos, func(match searchMatch, pos int) int {
		return position(match) - pos
	})
	var wrap string
	if direction == searchBackward {
		index--
		if index < 0 {
			index = len(cache.matches) - 1
			wrap = " · search hit TOP, continuing at BOTTOM"
		}
	} else {
		for index < len(cache.matches) && position(cache.matches[index]) <= pos {
			index++
		}
		if index == len(cache.matches) {
			index = 0
			wrap = " · search hit BOTTOM, continuing at TOP"
		}
	}
	return index, fmt.Sprintf("%s%s [%d/%d]%s", searchPrompt(direction), cache.query, index+1, len(cache.matches), wrap)
}
