package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestSummaryFieldsAndExactOutputs(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	repo := t.TempDir()
	args := []string{"--config", filepath.Join(t.TempDir(), "config.toml"), "--repo", repo}
	id := "heading.md"
	body := "First line\nSecond\tpart\x1b[31m\u0085\u2028\n===\n\nBody.\n"
	if err := os.WriteFile(filepath.Join(repo, id), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "", append(args, "list", "--long", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, "\n") != 1 || strings.Count(out, "\t") != 3 || !strings.Contains(out, "First line␊Second␉part␛[31m") || strings.ContainsAny(out, "\x1b\u0085\u2028") {
		t.Fatalf("unsafe long row %q", out)
	}
	out, err = run(t, "", append(args, "list", "--json")...)
	var rows []struct{ Title string }
	if err != nil || json.Unmarshal([]byte(out), &rows) != nil || len(rows) != 1 || !strings.Contains(rows[0].Title, "First line\nSecond\tpart\x1b[31m") {
		t.Fatalf("JSON title %q, %v", out, err)
	}
	if out, err = run(t, "", append(args, "show", id)...); err != nil || out != body {
		t.Fatalf("exact Markdown %q, %v", out, err)
	}
	out, err = run(t, "", append(args, "find", "Second", "--relative", "--matches")...)
	if err != nil || strings.Count(out, "\n") != 1 || strings.ContainsAny(out, "\x1b\t\u0085\u2028") || !strings.Contains(out, "heading.md:2:Second␉part␛") {
		t.Fatalf("match %q, %v", out, err)
	}

	unsafeID := "name\x1b[31m.md"
	if runtime.GOOS == "windows" {
		// Windows rejects C0 controls in filenames. U+2028 is legal on
		// Windows and is still rendered as an unsafe line separator.
		unsafeID = "name\u2028.md"
	}
	if err := os.Rename(filepath.Join(repo, id), filepath.Join(repo, unsafeID)); err != nil {
		t.Fatal(err)
	}
	if out, err = run(t, "", append(args, "list", "--relative")...); ExitCode(err) != 2 || out != "" {
		t.Fatalf("unsafe path output %q, %v", out, err)
	}
	if out, err = run(t, "", append(args, "list", "--relative", "--print0")...); err != nil || out != unsafeID+"\x00" {
		t.Fatalf("exact path %q, %v", out, err)
	}
}

func TestMatchesPrintEveryCRLFLineAndSeparatesTitleMatches(t *testing.T) {
	base := t.TempDir()
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "source.md"), []byte("# Source\n\nneedle\r\nneedle\r\nneedle\r\nneedle\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "needle.md"), []byte("# Other\n\nBody only\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "", "--config", configPath, "--repo", repo, "find", "needle", "--relative", "--matches")
	if err != nil {
		t.Fatal(err)
	}
	want := "source.md:3:needle\nsource.md:4:needle\nsource.md:5:needle\nsource.md:6:needle\n"
	if out != want {
		t.Fatalf("matching lines = %q, want %q", out, want)
	}
}
