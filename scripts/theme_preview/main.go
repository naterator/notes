//go:build !plan9

package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/naterator/notes/internal/theme"
	"github.com/naterator/notes/internal/tui"
)

func main() {
	all := flag.Bool("all", false, "show all themes")
	width := flag.Int("width", 80, "sample width in terminal columns")
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: go run ./scripts/theme_preview [-width 80] [-all | THEME]")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() > 1 || *all && flag.NArg() != 0 || *width < 16 {
		flag.Usage()
		os.Exit(2)
	}
	names := []string{theme.Default}
	if *all {
		names = theme.Names()
	} else if flag.NArg() == 1 {
		names = []string{flag.Arg(0)}
	}
	for _, name := range names {
		scheme, ok := theme.Lookup(name)
		if !ok {
			fmt.Fprintf(os.Stderr, "Unknown theme %q\n", name)
			os.Exit(2)
		}
		fmt.Printf("%s\n%s\n", scheme.ID, tui.RenderThemeSample(scheme.ID, *width))
	}
}
