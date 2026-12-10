//go:build !plan9

package tui

import (
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/internal/theme"
)

func (m *Model) runEx(ex ExParseResult) tea.Cmd {
	if ex.Err != nil {
		m.DialogMessage = ex.Err.Error()
		return nil
	}
	if ex.Kind == ExParseAddress && ex.Range.Single && ex.Range.Start.Kind == ExAddressLine && ex.Range.Start.Offset == 0 && m.Editor != nil {
		// Plain :N has always moved to the last line when the address is
		// beyond the note. Validate actual command ranges independently.
		m.closeOverlay()
		m.gotoLine(max(1, ex.Range.Start.Line))
		return nil
	}
	first, last, err := m.resolveExRange(ex.Range)
	if err != nil {
		m.DialogMessage = err.Error()
		return nil
	}
	if ex.Kind == ExParseSubstitute {
		if first < 1 || last < 1 {
			m.DialogMessage = "Invalid range"
			return nil
		}
		sub := ex.Substitute
		command := exSubstitution{sub.Pattern, unescapeReplacementDelimiter(sub.Replacement, sub.Delimiter)}
		if sub.Repeat {
			if m.lastSubstitution == nil {
				m.DialogMessage = "No previous substitute regular expression"
				return nil
			}
			command = *m.lastSubstitution
		}
		if err := m.startSubstitution(first, last, command, sub.FlagText); err != nil {
			m.DialogMessage = err.Error()
		}
		return nil
	}
	if ex.Command == "edit" && ex.Args != "" {
		if path.Ext(ex.Args) == "" {
			ex.Args += ".md"
		}
		if _, _, err := m.Store.Resolve(ex.Args); err != nil {
			m.DialogMessage = err.Error()
			return nil
		}
	}
	if ex.Command == "colorscheme" && ex.Args != "" {
		if _, ok := theme.Lookup(ex.Args); !ok {
			m.DialogMessage = fmt.Sprintf("Cannot find color scheme %q", ex.Args)
			return nil
		}
	}
	if m.Dirty && !ex.Bang && (ex.Command == "quit" || ex.Command == "quitall" || ex.Command == "edit" && ex.Args == "") {
		m.DialogMessage = unsavedExMessage
		return nil
	}
	m.closeOverlay()
	if ex.Kind == ExParseAddress {
		m.gotoLine(max(1, last))
		return nil
	}
	switch ex.Command {
	case "quit", "quitall":
		return m.exQuit(ex.Bang, false)
	case "xit", "xa", "wq", "wqa":
		return m.exQuit(false, true)
	case "update", "write", "wall":
		return m.action("save")
	case "edit":
		return m.exEdit(ex.Args, ex.Bang)
	case "enew":
		return m.action("new")
	case "nohlsearch":
		m.noteSearchHighlighted = false
	case "colorscheme":
		m.exTheme(ex.Args)
		if ex.Args == theme.Default {
			return m.queryTerminalTheme()
		}
	case "help":
		m.openHelp(ex.Args)
	case "set", "settings":
		cmd := m.openSettings(false)
		if ex.Args != "" {
			m.Settings.Filter.SetValue(ex.Args)
			m.Settings.Filter.CursorEnd()
		}
		return cmd
	case "find":
		return m.exFind(ex.Args)
	default:
		return m.action(ex.Command)
	}
	return nil
}

func (m *Model) resolveExRange(r ExRange) (int, int, error) {
	if m.Editor == nil {
		if r.Present {
			return 0, 0, errors.New("Open a note first")
		}
		return 1, 1, nil
	}
	last, _ := m.Editor.lineCol(m.Editor.lastLine())
	last++
	current, _ := m.Editor.lineCol(m.Editor.Pos)
	current = min(last, current+1)
	if !r.Present {
		return current, current, nil
	}
	if r.All {
		return 1, last, nil
	}
	first := resolveExAddress(r.Start, current, last)
	end := first
	if !r.Single {
		if r.Separator == ';' {
			current = first
		}
		end = resolveExAddress(r.End, current, last)
	}
	if first < 0 || end < first || end > last {
		return 0, 0, errors.New("Invalid range")
	}
	return first, end, nil
}

func resolveExAddress(a ExAddress, current, last int) int {
	base := current
	switch a.Kind {
	case ExAddressLast:
		base = last
	case ExAddressLine:
		base = a.Line
	}
	if base < 0 || a.Offset < -base || a.Offset > last-base {
		return -1
	}
	return base + a.Offset
}

func exPaletteItem(ex ExParseResult) commandItem {
	label := ex.Command
	switch ex.Kind {
	case ExParseAddress:
		label = "Go to addressed line"
		if ex.Range.Single && ex.Range.Start.Kind == ExAddressLine && ex.Range.Start.Offset == 0 {
			label = "Go to line " + strconv.Itoa(ex.Range.Start.Line)
		}
	case ExParseSubstitute:
		label = "Substitute in the note"
	case ExParseCommand:
		switch ex.Command {
		case "quit", "quitall":
			label = "Quit"
		case "xit", "wq", "wqa", "xa":
			label = "Save and quit"
		case "write", "wall", "update":
			label = "Save note"
		case "edit":
			label = "Edit note"
		case "nohlsearch":
			label = "Clear search highlights"
		case "colorscheme":
			label = "Change session theme"
		case "set", "settings":
			label = "Configure Notes"
		case "find":
			label = "Find note"
		default:
			if action, ok := ActionByLegacyID(ex.Command); ok {
				label = action.Label
			}
		}
	}
	return commandItem{label: label, commandHint: ex.Raw, completion: ex.Raw, group: paletteNotes}
}

func unescapeReplacementDelimiter(text string, delimiter rune) string {
	if delimiter == '&' || delimiter == 0 {
		return text
	}
	var result strings.Builder
	chars := []rune(text)
	for i := 0; i < len(chars); i++ {
		if chars[i] == '\\' && i+1 < len(chars) {
			if chars[i+1] != delimiter {
				result.WriteRune(chars[i])
			}
			i++
		}
		result.WriteRune(chars[i])
	}
	return result.String()
}

func (m *Model) exFind(name string) tea.Cmd {
	if name == "" {
		m.find(searchForward)
		return nil
	}
	name = strings.ToLower(name)
	best, bestRank := "", 4
	for _, note := range m.Notes {
		id, title := strings.ToLower(note.ID), strings.ToLower(note.Title)
		switch {
		case id == name:
			return m.openAfterSave(note.ID)
		case bestRank > 1 && (strings.TrimSuffix(id, ".md") == name || title == name):
			best, bestRank = note.ID, 1
		case bestRank > 2 && (strings.HasPrefix(id, name) || strings.HasPrefix(title, name)):
			best, bestRank = note.ID, 2
		case bestRank > 3 && (strings.Contains(id, name) || strings.Contains(title, name)):
			best, bestRank = note.ID, 3
		}
	}
	if best == "" {
		m.Message = "No note matches " + termtext.Line(name)
		return nil
	}
	return m.openAfterSave(best)
}

func (m *Model) exTheme(name string) {
	if name == "" {
		m.Message = m.schemeName()
		return
	}
	if _, ok := theme.Lookup(name); !ok {
		m.Message = fmt.Sprintf("Cannot find color scheme %q", name)
		return
	}
	m.sessionTheme = name
	m.Message = "Color scheme: " + termtext.Line(name)
}

func (m *Model) openHelp(topic string) {
	m.setOverlay("help")
	m.help = shortcutHelpState{Query: topic}
}
