//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
)

type replacementPart struct {
	literal string
	group   int // -1 for literal text, 0 for the full pattern match
}

type preparedReplacement struct {
	searchMatch
	text string
}

type exSubstitution struct {
	pattern, replacement string
}

type substitutionConfirm struct {
	source       string
	replacements []preparedReplacement
	accepted     []preparedReplacement
	index        int
	start, top   int
}

// prepareSubstitution validates the entire command and captures replacement
// text against the same source before any edit or confirmation takes place.
func (m *Model) prepareSubstitution(first, last int, sub exSubstitution, flags string) (string, []preparedReplacement, error) {
	e := m.Editor
	parts, err := parseReplacement(sub.replacement)
	if err != nil {
		return "", nil, err
	}
	caseMode := m.Config.TUI.SearchCase
	for _, flag := range flags {
		if flag == 'i' {
			caseMode = "ignore"
		} else if flag == 'I' {
			caseMode = "match"
		}
	}
	start := e.lineStartAt(first)
	end := e.lineEnd(e.lineStartAt(last))
	source := e.Value()
	byteStart := len(string(e.Text[:start]))
	matches, err := findVimPatternMatchesWithCaptures(source[byteStart:], sub.pattern, caseMode, false)
	if err != nil {
		return "", nil, err
	}
	globally := strings.ContainsRune(flags, 'g')
	var replacements []preparedReplacement
	lineStart, lineEnd := start, e.lineEnd(start)
	lastReplacedLine := -1
	for _, match := range matches {
		position := start + match.Start
		if position > end {
			break
		}
		for position > lineEnd {
			lineStart = e.stepForward(lineEnd)
			lineEnd = e.lineEnd(lineStart)
		}
		if !globally && lineStart == lastReplacedLine {
			continue
		}
		lastReplacedLine = lineStart
		lineEnding := e.newline
		if n := e.lineBreakLenAt(lineEnd); n > 0 {
			lineEnding = string(e.Text[lineEnd : lineEnd+n])
		}
		absolute := searchMatch{Start: position, End: start + match.End, ByteStart: byteStart + match.ByteStart, ByteEnd: byteStart + match.ByteEnd}
		text := expandReplacement(parts, source[byteStart:], match, lineEnding)
		replacements = append(replacements, preparedReplacement{absolute, text})
	}
	return source, replacements, nil
}

func expandReplacement(parts []replacementPart, source string, match vimPatternMatch, newline string) string {
	var result strings.Builder
	for _, part := range parts {
		switch {
		case part.group < 0:
			result.WriteString(strings.ReplaceAll(part.literal, "\n", newline))
		case part.group == 0:
			result.WriteString(source[match.ByteStart:match.ByteEnd])
		case part.group <= len(match.Captures):
			capture := match.Captures[part.group-1]
			if capture.Found {
				result.WriteString(source[capture.ByteStart:capture.ByteEnd])
			}
		}
	}
	return result.String()
}

func (m *Model) startSubstitution(first, last int, sub exSubstitution, flags string) error {
	if m.Editor == nil || m.Active == nil {
		return fmt.Errorf("Open a note first")
	}
	if sub.pattern == "" {
		if m.NoteSearch == "" {
			return fmt.Errorf("No previous search pattern")
		}
		sub.pattern = m.NoteSearch
	}
	source, replaces, err := m.prepareSubstitution(first, last, sub, flags)
	if err != nil {
		return err
	}
	if len(replaces) == 0 {
		return fmt.Errorf("Pattern not found: %s", sub.pattern)
	}
	if m.Overlay == "command" {
		m.closeOverlay()
	}
	m.lastSubstitution = &sub
	m.NoteSearch, m.NoteSearchWord, m.noteSearchLiteral = sub.pattern, false, false
	m.noteSearchOffset, m.noteSearchLanding = searchOffset{}, searchLanding{}
	m.noteSearchDirection = searchForward
	m.noteSearchHighlighted = true
	m.focus("editor")
	m.Editor.Escape()
	if !strings.ContainsRune(flags, 'c') {
		m.applyReplacements(source, replaces)
		m.Message = substitutionMessage(len(replaces))
		return nil
	}
	m.substitution = &substitutionConfirm{source: source, replacements: replaces, start: m.Editor.Pos, top: m.Editor.Area.ScrollYOffset()}
	m.setOverlay("substitute")
	m.previewSubstitution()
	return nil
}

func (m *Model) previewSubstitution() {
	conf := m.substitution
	m.Editor.Pos = conf.replacements[conf.index].Start
	m.Editor.render()
}

func (m *Model) substitutionKey(key string) tea.Cmd {
	conf := m.substitution
	if conf == nil {
		m.closeOverlay()
		return nil
	}
	switch key {
	case "y", "l":
		conf.accepted = append(conf.accepted, conf.replacements[conf.index])
		conf.index++
	case "n":
		conf.index++
	case "a":
		conf.accepted = append(conf.accepted, conf.replacements[conf.index:]...)
		conf.index = len(conf.replacements)
	case "esc", "ctrl+c", "q":
		conf.index = len(conf.replacements)
	default:
		return nil
	}
	if key == "l" || conf.index == len(conf.replacements) {
		m.substitution = nil
		m.closeOverlay()
		m.Editor.restoreSearchPosition(conf.start, conf.top)
		m.applyReplacements(conf.source, conf.accepted)
		m.Message = substitutionMessage(len(conf.accepted))
	} else {
		m.previewSubstitution()
	}
	return nil
}

func substitutionMessage(count int) string {
	if count == 1 {
		return "1 substitution"
	}
	return fmt.Sprintf("%d substitutions", count)
}

func (m *Model) substitutionPrompt() string {
	if conf := m.substitution; conf != nil {
		return fmt.Sprintf("replace with %s (y/n/a/q/l)?", termtext.Line(conf.replacements[conf.index].text))
	}
	return ""
}

func (m *Model) applyReplacements(source string, replacements []preparedReplacement) {
	if len(replacements) == 0 {
		return
	}
	e := m.Editor
	var result strings.Builder
	result.Grow(len(source))
	previous, lastStart := 0, 0
	for _, edit := range replacements {
		result.WriteString(source[previous:edit.ByteStart])
		lastStart = result.Len()
		result.WriteString(edit.text)
		previous = edit.ByteEnd
	}
	result.WriteString(source[previous:])
	changed := result.String()
	lastPos := utf8.RuneCountInString(changed[:lastStart])
	if changed != source {
		before := e.snapshot()
		e.replaceText(changed, lastPos)
		e.pushUndo(before)
		m.Dirty = true
		m.LastEdit = time.Now()
	}
	e.Pos = e.firstNonblank(e.lineStart(lastPos))
	e.render()
}

func parseReplacement(text string) ([]replacementPart, error) {
	parts := make([]replacementPart, 0, 4)
	var literal strings.Builder
	flush := func() {
		if literal.Len() > 0 {
			parts = append(parts, replacementPart{literal: literal.String(), group: -1})
			literal.Reset()
		}
	}
	for i := 0; i < len(text); i++ {
		ch := text[i]
		switch ch {
		case '&':
			flush()
			parts = append(parts, replacementPart{group: 0})
		case '\\':
			i++
			if i >= len(text) {
				return nil, fmt.Errorf("Malformed replacement: trailing backslash")
			}
			ch = text[i]
			switch {
			case ch >= '0' && ch <= '9':
				flush()
				parts = append(parts, replacementPart{group: int(ch - '0')})
			case ch == '\\', ch == '&':
				literal.WriteByte(ch)
			case ch == 't':
				literal.WriteByte('\t')
			case ch == 'r':
				literal.WriteByte('\n')
			default:
				return nil, fmt.Errorf("Notes doesn't support this replacement item: \\%c", ch)
			}
		default:
			literal.WriteByte(ch)
		}
	}
	flush()
	return parts, nil
}
