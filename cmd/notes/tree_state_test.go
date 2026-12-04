package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/naterator/notes/internal/config"
	"github.com/pelletier/go-toml/v2"
)

func TestCLIInspectsButCannotEditTreeState(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	args := []string{"--config", configPath}

	out, err := run(t, "", append(args, "config", "get", "tui.tree_selected")...)
	if err != nil || out != "group:all\n" {
		t.Fatalf("default tree selection: %q, %v", out, err)
	}
	out, err = run(t, "", append(args, "config", "render")...)
	if err != nil {
		t.Fatal(err)
	}
	var rendered config.Config
	if err := toml.Unmarshal([]byte(out), &rendered); err != nil {
		t.Fatal(err)
	}
	if rendered.TUI.TreeExpanded != "group:all" || rendered.TUI.TreeSelected != "group:all" {
		t.Fatalf("tree state missing from config render: %+v", rendered.TUI)
	}

	for _, command := range [][]string{
		{"config", "set", "tui.tree_expanded", "work"},
		{"config", "unset", "tui.tree_selected"},
	} {
		if _, err := run(t, "", append(args, command...)...); err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), "read-only") {
			t.Fatalf("%v accepted a read-only tree setting: %v", command, err)
		}
	}
	if _, err := os.Stat(configPath); !os.IsNotExist(err) {
		t.Fatalf("read-only CLI edits materialized config: %v", err)
	}

	out, err = run(t, "", "__complete", "config", "get", "")
	if err != nil || !strings.Contains(out, "tui.tree_expanded") || !strings.Contains(out, "tui.tree_selected") {
		t.Fatalf("tree state missing from CLI getter completion: %q, %v", out, err)
	}
}
