//go:build !plan9

package tui

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/pkg/notebook"
)

type saveFailureCase struct {
	name        string
	content     string
	wantOverlay string
	wantMessage string
	prepare     func(*testing.T, *Model) func()
}

func saveFailureCases() []saveFailureCase {
	return []saveFailureCase{
		{
			name:        "stale revision",
			content:     "local stale revision\n",
			wantOverlay: "conflict",
			wantMessage: "note changed on disk",
			prepare: func(t *testing.T, m *Model) func() {
				t.Helper()
				if err := os.WriteFile(m.Active.Path, []byte("external revision\n"), 0600); err != nil {
					t.Fatal(err)
				}
				return nil
			},
		},
		{
			name:        "deleted note",
			content:     "local deleted note\n",
			wantOverlay: "save-error",
			wantMessage: "note or its directory is missing",
			prepare: func(t *testing.T, m *Model) func() {
				t.Helper()
				if err := os.Remove(m.Active.Path); err != nil {
					t.Fatal(err)
				}
				return nil
			},
		},
		{
			name:        "over-limit buffer",
			content:     strings.Repeat("x", maxEditable+1),
			wantOverlay: "save-error",
			wantMessage: "note exceeds 2 MiB editor limit",
			prepare: func(*testing.T, *Model) func() {
				return nil
			},
		},
	}
}

func dirtySaveModel(t *testing.T, content string) *Model {
	t.Helper()
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	// Save and recovery read the buffer directly. Rendering the oversized
	// fixture would spend most of the race run wrapping a 2 MiB line.
	m.Editor.Text = []rune(content)
	m.Editor.Pos = len(m.Editor.Text)
	m.Dirty = true
	m.LastEdit = time.Now().Add(-time.Hour)
	m.Config.TUI.AutosaveDelay = "1s"
	return m
}

func assertSaveFailure(t *testing.T, m *Model, want, wantOverlay, wantMessage string) {
	t.Helper()
	if !m.Dirty {
		t.Fatal("save failure cleared dirty state")
	}
	if got := m.Editor.Value(); got != want {
		t.Fatalf("save failure changed dirty buffer: got %s, want %s", bufferSummary(got), bufferSummary(want))
	}
	if m.Overlay != wantOverlay {
		t.Fatalf("save failure overlay: got %q, want %q", m.Overlay, wantOverlay)
	}
	if !strings.Contains(m.DialogMessage, wantMessage) {
		t.Fatalf("save failure message: got %q, want substring %q", m.DialogMessage, wantMessage)
	}
}

func bufferSummary(s string) string {
	const limit = 80
	if len([]rune(s)) <= limit {
		return fmt.Sprintf("%q", s)
	}
	runes := []rune(s)
	return fmt.Sprintf("%q... (length %d)", string(runes[:limit]), len(runes))
}

func assertQuitCommand(t *testing.T, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		t.Fatal("recovery did not return a quit command")
	}
	if got := cmd(); got != (tea.QuitMsg{}) {
		t.Fatalf("recovery returned %T, want tea.QuitMsg", got)
	}
}

func assertRecoveryContent(t *testing.T, m *Model, want string) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(m.Store.RecoveryDirectory(), "draft-*", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("recovery files: got %d, want one (%v)", len(files), files)
	}
	bundle, err := notebook.LoadRecoveryBundle(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Operation != "draft" || len(bundle.Entries) != 1 || bundle.EntryPath(bundle.Entries[0].ID) != files[0] {
		t.Fatalf("recovery metadata: %#v", bundle)
	}
	got, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("recovery content: got %s, want %s", bufferSummary(string(got)), bufferSummary(want))
	}
	if bundle.Entries[0].Digest == "" {
		t.Fatal("recovery metadata omitted the draft digest")
	}
}

func TestConflictRecoveryPublishesDraftMetadata(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	originalRevision := m.Saved
	draft := "# Local\r\nbody without final newline"
	m.Editor.Text = []rune(draft)
	m.Editor.Pos = len(m.Editor.Text)
	m.Dirty = true
	if err := os.WriteFile(m.Active.Path, []byte("# External\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.save(); err == nil || m.Overlay != "conflict" {
		t.Fatalf("conflict missing: %v", err)
	}
	press(m, 'c', "c", 0)
	files, err := filepath.Glob(filepath.Join(m.Store.RecoveryDirectory(), "draft-*", "*.md"))
	if err != nil || len(files) != 1 {
		t.Fatalf("draft bundle files: %q, %v", files, err)
	}
	bundle, err := notebook.LoadRecoveryBundle(files[0])
	if err != nil {
		t.Fatal(err)
	}
	entry := bundle.Entries[0]
	if entry.ID != "question.md" || entry.Revision != hex.EncodeToString(originalRevision[:]) || entry.Revision == entry.Digest {
		t.Fatalf("draft revision metadata = %#v, original=%x", entry, originalRevision)
	}
	got, err := os.ReadFile(files[0])
	if err != nil || string(got) != draft {
		t.Fatalf("draft bytes = %q, %v; want %q", got, err, draft)
	}
	reportedPath, ok := strings.CutPrefix(m.Message, "Recovery draft saved outside Git: ")
	if !ok {
		t.Fatalf("draft output message = %q", m.Message)
	}
	wantFile, err := os.Stat(files[0])
	if err != nil {
		t.Fatal(err)
	}
	reportedFile, err := os.Stat(reportedPath)
	if err != nil || !os.SameFile(reportedFile, wantFile) {
		t.Fatalf("draft output path %q does not identify %q (%v)", reportedPath, files[0], err)
	}
}

func TestRestoreNoteAcceptsDraftPathOrBundleDirectory(t *testing.T) {
	for _, input := range []string{"entry", "directory"} {
		t.Run(input, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			original, err := m.Store.Read(m.Context, "question.md")
			if err != nil {
				t.Fatal(err)
			}
			draft := []byte("# Restored draft\r\nbody")
			bundle, err := m.Store.SaveRecoveryDraft(m.Context, original.ID, original.Revision(), draft)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(original.Path); err != nil {
				t.Fatal(err)
			}
			finishTreeCommands(m, m.action("restore-note"))
			if m.treeBatch == nil {
				t.Fatal("restore action did not open its dialog")
			}
			if input == "entry" {
				m.Prompt.SetValue(bundle.EntryPath(original.ID))
			} else {
				m.Prompt.SetValue(bundle.Directory)
			}
			finishTreeCommands(m, m.treeBatchKey(pressForKeyName("enter")))
			restored, err := m.Store.Read(m.Context, original.ID)
			if err != nil || string(restored.Content) != string(draft) {
				t.Fatalf("restored draft = %q, %v", restored.Content, err)
			}
		})
	}
}

func TestAutosaveFailuresPreserveDirtyBuffer(t *testing.T) {
	for _, tc := range saveFailureCases() {
		t.Run(tc.name, func(t *testing.T) {
			m := dirtySaveModel(t, tc.content)
			release := tc.prepare(t, m)
			if release != nil {
				defer release()
			}

			want := m.Editor.Value()
			finishNoteWrites(m, m.maybeAutosave(time.Now()))
			assertSaveFailure(t, m, want, tc.wantOverlay, tc.wantMessage)
		})
	}
}

func TestQuitSaveFailuresStayOpenUntilRecovery(t *testing.T) {
	for _, tc := range saveFailureCases() {
		t.Run(tc.name, func(t *testing.T) {
			m := dirtySaveModel(t, tc.content)
			release := tc.prepare(t, m)
			if release != nil {
				defer release()
			}

			want := m.Editor.Value()
			if cmd := finishNoteWrites(m, m.action("quit")); cmd != nil {
				t.Fatalf("failed save quit unexpectedly returned %T", cmd())
			}
			assertSaveFailure(t, m, want, tc.wantOverlay, tc.wantMessage)
			if m.ExitMessage != "" {
				t.Fatalf("failed save set exit message before recovery: %q", m.ExitMessage)
			}

			// Recovery is outside Git and remains available while a notebook lock
			// is held; the failed quit stays open until this explicit step.
			_, cmd := m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
			assertQuitCommand(t, cmd)
			if m.ExitMessage == "" {
				t.Fatal("recovery quit did not report its draft")
			}
			assertRecoveryContent(t, m, want)
		})
	}
}

func TestQuitRetriesAfterNotebookLockRelease(t *testing.T) {
	m := dirtySaveModel(t, "local retry after lock release\n")
	want := m.Editor.Value()
	unlock := holdNotebookLock(t, m)
	assertWaitingForLock(t, m, m.action("quit"))
	if m.Overlay != "" || !m.Dirty {
		t.Fatalf("quit changed the buffer while waiting: overlay=%q dirty=%t", m.Overlay, m.Dirty)
	}
	unlock()
	cmd := finishNoteWrites(m, m.maybeAutosave(time.Now()))
	assertQuitCommand(t, cmd)
	if m.Overlay != "" || m.Dirty || m.Editor.Value() != want || m.WriteGeneration != 1 {
		t.Fatalf("quit retry did not save exactly once: dirty=%t writes=%d", m.Dirty, m.WriteGeneration)
	}
	assertNoteBytes(t, m, "question.md", want)
}
