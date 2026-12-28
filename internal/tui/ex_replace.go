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
	vimPatternMatch // absolute byte/rune offsets into source, including captures
	lineEnding      string
	text            string // expanded only for ready edits or accepted replacements
}

type replacementMetrics struct {
	literalBytes  int // literal bytes excluding line breaks
	literalBreaks int // literal newlines, expanded to the current line ending
}

type exSubstitution struct {
	pattern, replacement string
}

type substitutionConfirm struct {
	source        string
	parts         []replacementPart
	metrics       replacementMetrics
	replacements  []preparedReplacement
	accepted      []preparedReplacement
	acceptedBytes int
	limitHit      bool
	index         int
	start, top    int
}

func measureReplacementParts(parts []replacementPart) replacementMetrics {
	var metrics replacementMetrics
	for _, part := range parts {
		if part.group >= 0 {
			continue
		}
		breaks := strings.Count(part.literal, "\n")
		metrics.literalBytes += len(part.literal) - breaks
		metrics.literalBreaks += breaks
	}
	return metrics
}

// expansionBytes reports the UTF-8 byte length expandReplacement would produce
// for match without allocating the expanded string.
func (m replacementMetrics) expansionBytes(parts []replacementPart, source string, match vimPatternMatch, newline string) int {
	total := m.literalBytes + m.literalBreaks*len(newline)
	for _, part := range parts {
		switch {
		case part.group < 0:
		case part.group == 0:
			total += match.ByteEnd - match.ByteStart
		case part.group <= len(match.Captures):
			capture := match.Captures[part.group-1]
			if capture.Found {
				total += capture.ByteEnd - capture.ByteStart
			}
		}
	}
	return total
}

// prepareSubstitution validates the entire command and captures replacement
// matches against the same source before any edit or confirmation takes place.
// Each logical line is matched on its own content, so atoms and classes cannot
// consume line breaks and every reported offset remains in original-buffer
// coordinates. Non-confirming replacements are rejected as soon as their
// aggregate UTF-8 size cannot fit the editor limit, before any replacement text
// is expanded; confirmation expands only the current prompt and accepted edits.
func (m *Model) prepareSubstitution(first, last int, sub exSubstitution, flags string) (string, []replacementPart, []preparedReplacement, error) {
	e := m.Editor
	parts, err := parseReplacement(sub.replacement)
	if err != nil {
		return "", nil, nil, err
	}
	caseMode := m.Config.TUI.SearchCase
	for _, flag := range flags {
		if flag == 'i' {
			caseMode = "ignore"
		} else if flag == 'I' {
			caseMode = "match"
		}
	}
	pattern, err := compileVimPattern(sub.pattern, caseMode, false)
	if err != nil {
		return "", nil, nil, err
	}
	metrics := measureReplacementParts(parts)
	source := e.Value()
	globally := strings.ContainsRune(flags, 'g')
	confirming := strings.ContainsRune(flags, 'c')
	projectedSize := len(source)
	var replacements []preparedReplacement
	if first <= last {
		lineStart := e.lineStartAt(first)
		lineByteStart := len(string(e.Text[:lineStart]))
		for line := first; line <= last; line++ {
			lineEnd := e.lineEnd(lineStart)
			content := string(e.Text[lineStart:lineEnd])
			breakLen := e.lineBreakLenAt(lineEnd)
			lineEnding := e.newline
			if breakLen > 0 {
				lineEnding = string(e.Text[lineEnd : lineEnd+breakLen])
			}
			for _, match := range pattern.findMatchesInLine(content, true) {
				absolute := searchMatch{
					Start:     lineStart + match.Start,
					End:       lineStart + match.End,
					ByteStart: lineByteStart + match.ByteStart,
					ByteEnd:   lineByteStart + match.ByteEnd,
				}
				match.searchMatch = absolute
				for i := range match.Captures {
					capture := &match.Captures[i]
					if capture.Found {
						capture.Start += lineStart
						capture.End += lineStart
						capture.ByteStart += lineByteStart
						capture.ByteEnd += lineByteStart
					}
				}
				if !confirming {
					projectedSize += metrics.expansionBytes(parts, source, match, lineEnding) - (absolute.ByteEnd - absolute.ByteStart)
					// Even deleting every remaining source byte after this match
					// could not bring the aggregate back under the limit.
					if projectedSize-(len(source)-absolute.ByteEnd) > maxEditable {
						return "", nil, nil, fmt.Errorf("%s", noteLimitMessage)
					}
				}
				replacements = append(replacements, preparedReplacement{vimPatternMatch: match, lineEnding: lineEnding})
				if !globally {
					break
				}
			}
			if line == last {
				break
			}
			next := lineEnd + breakLen
			// A trailing break terminates the last logical line rather than
			// starting another one, matching Editor.lastLine.
			if next >= len(e.Text) {
				break
			}
			lineByteStart += len(content) + breakLen
			lineStart = next
		}
	}
	if !confirming {
		// The lower-bound check above exits early for expanding replacements;
		// this exact aggregate check rejects an over-limit result before any
		// replacement text is expanded or command state changes.
		if projectedSize > maxEditable {
			return "", nil, nil, fmt.Errorf("%s", noteLimitMessage)
		}
		for i := range replacements {
			replacements[i].text = expandReplacement(parts, source, replacements[i].vimPatternMatch, replacements[i].lineEnding)
			replacements[i].Captures = nil
		}
	}
	return source, parts, replacements, nil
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
	// A staged Visual Block insert is committed before the substitution takes
	// its source snapshot, so offsets and undo snapshots use the complete edit.
	m.commitVisualBlockInput()
	source, parts, replaces, err := m.prepareSubstitution(first, last, sub, flags)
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
		if !m.applyReplacements(source, replaces) {
			m.Message = noteLimitMessage
			return nil
		}
		m.Message = substitutionMessage(len(replaces))
		return nil
	}
	m.substitution = &substitutionConfirm{
		source: source, parts: parts, metrics: measureReplacementParts(parts),
		replacements: replaces, acceptedBytes: len(source),
		start: m.Editor.Pos, top: m.Editor.Area.ScrollYOffset(),
	}
	m.setOverlay("substitute")
	m.previewSubstitution()
	return nil
}

func (m *Model) previewSubstitution() {
	conf := m.substitution
	m.Editor.Pos = conf.replacements[conf.index].Start
	m.Editor.render()
}

func (conf *substitutionConfirm) replacementDelta(edit preparedReplacement) int {
	return conf.metrics.expansionBytes(conf.parts, conf.source, edit.vimPatternMatch, edit.lineEnding) - (edit.ByteEnd - edit.ByteStart)
}

func (m *Model) finishSubstitution(conf *substitutionConfirm) {
	m.substitution = nil
	m.closeOverlay()
	m.Editor.restoreSearchPosition(conf.start, conf.top)
	accepted := conf.accepted
	if len(accepted) > 0 {
		expanded := make([]preparedReplacement, len(accepted))
		for i, edit := range accepted {
			edit.text = expandReplacement(conf.parts, conf.source, edit.vimPatternMatch, edit.lineEnding)
			expanded[i] = edit
		}
		if m.applyReplacements(conf.source, expanded) {
			accepted = expanded
		} else {
			conf.limitHit = true
			accepted = nil
		}
	}
	if conf.limitHit {
		m.Message = noteLimitMessage
	} else {
		m.Message = substitutionMessage(len(accepted))
	}
}

func (m *Model) substitutionKey(key string) tea.Cmd {
	conf := m.substitution
	if conf == nil {
		m.closeOverlay()
		return nil
	}
	switch key {
	case "y", "l":
		edit := conf.replacements[conf.index]
		delta := conf.replacementDelta(edit)
		if conf.acceptedBytes+delta > maxEditable {
			// The chosen aggregate is one compound edit. Rejecting it discards
			// every previously staged acceptance too; voluntary y+n, n+y, y+q
			// and l subsets remain available when their aggregate fits.
			conf.limitHit = true
			conf.accepted = nil
			conf.index = len(conf.replacements)
		} else {
			conf.accepted = append(conf.accepted, edit)
			conf.acceptedBytes += delta
			conf.index++
		}
	case "n":
		conf.index++
	case "a":
		total := conf.acceptedBytes
		for _, edit := range conf.replacements[conf.index:] {
			total += conf.replacementDelta(edit)
		}
		if total > maxEditable {
			conf.limitHit = true
			conf.accepted = nil
			conf.index = len(conf.replacements)
		} else {
			conf.accepted = append(conf.accepted, conf.replacements[conf.index:]...)
			conf.acceptedBytes = total
			conf.index = len(conf.replacements)
		}
	case "esc", "ctrl+c", "q":
		conf.index = len(conf.replacements)
	default:
		return nil
	}
	if key == "l" || conf.index == len(conf.replacements) {
		m.finishSubstitution(conf)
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
		edit := conf.replacements[conf.index]
		text := expandReplacementPreview(conf.parts, conf.source, edit.vimPatternMatch, edit.lineEnding)
		return fmt.Sprintf("replace with %s (y/n/a/q/l)?", termtext.Line(text))
	}
	return ""
}

const substitutionPreviewLimit = 160

type boundedReplacementPreview struct {
	text      strings.Builder
	limit     int
	truncated bool
}

func (w *boundedReplacementPreview) writeString(text string) {
	if text == "" || w.truncated {
		return
	}
	remaining := w.limit - w.text.Len()
	if remaining <= 0 {
		w.truncated = true
		return
	}
	if len(text) > remaining {
		cut := remaining
		for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut--
		}
		w.text.WriteString(text[:cut])
		w.truncated = true
		return
	}
	w.text.WriteString(text)
}

func (w *boundedReplacementPreview) writeLiteral(literal, newline string) {
	for len(literal) > 0 && !w.truncated {
		if i := strings.IndexByte(literal, '\n'); i >= 0 {
			if i > 0 {
				w.writeString(literal[:i])
			}
			if w.truncated {
				return
			}
			w.writeString(newline)
			literal = literal[i+1:]
			continue
		}
		w.writeString(literal)
	}
}

// expandReplacementPreview expands only enough of a replacement for the
// confirmation prompt. It bounds memory even when a match has a very large
// capture referenced many times, so previewing never allocates an over-limit
// expanded string.
func expandReplacementPreview(parts []replacementPart, source string, match vimPatternMatch, newline string) string {
	w := boundedReplacementPreview{limit: substitutionPreviewLimit}
	for _, part := range parts {
		if w.truncated {
			break
		}
		switch {
		case part.group < 0:
			w.writeLiteral(part.literal, newline)
		case part.group == 0:
			w.writeString(source[match.ByteStart:match.ByteEnd])
		case part.group <= len(match.Captures):
			capture := match.Captures[part.group-1]
			if capture.Found {
				w.writeString(source[capture.ByteStart:capture.ByteEnd])
			}
		}
	}
	if w.truncated {
		return w.text.String() + "…"
	}
	return w.text.String()
}

// replacementResultBytes reports the UTF-8 byte length of source after all
// replacements, without allocating the result buffer.
func replacementResultBytes(source string, replacements []preparedReplacement) int {
	size := len(source)
	for _, edit := range replacements {
		size += len(edit.text) - (edit.ByteEnd - edit.ByteStart)
	}
	return size
}

func (m *Model) applyReplacements(source string, replacements []preparedReplacement) bool {
	if len(replacements) == 0 {
		return true
	}
	if replacementResultBytes(source, replacements) > maxEditable {
		return false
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
	return true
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
