package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/internal/theme"
)

// Write raw values for scripts and render a single safe line for a terminal.
func (a *App) printValue(value string) error {
	if f, ok := a.Out.(*os.File); ok && term.IsTerminal(f.Fd()) {
		value = termtext.Line(value)
	}
	_, err := fmt.Fprintln(a.Out, value)
	return err
}

func humanColor(out io.Writer, c config.Config, kind, value string) string {
	terminal := false
	if f, ok := out.(*os.File); ok {
		terminal = term.IsTerminal(f.Fd())
	}
	if !theme.Enabled(c.Color, terminal) {
		return value
	}
	if c.Theme == "terminal-native" {
		code := "36"
		if kind == "muted" {
			code = "2"
		}
		return "\x1b[" + code + "m" + value + "\x1b[0m"
	}
	p := theme.Get(c.Theme)
	hex := p.Accent
	if kind == "muted" {
		hex = p.Muted
	}
	hex = strings.TrimPrefix(hex, "#")
	r, _ := strconv.ParseUint(hex[0:2], 16, 8)
	g, _ := strconv.ParseUint(hex[2:4], 16, 8)
	b, _ := strconv.ParseUint(hex[4:6], 16, 8)
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm%s\x1b[0m", r, g, b, value)
}

func (a *App) terminalDark() bool {
	in, inputOK := a.In.(*os.File)
	out, outputOK := a.Out.(*os.File)
	return !inputOK || !outputOK || !term.IsTerminal(out.Fd()) || lipgloss.HasDarkBackground(in, out)
}

// writeThemeList shows background swatches on color terminals and hex values
// for plain output.
func (a *App) writeThemeList() error {
	c, err := a.config()
	if err != nil {
		return err
	}
	terminal := false
	if f, ok := a.Out.(*os.File); ok {
		terminal = term.IsTerminal(f.Fd())
	}
	profile := colorprofile.NoTTY
	if theme.Enabled(c.Color, terminal) {
		profile = colorprofile.TrueColor
		if c.Color == "auto" {
			profile = max(colorprofile.ANSI, colorprofile.Detect(a.Out, os.Environ()))
		}
	}
	schemes := theme.List()
	for i := range schemes {
		if schemes[i].ID == theme.Default {
			variant := theme.Resolve(theme.Default, a.terminalDark())
			schemes[i].Palette = variant.Palette
			break
		}
	}
	nameWidth, titleWidth := len("NAME"), len("TITLE")
	for _, scheme := range schemes {
		nameWidth = max(nameWidth, len(scheme.ID))
		titleWidth = max(titleWidth, len(scheme.Name))
	}
	if _, err = fmt.Fprintf(a.Out, "%-*s  %-*s  %s\n", nameWidth, "NAME", titleWidth, "TITLE", "SWATCHES"); err != nil {
		return err
	}
	for _, scheme := range schemes {
		if _, err = fmt.Fprintf(a.Out, "%-*s  %-*s  %s\n", nameWidth, scheme.ID, titleWidth, scheme.Name, themeSwatches(scheme, profile)); err != nil {
			return err
		}
	}
	return nil
}

func themeSwatches(scheme theme.Scheme, profile colorprofile.Profile) string {
	if scheme.ID == "terminal-native" {
		return "Inherits terminal colors"
	}
	p := scheme.Palette
	values := []string{
		p.Base, p.Surface, p.Field, p.Text, p.Muted, p.Accent, p.Key,
		p.Border, p.SelectionText, p.Selection, p.Success, p.Error, p.Warning,
	}
	var swatches []string
	for _, value := range values {
		if value == "" {
			continue
		}
		if profile < colorprofile.ANSI {
			swatches = append(swatches, strings.ToUpper(value))
			continue
		}
		hex, err := strconv.ParseUint(strings.TrimPrefix(value, "#"), 16, 24)
		if err != nil {
			continue
		}
		swatch := ansi.Style{}.BackgroundColor(profile.Convert(ansi.RGBColor{
			R: uint8(hex >> 16), G: uint8(hex >> 8), B: uint8(hex),
		})).Styled(" ")
		swatches = append(swatches, swatch)
	}
	if profile < colorprofile.ANSI {
		return strings.Join(swatches, " ")
	}
	return strings.Join(swatches, "")
}
