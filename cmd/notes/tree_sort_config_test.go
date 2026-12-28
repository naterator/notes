package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/naterator/notes/internal/config"
	"github.com/pelletier/go-toml/v2"
)

func TestCLITreeSortPreferenceCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	configCommand := func(args ...string) (string, error) {
		return run(t, "", append([]string{"--config", path, "config"}, args...)...)
	}
	check := func(want string) {
		t.Helper()
		if got, err := configCommand("tui-tree-sort", "get"); err != nil || got != want+"\n" {
			t.Fatalf("tui-tree-sort get = %q, want %q, error %v", got, want, err)
		}
		if got, err := configCommand("get", "tui.tree_sort"); err != nil || got != want+"\n" {
			t.Fatalf("config get tui.tree_sort = %q, want %q, error %v", got, want, err)
		}
		raw, err := configCommand("render", "--json")
		if err != nil {
			t.Fatal(err)
		}
		var rendered config.Config
		if err := json.Unmarshal([]byte(raw), &rendered); err != nil || rendered.TUI.TreeSort != want {
			t.Fatalf("rendered JSON tree sort = %q, want %q, error %v", rendered.TUI.TreeSort, want, err)
		}
		tomlOutput, err := configCommand("render")
		if err != nil {
			t.Fatal(err)
		}
		var parsed config.Config
		if err := toml.Unmarshal([]byte(tomlOutput), &parsed); err != nil || parsed.TUI.TreeSort != want {
			t.Fatalf("rendered TOML tree sort = %q, want %q, error %v", parsed.TUI.TreeSort, want, err)
		}
	}

	check("title")
	list, err := configCommand("tui-tree-sort", "list")
	if err != nil || list != "title\nmodified\n" {
		t.Fatalf("tree sort choices = %q, error %v", list, err)
	}
	if got, err := configCommand("tui.tree_sort", "get"); err != nil || got != "title\n" {
		t.Fatalf("dotted tree sort alias = %q, error %v", got, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("read-only config commands materialized config: %v", err)
	}

	if _, err := configCommand("theme", "set", "nord"); err != nil {
		t.Fatal(err)
	}
	if _, err := configCommand("tui-tree-sort", "set", "modified"); err != nil {
		t.Fatal(err)
	}
	check("modified")
	loaded, err := config.Load(path)
	if err != nil || loaded.TUI.TreeSort != "modified" || loaded.Theme != "nord" {
		t.Fatalf("saved config = %+v, error %v", loaded, err)
	}
	before, _ := os.ReadFile(path)
	if _, err := configCommand("tui-tree-sort", "set", "newest"); err == nil || ExitCode(err) != 2 || !strings.Contains(err.Error(), "choose title or modified") {
		t.Fatalf("invalid tree sort error = %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("invalid tree sort changed config")
	}
	check("modified")

	if _, err := configCommand("set", "tui.tree_sort", "title"); err != nil {
		t.Fatal(err)
	}
	check("title")
	if _, err := configCommand("tui.tree_sort", "unset"); err != nil {
		t.Fatal(err)
	}
	check("title")
	snapshot, err := config.Inspect(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Stored["tui.tree_sort"].Present || snapshot.Sources["tui.tree_sort"] != "default" || snapshot.File.Theme != "nord" {
		t.Fatalf("unset tree sort state = %+v", snapshot)
	}

	completion, err := run(t, "", "__complete", "config", "tui-tree-sort", "set", "")
	for _, choice := range []string{"title\n", "modified\n"} {
		if err != nil || !strings.Contains(completion, choice) {
			t.Fatalf("missing tree sort choice %q in completion %q, error %v", choice, completion, err)
		}
	}
	completion, err = run(t, "", "__complete", "config", "get", "")
	if err != nil || !strings.Contains(completion, "tui.tree_sort") {
		t.Fatalf("tree sort missing from getter completion: %q, %v", completion, err)
	}
}
