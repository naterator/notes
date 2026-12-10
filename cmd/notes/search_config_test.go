package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/naterator/notes/internal/config"
)

func TestConfigNoteSearchCase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	configCommand := func(args ...string) (string, error) {
		return run(t, "", append([]string{"--config", path, "config"}, args...)...)
	}
	check := func(want string) {
		t.Helper()
		if got, err := configCommand("tui-search-case", "get"); err != nil || got != want+"\n" {
			t.Fatalf("search case = %q, want %q, error %v", got, want, err)
		}
		raw, err := configCommand("render", "--json")
		if err != nil {
			t.Fatal(err)
		}
		var c config.Config
		if err := json.Unmarshal([]byte(raw), &c); err != nil || c.TUI.SearchCase != want {
			t.Fatalf("rendered search case = %q, want %q, error %v", c.TUI.SearchCase, want, err)
		}
	}
	check("smart")
	for _, value := range []string{"ignore", "match"} {
		if _, err := configCommand("tui-search-case", "set", value); err != nil {
			t.Fatal(err)
		}
		check(value)
	}
	if _, err := configCommand("tui-search-case", "set", "unknown"); err == nil || !strings.Contains(err.Error(), "smart, ignore, or match") {
		t.Fatalf("invalid search case error = %v", err)
	}
	check("match")
	if _, err := configCommand("tui-search-case", "unset"); err != nil {
		t.Fatal(err)
	}
	check("smart")
	list, err := configCommand("tui-search-case", "list")
	if err != nil || list != "smart\nignore\nmatch\n" {
		t.Fatalf("search case choices = %q, error %v", list, err)
	}
	completion, err := run(t, "", "__complete", "config", "tui-search-case", "set", "")
	for _, choice := range []string{"smart\n", "ignore\n", "match\n"} {
		if err != nil || !strings.Contains(completion, choice) {
			t.Fatalf("missing choice %q in completion %q, error %v", choice, completion, err)
		}
	}
}
