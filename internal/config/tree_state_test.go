package config

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTreeStateDefaultsAndReadOnlyConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	defaults := Defaults(path)
	if defaults.TUI.TreeExpanded != "group:all" || defaults.TUI.TreeSelected != "group:all" {
		t.Fatalf("tree defaults = %q, %q", defaults.TUI.TreeExpanded, defaults.TUI.TreeSelected)
	}
	if err := Set(path, "tui.tree_selected", "projects/work"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("config set accepted tree selection: %v", err)
	}
	if err := Unset(path, "tui.tree_expanded"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("config unset accepted expanded tree state: %v", err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("read-only edit materialized config: %v", err)
	}
	for _, setting := range Settings() {
		if IsReadOnly(setting.Key) {
			t.Fatalf("tree state leaked into editable settings: %q", setting.Key)
		}
	}
}

func TestSaveTreeStateMissingConfigAndEmptyExpansion(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.toml")
	if err := SaveTreeState(context.Background(), path, "group:all", "group:all"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("default tree state created config: %v", err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), ".config.lock")); !os.IsNotExist(err) {
		t.Fatalf("default tree state created lock: %v", err)
	}

	if err := SaveTreeState(context.Background(), path, "", "group:untagged"); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.TUI.TreeExpanded != "" || c.TUI.TreeSelected != "group:untagged" {
		t.Fatalf("saved tree state = %q, %q", c.TUI.TreeExpanded, c.TUI.TreeSelected)
	}

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	before = append([]byte("# Keep this comment when the tree state matches.\n"), before...)
	if err := os.WriteFile(path, before, 0600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTreeState(context.Background(), path, "", "group:untagged"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("unchanged tree state rewrote config")
	}
}

func TestSaveTreeStatePreservesConfigAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.toml")
	link := filepath.Join(dir, "link.toml")
	if err := Set(target, "theme", "nord"); err != nil {
		t.Fatal(err)
	}
	if err := Set(target, "git.timeout", "8s"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(target), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if err := SaveTreeState(context.Background(), link, "group:all,projects/work", "projects/work"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("tree state replaced config symlink: %v", err)
	}
	c, err := Load(link)
	if err != nil {
		t.Fatal(err)
	}
	if c.Theme != "nord" || c.Git.Timeout != "8s" || c.TUI.TreeExpanded != "group:all,projects/work" || c.TUI.TreeSelected != "projects/work" {
		t.Fatalf("tree save lost unrelated config: %+v", c)
	}

	if err := Set(link, "theme", "gruvbox-dark"); err != nil {
		t.Fatal(err)
	}
	if err := SaveTreeState(context.Background(), link, "", "group:untagged"); err != nil {
		t.Fatal(err)
	}
	c, err = Load(target)
	if err != nil {
		t.Fatal(err)
	}
	if c.Theme != "gruvbox-dark" || c.Git.Timeout != "8s" || c.TUI.TreeExpanded != "" || c.TUI.TreeSelected != "group:untagged" {
		t.Fatalf("later config change was lost: %+v", c)
	}
}

func TestSaveTreeStateReadsLegacyConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("theme = \"nord\"\n[tui]\neditor_mode = \"vim\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SaveTreeState(context.Background(), path, "work", "work/research"); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Theme != "nord" || c.TUI.EditorMode != "vim" || c.TUI.TreeExpanded != "work" || c.TUI.TreeSelected != "work/research" {
		t.Fatalf("legacy config state = %+v", c)
	}
}
