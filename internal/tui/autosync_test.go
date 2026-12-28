//go:build !plan9

package tui

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func testGitOutput(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func peerClone(t *testing.T, remote string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other")
	runTestGit(t, "clone", remote, other)
	configureTestGitIdentity(t, other)
	return other
}

func writeTestNote(t *testing.T, repo, rel, content string) {
	t.Helper()
	path := filepath.Join(repo, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func commitLocalNote(t *testing.T, repo, rel, content string) {
	t.Helper()
	writeTestNote(t, repo, rel, content)
	runTestGit(t, "-C", repo, "add", "--", rel)
	runTestGit(t, "-C", repo, "commit", "-m", "local machine")
}

func launchReceipt(t *testing.T, m *Model) []byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(m.Store.StateDir, "last-sync-*.receipt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 1 {
		t.Fatalf("expected one launch receipt, found %v", paths)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func appendTestExclude(t *testing.T, repo string, patterns ...string) {
	t.Helper()
	path := filepath.Join(repo, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(strings.Join(patterns, "\n") + "\n"); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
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
	other := peerClone(t, remote)
	writeTestNote(t, other, "another.md", "# Another machine\n")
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
	for _, divergent := range []bool{false, true} {
		name := "fast-forward"
		if divergent {
			name = "divergent"
		}
		t.Run(name, func(t *testing.T) {
			m, remote := launchFixture(t)
			if divergent {
				commitLocalNote(t, m.Store.Repo, "local.md", "# Local machine\n")
			}
			pushFromAnotherMachine(t, remote)

			result := m.startSync(false)().(syncMsg)
			if result.err != nil || result.skipped {
				t.Fatalf("launch sync did not contact the remote: skipped=%t err=%v", result.skipped, result.err)
			}
			m.Update(result)
			wantNotes := 2
			if divergent {
				wantNotes = 3
			}
			if len(m.Notes) != wantNotes || m.launchSyncRunning {
				t.Fatalf("launch sync did not load the pulled note: notes=%d want=%d running=%t", len(m.Notes), wantNotes, m.launchSyncRunning)
			}
			if divergent {
				if got := testGitOutput(t, "--git-dir", remote, "show", "main:local.md"); got != "# Local machine" {
					t.Fatalf("launch sync did not push the local note: %q", got)
				}
				if parents := strings.Fields(testGitOutput(t, "-C", m.Store.Repo, "rev-list", "--parents", "-n", "1", "HEAD")); len(parents) != 3 {
					t.Fatalf("expected a divergent merge commit, got %v", parents)
				}
			}

			// Only the first automatic check bypasses the receipt.
			if result := m.startSync(false)().(syncMsg); !result.skipped {
				t.Fatalf("a later automatic check ignored the receipt: err=%v", result.err)
			}
		})
	}
}

func TestLaunchSyncProtectsIgnoredPaths(t *testing.T) {
	for _, divergent := range []bool{false, true} {
		name := "fast-forward"
		if divergent {
			name = "divergent"
		}
		t.Run(name, func(t *testing.T) {
			m, remote := launchFixture(t)
			// Dismiss the startup picker so the test opens and refreshes the
			// active note through the normal editing layout.
			press(m, tea.KeyEsc, "", 0)
			repo := m.Store.Repo
			appendTestExclude(t, repo, "local.md", "private/")
			writeTestNote(t, repo, "local.md", "# Private local\n")
			writeTestNote(t, repo, "private/secret.md", "private folder secret\n")
			if err := m.open("local.md"); err != nil {
				t.Fatal(err)
			}
			if divergent {
				commitLocalNote(t, repo, "local-work.md", "# Local work\n")
			}
			peer := peerClone(t, remote)
			writeTestNote(t, peer, "local.md", "# Incoming local\n")
			writeTestNote(t, peer, "private", "incoming file replacing ignored directory\n")
			runTestGit(t, "-C", peer, "add", "-A")
			runTestGit(t, "-C", peer, "commit", "-m", "peer incoming paths")
			runTestGit(t, "-C", peer, "push", "origin", "HEAD")
			peerHead := testGitOutput(t, "--git-dir", remote, "rev-parse", "main")
			receiptBefore := launchReceipt(t, m)

			result := m.startSync(false)().(syncMsg)
			if result.err == nil || result.skipped {
				t.Fatalf("launch sync accepted ignored path collisions: skipped=%t err=%v", result.skipped, result.err)
			}
			m.Update(result)
			if !m.SyncFailed || m.SyncRunning || m.launchSyncRunning {
				t.Fatalf("launch collision state: failed=%t running=%t launch=%t", m.SyncFailed, m.SyncRunning, m.launchSyncRunning)
			}
			for _, want := range []string{"local.md", "private", "ignored", "incoming"} {
				if !strings.Contains(m.Message, want) {
					t.Fatalf("launch sync message omitted %q: %q", want, m.Message)
				}
			}
			if strings.Contains(m.Message, "Synced with origin") {
				t.Fatalf("launch sync falsely reported success: %q", m.Message)
			}
			if got, err := os.ReadFile(filepath.Join(repo, "local.md")); err != nil || string(got) != "# Private local\n" {
				t.Fatalf("launch sync overwrote ignored note on disk: %q, %v", got, err)
			}
			if got, err := os.ReadFile(filepath.Join(repo, "private", "secret.md")); err != nil || string(got) != "private folder secret\n" {
				t.Fatalf("launch sync overwrote ignored directory: %q, %v", got, err)
			}
			if got := m.Editor.Value(); got != "# Private local\n" {
				t.Fatalf("launch sync replaced open ignored note in editor: %q", got)
			}
			if got := launchReceipt(t, m); !bytes.Equal(got, receiptBefore) {
				t.Fatalf("failed launch sync changed receipt: %q -> %q", receiptBefore, got)
			}
			if got := testGitOutput(t, "--git-dir", remote, "rev-parse", "main"); got != peerHead {
				t.Fatalf("failed launch sync changed remote main: %s -> %s", peerHead, got)
			}

			backup := t.TempDir()
			if err := os.Rename(filepath.Join(repo, "local.md"), filepath.Join(backup, "local.md")); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(filepath.Join(repo, "private"), filepath.Join(backup, "private")); err != nil {
				t.Fatal(err)
			}
			retry := m.startSync(true)().(syncMsg)
			if retry.err != nil || retry.skipped {
				t.Fatalf("launch sync retry failed: skipped=%t err=%v", retry.skipped, retry.err)
			}
			m.Update(retry)
			if m.SyncFailed || m.SyncRunning || !strings.Contains(m.Message, "Synced with origin") {
				t.Fatalf("launch sync retry state: failed=%t running=%t message=%q", m.SyncFailed, m.SyncRunning, m.Message)
			}
			if got, err := os.ReadFile(filepath.Join(repo, "local.md")); err != nil || string(got) != "# Incoming local\n" {
				t.Fatalf("launch sync retry did not pull incoming note: %q, %v", got, err)
			}
			if got, err := os.ReadFile(filepath.Join(repo, "private")); err != nil || string(got) != "incoming file replacing ignored directory\n" {
				t.Fatalf("launch sync retry did not pull incoming file: %q, %v", got, err)
			}
			if got, err := os.ReadFile(filepath.Join(backup, "local.md")); err != nil || string(got) != "# Private local\n" {
				t.Fatalf("moved local note changed: %q, %v", got, err)
			}
			if got, err := os.ReadFile(filepath.Join(backup, "private", "secret.md")); err != nil || string(got) != "private folder secret\n" {
				t.Fatalf("moved ignored folder changed: %q, %v", got, err)
			}
			if got := m.Editor.Value(); got != "# Incoming local\n" {
				t.Fatalf("launch sync retry did not refresh open note: %q", got)
			}
			wantNotes := 2
			if divergent {
				wantNotes = 3
				if got := testGitOutput(t, "--git-dir", remote, "show", "main:local-work.md"); got != "# Local work" {
					t.Fatalf("launch sync retry did not publish local note: %q", got)
				}
			}
			if len(m.Notes) != wantNotes {
				t.Fatalf("launch sync retry notes = %d, want %d", len(m.Notes), wantNotes)
			}
			if got := launchReceipt(t, m); bytes.Equal(got, receiptBefore) {
				t.Fatal("successful launch sync retry did not update the receipt")
			}
			localHead := testGitOutput(t, "-C", repo, "rev-parse", "HEAD")
			if got := testGitOutput(t, "--git-dir", remote, "rev-parse", "main"); got != localHead {
				t.Fatalf("launch sync retry did not publish HEAD: remote=%s local=%s", got, localHead)
			}
		})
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
	m.openNotebookPicker(allGroupKey)
	find := func(id string) int {
		for i, item := range m.pickerItems() {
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
