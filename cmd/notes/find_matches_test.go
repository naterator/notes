package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFindMatchesUsesRealLinesForScopedAndUnscopedRegex(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"000-plain.md":   "# Plain\n\nNothing\n",
		"aaa.md":         "# needle\n\nBody\n",
		"cross.md":       "# Cross\n\nfirst\nsecond\n",
		"crlf.md":        "# CRLF\r\n\r\nneedle\r\n\r\n",
		"empty-lines.md": "# Empty\n\n\n\nneedle\n",
		"lf.md":          "# LF\n\nneedle\n\n",
		"needle.md":      "# Other\n\nBody only\n",
		"tail.md":        "# Tail\n\nneedle",
	}
	for id, body := range files {
		if err := os.WriteFile(filepath.Join(repo, id), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"--config", configPath, "--repo", repo}
	find := func(extra ...string) string {
		t.Helper()
		command := append(append([]string{}, args...), "find")
		command = append(command, extra...)
		out, err := run(t, "", command...)
		if err != nil {
			t.Fatalf("find %v: %v", extra, err)
		}
		return out
	}

	for _, pattern := range []string{"^needle$", "(?m)^needle$"} {
		unscoped := find(pattern, "--regex", "--matches", "--relative")
		want := "crlf.md:3:needle\nempty-lines.md:5:needle\nlf.md:3:needle\ntail.md:3:needle\n"
		if unscoped != want {
			t.Fatalf("unscoped find %q --matches = %q, want %q", pattern, unscoped, want)
		}
		for id := range files {
			scoped := find(pattern, "--regex", "--matches", "--relative", "--note", id)
			var wantScoped strings.Builder
			for _, line := range strings.SplitAfter(unscoped, "\n") {
				if strings.HasPrefix(line, id+":") {
					wantScoped.WriteString(line)
				}
			}
			if scoped != wantScoped.String() {
				t.Fatalf("scoped find %q --note %s = %q, want %q", pattern, id, scoped, wantScoped.String())
			}
		}
	}

	// Empty lines are matched where they really exist. A note ending with a
	// newline does not gain an extra empty line, and a scoped search agrees.
	unscopedEmpty := find("^$", "--regex", "--matches", "--relative")
	wantEmpty := "000-plain.md:2:\naaa.md:2:\ncrlf.md:2:\ncrlf.md:4:\ncross.md:2:\nempty-lines.md:2:\nempty-lines.md:3:\nempty-lines.md:4:\nlf.md:2:\nlf.md:4:\nneedle.md:2:\ntail.md:2:\n"
	if unscopedEmpty != wantEmpty {
		t.Fatalf("empty-line --matches = %q, want %q", unscopedEmpty, wantEmpty)
	}
	for _, id := range []string{"lf.md", "crlf.md", "empty-lines.md", "tail.md"} {
		scoped := find("^$", "--regex", "--matches", "--relative", "--note", id)
		var wantScoped strings.Builder
		for _, line := range strings.SplitAfter(unscopedEmpty, "\n") {
			if strings.HasPrefix(line, id+":") {
				wantScoped.WriteString(line)
			}
		}
		if scoped != wantScoped.String() {
			t.Fatalf("scoped empty-line --note %s = %q, want %q", id, scoped, wantScoped.String())
		}
	}
	if got := find("^", "--regex", "--matches", "--relative", "--note", "lf.md"); got != "lf.md:1:# LF\nlf.md:2:\nlf.md:3:needle\nlf.md:4:\n" {
		t.Fatalf("final newline invented a row: %q", got)
	}

	// A title-only match is selected, prints no source lines, counts toward
	// --limit, and the limit applies after line/title filtering. 000-plain.md
	// sorts first but does not match, so limit 2 keeps aaa.md and crlf.md.
	if got := find("^needle$", "--regex", "--matches", "--relative", "--limit", "1"); got != "" {
		t.Fatalf("limit 1 title-only match printed lines: %q", got)
	}
	if got := find("^needle$", "--regex", "--matches", "--relative", "--limit", "2"); got != "crlf.md:3:needle\n" {
		t.Fatalf("limit 2 after title-only match = %q", got)
	}
	if got := find("^needle$", "--regex", "--matches", "--relative", "--note", "aaa.md"); got != "" {
		t.Fatalf("scoped title-only match printed lines: %q", got)
	}

	// Ordinary find without --matches keeps Query.Matcher's whole-note
	// semantics, including regular expressions that span source lines.
	if got := find("first\nsecond", "--regex", "--relative"); got != "cross.md\n" {
		t.Fatalf("ordinary cross-line regex = %q, want cross.md", got)
	}
	if got := find("first\nsecond", "--regex", "--matches", "--relative"); got != "" {
		t.Fatalf("--matches printed a match for a multi-line pattern: %q", got)
	}
	if got := find("^needle$", "--regex", "--relative", "--note", "lf.md"); got != "" {
		t.Fatalf("ordinary anchored regex changed whole-note semantics: %q", got)
	}
}
