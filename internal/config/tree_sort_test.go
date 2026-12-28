package config

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestTreeSortSettingRegisteredAndDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	defaults := Defaults(path)
	if defaults.TUI.TreeSort != "title" {
		t.Fatalf("default tui.tree_sort = %q, want title", defaults.TUI.TreeSort)
	}
	var found *Setting
	for _, setting := range Settings() {
		if setting.Key != "tui.tree_sort" {
			continue
		}
		if found != nil {
			t.Fatal("tui.tree_sort registered twice")
		}
		copy := setting
		found = &copy
	}
	if found == nil {
		t.Fatal("tui.tree_sort missing from Settings()")
	}
	if IsReadOnly("tui.tree_sort") {
		t.Fatal("tui.tree_sort must remain writable")
	}
	if found.Kind != "enum" || !reflect.DeepEqual(found.Options, []string{"title", "modified"}) {
		t.Fatalf("tui.tree_sort setting = %+v", *found)
	}
	if found.Group == "" || found.Label == "" || found.Help == "" || found.Timing == "" {
		t.Fatalf("incomplete tui.tree_sort metadata: %+v", *found)
	}

	snapshot, err := Inspect(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Effective.TUI.TreeSort != "title" || snapshot.Stored["tui.tree_sort"].Present || snapshot.Sources["tui.tree_sort"] != "default" {
		t.Fatalf("default inspection = %+v", snapshot)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("inspecting the default created config: %v", err)
	}
	for _, bad := range []string{"newest", "Modified", "", "title ", "modified\nextra"} {
		err := Set(path, "tui.tree_sort", bad)
		if err == nil || !strings.Contains(err.Error(), "choose title or modified") {
			t.Fatalf("invalid tui.tree_sort %q error = %v", bad, err)
		}
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			t.Fatalf("invalid value %q materialized config: %v", bad, statErr)
		}
	}
}

func TestTreeSortSetUnsetConditionalChangePreserveLayout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	original := "# keep the heading\ntheme = 'arctic'\n\n[tui]\n# keep the tui comment\neditor_mode = 'vim' # keep inline\n"
	if err := os.WriteFile(path, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "tui.tree_sort", "modified"); err != nil {
		t.Fatal(err)
	}
	want := "# keep the heading\ntheme = 'arctic'\n\n[tui]\n# keep the tui comment\neditor_mode = 'vim' # keep inline\ntree_sort = 'modified'\n"
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("set rewrote TOML layout:\nwant:\n%s\ngot:\n%s", want, got)
	}
	s, err := Inspect(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Effective.TUI.TreeSort != "modified" || s.File.TUI.TreeSort != "modified" || !s.Stored["tui.tree_sort"].Present || s.Stored["tui.tree_sort"].Value != "modified" || s.Sources["tui.tree_sort"] != "file" {
		t.Fatalf("saved tree sort inspection = %+v", s)
	}
	rendered, err := RenderTOML(s.Effective)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rendered), "tree_sort = 'modified'") {
		t.Fatalf("rendered config missing tree sort:\n%s", rendered)
	}

	before, _ := os.ReadFile(path)
	stale := s.Stored["tui.tree_sort"]
	if err := Set(path, "tui.tree_sort", "newest"); err == nil {
		t.Fatal("invalid tree sort accepted")
	}
	if _, err := Change(path, "tui.tree_sort", "title", false, &StoredValue{Present: true, Value: "title"}, nil); !errors.Is(err, ErrChanged) {
		t.Fatalf("stale expectation error = %v, want ErrChanged", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("failed or stale change rewrote config")
	}

	changed, err := Change(path, "tui.tree_sort", "title", false, &stale, nil)
	if err != nil {
		t.Fatal(err)
	}
	if changed.Effective.TUI.TreeSort != "title" || changed.Stored["tui.tree_sort"].Value != "title" {
		t.Fatalf("changed tree sort = %+v", changed)
	}
	if err := Unset(path, "tui.tree_sort"); err != nil {
		t.Fatal(err)
	}
	want = "# keep the heading\ntheme = 'arctic'\n\n[tui]\n# keep the tui comment\neditor_mode = 'vim' # keep inline\n"
	got, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("unset rewrote TOML layout:\nwant:\n%s\ngot:\n%s", want, got)
	}
	loaded, err := Load(path)
	if err != nil || loaded.TUI.TreeSort != "title" {
		t.Fatalf("unset tree sort = %q, %v", loaded.TUI.TreeSort, err)
	}

	missing := filepath.Join(t.TempDir(), "missing.toml")
	expected := StoredValue{}
	if _, err := Change(missing, "tui.tree_sort", "", true, &expected, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("reset of missing tree sort created config: %v", err)
	}
}

func TestSaveTreeStatePreservesTreeSortPreference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Set(path, "tui.tree_sort", "modified"); err != nil {
		t.Fatal(err)
	}
	if err := SaveTreeState(context.Background(), path, "group:all,work", "work"); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.TUI.TreeSort != "modified" || loaded.TUI.TreeExpanded != "group:all,work" || loaded.TUI.TreeSelected != "work" {
		t.Fatalf("tree state save lost preference: %+v", loaded.TUI)
	}
	if err := Unset(path, "tui.tree_sort"); err != nil {
		t.Fatal(err)
	}
	if err := SaveTreeState(context.Background(), path, "", "group:untagged"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "tree_sort") {
		t.Fatalf("tree state save materialized default tree sort:\n%s", raw)
	}
	loaded, err = Load(path)
	if err != nil || loaded.TUI.TreeSort != "title" || loaded.TUI.TreeExpanded != "" || loaded.TUI.TreeSelected != "group:untagged" {
		t.Fatalf("tree state after unset = %+v, %v", loaded.TUI, err)
	}
}
