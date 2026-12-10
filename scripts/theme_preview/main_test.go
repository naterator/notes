//go:build !plan9

package main

import (
	"bytes"
	"io"
	"testing"
)

func TestPreviewBackground(t *testing.T) {
	backgrounds := []struct {
		value string
		dark  bool
		ok    bool
	}{
		{value: "dark", dark: true, ok: true},
		{value: "light", dark: false, ok: true},
		{value: "auto", ok: false},
		{value: "", ok: false},
	}
	for _, test := range backgrounds {
		dark, ok := previewBackground(test.value)
		if dark != test.dark || ok != test.ok {
			t.Errorf("previewBackground(%q) = (%t, %t), want (%t, %t)", test.value, dark, ok, test.dark, test.ok)
		}
	}
}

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
