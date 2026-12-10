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
	revision        uint64
	valid           bool
	matches         []searchMatch
	err             error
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

func (m *Model) collectSearchMatches(cache *noteSearchCache, query string, word bool) {
	caseMode, revision := m.Config.TUI.SearchCase, m.Editor.Revision()
	if cache.valid && cache.query == query && cache.word == word && cache.caseMode == caseMode && cache.revision == revision {
		return
	}
	*cache = noteSearchCache{query: query, word: word, caseMode: caseMode, revision: revision, valid: true}
	cache.matches, cache.err = findVimPatternMatches(m.Editor.Value(), query, caseMode, word)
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
	query := input.field.Value()
	input.current, input.status = -1, ""
	if query != "" {
		m.collectSearchMatches(&input.cache, query, false)
		input.current, input.status = noteSearchResult(input.cache, input.start, input.direction)
	}
	if input.current == -1 {
		m.Editor.restoreSearchPosition(input.start, input.scroll)
		return
	}
	m.Editor.Pos = input.cache.matches[input.current].Start
	m.Editor.render()
}

func (m *Model) acceptNoteSearch(input *noteSearchInput) {
	query := input.field.Value()
	if query == "" && m.NoteSearch == "" {
		m.closeOverlay()
		m.Message = "No previous search pattern"
		return
	}
	if query != "" {
		m.collectSearchMatches(&input.cache, query, false)
		if input.cache.err != nil {
			input.status = input.cache.err.Error()
			return
		}
		m.rememberNoteSearch(query)
		m.NoteSearch, m.NoteSearchWord = query, false
		m.noteSearchCache = input.cache
	}
	// Use the original cursor even if an incremental match is visible.
	m.Editor.restoreSearchPosition(input.start, input.scroll)
	m.noteSearchInput = nil
	m.closeOverlay()
	m.focus("editor")
	m.Editor.Escape()
	m.Editor.Pos = input.start
	m.noteSearchDirection = input.direction
	m.match(input.direction)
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
	m.collectSearchMatches(&m.noteSearchCache, m.NoteSearch, m.NoteSearchWord)
	index, status := noteSearchResult(m.noteSearchCache, m.Editor.Pos, direction)
	m.Message = status
	m.noteSearchHighlighted = index >= 0
	if index >= 0 {
		m.Editor.Pos = m.noteSearchCache.matches[index].Start
		m.Editor.render()
	}
}

func (m *Model) searchWord(direction searchDirection) {
	word, start := m.Editor.SearchWord()
	if word == "" {
		m.Message = "No word under cursor"
		return
	}
	m.NoteSearch, m.NoteSearchWord = word, true
	m.noteSearchDirection = direction
	m.Editor.Pos = start
	m.match(direction)
}

func noteSearchResult(cache noteSearchCache, pos int, direction searchDirection) (int, string) {
	if cache.err != nil {
		return -1, cache.err.Error()
	}
	if len(cache.matches) == 0 {
		return -1, "Pattern not found: " + cache.query
	}
	index, _ := slices.BinarySearchFunc(cache.matches, pos, func(match searchMatch, pos int) int {
		return match.Start - pos
	})
	var wrap string
	if direction == searchBackward {
		index--
		if index < 0 {
			index = len(cache.matches) - 1
			wrap = " · search hit TOP, continuing at BOTTOM"
		}
	} else {
		for index < len(cache.matches) && cache.matches[index].Start <= pos {
			index++
		}
		if index == len(cache.matches) {
			index = 0
			wrap = " · search hit BOTTOM, continuing at TOP"
		}
	}
	return index, fmt.Sprintf("%s%s [%d/%d]%s", searchPrompt(direction), cache.query, index+1, len(cache.matches), wrap)
}
