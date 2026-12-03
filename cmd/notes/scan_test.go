package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListPrintsHealthyNotesAndScanWarnings(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "good.md"), []byte("# Good\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "bad.md"), []byte{0xff}, 0600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	a := New(strings.NewReader(""), &out, &errOut)
	if err := a.Execute(context.Background(), []string{"--repo", repo, "list"}); err != nil {
		t.Fatalf("list error = %v", err)
	}
	if got := out.String(); !strings.HasSuffix(got, string(filepath.Separator)+"good.md\n") {
		t.Fatalf("list output = %q", got)
	}
	if got := errOut.String(); !strings.Contains(got, "warning:") || !strings.Contains(got, "bad.md") {
		t.Fatalf("list diagnostics = %q", got)
	}
}
