package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unicode"
)

type completionRecord struct {
	candidate   string
	description string
}

func parseCompletions(t *testing.T, output string) ([]completionRecord, string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(output, "\n"), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[len(lines)-1], ":") {
		t.Fatalf("completion output has no directive: %q", output)
	}
	directive := lines[len(lines)-1]
	records := make([]completionRecord, 0, len(lines)-1)
	for _, line := range lines[:len(lines)-1] {
		parts := strings.Split(line, "\t")
		if len(parts) > 2 {
			t.Fatalf("completion record %q contains more than one tab", line)
		}
		record := completionRecord{candidate: parts[0]}
		if len(parts) == 2 {
			record.description = parts[1]
		}
		if record.candidate == "" {
			t.Fatalf("empty completion candidate in %q", output)
		}
		if record.candidate != strings.TrimSpace(record.candidate) {
			t.Fatalf("completion candidate %q lost surrounding whitespace in protocol", line)
		}
		if strings.HasPrefix(record.candidate, "_activeHelp_ ") {
			t.Fatalf("completion candidate %q uses Cobra's active help prefix", line)
		}
		for _, value := range []string{record.candidate, record.description} {
			for _, r := range value {
				if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
					t.Fatalf("completion record %q contains control character %q", line, r)
				}
			}
		}
		records = append(records, record)
	}
	return records, directive
}

func completionCandidates(records []completionRecord) []string {
	out := make([]string, 0, len(records))
	for _, record := range records {
		out = append(out, record.candidate)
	}
	return out
}

func TestCompletionRecordsOmitUnrepresentablePaths(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	write := func(id, body string) {
		t.Helper()
		path := filepath.Join(repo, filepath.FromSlash(id))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, value := range []string{" leading.md", "leading.md ", "  lead", "foo   ", "_activeHelp_ note.md", "_activeHelp_ cat", "bad\ncategory", "bad\tcategory"} {
		if safeCompletionCandidate(value) {
			t.Fatalf("safeCompletionCandidate(%q) = true, want false", value)
		}
	}
	for _, value := range []string{"my note.md", "foo   /bar.md", "work space/nested.md", "a_b.md"} {
		if !safeCompletionCandidate(value) {
			t.Fatalf("safeCompletionCandidate(%q) = false, want true", value)
		}
	}

	unsafeID := "one\ntwo.md"
	unsafeCategoryNote := "bad\ncategory/inner.md"
	hasTrimmedSpaceFiles := runtime.GOOS != "windows"
	if runtime.GOOS == "windows" {
		// Windows rejects C0 controls and trailing spaces in filename
		// components. U+2028 is legal there and still cannot be represented
		// in a line-oriented completion record.
		unsafeID = "one\u2028two.md"
		unsafeCategoryNote = "bad\u2028category/inner.md"
	}
	write("my note.md", "# My Note\n\nBody\n")
	write("titled.md", "# Tab\tTitle\x1b[31m\n\nBody\n")
	write(unsafeID, "# Unsafe ID\n")
	write("work space/nested.md", "# Nested\n")
	write(unsafeCategoryNote, "# Unsafe Category\n")
	write("_activeHelp_ note.md", "# Reserved ID\n")
	write("_activeHelp_ cat/inner.md", "# Reserved Category\n")
	if hasTrimmedSpaceFiles {
		write(" leading.md", "# Leading ID Space\n")
		write("  lead/foo.md", "# Leading Category Space\n")
		write("foo   /bar.md", "# Trailing Category Space\n")
	}
	if runtime.GOOS != "windows" {
		write("multi\tcolumn.md", "# Unsafe Tab ID\n")
		write("multi\tcolumn/inner.md", "# Unsafe Tab Category\n")
	}
	complete := func(extra ...string) []completionRecord {
		t.Helper()
		out, err := run(t, "", append(append([]string{}, args...), append([]string{"__complete"}, extra...)...)...)
		if err != nil {
			t.Fatalf("__complete %v: %v", extra, err)
		}
		records, directive := parseCompletions(t, out)
		if directive != ":4" {
			t.Fatalf("__complete %v directive = %q, want :4", extra, directive)
		}
		return records
	}

	wantNotes := []string{"foo   /bar.md", "my note.md", "titled.md", "work space/nested.md"}
	if !hasTrimmedSpaceFiles {
		wantNotes = wantNotes[1:]
	}
	noteDescriptions := map[string]string{
		"foo   /bar.md":        "Trailing Category Space",
		"my note.md":           "My Note",
		"titled.md":            "Tab␉Title␛[31m",
		"work space/nested.md": "Nested",
	}
	for _, invocation := range [][]string{
		{"show", ""},
		{"find", "--note", ""},
		{"tags", "--note", ""},
		{"tags", "add", ""},
	} {
		records := complete(invocation...)
		if got := completionCandidates(records); !slices.Equal(got, wantNotes) {
			t.Fatalf("__complete %v candidates = %v, want %v", invocation, got, wantNotes)
		}
		for _, record := range records {
			if want := noteDescriptions[record.candidate]; record.description != want {
				t.Fatalf("__complete %v record %q description = %q, want %q", invocation, record.candidate, record.description, want)
			}
		}
	}

	wantCategories := []string{".", "work space"}
	for _, invocation := range [][]string{
		{"list", "--category", ""},
		{"find", "query", "--category", ""},
		{"new", "Title", "--category", ""},
		{"tags", "--category", ""},
	} {
		records := complete(invocation...)
		if got := completionCandidates(records); !slices.Equal(got, wantCategories) {
			t.Fatalf("__complete %v candidates = %v, want %v", invocation, got, wantCategories)
		}
		for _, record := range records {
			if record.description != "" {
				t.Fatalf("__complete %v category record has a description: %#v", invocation, record)
			}
		}
	}
}
