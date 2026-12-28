package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/naterator/notes/internal/termtext"
)

// isQuietBrokenPipe reports whether err should be treated as a closed output
// pipe. A saved write whose automatic sync failed must still report exit 3
// even if the pipe error is present in the chain.
func isQuietBrokenPipe(err error) bool {
	var saved SavedSyncError
	return !errors.As(err, &saved) && isBrokenPipe(err)
}

func main() {
	ctx, stop := configureSignals()
	defer stop()
	app := New(os.Stdin, os.Stdout, os.Stderr)
	if err := app.Execute(ctx, os.Args[1:]); err != nil {
		if isQuietBrokenPipe(err) {
			return
		}
		fmt.Fprintln(os.Stderr, "notes:", termtext.Line(err.Error()))
		os.Exit(ExitCode(err))
	}
}
