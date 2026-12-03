//go:build !plan9

package tui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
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
		{
			name:        "temporarily held notebook lock",
			content:     "local busy notebook\n",
			wantOverlay: "save-error",
			wantMessage: "notebook is busy, retry save",
			prepare: func(t *testing.T, m *Model) func() {
				t.Helper()
				release, err := m.Store.Lock(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				return release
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
	if !strings.Contains(m.Message, wantMessage) {
		t.Fatalf("save failure message: got %q, want substring %q", m.Message, wantMessage)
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
	files, err := filepath.Glob(filepath.Join(m.Store.StateDir, "recovery", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("recovery files: got %d, want one (%v)", len(files), files)
	}
	got, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("recovery content: got %s, want %s", bufferSummary(string(got)), bufferSummary(want))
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
			m.maybeAutosave(time.Now())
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
			if cmd := m.action("quit"); cmd != nil {
				t.Fatalf("failed save quit unexpectedly returned %T", cmd())
			}
			assertSaveFailure(t, m, want, tc.wantOverlay, tc.wantMessage)
			if m.ExitMessage != "" {
				t.Fatalf("failed save set exit message before recovery: %q", m.ExitMessage)
			}

			// Recovery is outside Git and remains available while a notebook lock
			// is held; the failed quit stays open until this explicit step.
			_, cmd := m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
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
	release, err := m.Store.Lock(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	released := false
	defer func() {
		if !released {
			release()
		}
	}()

	if cmd := m.action("quit"); cmd != nil {
		t.Fatalf("busy notebook quit unexpectedly returned %T", cmd())
	}
	assertSaveFailure(t, m, want, "save-error", "notebook is busy, retry save")

	release()
	released = true
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'r', Text: "r"})
	if cmd != nil {
		t.Fatalf("retry unexpectedly returned a command: %T", cmd())
	}
	if m.Overlay != "" || m.Dirty {
		t.Fatalf("successful retry left recovery state open: overlay=%q dirty=%t", m.Overlay, m.Dirty)
	}
	if m.Editor.Value() != want {
		t.Fatalf("successful retry changed editor buffer: got %s, want %s", bufferSummary(m.Editor.Value()), bufferSummary(want))
	}
	if !strings.Contains(m.Message, "Saved question.md") {
		t.Fatalf("successful retry feedback: %q", m.Message)
	}
	n, err := m.Store.Read(context.Background(), "question.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(n.Content) != want {
		t.Fatalf("successful retry wrote %q, want %q", n.Content, want)
	}
	assertQuitCommand(t, m.action("quit"))
}
