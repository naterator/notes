package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/naterator/notes/internal/config"
)

func run(t *testing.T, in string, args ...string) (string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	a := New(strings.NewReader(in), &out, &errOut)
	e := a.Execute(context.Background(), args)
	return out.String(), e
}

func initTestRepo(t *testing.T, args []string) {
	t.Helper()
	if _, err := run(t, "", append(args, "init")...); err != nil {
		t.Fatal(err)
	}
}

func TestConfigMutationWarnsAboutEnvironmentOverride(t *testing.T) {
	t.Setenv("NOTES_THEME", "arctic")
	path := filepath.Join(t.TempDir(), "config.toml")
	var out, errOut bytes.Buffer
	for _, action := range [][]string{{"set", "nord"}, {"unset"}} {
		out.Reset()
		errOut.Reset()
		app := New(strings.NewReader(""), &out, &errOut)
		args := append([]string{"--config", path, "config", "theme"}, action...)
		if err := app.Execute(context.Background(), args); err != nil {
			t.Fatal(err)
		}
		if got := errOut.String(); got != "theme remains overridden by NOTES_THEME\n" || out.Len() != 0 {
			t.Fatalf("config theme %s: stdout %q, stderr %q", action[0], out.String(), got)
		}
		if got, err := config.Load(path); err != nil || got.Theme != "arctic" {
			t.Fatalf("effective theme %q, error %v", got.Theme, err)
		}
	}
}

func TestConfigEditLeavesAbsentFileWithoutWorkingEditor(t *testing.T) {
	t.Setenv("VISUAL", "")
	for _, editor := range []string{"", "notes-test-missing-editor"} {
		path := filepath.Join(t.TempDir(), "settings", "config.toml")
		t.Setenv("EDITOR", editor)
		if _, err := run(t, "", "--config", path, "config", "edit"); err == nil {
			t.Fatalf("accepted unavailable editor %q", editor)
		}
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("edit with unavailable editor %q materialized config: %v", editor, err)
		}
	}
}

func TestVersionOutput(t *testing.T) {
	for _, arg := range []string{"version", "v", "--version", "-v", "-V"} {
		if out, err := run(t, "", arg); err != nil || out != "notes "+Version+"\n" {
			t.Fatalf("notes %s: stdout %q, error %v", arg, out, err)
		}
	}

	out, err := run(t, "", "version", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var metadata map[string]string
	if err := json.Unmarshal([]byte(out), &metadata); err != nil {
		t.Fatal(err)
	}
	if len(metadata) != 3 || metadata["version"] != Version || metadata["commit"] != Commit || metadata["build_date"] != BuildDate {
		t.Fatalf("unexpected version metadata: %s", out)
	}
}

func TestConfigShowsHelpWithoutLoadingSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[broken"), 0600); err != nil {
		t.Fatal(err)
	}
	help, err := run(t, "", "--config", path, "config", "--help")
	if err != nil || !strings.Contains(help, "Available Commands") || !strings.Contains(help, "render") {
		t.Fatalf("config help: %q, %v", help, err)
	}
	out, err := run(t, "", "--config", path, "config")
	if err != nil || out != help {
		t.Fatalf("bare config output: %q, %v; want %q", out, err, help)
	}
	if out, err := run(t, "", "--config", path, "config", "render"); ExitCode(err) != 1 || out != "" {
		t.Fatalf("rendering malformed config: %q, %v", out, err)
	}
}

func TestBareNotesInPipelinesShowsHelpWithTUIDefault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	args := []string{"--config", path}
	if _, err := run(t, "", append(args, "config", "set", "tui.default", "true")...); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, "", args...); err != nil || !strings.Contains(out, "Available Commands") {
		t.Fatalf("noninteractive bare command: %q, %v", out, err)
	}
	if out, err := run(t, "", append(args, "config", "get", "tui.default")...); err != nil || out != "true\n" {
		t.Fatalf("explicit command with TUI enabled: %q, %v", out, err)
	}
}

func TestConfigRenderAutosaveDelay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	check := func(want string) {
		t.Helper()
		out, err := run(t, "", "--config", path, "config", "render", "--json")
		if err != nil {
			t.Fatal(err)
		}
		var c config.Config
		if err := json.Unmarshal([]byte(out), &c); err != nil {
			t.Fatal(err)
		}
		if c.TUI.AutosaveDelay != want {
			t.Fatalf("rendered autosave delay = %q, want %q", c.TUI.AutosaveDelay, want)
		}
	}
	check("5s")
	if err := os.WriteFile(path, []byte("[tui]\nautosave_delay = '1s'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check("1s")
}

func TestConfigMarkdownFormattingSetting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if got, err := run(t, "", "--config", path, "config", "tui-markdown-formatting", "get"); err != nil || got != "true\n" {
		t.Fatalf("default Markdown formatting: %q, %v", got, err)
	}
	if _, err := run(t, "", "--config", path, "config", "tui-markdown-formatting", "set", "false"); err != nil {
		t.Fatal(err)
	}
	if got, err := run(t, "", "--config", path, "config", "tui-markdown-formatting", "get"); err != nil || got != "false\n" {
		t.Fatalf("saved Markdown formatting: %q, %v", got, err)
	}
}

func TestTopLevelShortcuts(t *testing.T) {
	a := New(strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
	for _, pair := range [][2]string{
		{"c", "categories"}, {"ca", "categories"}, {"cat", "categories"}, {"cate", "categories"},
		{"co", "config"}, {"con", "config"}, {"conf", "config"},
		{"com", "completion"}, {"comp", "completion"}, {"compl", "completion"},
		{"d", "delete"}, {"e", "edit"}, {"f", "find"}, {"h", "help"}, {"i", "init"},
		{"j", "journal"}, {"l", "list"}, {"li", "list"}, {"lis", "list"},
		{"m", "move"}, {"n", "new"}, {"s", "show"}, {"sh", "show"}, {"sho", "show"},
		{"sy", "sync"}, {"syn", "sync"}, {"ta", "tags"}, {"tag", "tags"},
		{"t", "tui"}, {"tu", "tui"}, {"u", "update"}, {"v", "version"},
	} {
		cmd, _, err := a.Root.Find([]string{pair[0]})
		if err != nil || cmd == nil {
			t.Fatalf("%q did not resolve: %v", pair[0], err)
		}
		if cmd.Name() != pair[1] {
			t.Fatalf("%q resolved to %q; want %q", pair[0], cmd.Name(), pair[1])
		}
	}
	for _, cmd := range a.Root.Commands() {
		if cmd.Hidden {
			continue
		}
		found := false
		for _, alias := range cmd.Aliases {
			if strings.HasPrefix(cmd.Name(), alias) && alias != cmd.Name() {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("top-level command %q has no prefix shortcut", cmd.Name())
		}
	}
	out, err := run(t, "", "h")
	if err != nil || !strings.Contains(out, "Available Commands") {
		t.Fatalf("help shortcut did not execute: %q, %v", out, err)
	}
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	args := []string{"--config", filepath.Join(base, "config.toml"), "--repo", filepath.Join(base, "repo")}
	initTestRepo(t, args)
	if _, err := run(t, "", append(args, "config", "set", "git.auto_sync", "false")...); err != nil {
		t.Fatal(err)
	}
	path, err := run(t, "", append(args, "n", "Shortcut")...)
	if err != nil {
		t.Fatal(err)
	}
	out, err = run(t, "", append(args, "l")...)
	if err != nil || out != path {
		t.Fatalf("list shortcut output: %q, %v; want %q", out, err, path)
	}
}

func TestNestedShortcuts(t *testing.T) {
	a := New(strings.NewReader(""), &bytes.Buffer{}, &bytes.Buffer{})
	for _, tc := range []struct{ parent, shortcut, command string }{
		{"co", "r", "render"}, {"co", "rend", "render"},
		{"co", "p", "path"}, {"co", "g", "get"},
		{"co", "s", "set"}, {"co", "u", "unset"}, {"co", "e", "edit"},
		{"sy", "s", "status"}, {"ta", "a", "add"},
		{"ta", "rem", "remove"}, {"j", "a", "add"},
		{"comp", "f", "fish"},
	} {
		cmd, args, err := a.Root.Find([]string{tc.parent, tc.shortcut})
		if err != nil || cmd == nil || cmd.Name() != tc.command || len(args) != 0 {
			t.Fatalf("%s %s resolved to %v with %v: %v", tc.parent, tc.shortcut, cmd, args, err)
		}
	}

	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	out, err := run(t, "", "--config", configPath, "co", "rend", "--json")
	if err != nil || !json.Valid([]byte(out)) {
		t.Fatalf("config render shortcut: %q, %v", out, err)
	}
	out, err = run(t, "", "--config", configPath, "co", "r")
	if err != nil || !strings.Contains(out, "default_category") {
		t.Fatalf("shortest config render shortcut: %q, %v", out, err)
	}
	for _, args := range [][]string{{"co", "renderd"}, {"ta", "removee"}, {"j", "addd"}, {"sy", "statuss"}} {
		_, err := run(t, "", args...)
		if ExitCode(err) != 2 || !strings.Contains(err.Error(), "unknown subcommand") {
			t.Fatalf("%v: expected unknown subcommand error, got %v", args, err)
		}
	}
}

func TestEditFallsBackToTUIWithoutExternalEditor(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("EDITOR", "")
	t.Setenv("VISUAL", "")
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, []string{"--config", configPath, "--repo", repo})
	path, err := run(t, "", "--config", configPath, "--repo", repo, "j")
	if err != nil {
		t.Fatal(err)
	}
	_, err = run(t, "", "--config", configPath, "--repo", repo, "e", strings.TrimSpace(path))
	if err == nil || !strings.Contains(err.Error(), "requires an interactive terminal") {
		t.Fatalf("edit did not select TUI without an external editor: %v", err)
	}
}

func TestCLIFilePipeline(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if _, e := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); e != nil {
		t.Fatal(e)
	}
	args := []string{"--config", configPath, "--repo", repo}
	initTestRepo(t, args)
	newOut, e := run(t, "", append(args, "new", "Release checklist", "--category", "work", "--tag", "release")...)
	if e != nil {
		t.Fatal(e)
	}
	path := strings.TrimSpace(newOut)
	if !strings.HasPrefix(path, repo) {
		t.Fatal(path)
	}
	if _, e := run(t, "", append(args, "tags", "add", path, "urgent")...); e != nil {
		t.Fatal(e)
	}
	out, e := run(t, "", append(args, "find", "release", "--tag", "urgent", "--json")...)
	if e != nil {
		t.Fatal(e)
	}
	var results []map[string]any
	if e = json.Unmarshal([]byte(out), &results); e != nil || len(results) != 1 {
		t.Fatalf("find: %s %v", out, e)
	}
	out, e = run(t, "", append(args, "list", "--print0", "--relative")...)
	if e != nil || !strings.HasSuffix(out, "\x00") || strings.Contains(out, repo) {
		t.Fatalf("NUL output: %q %v", out, e)
	}
	t.Setenv("NO_COLOR", "1")
	out, e = run(t, "", append(args, "--color", "always", "list")...)
	if e != nil || strings.Contains(out, "\x1b[") {
		t.Fatalf("path output gained ANSI: %q %v", out, e)
	}
	out, e = run(t, "", append(args, "--color", "always", "list", "--long")...)
	if e != nil || !strings.Contains(out, "\x1b[") {
		t.Fatalf("human color missing: %q %v", out, e)
	}
	spaced, e := run(t, "", append(args, "new", "Spaced", "--path", "work/a spaced note.md")...)
	if e != nil {
		t.Fatal(e)
	}
	out, e = run(t, "", append(args, "find", "spaced", "--relative", "--print0")...)
	if e != nil || out != "work/a spaced note.md\x00" {
		t.Fatalf("spaced NUL path: %q %v", out, e)
	}
	if _, e = run(t, "", append(args, "find", "(", "--regex")...); ExitCode(e) != 2 {
		t.Fatalf("malformed regex exit: %v", e)
	}
	if _, e = run(t, "", append(args, "delete", strings.TrimSpace(spaced))...); ExitCode(e) != 2 {
		t.Fatalf("non-interactive delete exit: %v", e)
	}
	if _, e = run(t, "", append(args, "delete", strings.TrimSpace(spaced), "--yes")...); e != nil {
		t.Fatal(e)
	}
	moved, e := run(t, "", append(args, "move", path, "archive/release.md")...)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = run(t, "", append(args, "delete", strings.TrimSpace(moved), "--yes")...); e != nil {
		t.Fatal(e)
	}
	out, e = run(t, "", append(args, "list", "--json")...)
	if e != nil || strings.TrimSpace(out) != "[]" {
		t.Fatalf("empty list: %s %v", out, e)
	}
}
func TestPipedNotesCanExceedTUIEditorLimit(t *testing.T) {
	const tuiLimit = 2 << 20
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	args := []string{"--config", configPath, "--repo", repo}
	initTestRepo(t, args)
	large := strings.Repeat(strings.Repeat("a", 1023)+"\n", tuiLimit/1024+1)
	noteBody := large + "unique-large-note-marker\n"
	if out, err := run(t, noteBody, append(args, "new", "Large", "--path", "large.md", "--stdin")...); err != nil || strings.TrimSpace(out) != filepath.Join(repo, "large.md") {
		t.Fatalf("new with large stdin: %q, %v", out, err)
	}
	if out, err := run(t, "", append(args, "show", "large.md")...); err != nil || out != "# Large\n\n"+noteBody {
		t.Fatalf("large note changed: length %d, %v", len(out), err)
	}
	if out, err := run(t, "", append(args, "find", "unique-large-note-marker", "--relative")...); err != nil || out != "large.md\n" {
		t.Fatalf("large note not searchable: %q, %v", out, err)
	}
	journalBody := large + "unique-large-journal-marker\n"
	if out, err := run(t, journalBody, append(args, "journal", "add", "--date", "2026-09-28", "--section", "actions", "--stdin")...); err != nil || strings.TrimSpace(out) != filepath.Join(repo, "journal", "2026", "09", "2026-09-28.md") {
		t.Fatalf("journal with large stdin: %q, %v", out, err)
	}
	if out, err := run(t, "", append(args, "show", "journal/2026/09/2026-09-28.md")...); err != nil || !strings.Contains(out, "  unique-large-journal-marker\n") || len(out) <= tuiLimit {
		t.Fatalf("large journal changed: length %d, %v", len(out), err)
	}
}
func TestDefaultRepoSetupHint(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	t.Setenv("NOTES_CONFIG", "")
	t.Setenv("NOTES_REPO", "")
	if err := os.Unsetenv("NOTES_REPO"); err != nil {
		t.Fatal(err)
	}
	out, err := run(t, "", "new", "Idea")
	if out != "" || ExitCode(err) != 1 || !strings.Contains(err.Error(), "run notes init first") {
		t.Fatalf("missing default repo: stdout %q, error %v", out, err)
	}
}

func TestCommandsRequireExplicitRepoSetup(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	repo := filepath.Join(base, "my notes")
	configPath := filepath.Join(base, "missing.toml")
	args := []string{"--config", configPath, "--repo", repo}
	wantCommand := "run notes --config '" + configPath + "' --repo '" + repo + "' init first"
	for _, command := range [][]string{
		{"new", "Idea"}, {"edit", "idea.md", "--stdin"},
		{"move", "idea.md", "archive.md"}, {"delete", "idea.md", "--yes"},
		{"tags", "add", "idea.md", "tag"}, {"tags", "remove", "idea.md", "tag"}, {"tags", "set", "idea.md"},
		{"journal"}, {"journal", "add", "entry"}, {"sync"}, {"sync", "status"},
	} {
		out, err := run(t, "", append(args, command...)...)
		if out != "" || ExitCode(err) != 1 || !strings.Contains(err.Error(), wantCommand) {
			t.Fatalf("%v: expected setup instructions on failure, got stdout %q, error %v", command, out, err)
		}
	}
	if out, err := run(t, "", append(args, "list", "--json")...); err != nil || out != "[]\n" {
		t.Fatalf("list without a repository: %q, %v", out, err)
	}
	if _, err := os.Stat(repo); !os.IsNotExist(err) {
		t.Fatalf("commands touched the missing notes directory: %v", err)
	}

	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(repo, "existing.md")
	if err := os.WriteFile(path, []byte("# Original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, "", append(args, "show", "existing.md")...); err != nil || out != "# Original\n" {
		t.Fatalf("existing Markdown should remain readable: %q, %v", out, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".git")); !os.IsNotExist(err) {
		t.Fatalf("show initialized Git: %v", err)
	}
	for range 2 {
		if out, err := run(t, "", append(args, "init")...); err != nil || out != repo+"\n" {
			t.Fatalf("explicit init failed: %q, %v", out, err)
		}
	}
	if _, err := run(t, "", append(args, "config", "set", "git.auto_sync", "false")...); err != nil {
		t.Fatal(err)
	}
	if out, err := run(t, "", append(args, "show", "existing.md")...); err != nil || out != "# Original\n" {
		t.Fatalf("init changed existing Markdown: %q, %v", out, err)
	}
	out, err := run(t, "", append(args, "new", "Offline note")...)
	if err != nil {
		t.Fatalf("note creation after init failed: %v", err)
	}
	if _, err := os.Stat(strings.TrimSpace(out)); err != nil {
		t.Fatalf("note lost: %v", err)
	}
	for _, config := range [][]string{{"user.name", "Notes Test"}, {"user.email", "notes@example.invalid"}} {
		command := exec.Command("git", append([]string{"-C", repo, "config"}, config...)...)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git config %v: %v: %s", config, err, output)
		}
	}
	if output, err := run(t, "", append(args, "sync")...); err != nil || !strings.Contains(output, "Local Git history saved") {
		t.Fatalf("manual sync without origin did not save local history: output=%q err=%v", output, err)
	}
	if output, err := run(t, "", append(args, "sync", "status")...); err != nil || !strings.Contains(output, "origin_missing") {
		t.Fatalf("local-only sync status omitted origin guidance: output=%q err=%v", output, err)
	}
}

func TestNoOpTagEditDoesNotAttemptGit(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, []string{"--config", configPath, "--repo", repo})
	path, err := run(t, "", "--config", configPath, "--repo", repo, "new", "Tagged", "--tag", "work")
	if err != nil {
		t.Fatalf("local creation: %v", err)
	}
	id := strings.TrimSpace(path)
	if out, err := run(t, "", "--config", configPath, "--repo", repo, "tags", "add", id, "work"); err != nil || out != "" {
		t.Fatalf("no-op tag edit attempted sync or wrote output: %q, %v", out, err)
	}
	if out, err := run(t, "", "--config", configPath, "--repo", repo, "tags", "remove", id, "absent"); err != nil || out != "" {
		t.Fatalf("no-op tag removal attempted sync or wrote output: %q, %v", out, err)
	}
}
func TestNewlineNamedExistingNotesRequireSafeOutput(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.md"), []byte("# A\n"), 0600); err != nil {
		t.Fatal(err)
	}
	id := "z\nname.md"
	if runtime.GOOS == "windows" {
		// Windows rejects C0 controls in filenames. U+2028 is legal on
		// Windows and is still deliberately unsafe for line-oriented output.
		id = "z\u2028name.md"
	}
	if err := os.WriteFile(filepath.Join(repo, id), []byte("# Z\n"), 0600); err != nil {
		t.Fatal(err)
	}
	unsafeCategoryName := "bad\ncategory"
	if runtime.GOOS == "windows" {
		unsafeCategoryName = "bad\u2028category"
	}
	unsafeCategory := filepath.Join(repo, unsafeCategoryName)
	if err := os.Mkdir(unsafeCategory, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unsafeCategory, "nested.md"), []byte("# Nested\n"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--config", configPath, "--repo", repo}
	if out, err := run(t, "", append(args, "list")...); ExitCode(err) != 2 || out != "" {
		t.Fatalf("line output was partial or accepted newline path: %q, %v", out, err)
	}
	wantNUL := "a.md\x00" + unsafeCategoryName + "/nested.md\x00" + id + "\x00"
	if out, err := run(t, "", append(args, "list", "--relative", "--print0", "--sort", "path")...); err != nil || out != wantNUL {
		t.Fatalf("NUL output lost newline path: %q, %v", out, err)
	}
	if out, err := run(t, "", append(args, "categories")...); ExitCode(err) != 2 || out != "" {
		t.Fatalf("categories emitted ambiguous partial output: %q, %v", out, err)
	}
	initTestRepo(t, args)
	if out, err := run(t, "", append(args, "new", "bad", "--path", "bad\nname.md")...); err == nil || out != "" {
		t.Fatalf("created ambiguous path: %q, %v", out, err)
	}
	if out, err := run(t, "", append(args, "new", "bad", "--category", "bad\ncat")...); err == nil || out != "" {
		t.Fatalf("created ambiguous category: %q, %v", out, err)
	}
	if out, err := run(t, "", append(args, "move", "a.md", "bad\nname.md")...); err == nil || out != "" {
		t.Fatalf("moved to ambiguous path: %q, %v", out, err)
	}
}
func TestCharacterDeviceIsNotAnInteractiveTerminal(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, []string{"--config", configPath, "--repo", repo})
	path, err := run(t, "", "--config", configPath, "--repo", repo, "new", "Keep", "--path", "keep.md")
	if err != nil {
		t.Fatal(err)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	var out, errOut bytes.Buffer
	app := New(null, &out, &errOut)
	if err := app.Execute(context.Background(), []string{"--config", configPath, "--repo", repo, "delete", "keep.md"}); ExitCode(err) != 2 {
		t.Fatalf("delete accepted non-TTY character device: %v", err)
	}
	if _, err := os.Stat(strings.TrimSpace(path)); err != nil {
		t.Fatalf("note was deleted without interactive confirmation: %v", err)
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	if colored := humanColor(null, config.Defaults(configPath), "accent", "plain"); colored != "plain" {
		t.Fatalf("automatic color treated /dev/null as TTY: %q", colored)
	}
}

func TestConfirmDeletionRequiresCompleteAffirmativeLine(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  bool
	}{
		{name: "lowercase y", input: "y\n", want: true},
		{name: "lowercase yes", input: "yes\n", want: true},
		{name: "uppercase yes", input: " YES \n", want: true},
		{name: "partial affirmative at eof", input: "y", want: false},
		{name: "yes at eof", input: "yes", want: false},
		{name: "negative", input: "n\n", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := confirmDeletion(strings.NewReader(tc.input))
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("confirmDeletion(%q) = %t, want %t", tc.input, got, tc.want)
			}
		})
	}
}

type deleteReadError struct{}

func (deleteReadError) Read([]byte) (int, error) { return 0, errors.New("input failed") }

func TestConfirmDeletionRejectsReadFailure(t *testing.T) {
	confirmed, err := confirmDeletion(deleteReadError{})
	if confirmed {
		t.Fatal("read failure confirmed deletion")
	}
	if err == nil || err.Error() != "input failed" {
		t.Fatalf("read failure = %v, want input failed", err)
	}
}

func TestConfirmDeletionDoesNotTreatUnexpectedEOFAsConfirmation(t *testing.T) {
	confirmed, err := confirmDeletion(&readerWithError{data: "y", err: io.ErrUnexpectedEOF})
	if confirmed {
		t.Fatal("unexpected EOF confirmed deletion")
	}
	if !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("unexpected EOF error = %v", err)
	}
}

type readerWithError struct {
	data string
	err  error
}

func (r *readerWithError) Read(p []byte) (int, error) {
	if r.data == "" {
		return 0, r.err
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	return n, r.err
}

func TestFailedExternalEditorLeavesItsChanges(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(base, "edit-and-fail.sh")
	editor := []string{script}
	scriptBody := []byte("#!/bin/sh\nprintf '\\neditor changed\\n' >> \"$1\"\nexit 7\n")
	if runtime.GOOS == "windows" {
		script = filepath.Join(base, "edit-and-fail.cmd")
		scriptBody = []byte("@echo off\r\n>>\"%~1\" echo.\r\n>>\"%~1\" echo editor changed\r\nexit /b 7\r\n")
		// .cmd files are interpreted by cmd.exe, rather than by a POSIX
		// shell which is not part of a native Windows runner.
		editor = []string{"cmd.exe", "/d", "/c", script}
	}
	if err := os.WriteFile(script, scriptBody, 0700); err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(editor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, "", "--config", configPath, "config", "set", "editor", string(args)); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, []string{"--config", configPath, "--repo", repo})
	if _, err := run(t, "", "--config", configPath, "--repo", repo, "new", "Test", "--path", "test.md"); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, "", "--config", configPath, "--repo", repo, "edit", "test.md"); ExitCode(err) != 1 {
		t.Fatalf("failed external editor was reported as success: %v", err)
	}
	content, err := os.ReadFile(filepath.Join(repo, "test.md"))
	if err != nil || !bytes.Contains(content, []byte("editor changed")) {
		t.Fatalf("external editor changes were lost: %q, %v", content, err)
	}
}

func TestThemeCompletionAndLaunchContext(t *testing.T) {
	for _, args := range [][]string{{"__complete", "--theme", ""}, {"__complete", "co", "s", "theme", ""}} {
		out, err := run(t, "", args...)
		if err != nil || !strings.Contains(out, "catppuccin-frappe") || !strings.Contains(out, "solarized-light") {
			t.Fatalf("theme completion: %q %v", out, err)
		}
	}
	base := t.TempDir()
	path := filepath.Join(base, "config.toml")
	if err := config.Set(path, "theme", "gruvbox-dark"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NOTES_THEME", "catppuccin-mocha")
	var out, errOut bytes.Buffer
	a := New(strings.NewReader(""), &out, &errOut)
	if err := a.Execute(context.Background(), []string{"--config", path, "--theme", "nord", "--color", "always", "--no-color", "co", "rend", "--json"}); err != nil {
		t.Fatal(err)
	}
	c, err := a.config()
	if err != nil {
		t.Fatal(err)
	}
	s, err := config.Inspect(path, c.Launch)
	if err != nil || s.Effective.Theme != "nord" || s.Effective.Color != "never" || s.Sources["theme"] != "flag --theme" || s.Sources["color"] != "flag --no-color" || s.File.Theme != "gruvbox-dark" {
		t.Fatalf("launch context: %+v %v", s, err)
	}
	if strings.Contains(out.String(), "Launch") || strings.Contains(out.String(), "Source") {
		t.Fatal("render leaked internal launch metadata")
	}
}

func TestQuerySortHelpAndOperandCompletion(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, args)
	for _, title := range []string{"Zebra", "apple"} {
		newArgs := append(args, "new", title)
		if title == "Zebra" {
			newArgs = append(newArgs, "--tag", "work", "--category", "docs")
		}
		if _, err := run(t, "", newArgs...); err != nil {
			t.Fatal(err)
		}
	}
	list, err := run(t, "", append(args, "list", "--sort", "title-ignore-case", "--relative")...)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(list), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "apple.md") || !strings.HasSuffix(lines[1], "zebra.md") {
		t.Fatalf("case-insensitive title order: %q", list)
	}
	if _, err := run(t, "", append(args, "find", "a", "--sort", "title-ignore-case", "--relative")...); err != nil {
		t.Fatalf("find accepted title-ignore-case: %v", err)
	}
	completion, err := run(t, "", append(args, "__complete", "list", "--sort", "")...)
	if err != nil || !strings.Contains(completion, "title-ignore-case") {
		t.Fatalf("sort completion: %q, %v", completion, err)
	}
	noteCompletion, err := run(t, "", append(args, "__complete", "show", "")...)
	if err != nil || !strings.Contains(noteCompletion, "apple.md") || !strings.Contains(noteCompletion, "zebra.md") {
		t.Fatalf("note completion: %q, %v", noteCompletion, err)
	}
	tagCompletion, err := run(t, "", append(args, "__complete", "list", "--tag", "")...)
	if err != nil || !strings.Contains(tagCompletion, "work") {
		t.Fatalf("tag completion: %q, %v", tagCompletion, err)
	}
	categoryCompletion, err := run(t, "", append(args, "__complete", "list", "--category", "")...)
	if err != nil || !strings.Contains(categoryCompletion, "docs") {
		t.Fatalf("category completion: %q, %v", categoryCompletion, err)
	}
	tagHelp, err := run(t, "", append(args, "tags", "--help")...)
	if err != nil || !strings.Contains(tagHelp, "Add tags to one note") || !strings.Contains(tagHelp, "Remove tags from one note") {
		t.Fatalf("tag help: %q, %v", tagHelp, err)
	}
	journalHelp, err := run(t, "", append(args, "journal", "--help")...)
	if err != nil || !strings.Contains(journalHelp, "Open or create a journal note") || !strings.Contains(journalHelp, "--date") {
		t.Fatalf("journal help: %q, %v", journalHelp, err)
	}
	rootHelp, err := run(t, "", "--help")
	if err != nil || strings.Contains(rootHelp, "[=true|false]") || !strings.Contains(rootHelp, "--no-color") {
		t.Fatalf("boolean help: %q, %v", rootHelp, err)
	}
	if _, err := run(t, "", "--no-color=false", "--help"); err != nil {
		t.Fatalf("explicit boolean value: %v", err)
	}
}

func TestCLIScopedFiltersAndTagCounts(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, args)
	create := func(title, path, category, body string, tags ...string) {
		t.Helper()
		command := append(append([]string{}, args...), "new", title, "--path", path, "--category", category, "--stdin")
		for _, tag := range tags {
			command = append(command, "--tag", tag)
		}
		if _, err := run(t, body, command...); err != nil {
			t.Fatal(err)
		}
	}
	create("Alpha", "work/project/alpha.md", "work/project", "needle alpha\n", "work", "work/project", "urgent")
	create("Beta", "work/beta.md", "work", "needle beta\n", "work", "review")
	create("Gamma", "other/gamma.md", "other", "needle gamma\n", "review")
	create("Delta", "other/delta.md", "other", "needle delta\n")

	findScoped := func(note string) string {
		t.Helper()
		out, err := run(t, "", append(append([]string{}, args...), "find", "needle", "--note", note, "--relative")...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := findScoped("work/project/alpha.md"); got != "work/project/alpha.md\n" {
		t.Fatalf("scoped find alpha = %q", got)
	}
	if got := findScoped("work/beta.md"); got != "work/beta.md\n" {
		t.Fatalf("scoped find beta = %q", got)
	}

	list := func(extra ...string) []string {
		t.Helper()
		command := append(append([]string{}, args...), "list", "--relative", "--sort", "path")
		command = append(command, extra...)
		out, err := run(t, "", command...)
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(out) == "" {
			return nil
		}
		return strings.Split(strings.TrimSpace(out), "\n")
	}
	if got := list("--tag", "work", "--tag", "urgent"); strings.Join(got, "\n") != "work/project/alpha.md" {
		t.Fatalf("AND tag filter = %q", got)
	}
	if got := list("--tag", "work", "--tag", "review"); strings.Join(got, "\n") != "work/beta.md" {
		t.Fatalf("second AND tag filter = %q", got)
	}
	if got := list("--tag-prefix", "work"); strings.Join(got, "\n") != "work/beta.md\nwork/project/alpha.md" {
		t.Fatalf("tag prefix filter = %q", got)
	}
	if got := list("--category", "work"); strings.Join(got, "\n") != "work/beta.md\nwork/project/alpha.md" {
		t.Fatalf("category descendant filter = %q", got)
	}
	if got := list("--untagged"); strings.Join(got, "\n") != "other/delta.md" {
		t.Fatalf("untagged filter = %q", got)
	}

	countOutput, err := run(t, "", append(append([]string{}, args...), "tags", "--counts", "--json")...)
	if err != nil {
		t.Fatal(err)
	}
	var counts map[string]int
	if err := json.Unmarshal([]byte(countOutput), &counts); err != nil {
		t.Fatalf("tag counts JSON: %q: %v", countOutput, err)
	}
	for tag, want := range map[string]int{"work": 2, "urgent": 1, "review": 2} {
		if counts[tag] != want {
			t.Fatalf("tag count %q = %d, want %d: %v", tag, counts[tag], want, counts)
		}
	}
	treeOutput, err := run(t, "", append(append([]string{}, args...), "tags", "--tree", "--counts", "--json")...)
	if err != nil {
		t.Fatal(err)
	}
	var tree map[string]int
	if err := json.Unmarshal([]byte(treeOutput), &tree); err != nil {
		t.Fatalf("tag tree JSON: %q: %v", treeOutput, err)
	}
	if tree["work"] != 2 || tree["work/project"] != 1 {
		t.Fatalf("tag tree counts = %v", tree)
	}
}

func TestTagsSetRequiresConfirmationForInlineRemoval(t *testing.T) {
	base := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(base, "state"))
	configPath := filepath.Join(base, "config.toml")
	repo := filepath.Join(base, "repo")
	args := []string{"--config", configPath, "--repo", repo}
	if _, err := run(t, "", "--config", configPath, "config", "set", "git.auto_sync", "false"); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, args)
	create := append(append([]string{}, args...), "new", "Tagged", "--path", "tagged.md", "--tag", "remove", "--stdin")
	if _, err := run(t, "Body #remove and #keep\n", create...); err != nil {
		t.Fatal(err)
	}
	original, err := run(t, "", append(append([]string{}, args...), "show", "tagged.md")...)
	if err != nil {
		t.Fatal(err)
	}
	withoutConfirmation := append(append([]string{}, args...), "tags", "set", "tagged.md", "keep")
	if out, err := run(t, "", withoutConfirmation...); ExitCode(err) != 2 || !strings.Contains(err.Error(), "requires --yes") || out != "" {
		t.Fatalf("tag removal without confirmation: output=%q error=%v", out, err)
	}
	unchanged, err := run(t, "", append(append([]string{}, args...), "show", "tagged.md")...)
	if err != nil || unchanged != original {
		t.Fatalf("unconfirmed tag removal changed note: %q versus %q (err %v)", unchanged, original, err)
	}
	if out, err := run(t, "", append(withoutConfirmation, "--yes")...); err != nil || out != "" {
		t.Fatalf("confirmed tag removal: output=%q error=%v", out, err)
	}
	updated, err := run(t, "", append(append([]string{}, args...), "show", "tagged.md")...)
	if err != nil || strings.Contains(updated, "#remove") || !strings.Contains(updated, "#keep") {
		t.Fatalf("confirmed tag removal result: %q (err %v)", updated, err)
	}
}

func TestOptionConfigCommands(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "config.toml")

	help, err := run(t, "", "--config", path, "config", "theme")
	if err != nil || !strings.Contains(help, "get") || !strings.Contains(help, "list") || !strings.Contains(help, "set") {
		t.Fatalf("theme help: %q, %v", help, err)
	}
	list, err := run(t, "", "--config", path, "config", "theme", "list")
	if err != nil || !strings.Contains(list, "NAME") || !strings.Contains(list, "TITLE") || !strings.Contains(list, "SWATCHES") || !strings.Contains(list, "catppuccin") {
		t.Fatalf("theme list: %q, %v", list, err)
	}
	if strings.Contains(list, "\x1b[") {
		t.Fatal("theme list unexpectedly colored a non-terminal buffer")
	}
	colored, err := run(t, "", "--config", path, "--color", "always", "config", "theme", "list")
	if err != nil || !strings.Contains(colored, "\x1b[48;2;") {
		t.Fatalf("theme swatches did not honor --color always: %q, %v", colored, err)
	}
	plain, err := run(t, "", "--config", path, "--color", "always", "--no-color", "config", "theme", "list")
	if err != nil || plain != list || !strings.Contains(plain, "#") {
		t.Fatalf("theme swatches did not honor --no-color: %q, %v", plain, err)
	}

	if _, err = run(t, "", "--config", path, "config", "theme", "set", "nord"); err != nil {
		t.Fatal(err)
	}
	if _, err = run(t, "", "--config", path, "config", "theme", "set", "unknown-theme"); ExitCode(err) != 2 {
		t.Fatalf("invalid theme was accepted: %v", err)
	}
	if got, err := run(t, "", "--config", path, "config", "theme", "get"); err != nil || got != "nord\n" {
		t.Fatalf("theme get: %q, %v", got, err)
	}
	if _, err = run(t, "", "--config", path, "config", "tui-default", "set", "true"); err != nil {
		t.Fatal(err)
	}
	if got, err := run(t, "", "--config", path, "config", "tui-default", "get"); err != nil || got != "true\n" {
		t.Fatalf("hyphenated option get: %q, %v", got, err)
	}
	if _, err = run(t, "", "--config", path, "config", "git-auto-sync", "set", "false"); err != nil {
		t.Fatal(err)
	}
	if got, err := run(t, "", "--config", path, "config", "git-auto-sync", "get"); err != nil || got != "false\n" {
		t.Fatalf("underscore option get: %q, %v", got, err)
	}
	if _, err = run(t, "", "--config", path, "config", "git.auto_sync", "unset"); err != nil {
		t.Fatal(err)
	}
	if got, err := run(t, "", "--config", path, "config", "git-auto-sync", "get"); err != nil || got != "true\n" {
		t.Fatalf("unsetting a preference through its dotted alias: %q, %v", got, err)
	}
	if _, err = run(t, "", "--config", path, "config", "tui-tree-selected", "set", "work"); ExitCode(err) != 2 || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only option accepted: %v", err)
	}
	if got, err := run(t, "", "--config", path, "config", "tui-tree-selected", "get"); err != nil || got != "group:all\n" {
		t.Fatalf("read-only option get: %q, %v", got, err)
	}
	if got, err := run(t, "", "--config", path, "config", "get", "theme"); err != nil || got != "nord\n" {
		t.Fatalf("legacy config get: %q, %v", got, err)
	}
}
