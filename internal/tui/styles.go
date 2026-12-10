//go:build !plan9

package tui

import (
	"image/color"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/theme"
)

func (m *Model) schemeName() string {
	if m.Settings != nil && m.hasOverlay("settings") && m.Settings.Preview != "" {
		return m.Settings.Preview
	}
	if m.sessionTheme != "" {
		return m.sessionTheme
	}
	return m.Config.Theme
}
func (m *Model) currentScheme() theme.Scheme {
	return theme.Resolve(m.schemeName(), !m.terminalTheme.light)
}

func (m *Model) palette() theme.Palette { return m.currentScheme().Palette }
func (m *Model) colored() bool          { return theme.Enabled(m.Config.Color, true) }
func (m *Model) fixedColor() bool       { return m.colored() && m.schemeName() != "terminal-native" }

func (m *Model) canvasBackground() string { return m.currentScheme().Canvas() }
func (m *Model) panelBackground() string  { return m.currentScheme().Panel() }
func (m *Model) fieldBackground() string  { return m.currentScheme().Field() }

func (m *Model) textStyle(fg, bg string) lipgloss.Style {
	s := lipgloss.NewStyle()
	if m.fixedColor() {
		if fg != "" {
			s = s.Foreground(lipgloss.Color(fg))
		}
		if bg != "" {
			s = s.Background(lipgloss.Color(bg))
		}
	}
	return s
}

// paneColor scales fixed palette colors while leaving terminal-native colors
// to the terminal's own faint attribute.
func (m *Model) paneColor(value string, brightness float64, background bool) color.Color {
	full := lipgloss.Color(value)
	if brightness >= 1 || value == "" {
		return full
	}
	return m.fadePaneRGBA(color.RGBAModel.Convert(full).(color.RGBA), brightness, background)
}

func (m *Model) fadePaneRGBA(value color.RGBA, brightness float64, background bool) color.RGBA {
	if m.currentScheme().Kind != "light" {
		return dimPaneRGBA(value, brightness)
	}
	// Light panes fade toward their canvas. Darkening a white surface makes
	// it visually heavier and can reduce the contrast of the dark text.
	target := color.RGBAModel.Convert(lipgloss.Color(m.canvasBackground())).(color.RGBA)
	strength := (1 - brightness) * 0.14
	if background {
		strength = (1 - brightness) * 0.6
	}
	mix := func(from, to uint8) uint8 {
		return uint8(float64(from)*(1-strength) + float64(to)*strength + 0.5)
	}
	return color.RGBA{R: mix(value.R, target.R), G: mix(value.G, target.G), B: mix(value.B, target.B), A: value.A}
}

func dimPaneRGBA(value color.RGBA, brightness float64) color.RGBA {
	value.R = uint8(float64(value.R) * brightness)
	value.G = uint8(float64(value.G) * brightness)
	value.B = uint8(float64(value.B) * brightness)
	return value
}

func (m *Model) paneStyle(fg, bg string, brightness float64) lipgloss.Style {
	if brightness >= 1 {
		return m.textStyle(fg, bg)
	}
	s := lipgloss.NewStyle()
	if !m.colored() {
		return s
	}
	if !m.fixedColor() {
		return s.Faint(true)
	}
	if fg != "" {
		s = s.Foreground(m.paneColor(fg, brightness, false))
	}
	if bg != "" {
		s = s.Background(m.paneColor(bg, brightness, true))
	}
	return s
}

func (m *Model) paneResetStyle(background string, brightness float64) string {
	if !m.colored() {
		return ""
	}
	if m.fixedColor() {
		return ansi.Style{}.
			ForegroundColor(m.paneColor(m.palette().Text, brightness, false)).
			BackgroundColor(m.paneColor(background, brightness, true)).String()
	}
	if brightness < 1 {
		return ansi.Style{}.Faint().String()
	}
	return ""
}

func (m *Model) selectedStyle() lipgloss.Style {
	return m.selectedPaneStyle(1)
}

func (m *Model) selectedPaneStyle(brightness float64) lipgloss.Style {
	p := m.palette()
	if m.schemeName() == "terminal-native" && m.colored() {
		s := lipgloss.NewStyle().Reverse(true)
		if brightness < 1 {
			s = s.Faint(true)
		}
		return s
	}
	return m.paneStyle(p.SelectionText, p.Selection, brightness)
}
func (m *Model) styleInput(input *textinput.Model, background string) {
	m.styleInputAt(input, background, 1)
}

func (m *Model) styleInputAt(input *textinput.Model, background string, brightness float64) {
	p := m.palette()
	normal := m.paneStyle(p.Text, background, brightness)
	muted := m.paneStyle(p.Muted, background, brightness)
	accent := m.paneStyle(p.Accent, background, brightness)
	state := textinput.StyleState{Text: normal, Placeholder: muted, Suggestion: muted, Prompt: accent}
	var cursor color.Color
	if m.fixedColor() {
		cursor = m.paneColor(p.Accent, brightness, false)
	}
	input.SetStyles(textinput.Styles{Focused: state, Blurred: state, Cursor: textinput.CursorStyle{Color: cursor}})
}
func (m *Model) refreshStyles() {
	p := m.palette()
	canvas, panel := m.canvasBackground(), m.panelBackground()
	m.styleInput(&m.Prompt, panel)
	if m.Overlay == "command" {
		m.styleInput(&m.CommandPrompt, panel)
	}
	for i := range m.Fields {
		m.styleInput(&m.Fields[i], panel)
	}
	if m.Settings != nil {
		m.styleInput(&m.Settings.Filter, panel)
		m.styleInput(&m.Settings.Input, panel)
	}
	if m.Editor == nil {
		return
	}
	normal := m.textStyle(p.Text, canvas)
	muted := m.textStyle(p.Muted, canvas)
	focused := textarea.StyleState{Base: normal, Text: normal, CursorLine: normal, LineNumber: muted, CursorLineNumber: m.textStyle(p.Accent, canvas), EndOfBuffer: muted, Placeholder: muted, Prompt: muted, Selection: normal.Reverse(true)}
	blurred := focused
	blurred.CursorLineNumber = muted
	var cursor color.Color
	if m.fixedColor() {
		cursor = lipgloss.Color(p.Accent)
	}
	m.Editor.Area.SetStyles(textarea.Styles{Focused: focused, Blurred: blurred, Cursor: textarea.CursorStyle{Color: cursor}})
}
