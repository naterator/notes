//go:build !plan9

package tui

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/syncgit"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

const maxEditable = 2 << 20

type tickMsg time.Time
type ignoredMsg struct {
	ID         string
	Generation uint64
	Ignored    bool
	Err        error
}
type ignoredCheck struct {
	ID         string
	Generation uint64
}
type syncMsg struct {
	err      error
	skipped  bool
	noOrigin bool
	force    bool
	dueAfter time.Duration
}

// SyncExitError lets the CLI preserve its exit-code-3 contract when the TUI
// saved locally but the final autosync failed.
type SyncExitError = syncgit.SavedSyncError

type searchMsg struct {
	Generation uint64
	Rows       []treeRow
}

// searchDueMsg is deliberately smaller than searchMsg.  The debounce timer
// only wakes the model; rows are built for the newest query in Update, so a
// superseded timer never scans the notebook snapshot.
type searchDueMsg struct{ Generation uint64 }
type treeRow struct {
	Label, ID, Tag, Key string
	Root                bool
}
type Binding struct {
	Sequence, Action, Scope, Description string
	Commands                             []string
	Priority                             int
}

var bindings = []Binding{
	{"?", "help", "navigation", "Show all shortcuts", []string{"help"}, 0},
	{"ctrl+g h", "help", "all", "Show all shortcuts", nil, 0},
	{"tab", "next-focus", "navigation", "Search → tree → editor", nil, 1},
	{"shift+tab", "previous-focus", "navigation", "Move focus backward", nil, 1},
	{"ctrl+g c", "settings", "all", "Configure Notes", []string{"settings", "config"}, 3},
	{"markdown", "markdown", "command", "Toggle Markdown formatting", []string{"markdown"}, 3},
	{"themes", "themes", "command", "Choose a theme", []string{"themes"}, 3},
	{"ctrl+g n", "new", "all", "Create a note", []string{"new"}, 3},
	{"ctrl+g j", "journal", "all", "Open today's journal", []string{"journal"}, 3},
	{"ctrl+g t", "tags", "all", "Edit active note tags", []string{"tags"}, 3},
	{"ctrl+g f", "find", "all", "Find within the active note", []string{"find"}, 3},
	{"ctrl+g a", "search", "all", "Focus all-notes search", []string{"search"}, 3},
	{"ctrl+g 1", "search", "all", "Focus all-notes search", nil, 3},
	{"ctrl+g b", "tree", "all", "Focus tag tree", []string{"tree"}, 3},
	{"ctrl+g 2", "tree", "all", "Focus tag tree", nil, 3},
	{"ctrl+g e", "editor", "all", "Focus note editor", []string{"editor"}, 3},
	{"ctrl+g 3", "editor", "all", "Focus note editor", nil, 3},
	{"ctrl+s", "save", "all", "Save note", []string{"w", "write"}, 3},
	{"ctrl+g s", "save", "all", "Save note", nil, 3},
	{"ctrl+g y", "sync", "all", "Save and sync", []string{"sync"}, 3},
	{"ctrl+g r", "refresh", "all", "Refresh notes", []string{"refresh"}, 3},
	{"ctrl+g w", "warnings", "all", "Show scan warnings", []string{"warnings"}, 3},
	{"ctrl+q", "quit", "all", "Quit safely", []string{"q", "quit"}, 3},
	{"ctrl+g q", "quit", "all", "Quit safely", nil, 3},
	{"/", "find", "search/command", "Find in current note", nil, 3},
	{"ctrl+p", "command", "all", "Open the command palette", nil, 3},
	{"ctrl+g p", "command", "all", "Open the command palette in any dialog", nil, 3},
	{":", "command", "navigation", "Open the command palette", nil, 3},
	{"ctrl+o", "save", "traditional entry", "Save note", nil, 4},
	{"wq", "save-quit", "command", "Save and quit", []string{"wq"}, 3},
}

func actionForSequence(sequence string) string {
	for _, b := range bindings {
		if b.Sequence == sequence {
			return b.Action
		}
	}
	return ""
}
func leaderHints(width int) (string, string) {
	order := []string{}
	sequences := map[string][]string{}
	for _, b := range bindings {
		if strings.HasPrefix(b.Sequence, "ctrl+g ") && b.Action != "command" {
			if _, seen := sequences[b.Action]; !seen {
				order = append(order, b.Action)
			}
			sequences[b.Action] = append(sequences[b.Action], strings.TrimPrefix(b.Sequence, "ctrl+g "))
		}
	}
	first, second := "Ctrl+G: ", ""
	for _, action := range order {
		part := strings.Join(sequences[action], "/") + " " + action
		if first != "Ctrl+G: " && len([]rune(first))+len([]rune(part))+3 > width {
			if second != "" {
				second += " · "
			}
			second += part
		} else {
			if first != "Ctrl+G: " {
				first += " · "
			}
			first += part
		}
	}
	return first, second
}

type Model struct {
	Context                    context.Context
	Config                     config.Config
	Store                      *notebook.Store
	Sync                       syncgit.Client
	Width, Height              int
	Focus, SearchMode, Overlay string
	OverlayStack               []overlayFrame
	Settings                   *settingsState
	Flavor                     string
	invertMarkdownFormatting   bool
	Query, Prompt              textinput.Model
	QueryVim                   *Editor
	Fields                     []textinput.Model
	Field                      int
	Notes                      []notebook.Note
	ScanIssues                 []notebook.ScanIssue
	ScanOffset                 int
	SelectedTagKey             string
	Rows                       []treeRow
	Selected                   int
	SelectedTag                string
	Expanded                   map[string]bool
	SearchGeneration           uint64
	SearchApplied              uint64
	Active                     *notebook.Note
	ActiveReloadError          string
	ActiveReloadStamp          string
	Editor                     *Editor
	Saved                      [32]byte
	Dirty                      bool
	LastEdit                   time.Time
	LastSyncAttempt            time.Time
	SyncRunning                bool
	SyncCancel                 context.CancelFunc
	SyncFailed                 bool
	SyncBlocked                bool
	SyncPending                bool
	searchHeight               int
	animatePanes               bool
	paneTransition             paneTransition
	cellPixels, logoPixels     [2]int // terminal cell size, and the size the logo was drawn for
	logoCols                   int
	logoPhase                  logoPhase
	WriteGeneration            uint64
	SyncGeneration             uint64
	IgnoredChecks              []ignoredCheck
	PendingWrites              map[string]uint64
	NextDue                    time.Time
	ExitAfterSync              bool
	Leader, Quoted             bool
	NavPrefix                  string
	NavCount                   int
	Message                    string
	DialogMessage              string
	ExitMessage                string
	ExitFailure                error
	NoteSearch                 string
	NoteSearchWord             bool // set by * and #: match whole words only
	MatchAt                    int
	TagPreview                 string
	HelpOffset                 int
	CommandPrompt              textinput.Model
	CommandSelection           int
}

// singleLineSearch keeps the global query compatible with the one-line
// textinput widget.  The query editor still supplies motions and undo, but a
// search command must never smuggle a line break into its backing Editor.
func singleLineSearch(s string) string {
	return strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(s)
}

func (m *Model) ensureQueryEditor() *Editor {
	if m.QueryVim == nil {
		e := NewEditor(m.Flavor, singleLineSearch(m.Query.Value()))
		e.SingleLine = true
		m.QueryVim = ptrEditor(e)
	} else if m.QueryVim.Flavor != m.Flavor {
		m.QueryVim.SetFlavor(m.Flavor)
		// Search does not need Traditional's command-mode transition. Keeping
		// it in ENTRY prevents h/l/u/o after Esc from becoming Vim commands.
		if m.Flavor == "traditional" {
			m.QueryVim.Mode = "ENTRY"
		}
	}
	m.QueryVim.SingleLine = true
	return m.QueryVim
}

// syncQueryEditor records direct textinput edits as one undoable search edit.
// Vim/Traditional insert mode is handled by Editor.Escape so it can preserve
// its normal insert transaction and dot-repeat metadata.
func (m *Model) syncQueryEditor() {
	e := m.ensureQueryEditor()
	value := singleLineSearch(m.Query.Value())
	if value != m.Query.Value() {
		pos := min(m.Query.Position(), len([]rune(value)))
		m.Query.SetValue(value)
		m.Query.SetCursor(pos)
	}
	if e.Value() == value {
		e.Pos = e.clampPos(m.Query.Position())
		return
	}
	before := e.snapshot()
	pos := min(m.Query.Position(), len([]rune(value)))
	e.replaceText(value, pos)
	if e.Mode != "INSERT" && e.Mode != "ENTRY" {
		e.pushUndo(before)
	}
}

func (m *Model) normalizeQueryInput() {
	value := singleLineSearch(m.Query.Value())
	if value == m.Query.Value() {
		return
	}
	pos := min(m.Query.Position(), len([]rune(value)))
	m.Query.SetValue(value)
	m.Query.SetCursor(pos)
}

func (m *Model) leaveSearchInput() {
	e := m.ensureQueryEditor()
	m.syncQueryEditor()
	if e.Flavor == "traditional" {
		// Traditional search remains a single-line entry field after Esc;
		// unlike note editing, it has no command-mode Vim escape hatch.
		e.Mode = "ENTRY"
		e.Selecting = false
	} else if e.Mode == "INSERT" || e.Mode == "ENTRY" {
		e.Escape()
	}
	m.SearchMode = "NORMAL"
	e.Pos = e.clampPos(m.Query.Position())
}

func (m *Model) syncQueryInput() {
	e := m.ensureQueryEditor()
	value := singleLineSearch(e.Value())
	pos := min(e.Pos, len([]rune(value)))
	if m.Query.Value() != value {
		m.Query.SetValue(value)
	}
	m.Query.SetCursor(pos)
}

func NewModel(ctx context.Context, c config.Config, s *notebook.Store, start string) (*Model, error) {
	notes, e := s.List(ctx)
	var scanErr *notebook.ScanError
	if e != nil && !errors.As(e, &scanErr) {
		return nil, e
	}
	q := textinput.New()
	q.Placeholder = "Type to search"
	q.SetWidth(60)
	q.Focus()
	p := textinput.New()
	p.SetWidth(60)
	selectedKey := treeStateKey(c.TUI.TreeSelected)
	if selectedKey == "" {
		selectedKey = allGroupKey
	}
	m := &Model{Context: ctx, Config: c, Store: s, Sync: syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}, Width: 100, Height: 30, Focus: "search", SearchMode: "INPUT", Flavor: c.TUI.EditorMode, Query: q, Prompt: p, Notes: notes, SelectedTag: treeStateTag(selectedKey), SelectedTagKey: selectedKey, Expanded: expandedTreeState(c.TUI.TreeExpanded)}
	if c.Git.AutoSync {
		// A clean launch should not turn the first one-second tick into an
		// unconditional fetch.  The first due check happens after the configured
		// interval, while a later local save clears NextDue in markChanged.
		if interval, err := time.ParseDuration(c.Git.MaxInterval); err == nil && interval > 0 {
			m.NextDue = time.Now().Add(interval)
		}
	}
	m.setScanIssues(scanErr)
	if c.TUI.EditorMode == "ask" {
		m.Overlay = "choose"
		m.Flavor = "vim"
	}
	queryEditor := NewEditor(m.Flavor, "")
	queryEditor.SingleLine = true
	m.QueryVim = ptrEditor(queryEditor)
	m.rebuildRows()
	// Keep the historic fresh-launch cursor on the first note under the
	// built-in all-notes state. Explicit nondefault selections are restored as
	// root rows so the tag is visibly highlighted when the tree is opened.
	if m.SelectedTagKey != allGroupKey {
		m.highlightTreeRoot(m.SelectedTagKey)
	}
	if start != "" {
		if e = m.open(start); e != nil {
			return nil, e
		}
		m.focus("editor")
	}
	return m, nil
}
func (m *Model) Init() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}
func noteInTag(n notebook.Note, tag string) bool {
	switch tag {
	case "", "all":
		return true
	case "untagged":
		return len(n.Tags) == 0
	default:
		return n.HasTagPrefix(tag)
	}
}

const (
	allGroupKey      = "group:all"
	untaggedGroupKey = "group:untagged"
)

func actualTagKey(tag string) string {
	if tag == "all" || tag == "untagged" {
		return "tag:" + tag
	}
	return tag
}

// treeStateKey converts the compact config spelling into the internal row key.
// Synthetic groups use an explicit group: prefix so they cannot collide with
// real tags named "all" or "untagged". All other values are tag paths.
func treeStateKey(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if path == allGroupKey || path == untaggedGroupKey {
		return path
	}
	if notebook.ValidateTag(path) != nil {
		return ""
	}
	return actualTagKey(path)
}

func treeStateTag(key string) string {
	switch key {
	case allGroupKey:
		return "all"
	case untaggedGroupKey:
		return "untagged"
	default:
		return strings.TrimPrefix(key, "tag:")
	}
}

func expandedTreeState(value string) map[string]bool {
	expanded := make(map[string]bool)
	for _, path := range strings.Split(value, ",") {
		if key := treeStateKey(path); key != "" {
			expanded[key] = true
		}
	}
	return expanded
}

func (m *Model) highlightTreeRoot(key string) bool {
	for i, row := range m.Rows {
		if row.Root && row.Key == key {
			m.Selected = i
			return true
		}
	}
	return false
}

// treeStateValues serializes the current roots in sidebar order.
func (m *Model) treeStateValues() (expanded, selected string) {
	selected = allGroupKey
	selectedKey := m.selectedTagKey()
	var paths []string
	for _, row := range m.Rows {
		if !row.Root {
			continue
		}
		path := strings.TrimPrefix(row.Key, "tag:")
		if m.Expanded[row.Key] {
			paths = append(paths, path)
		}
		if row.Key == selectedKey {
			selected = path
		}
	}
	return strings.Join(paths, ","), selected
}

func (m *Model) saveTreeState() error {
	if m.Config.Path == "" {
		return nil
	}
	expanded, selected := m.treeStateValues()
	// Bound the wait for the config lock during shutdown.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return config.SaveTreeState(ctx, m.Config.Path, expanded, selected)
}

func noteInTagKey(n notebook.Note, key string) bool {
	switch key {
	case "", allGroupKey:
		return true
	case untaggedGroupKey:
		return len(n.Tags) == 0
	default:
		key = strings.TrimPrefix(key, "tag:")
		return n.HasTagPrefix(key)
	}
}

func buildRowsForSelection(notes []notebook.Note, query, selectedKey string, expanded map[string]bool) []treeRow {
	counts, untagged := notebook.TagTree(notes)
	keys := make([]string, 0, len(counts))
	for tag := range counts {
		keys = append(keys, tag)
	}
	sort.Strings(keys)
	candidates := make([]notebook.Note, 0, len(notes))
	query = strings.ToLower(query)
	for _, n := range notes {
		if !noteInTagKey(n, selectedKey) {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(n.Title+"\n"+string(n.Content)), query) {
			continue
		}
		candidates = append(candidates, n)
	}
	rows := make([]treeRow, 0, len(notes)+len(keys)+2)
	addRoot := func(tag, key, label string) {
		if expanded[key] {
			label = "▾ " + label
		} else {
			label = "▸ " + label
		}
		rows = append(rows, treeRow{Label: label, Tag: tag, Key: key, Root: true})
		if expanded[key] {
			for _, n := range candidates {
				if noteInTagKey(n, key) {
					rows = append(rows, treeRow{Label: "  " + n.Title, ID: n.ID, Tag: tag, Key: key})
				}
			}
		}
	}
	addRoot("all", allGroupKey, fmt.Sprintf("All notes (%d)", len(notes)))
	addRoot("untagged", untaggedGroupKey, fmt.Sprintf("Untagged (%d)", untagged))
	for _, tag := range keys {
		label := fmt.Sprintf("#%s (%d)", tag, counts[tag])
		if strings.Contains(tag, "/") {
			label = "  " + label
		}
		addRoot(tag, actualTagKey(tag), label)
	}
	return rows
}
func (m *Model) applyRows(rows []treeRow) {
	var prior treeRow
	if m.Selected >= 0 && m.Selected < len(m.Rows) {
		prior = m.Rows[m.Selected]
	}
	m.Rows = rows
	if len(rows) == 0 {
		m.Selected = 0
		return
	}
	if m.Focus == "search" && m.Query.Value() != "" && prior.Root {
		for i, row := range rows {
			if !row.Root {
				m.Selected = i
				return
			}
		}
	}
	for i, row := range rows {
		if row.ID == prior.ID && row.Key == prior.Key && row.Root == prior.Root {
			m.Selected = i
			return
		}
	}
	if m.Focus == "search" {
		for i, row := range rows {
			if !row.Root {
				m.Selected = i
				return
			}
		}
	}
	m.Selected = min(m.Selected, len(rows)-1)
}
func (m *Model) rebuildRows() {
	m.SearchGeneration++
	query, selected := m.Query.Value(), m.selectedTagKey()
	rows := buildRowsForSelection(m.Notes, query, selected, m.Expanded)
	// Only roots derived from the current notebook can retain selections or
	// expansions. Saved paths cannot keep a removed tag active.
	roots := make(map[string]bool)
	for _, row := range rows {
		if row.Root {
			roots[row.Key] = true
		}
	}
	for key := range m.Expanded {
		if !roots[key] {
			delete(m.Expanded, key)
		}
	}
	lostSelection := selected != "" && !roots[selected]
	if lostSelection {
		m.SelectedTag, m.SelectedTagKey = "all", allGroupKey
		rows = buildRowsForSelection(m.Notes, query, allGroupKey, m.Expanded)
	}
	m.applyRows(rows)
	if lostSelection {
		m.highlightTreeRoot(allGroupKey)
	}
	m.SearchApplied = m.SearchGeneration
}

func (m *Model) selectedTagKey() string {
	if m.SelectedTagKey != "" {
		if (m.SelectedTagKey == allGroupKey && m.SelectedTag != "all") || (m.SelectedTagKey == untaggedGroupKey && m.SelectedTag != "untagged") {
			return actualTagKey(m.SelectedTag)
		}
		return m.SelectedTagKey
	}
	if m.SelectedTag == "" || m.SelectedTag == "all" {
		return allGroupKey
	}
	if m.SelectedTag == "untagged" {
		return untaggedGroupKey
	}
	return actualTagKey(m.SelectedTag)
}
func (m *Model) scheduleSearch() tea.Cmd {
	m.SearchGeneration++
	generation := m.SearchGeneration
	return tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg {
		return searchDueMsg{Generation: generation}
	})
}

// upsertNoteSnapshot keeps the in-memory sidebar current after a write. A
// save or retag operation already has the complete parsed note, so walking
// the entire notebook again only adds latency and races with that write.
// Explicit refresh remains the path that discovers unrelated external edits.
func (m *Model) upsertNoteSnapshot(n notebook.Note) {
	for i := range m.Notes {
		if m.Notes[i].ID != n.ID {
			continue
		}
		m.Notes[i] = n
		m.rebuildRows()
		return
	}
	m.Notes = append(m.Notes, n)
	sort.Slice(m.Notes, func(i, j int) bool { return m.Notes[i].ID < m.Notes[j].ID })
	m.rebuildRows()
}

// replaceActive installs a fresh disk version while restoring the editor's
// dimensions and focus. All reload paths use this helper so conflict/sync
// reloads cannot bypass the editor size guard.
func (m *Model) replaceActive(n notebook.Note) error {
	if len(n.Content) > maxEditable {
		return fmt.Errorf("note exceeds 2 MiB editor limit; use notes edit")
	}
	focus := m.Focus
	m.Active = &n
	m.ActiveReloadError = ""
	m.ActiveReloadStamp = ""
	m.Editor = ptrEditor(NewEditor(m.Flavor, string(n.Content)))
	m.sizeEditor()
	m.Saved = n.Revision()
	m.Dirty = false
	m.focus(focus)
	return nil
}

// reconcileActive checks a clean active buffer against disk. Idle checks use
// file metadata first, avoiding a full read/hash every second; explicit
// refreshes pass true to force a complete read. If the note was deleted or
// grew past the TUI limit, retain the last visible buffer and report an
// explicit state instead of manufacturing a local edit.
func (m *Model) reconcileActive(force ...bool) error {
	if m.Active == nil || m.Editor == nil || m.Dirty {
		return nil
	}
	forceRead := len(force) > 0 && force[0]
	if !forceRead {
		info, statErr := os.Stat(m.Active.Path)
		stamp := ""
		if statErr == nil {
			stamp = fmt.Sprintf("%d:%d", info.ModTime().UnixNano(), info.Size())
		} else if errors.Is(statErr, os.ErrNotExist) {
			stamp = "missing"
		} else {
			stamp = "error:" + statErr.Error()
		}
		if m.ActiveReloadError != "" && stamp == m.ActiveReloadStamp {
			return errors.New(m.ActiveReloadError)
		}
		if statErr == nil && info.ModTime().Equal(m.Active.ModifiedAt) && info.Size() == int64(len(m.Active.Content)) {
			return nil
		}
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			m.ActiveReloadError = termtext.Line(fmt.Sprintf("active note %s unavailable: %v", m.Active.ID, statErr))
			m.ActiveReloadStamp = stamp
			return errors.New(m.ActiveReloadError)
		}
		m.ActiveReloadStamp = stamp
	}
	n, err := m.Store.Read(m.Context, m.Active.ID)
	if err != nil {
		m.ActiveReloadError = termtext.Line(fmt.Sprintf("active note %s unavailable: %v", m.Active.ID, err))
		if m.ActiveReloadStamp == "" {
			m.ActiveReloadStamp = "missing"
		}
		return errors.New(m.ActiveReloadError)
	}
	if len(n.Content) > maxEditable {
		m.ActiveReloadError = termtext.Line(fmt.Sprintf("active note %s exceeds 2 MiB editor limit; use notes edit", n.ID))
		m.ActiveReloadStamp = fmt.Sprintf("%d:%d", n.ModifiedAt.UnixNano(), len(n.Content))
		return errors.New(m.ActiveReloadError)
	}
	if n.Revision() == m.Saved && string(n.Content) == m.Editor.Value() {
		// Metadata (title/tags/modtime) can change without changing the
		// rendered buffer. Keep the active note authoritative for later saves.
		m.Active = &n
		m.ActiveReloadError = ""
		m.ActiveReloadStamp = ""
		return nil
	}
	return m.replaceActive(n)
}
func (m *Model) refresh() error {
	notes, e := m.Store.List(m.Context)
	var scanErr *notebook.ScanError
	if e != nil && !errors.As(e, &scanErr) {
		return e
	}
	m.Notes = notes
	m.rebuildRows()
	m.setScanIssues(scanErr)
	// A sync may finish while a confirmation/settings dialog owns the active
	// buffer. Refresh the sidebar snapshot, but leave that dialog's editor and
	// tag preview untouched until it closes.
	if m.Overlay != "" {
		return nil
	}
	if err := m.reconcileActive(true); err != nil {
		m.Message = termtext.Line(err.Error())
		return err
	}
	return nil
}

func scanSummary(count int) string {
	return fmt.Sprintf("%d skipped · :warnings", count)
}

func (m *Model) setScanIssues(scanErr *notebook.ScanError) {
	previous := scanSummary(len(m.ScanIssues))
	if scanErr == nil {
		m.ScanIssues = nil
		m.ScanOffset = 0
		if m.Message == previous {
			m.Message = ""
		}
		return
	}
	m.ScanIssues = append(m.ScanIssues[:0], scanErr.Issues...)
	m.ScanOffset = 0
	m.Message = scanSummary(len(m.ScanIssues))
}
func (m *Model) open(id string) error {
	if m.Dirty {
		if e := m.save(); e != nil {
			return e
		}
	}
	n, e := m.Store.Read(m.Context, id)
	if e != nil {
		return e
	}
	if e := m.replaceActive(n); e != nil {
		return e
	}
	m.Message = "Opened " + n.ID
	return nil
}
func ptrEditor(e Editor) *Editor { return &e }
func (m *Model) markChanged(id string) {
	m.SyncPending = true
	if m.Config.Git.AutoSync && !m.SyncFailed && !m.SyncBlocked {
		// A local write is an explicit due event. The worker still consults
		// Git's receipt, but the next idle tick should perform that check
		// instead of waiting for a clean-launch interval.
		m.NextDue = time.Time{}
	}
	m.WriteGeneration++
	if m.PendingWrites == nil {
		m.PendingWrites = make(map[string]uint64)
	}
	m.PendingWrites[id] = m.WriteGeneration
	if !m.Config.Git.AutoSync {
		return
	}
	check := ignoredCheck{ID: id, Generation: m.WriteGeneration}
	for i, queued := range m.IgnoredChecks {
		if queued.ID == id {
			m.IgnoredChecks[i] = check
			return
		}
	}
	m.IgnoredChecks = append(m.IgnoredChecks, check)
}

func (m *Model) checkIgnored(check ignoredCheck) tea.Cmd {
	client := m.Sync
	ctx := m.Context
	return func() tea.Msg {
		ignored, err := client.Ignored(ctx, check.ID)
		return ignoredMsg{ID: check.ID, Generation: check.Generation, Ignored: ignored, Err: err}
	}
}

// A busy repository should offer retry or recovery on the next keypress.
func (m *Model) writeContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(m.Context, 100*time.Millisecond)
}

func (m *Model) writeBuffer(b []byte) error {
	if len(b) > maxEditable {
		return fmt.Errorf("note exceeds 2 MiB editor limit")
	}
	ctx, cancel := m.writeContext()
	defer cancel()
	err := m.Store.Save(ctx, m.Active.ID, m.Saved, b)
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("notebook is busy, retry save: %w", err)
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("note or its directory is missing: %w", err)
	}
	return err
}

func (m *Model) saveFailure(err error) error {
	if errors.Is(err, notebook.ErrChanged) {
		m.setOverlay("conflict")
	} else {
		m.setOverlay("save-error")
	}
	m.Message = termtext.Line(err.Error())
	return err
}

func (m *Model) save() error {
	if !m.Dirty || m.Active == nil || m.Editor == nil {
		return nil
	}
	b := []byte(m.Editor.Value())
	if err := m.writeBuffer(b); err != nil {
		return m.saveFailure(err)
	}
	revision := sha256.Sum256(b)
	changed := revision != m.Saved
	m.Saved = revision
	n, err := m.Store.Read(m.Context, m.Active.ID)
	if err != nil {
		return m.saveFailure(err)
	}
	if n.Revision() != revision {
		return m.saveFailure(notebook.ErrChanged)
	}
	m.Active = &n
	m.upsertNoteSnapshot(n)
	m.Dirty = false
	m.Message = "Saved " + n.ID
	if changed {
		m.markChanged(n.ID)
	}
	return nil
}
func (m *Model) maybeAutosave(now time.Time) {
	if !m.Dirty || m.hasOverlay("conflict") || m.hasOverlay("save-error") {
		return
	}
	delay, e := time.ParseDuration(m.Config.TUI.AutosaveDelay)
	if e != nil {
		return
	}
	if now.Sub(m.LastEdit) >= delay {
		if e = m.save(); e != nil {
			m.Message = termtext.Line(e.Error())
		}
	}
}
func (m *Model) startSync(force bool) tea.Cmd {
	if m.SyncRunning {
		return nil
	}
	if err := m.save(); err != nil {
		m.Message = termtext.Line(err.Error())
		return nil
	}
	m.SyncRunning = true
	m.LastSyncAttempt = time.Now()
	m.SyncGeneration = m.WriteGeneration
	client, ctx := m.Sync, m.Context
	workerCtx, cancel := context.WithCancel(ctx)
	m.SyncCancel = cancel
	interval, _ := time.ParseDuration(m.Config.Git.MaxInterval)
	return func() tea.Msg {
		defer cancel()
		result := syncMsg{force: force}
		hasOrigin, err := client.HasOrigin(workerCtx)
		if err != nil {
			result.err = err
			return result
		}
		if !hasOrigin {
			result.noOrigin = true
			return result
		}
		if !force {
			wait, err := client.DueIn(workerCtx, interval)
			if err != nil {
				result.err = err
				return result
			}
			if wait > 0 {
				result.skipped = true
				result.dueAfter = wait
				return result
			}
		}
		result.err = client.Sync(workerCtx, "", true)
		return result
	}
}

func (m *Model) originRetryDelay() time.Duration {
	delay, err := time.ParseDuration(m.Config.Git.MaxInterval)
	if err != nil || delay < time.Minute {
		return time.Minute
	}
	return delay
}

func (m *Model) saveCopy() error {
	if m.Editor == nil || m.Active == nil {
		return nil
	}
	path, e := m.Store.SaveRecovery(m.Context, m.Active.ID, []byte(m.Editor.Value()))
	if e != nil {
		m.setOverlay("save-error")
		m.Message = termtext.Line("recovery draft failed: " + e.Error())
		return e
	}
	id := m.Active.ID
	m.Dirty = false
	m.closeOverlay()
	if e := m.open(id); e != nil {
		m.Dirty = true
		m.setOverlay("save-error")
		err := fmt.Errorf("buffer saved at %s; reload failed: %s", termtext.Line(path), termtext.Line(e.Error()))
		m.Message = termtext.Line(err.Error())
		return err
	}
	m.Message = "Recovery draft saved outside Git: " + termtext.Line(path)
	return nil
}
func (m *Model) saveCopyAndQuit() error {
	if m.Editor == nil || m.Active == nil {
		return nil
	}
	path, e := m.Store.SaveRecovery(m.Context, m.Active.ID, []byte(m.Editor.Value()))
	if e != nil {
		m.setOverlay("save-error")
		m.Message = termtext.Line("recovery draft failed: " + e.Error())
		return e
	}
	m.ExitMessage = "Recovery draft saved outside Git: " + termtext.Line(path)
	return nil
}
func (m *Model) cancelSyncAndQuit() tea.Cmd {
	if m.SyncCancel != nil {
		m.SyncCancel()
	}
	if m.Dirty {
		if err := m.writeBuffer([]byte(m.Editor.Value())); err != nil {
			if recoveryErr := m.saveCopyAndQuit(); recoveryErr != nil {
				return nil
			}
		}
	}
	return tea.Quit
}
func (m *Model) focus(area string) {
	m.Focus = area
	m.Leader = false
	m.NavPrefix = ""
	m.NavCount = 0
	if area == "search" {
		m.Query.Focus()
	} else {
		m.Query.Blur()
	}
	if m.Editor != nil {
		if area == "editor" {
			m.Editor.Area.Focus()
		} else {
			m.Editor.Area.Blur()
		}
	}
}
func (m *Model) cycle(back bool) error {
	order := []string{"search", "tree", "editor"}
	n := 0
	for i, v := range order {
		if v == m.Focus {
			n = i
		}
	}
	if back {
		n = (n + 2) % 3
	} else {
		n = (n + 1) % 3
	}
	if order[n] == "search" {
		if e := m.save(); e != nil {
			return e
		}
	}
	m.focus(order[n])
	return nil
}

type overlayFrame struct {
	Overlay, Focus, SearchMode, EditorMode, Flavor string
	DialogMessage                                  string
	CommandPrompt                                  textinput.Model
	CommandSelection                               int
}

func (m *Model) hasOverlay(name string) bool {
	if m.Overlay == name {
		return true
	}
	for _, f := range m.OverlayStack {
		if f.Overlay == name {
			return true
		}
	}
	return false
}
func (m *Model) setOverlay(name string) {
	if m.Overlay == name {
		return
	}
	frame := overlayFrame{Overlay: m.Overlay, Focus: m.Focus, SearchMode: m.SearchMode, Flavor: m.Flavor, DialogMessage: m.DialogMessage}
	if m.Overlay == "command" {
		frame.CommandPrompt, frame.CommandSelection = m.CommandPrompt, m.CommandSelection
	}
	if m.Editor != nil {
		frame.EditorMode = m.Editor.Mode
		if name != "command" {
			m.Editor.Prefix = ""
			m.Editor.Count = 0
			m.Editor.PendingCount = 0
		}
	}
	m.OverlayStack = append(m.OverlayStack, frame)
	m.Overlay = name
	m.DialogMessage = ""
	m.Query.Blur()
	if m.Editor != nil {
		m.Editor.Area.Blur()
	}
	m.Leader = false
	m.Quoted = false
	if name != "command" {
		m.NavPrefix = ""
		m.NavCount = 0
	}
}
func (m *Model) closeOverlay() {
	if len(m.OverlayStack) == 0 {
		m.Overlay = ""
		m.DialogMessage = ""
		m.focus(m.Focus)
		return
	}
	wasCommand := m.Overlay == "command"
	navPrefix, navCount := m.NavPrefix, m.NavCount
	f := m.OverlayStack[len(m.OverlayStack)-1]
	m.OverlayStack = m.OverlayStack[:len(m.OverlayStack)-1]
	m.Overlay = f.Overlay
	m.DialogMessage = f.DialogMessage
	if f.Overlay == "command" {
		m.CommandPrompt, m.CommandSelection = f.CommandPrompt, f.CommandSelection
	}
	m.focus(f.Focus)
	if wasCommand {
		m.NavPrefix, m.NavCount = navPrefix, navCount
	}
	m.SearchMode = f.SearchMode
	if m.Editor != nil && f.Flavor == m.Flavor && f.EditorMode != "" {
		m.Editor.Mode = f.EditorMode
	}
	if m.Overlay != "" {
		m.Query.Blur()
		if m.Editor != nil {
			m.Editor.Area.Blur()
		}
	}
	if m.Overlay == "settings" && m.Settings != nil && m.Settings.CloseOnReturn {
		m.Settings = nil
		m.closeOverlay()
	}
}
func (m *Model) choose(flavor string) {
	m.Flavor = flavor
	if m.QueryVim != nil {
		m.QueryVim.SetFlavor(flavor)
		m.QueryVim.SingleLine = true
		if flavor == "traditional" {
			m.QueryVim.Mode = "ENTRY"
		}
	}
	m.Overlay = ""
	m.OverlayStack = nil
	if e := config.SetContext(m.Context, m.Config.Path, "tui.editor_mode", flavor); e != nil {
		m.Message = "Mode selected for this session; could not save setting: " + e.Error()
		m.DialogMessage = termtext.Line(m.Message)
	} else {
		m.Config.TUI.EditorMode = flavor
	}
	if m.Active != nil {
		m.Editor = ptrEditor(NewEditor(flavor, m.Editor.Value()))
		m.sizeEditor()
	}
	if m.Active != nil {
		m.focus("editor")
	} else {
		m.focus("search")
	}
}
func (m *Model) promptFor(name, initial string) {
	m.setOverlay(name)
	m.Prompt.SetValue(initial)
	m.Prompt.Focus()
}
func (m *Model) openNew() {
	m.setOverlay("new")
	m.Fields = make([]textinput.Model, 3)
	for i, placeholder := range []string{"Title", "Category", "Tags (space-separated)"} {
		m.Fields[i] = textinput.New()
		m.Fields[i].Placeholder = placeholder
		m.Fields[i].SetWidth(max(20, m.Width-12))
	}
	m.Fields[1].SetValue(m.Config.DefaultCategory)
	m.Field = 0
	m.Fields[0].Focus()
}
func (m *Model) openTags() {
	if m.Active == nil {
		m.Message = "Open a note first"
		return
	}
	m.promptFor("tags", strings.Join(m.Active.Tags, " "))
}
func (m *Model) find() {
	if m.Active == nil {
		m.Message = "Open a note to search within it"
		return
	}
	m.promptFor("find", "")
}

// match moves the editor to the next (or previous) case-insensitive match of
// NoteSearch, wrapping around the note. It compares runes, so positions stay
// exact even where lowercasing changes a character's byte length. After * or
// #, a keyword query matches only whole words, like Vim's \<word\>.
func (m *Model) match(forward bool) {
	if m.Editor == nil || m.NoteSearch == "" {
		return
	}
	text, query := m.Editor.Text, []rune(m.NoteSearch)
	whole := m.NoteSearchWord && wordClass(query[0]) == 1
	matchesAt := func(i int) bool {
		if i+len(query) > len(text) {
			return false
		}
		for j, r := range query {
			if unicode.ToLower(text[i+j]) != unicode.ToLower(r) {
				return false
			}
		}
		end := i + len(query)
		return !whole || (i == 0 || wordClass(text[i-1]) != 1) && (end == len(text) || wordClass(text[end]) != 1)
	}
	step := 1
	if !forward {
		step = -1
	}
	n := len(text)
	for k := 1; k <= n; k++ {
		i := ((m.Editor.Pos+k*step)%n + n) % n
		if matchesAt(i) {
			m.Editor.Pos = i
			m.Editor.render()
			m.MatchAt = i
			m.Message = fmt.Sprintf("Match at character %d", i+1)
			return
		}
	}
	m.Message = "No match"
}

// searchWord implements * (forward) and #: search for the word under the
// cursor as a whole word, then continue with n and N.
func (m *Model) searchWord(forward bool) {
	word, start := m.Editor.SearchWord()
	if word == "" {
		m.Message = "No word under cursor"
		return
	}
	m.NoteSearch, m.NoteSearchWord = word, true
	m.Editor.Pos = start
	m.match(forward)
}

// gotoLine implements :N (line N) and :$ (last line).
func (m *Model) gotoLine(line int) {
	if m.Editor == nil || m.Active == nil {
		m.Message = "Open a note first"
		return
	}
	m.Editor.jumpLine(line)
	m.focus("editor")
}

// quitAfterSave gives an autosync session one bounded, cancellable attempt to
// send edits made in the TUI. A quit while a transport is already running
// still takes the immediate cancellation/recovery path in cancelSyncAndQuit.
func (m *Model) quitAfterSave() tea.Cmd {
	if m.SyncRunning {
		return m.cancelSyncAndQuit()
	}
	if err := m.save(); err != nil {
		m.Message = termtext.Line(err.Error())
		return nil
	}
	if m.Config.Git.AutoSync && m.SyncPending && !m.SyncBlocked {
		m.ExitAfterSync = true
		m.ExitFailure = nil
		m.Message = "Syncing saved edits before exit"
		if cmd := m.startSync(false); cmd != nil {
			return cmd
		}
		m.ExitAfterSync = false
	}
	return tea.Quit
}

func (m *Model) action(a string) tea.Cmd {
	switch a {
	case "settings":
		return m.openSettings(false)
	case "themes":
		return m.openSettings(true)
	case "help":
		m.setOverlay("help")
		m.HelpOffset = 0
	case "warnings":
		if len(m.ScanIssues) == 0 {
			m.Message = "No scan warnings"
			return nil
		}
		m.setOverlay("warnings")
		m.ScanOffset = 0
	case "new":
		if e := m.save(); e != nil {
			m.Message = e.Error()
			return nil
		}
		m.openNew()
	case "journal":
		if e := m.save(); e != nil {
			m.Message = e.Error()
			return nil
		}
		now := time.Now()
		day, _, e := notebook.JournalDate("", m.Config.Journal.Timezone, now)
		if e != nil {
			m.Message = e.Error()
			return nil
		}
		_, oldErr := m.Store.Read(m.Context, notebook.JournalID(day))
		ctx, cancel := m.writeContext()
		n, e := m.Store.EnsureJournal(ctx, "", m.Config.Journal.Timezone, now)
		cancel()
		if e != nil {
			m.Message = e.Error()
		} else {
			if os.IsNotExist(oldErr) {
				m.markChanged(n.ID)
			}
			if e = m.open(n.ID); e != nil {
				m.Message = e.Error()
			} else {
				m.focus("editor")
			}
		}
	case "tags":
		if e := m.save(); e != nil {
			m.Message = e.Error()
			return nil
		}
		m.openTags()
	case "find":
		m.find()
	case "search":
		if e := m.save(); e != nil {
			m.Message = e.Error()
			return nil
		}
		m.focus("search")
		m.SearchMode = "INPUT"
	case "tree":
		m.focus("tree")
	case "editor":
		m.focus("editor")
	case "markdown":
		if m.Editor != nil {
			m.invertMarkdownFormatting = !m.invertMarkdownFormatting
			m.Message = "Markdown formatting enabled"
			if !m.markdownFormatting() {
				m.Message = "Showing Markdown source"
			}
		}
	case "save":
		if e := m.save(); e != nil {
			m.Message = termtext.Line(e.Error())
		}
	case "sync":
		return m.startSync(true)
	case "refresh":
		if e := m.save(); e != nil {
			m.Message = e.Error()
		} else if e = m.refresh(); e != nil {
			m.Message = e.Error()
		}
	case "quit":
		return m.quitAfterSave()
	case "save-quit":
		return m.quitAfterSave()
	case "command":
		m.setOverlay("command")
		m.CommandSelection = 0
		m.CommandPrompt = textinput.New()
		m.CommandPrompt.Focus()
	}
	return nil
}
