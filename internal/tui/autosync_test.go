//go:build !plan9

package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

func runTestGit(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// launchFixture reopens a notebook that this machine has just synced.
func launchFixture(t *testing.T) (m *Model, remote string) {
	t.Helper()
	seed := modelFixture(t, "vim")
	if err := seed.Sync.EnsureRepo(context.Background()); err != nil {
		t.Fatal(err)
	}
	configureTestGitIdentity(t, seed.Store.Repo)
	remote = filepath.Join(t.TempDir(), "origin.git")
	runTestGit(t, "init", "--bare", "-b", "main", remote)
	runTestGit(t, "-C", seed.Store.Repo, "remote", "add", "origin", remote)
	if err := seed.Sync.Sync(context.Background(), "", true); err != nil {
		t.Fatal(err)
	}
	seed.Config.Git.AutoSync = true
	seed.Config.Git.MaxInterval = "5m"
	m, err := NewModel(context.Background(), seed.Config, seed.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	return m, remote
}

func pushFromAnotherMachine(t *testing.T, remote string) {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	runTestGit(t, "clone", remote, other)
	configureTestGitIdentity(t, other)
	if err := os.WriteFile(filepath.Join(other, "another.md"), []byte("# Another machine\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, "-C", other, "add", "another.md")
	runTestGit(t, "-C", other, "commit", "-m", "another machine")
	runTestGit(t, "-C", other, "push", "origin", "HEAD")
}

func TestLaunchSyncStartsOnFirstTick(t *testing.T) {
	m, _ := launchFixture(t)
	m.Update(tickMsg(time.Now()))
	if !m.SyncRunning || !m.launchSyncRunning {
		t.Fatal("opening Notes did not start a sync")
	}

	config := m.Config
	config.Git.AutoSync = false
	off, err := NewModel(context.Background(), config, m.Store, "")
	if err != nil {
		t.Fatal(err)
	}
	off.Update(tickMsg(time.Now()))
	if off.SyncRunning {
		t.Fatal("opening Notes synced with automatic sync off")
	}
}

func TestLaunchSyncPullsDespiteRecentReceipt(t *testing.T) {
	m, remote := launchFixture(t)
	pushFromAnotherMachine(t, remote)

	result := m.startSync(false)().(syncMsg)
	if result.err != nil || result.skipped {
		t.Fatalf("launch sync did not contact the remote: skipped=%t err=%v", result.skipped, result.err)
	}
	m.Update(result)
	if len(m.Notes) != 2 || m.launchSyncRunning {
		t.Fatalf("launch sync did not load the pulled note: notes=%d running=%t", len(m.Notes), m.launchSyncRunning)
	}

	// Only the first automatic check bypasses the receipt.
	if result := m.startSync(false)().(syncMsg); !result.skipped {
		t.Fatalf("a later automatic check ignored the receipt: err=%v", result.err)
	}
}

func TestAutosyncRunsBehindPassiveDialogs(t *testing.T) {
	for _, test := range []struct {
		name  string
		open  func(*Model)
		dirty bool
		runs  bool
	}{
		{name: "settings", runs: true, open: func(m *Model) { m.openSettings(false) }},
		{name: "help", runs: true, open: func(m *Model) { m.openHelp("") }},
		{name: "command palette", runs: true, open: func(m *Model) { m.openCommandPalette("") }},
		{name: "help over settings", runs: true, open: func(m *Model) { m.openSettings(false); m.openHelp("") }},
		{name: "settings with unsaved edits", dirty: true, open: func(m *Model) { m.openSettings(false) }},
		{name: "new note", open: func(m *Model) { m.openNew() }},
		{name: "tags", open: func(m *Model) { m.openTags() }},
		{name: "find", open: func(m *Model) { m.setOverlay("find") }},
		{name: "conflict", open: func(m *Model) { m.setOverlay("conflict") }},
		{name: "save error", open: func(m *Model) { m.setOverlay("save-error") }},
		{name: "help over tags", open: func(m *Model) { m.openTags(); m.openHelp("") }},
		{name: "help over conflict", open: func(m *Model) { m.setOverlay("conflict"); m.openHelp("") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.Config.Git.AutoSync = true
			m.launchSyncDue = true
			test.open(m)
			if m.Overlay == "" {
				t.Fatal("dialog did not open")
			}
			if test.dirty {
				m.Editor.insert("unsaved")
				m.Dirty = true
				m.LastEdit = time.Now()
			}
			m.Update(tickMsg(time.Now()))
			if m.SyncRunning != test.runs {
				t.Fatalf("sync running = %t, want %t", m.SyncRunning, test.runs)
			}
			if m.notebookWriteOwnsDialog() {
				t.Fatal("automatic sync took over the dialog's input")
			}
			if !test.runs && !m.launchSyncDue {
				t.Fatal("paused launch sync was dropped")
			}
		})
	}
}

func TestSyncKeepsPaletteSelection(t *testing.T) {
	m := modelFixture(t, "vim")
	m.openNotePalette()
	find := func(id string) int {
		for i, item := range m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value()) {
			if item.noteID == id {
				return i
			}
		}
		t.Fatalf("palette does not list %s", id)
		return 0
	}
	before := find("question.md")
	m.CommandSelection = before
	if _, err := m.Store.Create(context.Background(), notebook.NewOptions{Title: "Earlier", Path: "a-earlier.md"}); err != nil {
		t.Fatal(err)
	}
	m.SyncRunning = true
	m.Update(syncMsg{})
	if after := find("question.md"); after == before || m.CommandSelection != after {
		t.Fatalf("selection = %d, question.md moved from %d to %d", m.CommandSelection, before, after)
	}
}

func TestQuitDuringLaunchSyncStillSyncsEdits(t *testing.T) {
	for _, edited := range []bool{true, false} {
		m, _ := launchFixture(t)
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		launch := m.startSync(false)
		if launch == nil || !m.launchSyncRunning {
			t.Fatal("launch sync did not start")
		}
		if edited {
			m.Editor.insert("quick edit")
			m.Dirty = true
		}
		m.action("quit") // cancels the launch sync and waits for it
		result := launch().(syncMsg)
		if result.err == nil {
			t.Fatal("quitting did not cancel the launch sync")
		}
		_, cmd := m.Update(result)
		cmd = finishNoteWrites(m, cmd)
		if m.Dirty || cmd == nil {
			t.Fatalf("edited=%t: quit did not finish: dirty=%t cmd=%v", edited, m.Dirty, cmd)
		}
		if m.ExitAfterSync != edited {
			t.Fatalf("edited=%t: exit sync = %t", edited, m.ExitAfterSync)
		}
		if !edited {
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("quit without edits did not exit")
			}
		}
	}
}
