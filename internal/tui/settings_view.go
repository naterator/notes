//go:build !plan9

package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/internal/theme"
)

func (m *Model) settingsView() string {
	s := m.Settings
	width := max(40, min(m.Width-4, 92))
	inner := width - 4
	budget := m.Height - 8 // Heading and padding leave space around the centered dialog.
	title := "Settings"
	lines := []string{"Config: " + termtext.Line(m.Config.Path)}
	footer := "↑/↓ Select · Enter Edit · Tab Focus · Ctrl+R Reset · Ctrl+G p Commands"
	if s.Loading {
		lines = append(lines, "Loading settings…", "Esc close")
	} else if s.View == "error" || s.View == "stale" {
		if s.View == "stale" {
			title = "Setting changed outside Notes"
			lines = append(lines, "Attempted: "+termtext.Line(s.Attempted))
		}
		lines = append(lines, m.textStyle(m.palette().Error, m.panelBackground()).Render("!")+" "+termtext.Line(s.Error), "r/Enter Reload · Esc Cancel · Ctrl+G h Help")
	} else if s.View == "render" {
		title = "Effective configuration"
		content := m.effectiveLines()
		window := max(1, budget-2)
		offset := min(max(0, s.Offset), max(0, len(content)-window))
		for _, line := range content[offset:min(len(content), offset+window)] {
			lines = append(lines, termtext.Line(line))
		}
		lines = append(lines, "j/k or arrows Scroll · Ctrl+F/B Page · Esc Back · Ctrl+G h Help")
	} else if s.View == "value" || s.View == "reset" {
		d := settingFor(s.Key)
		title = d.Label
		lines = append(lines, m.settingDetail(s.Key)...)
		if s.View == "reset" {
			title = "Reset " + d.Label
			lines = append(lines, "Remove the saved value of "+s.Key+"?", termtext.Line(m.resetDetail()))
		} else {
			label := focusLabel("Value", true) + " "
			input := s.Input
			input.SetVirtualCursor(!m.realCursor || s.Saving)
			render := inputRenderCopy(&input, inner-lipgloss.Width(label))
			lines = append(lines, label+safeInputView(render))
			m.dialogCursor = offsetFrameCursor(render.Cursor(), tea.Position{X: 2 + lipgloss.Width(label), Y: len(lines) + 2}, tea.CursorBlock)
		}
		if s.Error != "" {
			lines = append(lines, m.textStyle(m.palette().Error, m.panelBackground()).Render("!")+" Error: "+termtext.Line(s.Error))
		}
		if s.Saving {
			lines = append(lines, "Saving…")
		}
		lines = append(lines, "Enter/Ctrl+S Confirm · Esc Cancel · Ctrl+G h Help")
	} else {
		if s.View == "picker" {
			title = settingFor(s.Key).Label
		}
		filterFocused := s.Focus == "filter"
		focus := focusLabel("List", !filterFocused) + " · " + focusLabel("Filter", filterFocused) + " "
		filter := s.Filter
		filter.SetVirtualCursor(!m.realCursor || !filterFocused || s.Saving)
		render := inputRenderCopy(&filter, inner-lipgloss.Width(focus))
		lines = append(lines, focus+safeInputView(render))
		if filterFocused {
			m.dialogCursor = offsetFrameCursor(render.Cursor(), tea.Position{X: 2 + lipgloss.Width(focus), Y: len(lines) + 2}, tea.CursorBlock)
		}
		rows := s.rows()
		row, selected := s.selected()
		details := []string{"No matching settings", "Change or clear the filter"}
		if s.View == "picker" {
			details = []string{"Current saved preference: " + termtext.Line(s.Initial), settingFor(s.Key).Timing}
			if s.Key == "theme" {
				name := m.Config.Theme
				if s.Preview != "" {
					name = s.Preview
				}
				scheme := theme.Resolve(name, !m.terminalTheme.light)
				active := m.Config.Theme
				if active == theme.Default {
					active += " (" + theme.ResolveDefaultID(active, !m.terminalTheme.light) + ")"
				}
				details = []string{"Preview: " + scheme.Name + " · " + scheme.Kind + " · temporary", "Preference: " + termtext.Line(s.Initial) + " · Active: " + termtext.Line(active), m.themeSample()}
				if source := s.Snapshot.Sources[s.Key]; source != "default" && source != "file" {
					details[0] += " · overridden by " + source
				}
			}
			footer = "↑/↓ Select · Tab Focus · Enter/Ctrl+S Save · Esc Cancel · Ctrl+G p Commands"
		} else if selected {
			details = m.settingDetail(row.Key)
		}
		window := max(1, budget-len(lines)-len(details)-1)
		if s.Error != "" || s.Saving {
			window--
		}
		window = max(1, window)
		display, currentLine, group := []string{}, 0, ""
		rowIndices := make(map[int]int)
		labelWidth := settingsLabelWidth(rows, inner)
		for i, r := range rows {
			if r.Group != "" && r.Group != group {
				display = append(display, m.textStyle(m.palette().Accent, m.panelBackground()).Bold(true).Render(r.Group))
				group = r.Group
			}
			mark := "  "
			if i == s.Selected {
				mark = "› "
				currentLine = len(display)
			}
			label := r.Label
			if s.View == "picker" {
				value, _ := config.Get(s.Snapshot.Effective, s.Key)
				current := config.ValueText(value)
				if s.Key == "theme" {
					if scheme, ok := theme.Lookup(current); ok {
						current = scheme.ID
					}
				}
				if r.Key == current {
					label += " [CURRENT]"
				}
				if r.Detail != "" {
					label += " · " + r.Detail
				}
			} else {
				value := r.Value
				if r.Key == "theme" {
					if scheme, ok := theme.Lookup(value); ok {
						value = scheme.Name
					}
				}
				if r.Key == "editor" && value == "[]" {
					value = "Use environment/TUI"
				}
				if r.Key == "tui.tree_sort" {
					value = treeSortLabel(value)
				}
				label = clipText(termtext.Line(label), labelWidth)
				label += strings.Repeat(" ", 1+labelWidth-lipgloss.Width(label)) + termtext.Line(value)
			}
			line := clipText(mark+label, inner)
			if i == s.Selected {
				line = m.selectedStyle().Width(inner).Render(line)
			}
			rowIndices[len(display)] = i
			display = append(display, line)
		}
		if len(display) == 0 {
			display = []string{"(no results)"}
		}
		start := max(0, currentLine-window+1)
		if m.Config.TUI.Mouse {
			m.settingsMouseRows = make(map[int]int)
			for i := start; i < min(len(display), start+window); i++ {
				if index, ok := rowIndices[i]; ok {
					m.settingsMouseRows[3+len(lines)+i-start] = index
				}
			}
		}
		lines = append(lines, display[start:min(len(display), start+window)]...)
		lines = append(lines, details...)
		if s.Saving {
			lines = append(lines, "Saving…")
		} else if s.Error != "" {
			lines = append(lines, m.textStyle(m.palette().Error, m.panelBackground()).Render("!")+" Error: "+termtext.Line(s.Error))
		}
		lines = append(lines, footer)
	}
	// Clip individual lines by display cells; never split a color escape.
	for i := range lines {
		lines[i] = clipText(lines[i], inner)
	}
	if len(lines) > budget {
		lines = append(lines[:budget-1], lines[len(lines)-1])
	}
	hint := " · Esc back"
	if s.View == "home" || s.View == "error" || s.Direct {
		hint = " · Esc close"
	}
	return m.panel(title+hint, strings.Join(lines, "\n"), width, min(m.Height-4, len(lines)+4), true)
}
func (m *Model) themeSample() string {
	p := m.palette()
	bg := m.panelBackground()
	focus := m.textStyle(p.Accent, bg).Render(focusLabel("Focus", true))
	selected := m.selectedStyle().Render("› Sample note")
	markers := m.textStyle(p.Success, bg).Render("●") + " Saved  " + m.textStyle(p.Warning, bg).Render("●") + " Pending  " + m.textStyle(p.Error, bg).Render("●") + " Error"
	return fmt.Sprintf("%s %s  %s", focus, selected, markers)
}

// settingsLabelWidth keeps the settings value column aligned while leaving
// enough room for values on narrow terminals. Long labels stay on one display
// row and are clipped with an ellipsis when the terminal cannot fit them.
func settingsLabelWidth(rows []settingRow, inner int) int {
	maxLabel := 0
	for _, row := range rows {
		maxLabel = max(maxLabel, lipgloss.Width(termtext.Line(row.Label)))
	}
	if maxLabel == 0 {
		return 1
	}
	return min(maxLabel, max(1, inner-12))
}

func (m *Model) finishView(content string) string {
	if m.fixedColor() {
		background := m.canvasBackground()
		return m.protectTrailingBackground(m.block(content, m.Width, m.Height, background))
	}
	return content
}
