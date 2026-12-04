//go:build plan9

package tui

import (
	"context"
	"fmt"
	"io"

	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/pkg/notebook"
)

func Interactive(io.Reader, io.Writer) bool { return false }

// Run keeps the command contract available on Plan 9 while leaving the
// terminal UI implementation out of that target. The CLI remains usable for
// all note operations and reports the supported path clearly.
func Run(context.Context, config.Config, *notebook.Store, string, io.Reader, io.Writer) error {
	return fmt.Errorf("notes tui is not supported on plan9; use notes list, show, find, new, edit --stdin, or tags")
}
