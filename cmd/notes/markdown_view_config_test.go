package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMouseAndCodeHighlightingConfigRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	for _, setting := range []string{"tui-mouse", "tui-code-highlighting"} {
		for _, test := range []struct {
			args []string
			want string
		}{
			{[]string{"get"}, "true\n"},
			{[]string{"set", "false"}, ""},
			{[]string{"get"}, "false\n"},
			{[]string{"unset"}, ""},
			{[]string{"get"}, "true\n"},
		} {
			args := append([]string{"--config", path, "config", setting}, test.args...)
			out, err := run(t, "", args...)
			if err != nil || test.want != "" && out != test.want {
				t.Fatalf("%s %v: %q / %v", setting, test.args, out, err)
			}
		}
		if out, err := run(t, "", "--config", path, "config", setting, "list"); err != nil || !strings.Contains(out, "true") || !strings.Contains(out, "false") {
			t.Fatalf("%s list: %q / %v", setting, out, err)
		}
	}
}

func TestMarkdownViewConfigMigrationAndCompletion(t *testing.T) {
	for _, tc := range []struct{ stored, effective string }{
		{"true", "rendered"}, {"false", "source"},
	} {
		t.Run(tc.stored, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte("[tui]\nmarkdown_formatting = "+tc.stored+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			config := func(args ...string) (string, error) {
				return run(t, "", append([]string{"--config", path, "config"}, args...)...)
			}
			check := func(want string) {
				t.Helper()
				if got, err := config("tui-markdown-view", "get"); err != nil || got != want+"\n" {
					t.Fatalf("Markdown view = %q, want %q, error %v", got, want, err)
				}
				output, err := config("render", "--json")
				if err != nil {
					t.Fatal(err)
				}
				var data struct {
					TUI map[string]json.RawMessage `json:"tui"`
				}
				if err := json.Unmarshal([]byte(output), &data); err != nil || string(data.TUI["markdown_view"]) != `"`+want+`"` || string(data.TUI["markdown_formatting"]) != tc.stored {
					t.Fatalf("effective Markdown config = %s, error %v", output, err)
				}
			}
			check(tc.effective)
			for _, mode := range []string{"source", "highlighted", "rendered"} {
				if _, err := config("tui-markdown-view", "set", mode); err != nil {
					t.Fatal(err)
				}
				check(mode)
			}
			if _, err := config("tui-markdown-view", "set", "unknown"); err == nil || !strings.Contains(err.Error(), "rendered, highlighted, or source") {
				t.Fatalf("invalid Markdown view returned %v", err)
			}
			if _, err := config("tui-markdown-view", "unset"); err != nil {
				t.Fatal(err)
			}
			check(tc.effective)
			if output, err := config("render"); err != nil || !strings.Contains(output, "(deprecated; use tui.markdown_view)") {
				t.Fatalf("rendered legacy notice missing: %q, error %v", output, err)
			}
		})
	}
	completion, err := run(t, "", "__complete", "config", "tui-markdown-view", "set", "")
	if err != nil || !strings.Contains(completion, "highlighted\n") {
		t.Fatalf("Markdown view completion = %q, error %v", completion, err)
	}
}
