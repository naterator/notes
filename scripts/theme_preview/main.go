//go:build !plan9

package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/naterator/notes/internal/theme"
	"github.com/naterator/notes/internal/tui"
)

// previewWriter keeps redirected previews lossless while making interactive
// previews use the same terminal color profile as the application.
func previewWriter(out io.Writer, environ []string) io.Writer {
	file, ok := out.(*os.File)
	if !ok || !term.IsTerminal(file.Fd()) {
		return out
	}
	return colorprofile.NewWriter(out, environ)
}

func previewBackground(value string) (dark, ok bool) {
	switch value {
	case "dark":
		return true, true
	case "light":
		return false, true
	default:
		return false, false
	}
}

func main() {
	all := flag.Bool("all", false, "show all themes")
	width := flag.Int("width", 80, "sample width in terminal columns")
	background := flag.String("background", "dark", "background for the default theme alias (dark or light)")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: go run ./scripts/theme_preview [-background dark|light] [-width 80] [-all | THEME]")
		flag.PrintDefaults()
	}
	flag.Parse()
	dark, ok := previewBackground(*background)
	if !ok || flag.NArg() > 1 || *all && flag.NArg() != 0 || *width < 16 {
		flag.Usage()
		os.Exit(2)
	}
	names := []string{theme.Default}
	if *all {
		names = theme.Names()
	} else if flag.NArg() == 1 {
		names = []string{flag.Arg(0)}
	}
	out := previewWriter(os.Stdout, os.Environ())
	for _, name := range names {
		scheme, ok := theme.Lookup(name)
		if !ok {
			fmt.Fprintf(os.Stderr, "Unknown theme %q\n", name)
			os.Exit(2)
		}
		resolved := theme.ResolveDefaultID(scheme.ID, dark)
		fmt.Fprintf(out, "%s\n%s\n", scheme.ID, tui.RenderThemeSample(resolved, *width))
	}
}
