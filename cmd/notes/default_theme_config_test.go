package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDefaultThemeIDRoundTrip(t *testing.T) {
	t.Setenv("NOTES_THEME", "")
	if err := os.Unsetenv("NOTES_THEME"); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "config.toml")
	cmd := func(args ...string) string {
		t.Helper()
		out, err := run(t, "", append([]string{"--config", config}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, id := range []string{"default", "default-dark", "default-light", "arctic", "catppuccin-mocha"} {
		cmd("config", "theme", "set", id)
		got := cmd("config", "theme", "get")
		if got != id+"\n" {
			t.Fatalf("theme get = %q; want %q", got, id)
		}
		cmd("config", "theme", "set", strings.TrimSpace(got))
		if got := cmd("config", "theme", "get"); got != id+"\n" {
			t.Fatalf("theme after round trip = %q; want %q", got, id)
		}
	}
	cmd("config", "theme", "set", "default")
	if got := cmd("config", "render"); !strings.Contains(got, "# Resolved theme: default-dark\n") || !strings.Contains(got, "theme = 'default'") && !strings.Contains(got, `theme = "default"`) {
		t.Fatalf("redirected render lost requested or resolved theme: %s", got)
	}
	if got := cmd("config", "render", "--json"); !strings.Contains(got, `"theme": "default"`) {
		t.Fatalf("JSON render changed the configured ID: %s", got)
	}
	t.Setenv("NOTES_THEME", "arctic")
	if got := cmd("config", "theme", "get"); got != "arctic\n" {
		t.Fatalf("theme from environment = %q", got)
	}
	if got := cmd("--theme", "default-light", "config", "theme", "get"); got != "default-light\n" {
		t.Fatalf("theme override = %q", got)
	}
}
