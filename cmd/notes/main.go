package main

import (
	"fmt"
	"os"

	"github.com/naterator/notes/internal/termtext"
)

func main() {
	ctx, stop := configureSignals()
	defer stop()
	app := New(os.Stdin, os.Stdout, os.Stderr)
	if err := app.Execute(ctx, os.Args[1:]); err != nil {
		if isBrokenPipe(err) {
			return
		}
		fmt.Fprintln(os.Stderr, "notes:", termtext.Line(err.Error()))
		os.Exit(ExitCode(err))
	}
}
