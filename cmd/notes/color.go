package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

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
