//go:build !plan9

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/syncgit"
	"github.com/naterator/notes/pkg/notebook"
)

func modelFixture(t *testing.T, mode string) *Model {
	t.Helper()
	// Keep fixture repositories independent of the developer checkout's Git
	// signing and identity policy. Production sync still inherits repository
	// configuration, while tests that need signing set it explicitly.
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	base := t.TempDir()
	c := config.Defaults(filepath.Join(base, "config.toml"))
	c.Repo = filepath.Join(base, "repo")
	c.StateDir = filepath.Join(base, "state")
	c.Git.AutoSync = false
	c.TUI.EditorMode = mode
	s := notebook.New(c.Repo, c.StateDir)
	if _, e := s.Create(context.Background(), notebook.NewOptions{Title: "Question?", Path: "question.md"}); e != nil {
		t.Fatal(e)
	}
	m, e := NewModel(context.Background(), c, s, "")
	if e != nil {
		t.Fatal(e)
	}
	// Tests that exercise the editing panes start on the tree, as if Esc had
	// dismissed the startup all-notes picker. Picker tests open it explicitly.
	if m.Overlay == "command" {
		m.closeOverlay()
	}
	return m
}

func configureTestGitIdentity(t *testing.T, repo string) {
	t.Helper()
	for _, args := range [][]string{{"user.name", "Notes TUI Test"}, {"user.email", "notes-tui@example.invalid"}, {"commit.gpgsign", "false"}} {
		command := exec.Command("git", append([]string{"-C", repo, "config"}, args...)...)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("git config %v: %v: %s", args, err, output)
		}
	}
}
func TestTUIRequiresActualTerminal(t *testing.T) {
	input, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	if err := Run(context.Background(), config.Config{}, nil, "", input, output); err == nil || !strings.Contains(err.Error(), "interactive terminal") {
		t.Fatalf("TUI accepted character devices without a TTY: %v", err)
	}
}

func TestLocalRepoWithoutOriginShowsSetupHint(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.Sync.EnsureRepo(context.Background()); err != nil {
		t.Fatal(err)
	}
	configureTestGitIdentity(t, m.Store.Repo)
	cmd := m.startSync(true)
	if cmd == nil || !m.SyncRunning {
		t.Fatalf("unconfigured sync did not start in background: command %v, running %t", cmd, m.SyncRunning)
	}
	m.Update(cmd())
	if m.SyncRunning || !strings.Contains(m.Message, "add origin to enable sync") {
		t.Fatalf("unconfigured sync state: running %t, message %q", m.SyncRunning, m.Message)
	}
	if strings.Contains(m.Message, "Sync pending") || strings.Contains(m.Message, "not a Git working tree") {
		t.Fatalf("new local repo shown as failed sync: %q", m.Message)
	}
}

func TestLargeNoteUsesExternalEditor(t *testing.T) {
	m := modelFixture(t, "vim")
	large := strings.Repeat(strings.Repeat("a", 1023)+"\n", maxEditable/1024+1)
	if err := os.WriteFile(filepath.Join(m.Store.Repo, "question.md"), []byte(large), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewModel(context.Background(), m.Config, m.Store, "question.md"); err == nil || !strings.Contains(err.Error(), "notes edit") {
		t.Fatalf("large note entered TUI editor: %v", err)
	}
}

// settlePicker delivers the pending debounce wake-up and its background
// result for tests that type into the picker without a Bubble Tea runtime.
func settlePicker(t *testing.T, m *Model) {
	t.Helper()
	for range 4 {
		p := &m.picker
		if !p.active || !p.pending {
			return
		}
		worker := m.pickerDue(pickerDueMsg{Instance: p.instance, Generation: p.generation})
		if worker == nil {
			return
		}
		m.Update(worker())
	}
}

func press(m *Model, code rune, text string, mod tea.KeyMod) {
	wasWriting := m.notebookWrite != nil && m.notebookWrite.cancel != nil
	_, cmd := m.Update(tea.KeyPressMsg{Code: code, Text: text, Mod: mod})
	if !wasWriting {
		finishNoteWrites(m, cmd)
	}
}
func TestFocusHelpAndPaneCycleWithoutSearchPane(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "never"
	if m.Focus != "tree" {
		t.Fatalf("startup focus = %q, want tree", m.Focus)
	}
	view := m.View().Content
	if !strings.Contains(view, "{Tags / notes}") || !strings.Contains(view, "No note open") || !strings.Contains(view, "Space n to create a note") {
		t.Fatalf("startup tree lacks its visible focus or new-note hint: %q", view)
	}
	// Tab with no active note must not strand focus in a nil editor.
	press(m, tea.KeyTab, "", 0)
	if m.Focus != "tree" {
		t.Fatalf("Tab without an active note focused %q", m.Focus)
	}
	press(m, '?', "?", 0)
	if m.Overlay != "help" {
		t.Fatalf("? in tree navigation: %q", m.Overlay)
	}
	press(m, tea.KeyEsc, "", 0)
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	if !strings.Contains(m.View().Content, "{question.md}") {
		t.Fatal("explicit open did not move the visible focus to the editor")
	}
	press(m, 'i', "i", 0)
	press(m, '?', "?", 0)
	if m.Overlay != "" || !strings.Contains(m.Editor.Value(), "?") {
		t.Fatalf("? in insert was not literal text: overlay=%q", m.Overlay)
	}
	press(m, tea.KeyTab, "", 0)
	if m.Focus != "editor" || !strings.Contains(m.Editor.Value(), "\t") {
		t.Fatalf("tab in insert did not insert a tab: %q, %s", m.Editor.Value(), m.Focus)
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, tea.KeyTab, "", 0)
	if m.Focus != "tree" {
		t.Fatalf("Tab in Vim Normal focused %q, want tree", m.Focus)
	}
	press(m, 'w', "", tea.ModCtrl)
	press(m, 'w', "w", 0)
	if m.Focus != "editor" {
		t.Fatalf("Ctrl+W w focused %q, want editor", m.Focus)
	}
	press(m, 'w', "", tea.ModCtrl)
	press(m, 'k', "", tea.ModCtrl)
	if m.Overlay != "command" || m.picker.kind != pickerNotebook || m.Focus != "editor" {
		t.Fatalf("Ctrl+W k did not open notebook search: overlay=%q kind=%v focus=%q", m.Overlay, m.picker.kind, m.Focus)
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, '/', "/", 0)
	if m.Overlay != "find" {
		t.Fatalf("slash in editor did not open current-note search: %q", m.Overlay)
	}
}

func TestSpecificNoteStartsInEditor(t *testing.T) {
	for _, mode := range []string{"vim", "traditional", "ask"} {
		t.Run(mode, func(t *testing.T) {
			fixture := modelFixture(t, mode)
			m, err := NewModel(context.Background(), fixture.Config, fixture.Store, "question.md")
			if err != nil {
				t.Fatal(err)
			}
			if m.Focus != "editor" || m.Active == nil || m.Active.ID != "question.md" {
				t.Fatalf("note startup: focus=%q active=%v", m.Focus, m.Active)
			}
			if mode == "ask" {
				if m.Overlay != "choose" {
					t.Fatalf("missing mode choice: %q", m.Overlay)
				}
				press(m, tea.KeyEnter, "", 0)
				if m.Overlay != "" || m.Focus != "editor" {
					t.Fatalf("focus after mode choice: overlay=%q focus=%q", m.Overlay, m.Focus)
				}
			}
		})
	}
}
func TestFirstRunChoicePersists(t *testing.T) {
	m := modelFixture(t, "ask")
	if m.Overlay != "choose" || m.Flavor != "vim" {
		t.Fatalf("choose: %q %q", m.Overlay, m.Flavor)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "command" || m.picker.kind != pickerNotebook || m.picker.scope != allGroupKey || m.Focus != "tree" {
		t.Fatalf("after choice: overlay=%q kind=%v scope=%q focus=%q", m.Overlay, m.picker.kind, m.picker.scope, m.Focus)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "tree" {
		t.Fatalf("Esc after startup choice: overlay=%q focus=%q", m.Overlay, m.Focus)
	}
	c, e := config.Load(m.Config.Path)
	if e != nil {
		t.Fatal(e)
	}
	if c.TUI.EditorMode != "vim" {
		t.Fatal(c.TUI.EditorMode)
	}
	if _, e = os.Stat(m.Config.Path); e != nil {
		t.Fatal(e)
	}
}
func TestBindingRegistryHasNoCollisions(t *testing.T) {
	if err := ValidateActionRegistry(); err != nil {
		t.Fatal(err)
	}
	first, second := leaderHints(76)
	if len([]rune(first)) > 76 || len([]rune(second)) > 76 || !strings.Contains(first+second, "q quit") {
		t.Fatalf("leader hint overflows or omits quit: %q / %q", first, second)
	}
}
func TestTagDialogDoesNotOverwriteExternalEdit(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.action("tags")
	m.Prompt.SetValue("urgent")
	external := []byte("# Question?\n\nExternal change\n")
	if e := os.WriteFile(m.Active.Path, external, 0600); e != nil {
		t.Fatal(e)
	}
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "tags" {
		t.Fatalf("dialog closed after conflict: %q", m.Overlay)
	}
	actual, e := os.ReadFile(m.Active.Path)
	if e != nil {
		t.Fatal(e)
	}
	if string(actual) != string(external) {
		t.Fatalf("external edit overwritten: %q", actual)
	}
}
func TestTagDialogPreservesEditorState(t *testing.T) {
	for _, mode := range []string{"vim", "traditional"} {
		t.Run(mode, func(t *testing.T) {
			m := modelFixture(t, mode)
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.focus("editor")
			m.Editor.Pos = 5
			if mode == "vim" {
				m.Editor.Mode = "VISUAL"
				m.Editor.VisualStart = 2
			} else {
				m.Editor.Selecting = true
				m.Editor.SelectionStart = 2
			}
			m.Editor.render()
			prior := m.Editor
			m.action("tags")
			press(m, tea.KeyEnter, "", 0)
			if m.Overlay != "" || m.Focus != "editor" || m.Editor != prior || m.Editor.Pos != 5 {
				t.Fatalf("unchanged tags reset editor: overlay=%q focus=%q pos=%d", m.Overlay, m.Focus, m.Editor.Pos)
			}
			if mode == "vim" && (m.Editor.Mode != "VISUAL" || m.Editor.VisualStart != 2) || mode == "traditional" && (!m.Editor.Selecting || m.Editor.SelectionStart != 2) {
				t.Fatalf("selection lost: %+v", m.Editor)
			}
		})
	}
}
func TestTagEditRetainsInsertModeCursorAndUndo(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	before := m.Editor.Value()
	m.Editor.Pos = len(m.Editor.Text)
	oldPos := m.Editor.Pos
	m.Editor.beginInsert()
	m.action("tags")
	m.Prompt.SetValue("urgent")
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "" || m.Focus != "editor" || m.Editor.Mode != "INSERT" || len(m.Active.Tags) != 1 || m.Active.Tags[0] != "urgent" {
		t.Fatalf("tag edit lost mode or tags: overlay=%q focus=%q mode=%q tags=%v", m.Overlay, m.Focus, m.Editor.Mode, m.Active.Tags)
	}
	withTag := m.Editor.Value()
	if m.Editor.Pos != oldPos+len([]rune(withTag))-len([]rune(before)) {
		t.Fatalf("cursor did not follow original text: got %d, want %d; before %q after %q", m.Editor.Pos, oldPos+len([]rune(withTag))-len([]rune(before)), before, withTag)
	}
	press(m, 'x', "x", 0)
	press(m, tea.KeyEsc, "", 0)
	m.Editor.UndoEdit()
	if m.Editor.Value() != withTag {
		t.Fatal("undo of post-dialog typing removed the tag edit")
	}
	m.Editor.UndoEdit()
	if m.Editor.Value() != before {
		t.Fatal("tag edit was not a separate undo step")
	}
	t.Run("replace mode tag undo and reopen", testTagEditReplaceReportedUndo)
	t.Run("replace mode post-dialog undo redo autosave", testTagEditReplacePostDialogUndoRedoAutosave)
	t.Run("replace mode edits before and after dialog", testTagEditReplaceBothSides)
	t.Run("named registers survive retagging", testTagEditNamedRegisters)
	t.Run("bulk retagging keeps replace history and registers", testTagEditBulkReplaceHistory)
}
func TestHelpRestoresFirstRunChoiceAndCommandCompletion(t *testing.T) {
	m := modelFixture(t, "ask")
	press(m, '?', "?", 0)
	if m.Overlay != "help" {
		t.Fatal(m.Overlay)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "choose" {
		t.Fatalf("help did not restore choice: %q", m.Overlay)
	}
	press(m, tea.KeyEnter, "", 0)
	press(m, tea.KeyEsc, "", 0)
	press(m, ':', ":", 0)
	if m.Overlay != "command" {
		t.Fatal(m.Overlay)
	}
	m.CommandPrompt.SetValue("wq")
	press(m, tea.KeyTab, "", 0)
	if m.CommandPrompt.Value() != "wq" {
		t.Fatalf("completion changed command: %q", m.CommandPrompt.Value())
	}
}
func TestNavigationUsesSharedListMotions(t *testing.T) {
	m := modelFixture(t, "vim")
	m.focus("tree")
	press(m, 'G', "G", 0)
	if m.Selected != len(m.Rows)-1 {
		t.Fatalf("G selected %d of %d", m.Selected, len(m.Rows))
	}
	press(m, 'g', "g", 0)
	press(m, 'g', "g", 0)
	if m.Selected != 0 {
		t.Fatalf("gg selected %d", m.Selected)
	}
	press(m, 'G', "G", 0)
	press(m, 'k', "k", 0)
	if m.Selected != len(m.Rows)-2 {
		t.Fatalf("tree k selected %d", m.Selected)
	}
}
func TestSaveRefreshesActiveTags(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	content := "# Question?\n\n#urgent\n"
	m.Editor.replaceText(content, len([]rune(content)))
	m.Dirty = true
	if e := m.save(); e != nil {
		t.Fatal(e)
	}
	if len(m.Active.Tags) != 1 || m.Active.Tags[0] != "urgent" {
		t.Fatalf("stale active tags: %q", m.Active.Tags)
	}
}
func TestConflictOverlayRestoresEditorFocus(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	m.Editor.insert("local ")
	m.Dirty = true
	if e := os.WriteFile(m.Active.Path, []byte("# external\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.save(); e == nil || m.Overlay != "conflict" {
		t.Fatalf("conflict missing: %v %q", e, m.Overlay)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "editor" || !m.Dirty {
		t.Fatalf("editor state lost: overlay=%q focus=%q dirty=%t", m.Overlay, m.Focus, m.Dirty)
	}
}
func TestConflictRecoveryKeepsBothVersions(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	m.Editor.insert("local ")
	want := m.Editor.Value()
	m.Dirty = true
	if e := os.WriteFile(m.Active.Path, []byte("# external\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.save(); e == nil || m.Overlay != "conflict" {
		t.Fatalf("conflict missing: %v", e)
	}
	press(m, 'c', "c", 0)
	if m.Overlay != "" || m.Dirty || m.Editor.Value() != "# external\n" {
		t.Fatalf("external version not reloaded: overlay=%q dirty=%t value=%q", m.Overlay, m.Dirty, m.Editor.Value())
	}
	assertRecoveryContent(t, m, want)
	items, e := m.Store.List(context.Background())
	if e != nil || len(items) != 1 {
		t.Fatalf("recovery draft appeared in note index: %v, %v", items, e)
	}
}
func TestSaveFailureOffersRecoveryExit(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.Editor.Text = []rune(strings.Repeat("x", maxEditable+1))
	m.Editor.Pos = len(m.Editor.Text)
	m.Dirty = true
	if e := m.save(); e == nil || m.Overlay != "save-error" {
		t.Fatalf("oversize save did not open recovery overlay: %v %q", e, m.Overlay)
	}
	press(m, 'q', "q", 0)
	press(m, 'x', "x", 0)
	if m.ExitMessage != "" {
		t.Fatal("ordinary typing triggered recovery exit")
	}
	press(m, 'x', "", tea.ModCtrl)
	if m.ExitMessage == "" {
		t.Fatal("recovery exit did not report its draft")
	}
	files, e := filepath.Glob(filepath.Join(m.Store.RecoveryDirectory(), "draft-*", "*.md"))
	if e != nil || len(files) != 1 {
		t.Fatalf("recovery files: %q, %v", files, e)
	}
	b, e := os.ReadFile(files[0])
	if e != nil || len(b) != maxEditable+1 {
		t.Fatalf("recovery content: %d, %v", len(b), e)
	}
}
func TestSaveFailureClassificationAndRecoveryWriteFailure(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(*Model) error
		wantOverlay string
	}{
		{
			name: "stale revision",
			setup: func(m *Model) error {
				return os.WriteFile(m.Active.Path, []byte("# external\n"), 0600)
			},
			wantOverlay: "conflict",
		},
		{
			name: "deleted note",
			setup: func(m *Model) error {
				return os.Remove(m.Active.Path)
			},
			wantOverlay: "save-error",
		},
		{
			name: "nonregular note",
			setup: func(m *Model) error {
				if err := os.Remove(m.Active.Path); err != nil {
					return err
				}
				return os.Mkdir(m.Active.Path, 0700)
			},
			wantOverlay: "save-error",
		},
		{
			name: "oversize buffer",
			setup: func(m *Model) error {
				m.Editor.Text = make([]rune, maxEditable+1)
				return nil
			},
			wantOverlay: "save-error",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if e := m.open("question.md"); e != nil {
				t.Fatal(e)
			}
			m.Editor.insert("local ")
			m.Dirty = true
			if e := tc.setup(m); e != nil {
				t.Fatal(e)
			}
			if e := m.save(); e == nil || m.Overlay != tc.wantOverlay || !m.Dirty {
				t.Fatalf("save failure = %v overlay=%q dirty=%t, want %q and dirty", e, m.Overlay, m.Dirty, tc.wantOverlay)
			}
			if tc.name == "oversize buffer" {
				before := len(m.OverlayStack)
				m.maybeAutosave(time.Now().Add(time.Hour))
				if len(m.OverlayStack) != before {
					t.Fatalf("autosave reopened save-error overlay: %d -> %d", before, len(m.OverlayStack))
				}
			}
		})
	}

	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.Editor.insert("local ")
	m.Dirty = true
	if e := os.WriteFile(m.Active.Path, []byte("# external\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.save(); e == nil || m.Overlay != "conflict" {
		t.Fatalf("missing conflict overlay: %v %q", e, m.Overlay)
	}
	stateFile := filepath.Join(t.TempDir(), "state")
	if e := os.WriteFile(stateFile, []byte("state"), 0600); e != nil {
		t.Fatal(e)
	}
	m.Store.StateDir = stateFile
	press(m, 'c', "c", 0)
	if m.Overlay != "save-error" || !m.Dirty || !strings.Contains(m.Message, "recovery") {
		t.Fatalf("recovery failure lost buffer: overlay=%q dirty=%t message=%q", m.Overlay, m.Dirty, m.Message)
	}

	oversize := modelFixture(t, "vim")
	if e := oversize.open("question.md"); e != nil {
		t.Fatal(e)
	}
	oversize.Editor.Text = make([]rune, maxEditable+1)
	oversize.Dirty = true
	if cmd := oversize.startSync(true); cmd != nil || oversize.SyncRunning || oversize.Overlay != "save-error" {
		t.Fatalf("oversize sync bypassed save guard: command=%v running=%t overlay=%q", cmd, oversize.SyncRunning, oversize.Overlay)
	}
}
func TestRecoveryOverlayShowsExitHotkeyAtMinimumSize(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Width, m.Height = 80, 16
	m.saveFailure(errors.New("note or its directory is missing"))
	content := m.View().Content
	if !strings.Contains(content, "Ctrl+X save recovery draft") || !strings.Contains(content, "Esc keep editi") {
		t.Fatalf("recovery controls clipped at minimum size: %q", content)
	}
}
func TestQuotedLeadingMarkerStaysLiteralInPicker(t *testing.T) {
	m := modelFixture(t, "vim")
	m.openNotebookPicker(allGroupKey)
	for _, r := range `"#work` {
		press(m, r, string(r), 0)
	}
	if m.picker.mode != 0 || m.picker.query != `"#work` {
		t.Fatalf("quoted marker switched mode: mode=%q query=%q", m.picker.mode, m.picker.query)
	}
	if m.picker.scope != allGroupKey {
		t.Fatalf("quoted marker changed scope: %q", m.picker.scope)
	}
	m.CommandPrompt.SetValue("")
	m.CommandPrompt.CursorEnd()
	m.pickerPromptChanged(true)
	for _, r := range "#work" {
		press(m, r, string(r), 0)
	}
	if m.picker.mode != '#' {
		t.Fatalf("unquoted marker did not open tag mode: %q", m.picker.mode)
	}
}
func TestCurrentNoteSearchCancelKeepsEditorState(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	m.Editor.Pos = 3
	m.Editor.render()
	selected, tag := m.Selected, m.SelectedTag
	press(m, '/', "/", 0)
	if m.Overlay != "find" {
		t.Fatalf("slash did not open current-note search: %q", m.Overlay)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "editor" || m.Editor.Pos != 3 || m.Selected != selected || m.SelectedTag != tag {
		t.Fatalf("cancel lost editor state: overlay=%q focus=%q pos=%d selected=%d tag=%q", m.Overlay, m.Focus, m.Editor.Pos, m.Selected, m.SelectedTag)
	}
}
func TestPasteAndUnfocusedVisualSelection(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color, m.Config.Theme = "always", "terminal-native"
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	press(m, 'i', "i", 0)
	pasted := "? /: カフェ\n\t#tag"
	m.Update(tea.PasteMsg{Content: pasted})
	if m.Overlay != "" || !strings.HasPrefix(m.Editor.Value(), pasted) {
		t.Fatalf("paste was interpreted as shortcuts: overlay=%q text=%q", m.Overlay, m.Editor.Value())
	}
	press(m, tea.KeyEsc, "", 0)
	m.Editor.Pos = 0
	m.Editor.handleNormal("v")
	m.Editor.handleNormal("l")
	m.focus("tree")
	if got := m.View().Content; !strings.Contains(got, "\x1b[7m?") || !strings.Contains(got, " TREE ") {
		t.Fatalf("unfocused selection or focus missing: %q", got)
	}
	if e := m.save(); e != nil {
		t.Fatal(e)
	}
	n, e := m.Store.Read(context.Background(), "question.md")
	if e != nil || !strings.HasPrefix(string(n.Content), pasted) {
		t.Fatalf("pasted bytes changed on save: %q, %v", n.Content, e)
	}
}
func TestPastedPickerQueryInsertsAtCursorWithoutShortcuts(t *testing.T) {
	m := modelFixture(t, "vim")
	m.openNotebookPicker(allGroupKey)
	m.CommandPrompt.SetValue("ac")
	m.CommandPrompt.SetCursor(1)
	m.Update(tea.PasteMsg{Content: "b?/"})
	if m.CommandPrompt.Value() != "ab?/c" || m.Overlay != "command" || m.picker.mode != 0 || m.Focus != "tree" {
		t.Fatalf("picker paste lost position or triggered shortcut: %q, overlay=%q mode=%q focus=%q", m.CommandPrompt.Value(), m.Overlay, m.picker.mode, m.Focus)
	}
}
func TestSyncKeepsEditorResponsive(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	press(m, 'i', "i", 0)
	before := m.Editor.Value()
	m.SyncRunning = true
	view := m.View().Content
	if !strings.Contains(view, "SYNCING") || !strings.Contains(view, "local edits enabled") || strings.Contains(view, "READ-ONLY") {
		t.Fatalf("sync status did not describe responsive editing: %q", view)
	}
	press(m, tea.KeyTab, "", 0)
	press(m, 'x', "x", 0)
	m.Update(tea.PasteMsg{Content: "pasted"})
	if m.Editor.Value() == before {
		t.Fatalf("editor did not remain responsive during sync: %q", m.Editor.Value())
	}
	press(m, 'g', "", tea.ModCtrl)
	press(m, 'h', "h", 0)
	if m.Overlay != "help" {
		t.Fatal("help unavailable during read-only sync")
	}
}
func TestQuitCancelsBackgroundSyncAndWaitsForItsLock(t *testing.T) {
	for _, action := range []string{"quit", "save-quit"} {
		t.Run(action, func(t *testing.T) {
			m := dirtySaveModel(t, "local while sync is running")
			unlock := holdNotebookLock(t, m)
			m.SyncRunning = true
			canceled := false
			m.SyncCancel = func() { canceled = true }
			if cmd := m.action(action); cmd != nil || !canceled || m.notebookWrite == nil {
				t.Fatalf("quit did not wait for canceled sync: command=%v canceled=%t", cmd, canceled)
			}
			m.Editor.Mode = "INSERT"
			press(m, '!', "!", 0)
			unlock()
			_, cmd := m.update(syncMsg{err: context.Canceled})
			assertQuitCommand(t, finishNoteWrites(m, cmd))
			assertNoteBytes(t, m, "question.md", "local while sync is running!")
			if m.Dirty || m.WriteGeneration != 1 {
				t.Fatalf("final write: dirty=%t writes=%d", m.Dirty, m.WriteGeneration)
			}
		})
	}
}
func TestIgnoredSavedNoteWarnsInTUI(t *testing.T) {
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	m := modelFixture(t, "vim")
	if out, e := exec.Command("git", "init", "-b", "main", m.Store.Repo).CombinedOutput(); e != nil {
		t.Fatalf("init: %v: %s", e, out)
	}
	if e := os.WriteFile(filepath.Join(m.Store.Repo, ".gitignore"), []byte("question.md\n"), 0600); e != nil {
		t.Fatal(e)
	}
	m.Config.Git.AutoSync = true
	m.markChanged("question.md")
	if !m.SyncPending {
		t.Fatal("saved note should be pending until Git checks the path")
	}
	m.Update(m.checkIgnored(ignoredCheck{ID: "question.md", Generation: m.WriteGeneration})())
	if !strings.Contains(m.Message, "ignored by Git") || m.SyncPending {
		t.Fatalf("ignored note warning or pending state wrong: %q, pending=%t", m.Message, m.SyncPending)
	}
}
func TestIgnoredResultDoesNotClearAnotherPendingWrite(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Git.AutoSync = true
	m.markChanged("syncable.md")
	m.markChanged("ignored.md")
	m.Update(ignoredMsg{ID: "ignored.md", Generation: 2, Ignored: true})
	if !m.SyncPending {
		t.Fatal("ignored result cleared the other pending write")
	}
	m.Update(ignoredMsg{ID: "syncable.md", Generation: 1, Ignored: true})
	if m.SyncPending {
		t.Fatal("all ignored writes remained pending")
	}
	m.markChanged("ignored.md")
	m.markChanged("ignored.md")
	m.Update(ignoredMsg{ID: "ignored.md", Generation: 3, Ignored: true})
	if !m.SyncPending || len(m.IgnoredChecks) != 2 {
		t.Fatalf("stale result or duplicate checks after repeated saves: pending=%t, checks=%+v", m.SyncPending, m.IgnoredChecks)
	}
	m.Update(ignoredMsg{ID: "ignored.md", Generation: 4, Ignored: true})
	if m.SyncPending {
		t.Fatal("matching ignore check left the note pending")
	}
}
func TestShiftedPrintableTerminalKeys(t *testing.T) {
	m := modelFixture(t, "vim")
	press(m, '/', "?", tea.ModShift)
	if m.Overlay != "help" {
		t.Fatalf("shifted question mark did not open help: %q", m.Overlay)
	}
	press(m, tea.KeyEsc, "", 0)
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	press(m, 'a', "A", tea.ModShift)
	if m.Editor.Mode != "INSERT" || m.Editor.Pos != len([]rune("# Question?")) {
		t.Fatalf("shifted A did not enter insert at line end: %s %d", m.Editor.Mode, m.Editor.Pos)
	}
	press(m, tea.KeyEsc, "", 0)
	press(m, '/', "/", 0)
	if m.Overlay != "find" {
		t.Fatalf("/ in Vim Normal did not open in-note search: %q", m.Overlay)
	}
}
func TestCurrentNoteSearchWrapsBothWays(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.Editor.replaceText("alpha beta alpha", 0)
	m.NoteSearch = "alpha"
	m.match(searchBackward)
	if m.Editor.Pos != len([]rune("alpha beta ")) {
		t.Fatalf("backward wrap: %d", m.Editor.Pos)
	}
	m.match(searchForward)
	if m.Editor.Pos != 0 {
		t.Fatalf("forward wrap: %d", m.Editor.Pos)
	}
}
func TestAutosaveKeepsEditorUndo(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	before := m.Editor.Value()
	press(m, 'i', "i", 0)
	press(m, 'X', "X", 0)
	finishNoteWrites(m, m.maybeAutosave(m.LastEdit.Add(5*time.Second-time.Millisecond)))
	if !m.Dirty {
		t.Fatal("autosaved before five seconds of inactivity")
	}
	finishNoteWrites(m, m.maybeAutosave(m.LastEdit.Add(5*time.Second)))
	if m.Dirty {
		t.Fatal("autosave did not clear dirty state")
	}
	press(m, tea.KeyEsc, "", 0)
	m.Editor.UndoEdit()
	if m.Editor.Value() != before {
		t.Fatalf("undo lost after autosave: %q", m.Editor.Value())
	}
}
func TestTagRemovalPreviewsAffectedLines(t *testing.T) {
	m := modelFixture(t, "vim")
	path := filepath.Join(m.Store.Repo, "question.md")
	content := "# Question?\n\nTags: #work\n\nBody #idea\n"
	if e := os.WriteFile(path, []byte(content), 0600); e != nil {
		t.Fatal(e)
	}
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.action("tags")
	m.Prompt.SetValue("")
	press(m, tea.KeyEnter, "", 0)
	view := m.View().Content
	if m.Overlay != "confirm-tags" || !strings.Contains(view, "line 3 (managed") || !strings.Contains(view, "line 5 (prose") || !strings.Contains(view, "Enter applies") {
		t.Fatalf("missing removal preview: %q %q", m.Overlay, view)
	}
	press(m, tea.KeyEsc, "", 0)
	b, e := os.ReadFile(path)
	if e != nil || string(b) != content {
		t.Fatalf("cancel changed the note: %q %v", b, e)
	}
}
func TestTagTreeExpansionAndParentFilter(t *testing.T) {
	m := modelFixture(t, "vim")
	if _, e := m.Store.Create(context.Background(), notebook.NewOptions{Title: "Alpha", Path: "alpha.md", Tags: []string{"work/project"}}); e != nil {
		t.Fatal(e)
	}
	if e := m.refresh(); e != nil {
		t.Fatal(e)
	}
	m.focus("tree")
	for i, row := range m.Rows {
		if row.Root && row.Tag == "work" {
			m.Selected = i
			break
		}
	}
	m.toggleTreeGroupRow(m.Rows[m.Selected])
	if !m.Expanded["work"] || m.SelectedTag != "work" {
		t.Fatalf("parent tag did not expand: %v %q", m.Expanded, m.SelectedTag)
	}
	for i, row := range m.Rows {
		if row.Root && row.Tag == "work/project" {
			m.Selected = i
			break
		}
	}
	m.toggleTreeGroupRow(m.Rows[m.Selected])
	wantChildren := map[string][]string{
		allGroupKey:      {"alpha.md", "question.md"},
		untaggedGroupKey: {},
		"work":           {"alpha.md"},
		"work/project":   {"alpha.md"},
	}
	assertTreeChildren(t, m.Rows, wantChildren)
	assertExpandedSectionCounts(t, m.Rows)
	press(m, tea.KeyEsc, "", 0)
	if m.SelectedTag != "all" {
		t.Fatalf("clear tag selection failed: %q", m.SelectedTag)
	}
	assertTreeChildren(t, m.Rows, wantChildren)
}

func TestNotebookSearchTermsRankTitlesAndShowExcerpts(t *testing.T) {
	notes := []notebook.Note{
		{ID: "body.md", Title: "A note", Content: []byte("pick a trail for lunch")},
		{ID: "title.md", Title: "Lunch plans", Content: []byte("pick a trail")},
		{ID: "phrase.md", Title: "Other", Content: []byte("pick a trail")},
	}
	matches, total, err := matchNotebook(context.Background(), notes, allGroupKey, "lunch", notebookOrderBest)
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(matches) != 2 {
		t.Fatalf("search results = %#v total=%d, want two independent matches out of three", matches, total)
	}
	if matches[0].Note.ID != "title.md" || matches[1].Note.ID != "body.md" {
		t.Fatalf("result order = %q, %q; want metadata match first", matches[0].Note.ID, matches[1].Note.ID)
	}
	if matches[0].Snippet != "title.md" {
		t.Fatalf("metadata-only hit excerpt = %q, want relative path", matches[0].Snippet)
	}
	if !strings.Contains(strings.ToLower(matches[1].Snippet), "lunch") {
		t.Fatalf("body hit has no explanatory excerpt: %q", matches[1].Snippet)
	}
	phrase, _, err := matchNotebook(context.Background(), notes, allGroupKey, `lunch "pick a trail"`, notebookOrderBest)
	if err != nil || len(phrase) != 2 || phrase[0].Note.ID != "body.md" || phrase[1].Note.ID != "title.md" {
		t.Fatalf("quoted phrase matches = %#v err=%v; both body matches stay ordered by title", phrase, err)
	}
}

func TestSidebarNestedDepthAndFullCountsWithoutQueryFiltering(t *testing.T) {
	notes := []notebook.Note{
		{ID: "one.md", Title: "One", Tags: []string{"work/project/deep"}, Content: []byte("needle")},
		{ID: "two.md", Title: "Two", Tags: []string{"work/project"}, Content: []byte("other")},
		{ID: "three.md", Title: "Three", Tags: []string{"work"}, Content: []byte("other")},
		{ID: "four.md", Title: "Four", Content: []byte("other")},
	}
	rows := buildSortedTreeRows(notes, map[string]bool{allGroupKey: true}, treeSortTitle)
	var labels = make(map[string]string)
	for _, row := range rows {
		if row.Root {
			labels[row.Tag] = row.Label
		}
	}
	if !strings.Contains(labels["all"], "(4)") || !strings.Contains(labels["work"], "(3)") {
		t.Fatalf("full sidebar counts = %#v", labels)
	}
	var project, deep string
	for _, row := range rows {
		switch row.Tag {
		case "work/project":
			project = row.Label
		case "work/project/deep":
			deep = row.Label
		}
	}
	project = strings.TrimPrefix(project, "▸ ")
	deep = strings.TrimPrefix(deep, "▸ ")
	if lipgloss.Width(project)-lipgloss.Width(strings.TrimLeft(project, " ")) != 4 || lipgloss.Width(deep)-lipgloss.Width(strings.TrimLeft(deep, " ")) != 6 {
		t.Fatalf("nested tag indentation project=%q deep=%q", project, deep)
	}
}

func TestFooterStatusShowsTreeSortOrder(t *testing.T) {
	m := modelFixture(t, "vim")
	m.focus("tree")
	if got := m.footerStatus(); !strings.Contains(got, "sort: Title A–Z") {
		t.Fatalf("footer omitted title sort order: %q", got)
	}
	m.Config.TUI.TreeSort = "modified"
	if got := m.footerStatus(); !strings.Contains(got, "sort: Newest") {
		t.Fatalf("footer omitted modified sort order: %q", got)
	}
}

func TestSearchSnippetKeepsMatchNearEndOfLongUnicodeLine(t *testing.T) {
	note := notebook.Note{ID: "long.md", Content: []byte("Title\n" + strings.Repeat("Ⱥ", 500) + " Pack lunch\nTail")}
	matches, _, err := matchNotebook(context.Background(), []notebook.Note{note}, allGroupKey, "lunch", notebookOrderBest)
	if err != nil || len(matches) != 1 {
		t.Fatalf("matches=%d err=%v", len(matches), err)
	}
	if snippet := matches[0].Snippet; !strings.Contains(snippet, "Pack lunch") || !strings.HasPrefix(snippet, "…") {
		t.Fatalf("long Unicode line yielded snippet %q", snippet)
	}
}

func TestCompactSidebarKeepsTagCountsVisible(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "never"
	m.Rows = []treeRow{{Root: true, Label: "▸ #a-very-long-tag-name (12)"}}
	m.Selected = 0
	line := m.treeView(1, compactSidebarWidth, 0.5)
	if !strings.Contains(line, "(12)") {
		t.Fatalf("compact sidebar clipped tag count: %q", line)
	}
	if got := lipgloss.Width(line); got > compactSidebarWidth {
		t.Fatalf("compact sidebar row width = %d, want <= %d", got, compactSidebarWidth)
	}
	if !strings.HasSuffix(strings.TrimRight(line, " "), "(12)") {
		t.Fatalf("tag count is not right aligned: %q", line)
	}
}

func TestPickerGenerationDropsStaleResults(t *testing.T) {
	m := modelFixture(t, "vim")
	m.openNotebookPicker(allGroupKey)
	m.CommandPrompt.SetValue("question")
	m.CommandPrompt.CursorEnd()
	m.pickerPromptChanged(true)
	staleWorker := m.pickerDue(pickerDueMsg{Instance: m.picker.instance, Generation: m.picker.generation})
	if staleWorker == nil {
		t.Fatal("typed query did not schedule background work")
	}
	m.CommandPrompt.SetValue("not present")
	m.CommandPrompt.CursorEnd()
	m.pickerPromptChanged(true)
	m.Update(staleWorker())
	if !m.picker.pending {
		t.Fatal("stale result was accepted for a newer query")
	}
	settlePicker(t, m)
	if m.picker.pending || len(m.picker.matches) != 0 {
		t.Fatalf("latest query was not applied: pending=%t matches=%d", m.picker.pending, len(m.picker.matches))
	}
	if m.Overlay != "command" || !strings.Contains(ansi.Strip(m.View().Content), "No matching notes") {
		t.Fatal("zero-result query did not display No matching notes")
	}
}

func TestDialogFeedbackStaysInsideActiveDialog(t *testing.T) {
	m := modelFixture(t, "vim")
	m.openNew()
	m.Fields[0].SetValue("")
	m.Fields[1].SetValue("work")
	m.Field = 2
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "new" || !strings.Contains(m.DialogMessage, "title") || !strings.Contains(m.View().Content, "title") {
		t.Fatalf("new-note error was not inline: overlay=%q message=%q", m.Overlay, m.DialogMessage)
	}
	m.closeOverlay()

	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.action("tags")
	m.Prompt.SetValue("!")
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "tags" || !strings.Contains(m.View().Content, "invalid tag") {
		t.Fatalf("tag error was not inline: overlay=%q view=%q", m.Overlay, m.View().Content)
	}

	m.closeOverlay()
	m.action("command")
	m.CommandPrompt.SetValue("does-not-exist")
	press(m, tea.KeyEnter, "", 0)
	if m.Overlay != "command" || !strings.Contains(m.View().Content, "Not an editor command") {
		t.Fatalf("command error closed or hid dialog: overlay=%q view=%q", m.Overlay, m.View().Content)
	}
}

func TestReloadReconcilesActiveNoteAndPreservesUnavailableState(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	width, height := m.layout().editorSize()
	external := []byte("# External\n\nchanged\n")
	if err := os.WriteFile(m.Active.Path, external, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	if m.Editor.Value() != string(external) || m.Dirty || m.Focus != "editor" || m.Editor.Area.Width() != width || m.Editor.Area.Height() != height {
		t.Fatalf("manual reload lost state: value=%q dirty=%t focus=%q size=%dx%d", m.Editor.Value(), m.Dirty, m.Focus, m.Editor.Area.Width(), m.Editor.Area.Height())
	}

	if err := os.Remove(m.Active.Path); err != nil {
		t.Fatal(err)
	}
	m.Update(tickMsg(time.Now()))
	if m.Dirty || m.ActiveReloadError == "" || !strings.Contains(m.Message, "unavailable") {
		t.Fatalf("deleted clean note became a draft or hid its state: dirty=%t reload=%q message=%q", m.Dirty, m.ActiveReloadError, m.Message)
	}
}

func TestSyncRefreshDoesNotClobberTagDialogSnapshot(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.action("tags")
	m.Prompt.SetValue("keep")
	priorEditor, priorContent := m.Editor, m.Active.Content
	if err := os.WriteFile(m.Active.Path, []byte("# Remote\n\nremote change\n"), 0600); err != nil {
		t.Fatal(err)
	}
	m.SyncRunning = true
	m.SyncGeneration = m.WriteGeneration
	m.Update(syncMsg{})
	if m.Overlay != "tags" || m.Editor != priorEditor || string(m.Active.Content) != string(priorContent) || m.Prompt.Value() != "keep" {
		t.Fatalf("sync clobbered tag dialog: overlay=%q editorChanged=%t active=%q prompt=%q", m.Overlay, m.Editor != priorEditor, m.Active.Content, m.Prompt.Value())
	}
}

func TestAutosyncProtectsConcurrentExitEdit(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Git.AutoSync = true
	m.Config.Git.MaxInterval = "5m"
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.SyncRunning = true
	m.ExitAfterSync = true
	m.SyncGeneration = m.WriteGeneration
	m.Editor.insert("late edit")
	m.Dirty = true
	_, cmd := m.Update(syncMsg{})
	if cmd != nil || m.ExitAfterSync || m.SyncRunning || m.SyncCancel != nil || !m.Dirty || !strings.Contains(m.Message, "Exit canceled") {
		t.Fatalf("exit discarded concurrent edit: cmd=%v exit=%t running=%t cancel=%v dirty=%t message=%q", cmd, m.ExitAfterSync, m.SyncRunning, m.SyncCancel, m.Dirty, m.Message)
	}
}

func TestAutosyncExitWaitsForSavedEdit(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.Sync.EnsureRepo(context.Background()); err != nil {
		t.Fatal(err)
	}
	configureTestGitIdentity(t, m.Store.Repo)
	m.Config.Git.AutoSync = true
	m.Config.Git.MaxInterval = "5m"
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.Editor.insert("saved before exit")
	m.Dirty = true
	cmd := finishNoteWrites(m, m.action("quit"))
	if cmd == nil || !m.SyncRunning || !m.ExitAfterSync || m.Dirty {
		t.Fatalf("quit did not schedule a background sync: cmd=%v running=%t exit=%t dirty=%t", cmd, m.SyncRunning, m.ExitAfterSync, m.Dirty)
	}
	msg := cmd()
	_, quit := m.Update(msg)
	if quit == nil || m.SyncRunning || m.ExitMessage == "" || !strings.Contains(m.ExitMessage, "no Git origin") {
		t.Fatalf("exit did not finish with an explicit local-only policy: quit=%v running=%t message=%q", quit, m.SyncRunning, m.ExitMessage)
	}
}

func TestAutosyncNoOriginProbeIsQuietAndRetainsPendingWrite(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.Sync.EnsureRepo(context.Background()); err != nil {
		t.Fatal(err)
	}
	configureTestGitIdentity(t, m.Store.Repo)
	m.Config.Git.AutoSync = true
	m.Config.Git.MaxInterval = "1m"
	m.markChanged("question.md")
	m.Message = "keep this status"
	m.NextDue = time.Time{}
	cmd := m.startSync(false)
	if cmd == nil {
		t.Fatal("missing local-only probe")
	}
	_, _ = m.Update(cmd())
	if m.Message != "keep this status" || len(m.PendingWrites) != 0 || m.SyncPending {
		t.Fatalf("automatic no-origin sync changed status or left local write pending: message=%q pending=%v syncPending=%t", m.Message, m.PendingWrites, m.SyncPending)
	}
	if _, err := exec.Command("git", "-C", m.Store.Repo, "rev-parse", "--verify", "HEAD").Output(); err != nil {
		t.Fatalf("automatic no-origin sync did not create local history: %v", err)
	}
	// A later probe remains quiet while still allowing origin discovery.
	m.NextDue = time.Time{}
	m.LastSyncAttempt = time.Time{}
	cmd = m.startSync(false)
	if cmd == nil {
		t.Fatal("missing repeated local-only probe")
	}
	_, _ = m.Update(cmd())
	if m.Message != "keep this status" || len(m.PendingWrites) != 0 || m.SyncPending {
		t.Fatalf("repeated no-origin probe changed state: message=%q pending=%v syncPending=%t", m.Message, m.PendingWrites, m.SyncPending)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	remote := filepath.Join(t.TempDir(), "origin.git")
	for _, args := range [][]string{
		{"init", "--bare", remote},
		{"-C", m.Store.Repo, "config", "user.name", "Fixture"},
		{"-C", m.Store.Repo, "config", "user.email", "fixture@example.invalid"},
		{"-C", m.Store.Repo, "remote", "add", "origin", remote},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	_, _ = m.Update(m.startSync(false)())
	if m.SyncFailed || m.SyncPending || len(m.PendingWrites) != 0 {
		t.Fatalf("newly available origin did not absorb pending writes: %s", m.Message)
	}
	if out, err := exec.Command("git", "--git-dir", remote, "rev-list", "--all", "--count").Output(); err != nil || strings.TrimSpace(string(out)) != "1" {
		t.Fatalf("origin did not receive the pending commit: %q, %v", out, err)
	}
}

func TestOpeningPickerKeepsDirtyDraftMountedWithoutSaving(t *testing.T) {
	m := modelFixture(t, "vim")
	if e := m.open("question.md"); e != nil {
		t.Fatal(e)
	}
	m.focus("editor")
	m.Editor.insert("freshword ")
	m.Dirty = true
	press(m, 'w', "", tea.ModCtrl)
	press(m, 'w', "w", 0)
	if m.Focus != "tree" || !m.Dirty {
		t.Fatalf("dirty editor cycle: focus=%q dirty=%t", m.Focus, m.Dirty)
	}
	press(m, 'w', "", tea.ModCtrl)
	press(m, 'k', "", tea.ModCtrl)
	if m.Overlay != "command" || m.picker.kind != pickerNotebook || !m.Dirty || !strings.HasPrefix(m.Editor.Value(), "freshword ") {
		t.Fatalf("picker did not keep draft mounted: overlay=%q kind=%v dirty=%t value=%q", m.Overlay, m.picker.kind, m.Dirty, m.Editor.Value())
	}
	if b, e := os.ReadFile(m.Active.Path); e != nil || strings.Contains(string(b), "freshword") {
		t.Fatalf("opening picker forced a save: %q %v", b, e)
	}
	press(m, tea.KeyEsc, "", 0)
	if m.Overlay != "" || m.Focus != "tree" || !m.Dirty || !strings.HasPrefix(m.Editor.Value(), "freshword ") {
		t.Fatalf("Esc lost draft or origin: overlay=%q focus=%q dirty=%t", m.Overlay, m.Focus, m.Dirty)
	}
	if e := m.save(); e != nil {
		t.Fatal(e)
	}
	if m.Rows[m.Selected].ID != "question.md" && m.Rows[m.Selected].Key != allGroupKey {
		t.Fatalf("saved note absent from tree selection: %+v", m.Rows[m.Selected])
	}
}

func benchmarkLargeTUISnapshot() ([]notebook.Note, map[string]bool) {
	notes := make([]notebook.Note, 4000)
	for i := range notes {
		notes[i] = notebook.Note{
			ID:      fmt.Sprintf("work/note-%04d.md", i),
			Title:   fmt.Sprintf("Release note %04d", i),
			Tags:    []string{"work", "release"},
			Content: []byte("# Release note\n\nA representative search body.\n"),
		}
	}
	return notes, map[string]bool{allGroupKey: true}
}

func BenchmarkSortedTreeRowsLargeNotebook(b *testing.B) {
	notes, expanded := benchmarkLargeTUISnapshot()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		_ = buildSortedTreeRows(notes, expanded, treeSortTitle)
	}
}

func BenchmarkUpsertNoteSnapshotLargeNotebook(b *testing.B) {
	notes, expanded := benchmarkLargeTUISnapshot()
	m := &Model{Notes: notes, Expanded: expanded, SelectedTag: "all", SelectedTagKey: allGroupKey}
	note := notes[len(notes)/2]
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.upsertNoteSnapshot(note)
	}
}

func BenchmarkSaveLargeNotebookSnapshot(b *testing.B) {
	base := b.TempDir()
	s := notebook.New(filepath.Join(base, "repo"), filepath.Join(base, "state"))
	if _, err := s.Create(context.Background(), notebook.NewOptions{Title: "Question?", Path: "question.md"}); err != nil {
		b.Fatal(err)
	}
	c := config.Defaults(filepath.Join(base, "config.toml"))
	c.Repo, c.StateDir, c.Git.AutoSync = s.Repo, s.StateDir, false
	m, err := NewModel(context.Background(), c, s, "question.md")
	if err != nil {
		b.Fatal(err)
	}
	notes, expanded := benchmarkLargeTUISnapshot()
	notes[0].ID = "question.md"
	m.Notes, m.Expanded, m.SelectedTag = notes, expanded, "all"
	m.SelectedTagKey = allGroupKey
	m.rebuildRows()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		m.Dirty = true
		if err := m.save(); err != nil {
			b.Fatal(err)
		}
	}
}

func TestConflictStopsAutomaticRetry(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Git.AutoSync = true
	m.Update(syncMsg{err: fmt.Errorf("%w: shared.md", syncgit.ErrConflict)})
	if !m.SyncBlocked {
		t.Fatal("conflict did not block retry")
	}
	m.Update(tickMsg(time.Now()))
	if m.SyncRunning {
		t.Fatal("automatic retry started while conflict unresolved")
	}
}
func TestTUICRLFEditPasteUndoAndSave(t *testing.T) {
	m := modelFixture(t, "vim")
	orig := "# CRLF Title\r\n\r\nBody line\r\n"
	path := filepath.Join(m.Store.Repo, "crlf.md")
	if err := os.WriteFile(path, []byte(orig), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.open("crlf.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	// Reproduces the exact P0 scenario: open CRLF note, type A!, save.
	press(m, 'a', "A", tea.ModShift)
	press(m, '!', "!", 0)
	press(m, tea.KeyEsc, "", 0)
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# CRLF Title!\r\n\r\nBody line\r\n"; string(got) != want {
		t.Fatalf("saved CRLF after A! = %q, want %q", got, want)
	}
	// Navigate to line 3, delete last rune with $ x, then paste multi-line text.
	press(m, 'j', "j", 0)
	press(m, 'j', "j", 0)
	press(m, '$', "$", 0)
	press(m, 'x', "x", 0)
	press(m, 'a', "A", tea.ModShift)
	m.Update(tea.PasteMsg{Content: "\nextra\rline"})
	press(m, tea.KeyEsc, "", 0)
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# CRLF Title!\r\n\r\nBody lin\r\nextra\r\nline\r\n"; string(got) != want {
		t.Fatalf("saved CRLF after x and paste = %q, want %q", got, want)
	}
	// Undo all three edits and save back to the exact original bytes.
	press(m, 'u', "u", 0)
	press(m, 'u', "u", 0)
	press(m, 'u', "u", 0)
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != orig {
		t.Fatalf("saved CRLF after undo = %q, want %q", got, orig)
	}
	// In-note search positions the cursor on the matching CRLF display row.
	m.NoteSearch = "Body"
	m.match(searchForward)
	if m.Editor.Area.Line() != 2 || m.Editor.Text[m.Editor.Pos] != 'B' {
		t.Fatalf("CRLF in-note search landed on row %d rune %q", m.Editor.Area.Line(), m.Editor.Text[m.Editor.Pos])
	}
}
func TestTUIMixedAndUnterminatedCRLFSave(t *testing.T) {
	m := modelFixture(t, "vim")
	orig := "# Mixed\r\nLF line\nCRLF tail"
	path := filepath.Join(m.Store.Repo, "mixed.md")
	if err := os.WriteFile(path, []byte(orig), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.open("mixed.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	press(m, 'a', "A", tea.ModShift)
	press(m, '!', "!", 0)
	press(m, tea.KeyEsc, "", 0)
	press(m, 'G', "G", 0)
	press(m, 'a', "A", tea.ModShift)
	press(m, '.', ".", 0)
	press(m, tea.KeyEsc, "", 0)
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := "# Mixed!\r\nLF line\nCRLF tail."; string(got) != want {
		t.Fatalf("saved mixed/unterminated note = %q, want %q", got, want)
	}
}
