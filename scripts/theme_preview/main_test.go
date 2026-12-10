//go:build !plan9

package main

import (
	"bytes"
	"io"
	"testing"
)

func TestPreviewWriterPreservesRedirectedANSI(t *testing.T) {
	var redirected bytes.Buffer
	got := previewWriter(&redirected, []string{"TERM=xterm-256color", "NO_COLOR=1"})
	const sample = "\x1b[38;2;1;2;3mtext\x1b[0m\n"
	if _, err := io.WriteString(got, sample); err != nil {
		t.Fatalf("write preview: %v", err)
	}
	if got := redirected.String(); got != sample {
		t.Fatalf("redirected preview = %q, want raw ANSI %q", got, sample)
	}
}
