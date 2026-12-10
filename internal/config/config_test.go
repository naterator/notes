package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestXDGAndOverrides(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	path := DefaultPath()
	if path != filepath.Join(base, "notes", "config.toml") {
		t.Fatal(path)
	}
	if err := Set(path, "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "repo", "./relative-repo"); err != nil {
		t.Fatal(err)
	}
	fromFile, err := Load(path)
	if err != nil || fromFile.Repo != filepath.Join(filepath.Dir(path), "relative-repo") {
		t.Fatalf("relative repo path: %+v %v", fromFile, err)
	}
	t.Setenv("NOTES_REPO", "")
	if _, err := Load(path); err == nil {
		t.Fatal("empty NOTES_REPO accepted")
	}
	t.Setenv("NOTES_REPO", filepath.Join(base, "env-repo"))
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.Git.AutoSync || c.Repo != filepath.Join(base, "env-repo") {
		t.Fatalf("precedence: %+v", c)
	}
}
func TestRelativeXDGValuesFallBackToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	// os.UserHomeDir uses USERPROFILE on Windows rather than HOME. Set both
	// variables so the test controls the fallback home on every platform.
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "relative-config")
	t.Setenv("XDG_STATE_HOME", "relative-state")
	if got := DefaultPath(); got != filepath.Join(home, ".config", "notes", "config.toml") {
		t.Fatalf("relative XDG config value was used: %q", got)
	}
	if got := DefaultStateDir(); got != filepath.Join(home, ".local", "state", "notes") {
		t.Fatalf("relative XDG state value was used: %q", got)
	}
}

func TestHomePathExpansion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("home", home)

	for _, tc := range []struct{ input, want string }{
		{"~", home},
		{"~/notes", filepath.Join(home, "notes")},
	} {
		t.Run(tc.input, func(t *testing.T) {
			t.Setenv("NOTES_CONFIG", tc.input)
			if got := SelectedPath(""); got != tc.want {
				t.Fatalf("NOTES_CONFIG: got %q, want %q", got, tc.want)
			}
			if got := SelectedPath(tc.input); got != tc.want {
				t.Fatalf("--config: got %q, want %q", got, tc.want)
			}

			path := filepath.Join(t.TempDir(), "config.toml")
			if err := Set(path, "repo", tc.input); err != nil {
				t.Fatal(err)
			}
			stored, err := Inspect(path, nil)
			if err != nil || stored.Effective.Repo != tc.want {
				t.Fatalf("stored repo: got %q, want %q (error: %v)", stored.Effective.Repo, tc.want, err)
			}
			t.Setenv("NOTES_REPO", tc.input)
			effective, err := Load(path)
			if err != nil || effective.Repo != tc.want {
				t.Fatalf("NOTES_REPO: got %q, want %q (error: %v)", effective.Repo, tc.want, err)
			}
		})
	}
}

func TestConfigRoundTripAndReject(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "config.toml")
	t.Setenv("NOTES_REPO", filepath.Join(base, "env-repo"))
	if err := Set(path, "tui.editor_mode", "traditional"); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.TUI.EditorMode != "traditional" || c.Repo != filepath.Join(base, "env-repo") {
		t.Fatalf("config: %+v", c)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "git.max_interval", "-5m"); err == nil {
		t.Fatal("invalid duration accepted")
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("invalid set changed file")
	}
	if err := Unset(path, "tui.editor_mode"); err != nil {
		t.Fatal(err)
	}
	c, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if c.TUI.EditorMode != "ask" {
		t.Fatal(c.TUI.EditorMode)
	}
	if err = os.WriteFile(path, []byte("unknown = 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(path); err == nil {
		t.Fatal("unknown key accepted")
	}
}
func TestUnsetMissingKeyDoesNotCreateConfig(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings", "config.toml")
	if err := Unset(path, "theme"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("unset created a config file: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Fatalf("unset created a parent directory: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[git\nauto_sync = true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("malformed TOML accepted")
	}
}
func TestEditorModeAndTimezoneValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Set(path, "tui.editor_mode", "unsupported"); err == nil {
		t.Fatal("unknown TUI editor mode accepted")
	}
	if err := Set(path, "journal.timezone", "invalid/place"); err == nil {
		t.Fatal("invalid timezone accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid settings created a config file: %v", err)
	}
}

func TestLegacyUpdateRepository(t *testing.T) {
	for name, legacy := range map[string]string{
		"table":      "[update]\nrepository = \"example/fork\"\n",
		"quoted key": "\"update.repository\" = \"example/fork\"\n",
	} {
		t.Run(name, func(t *testing.T) {
			testLegacyUpdateRepository(t, legacy)
		})
	}
}

func testLegacyUpdateRepository(t *testing.T, legacy string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	oldConfig := "theme = \"nord\"\n" + legacy
	if err := os.WriteFile(path, []byte(oldConfig), 0600); err != nil {
		t.Fatal(err)
	}
	snapshot, err := Inspect(path, nil)
	if err != nil || snapshot.Effective.Theme != "nord" {
		t.Fatalf("inspect legacy config: %+v, %v", snapshot.Effective, err)
	}
	const key = "update.repository"
	if _, ok := snapshot.Stored[key]; ok {
		t.Fatal("deprecated setting appeared in the settings catalogue")
	}
	if _, err := Get(snapshot.Effective, key); err == nil {
		t.Fatal("deprecated setting is still readable")
	}
	if err := Set(path, key, "example/fork"); err == nil {
		t.Fatal("deprecated setting is still writable")
	}
	before, err := os.ReadFile(path)
	if err != nil || string(before) != oldConfig {
		t.Fatalf("reading or rejecting a setting modified the config: %s, %v", before, err)
	}
	if err := Set(path, "color", "never"); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(after), "repository") || strings.Contains(string(after), "[update]") {
		t.Fatalf("unexpected migrated config: %s, %v", after, err)
	}
	snapshot, err = Inspect(path, nil)
	if err != nil || snapshot.Effective.Theme != "nord" || snapshot.Effective.Color != "never" {
		t.Fatalf("migrating the config changed another setting: %+v, %v", snapshot.Effective, err)
	}
}
