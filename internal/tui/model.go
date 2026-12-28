//go:build !plan9

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	// Snippet is the first useful matching line for a filtered note. It is
	// rendered only for the selected result so the tree remains compact while
	// still explaining why that result matched.
	Snippet string
	Root    bool
}

func leaderHints(width int) (string, string) {
	first, second := "Ctrl+G", ""
	const quit = "q quit"
	for _, action := range actionRegistry {
		if action.Leader == "" || action.ID == ActionQuitID {
			continue
		}
		part := keyLabel(action.Leader) + " " + action.LegacyID
		if len([]rune(first))+len([]rune(part))+3 <= width {
			first += " · " + part
		} else if len([]rune(second))+len([]rune(part))+len(quit)+6 <= width {
			if second != "" {
				second += " · "
			}
			second += part
		}
	}
	if second != "" {
		second += " · "
	}
	return first, second + quit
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
	markdownViewOverride       string
	Query, Prompt              textinput.Model
	QueryVim                   *Editor
	Fields                     []textinput.Model
	Field                      int
	Notes                      []notebook.Note
	ScanIssues                 []notebook.ScanIssue
	ScanOffset                 int
	SelectedTagKey             string
	Rows                       []treeRow
	treeSelection              treeSelection
	treeBatch                  *treeBatchState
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
	tagTarget                  notebook.Note
	Dirty                      bool
	notebookWrite              *notebookWrite
	LastEdit                   time.Time
	LastSyncAttempt            time.Time
	lastSyncSuccess            time.Time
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
	launchSyncDue              bool // the once-per-launch sync has not started
	launchSyncRunning          bool
	ExitAfterSync              bool
	Leader, Quoted             bool
	leaderKey                  string
	leaderPopup                bool
	leaderGeneration           uint64
	windowPending              bool
	previousFocus              string
	lastBodyFocus              string
	quotedVim                  bool
	NavPrefix                  string
	NavCount                   int
	Message                    string
	DialogMessage              string
	ExitMessage                string
	ExitFailure                error
	NoteSearch                 string
	NoteSearchWord             bool // set by * and #: match whole words only
	noteSearchLiteral          bool // set by g* and g#: match a literal substring
	noteSearchOffset           searchOffset
	noteSearchLanding          searchLanding
	noteSearchDirection        searchDirection
	noteSearchInput            *noteSearchInput
	noteSearchHistory          []string
	noteSearchCache            noteSearchCache
	noteSearchHighlighted      bool
	afterWriteDiscard          func() tea.Cmd
	lastSubstitution           *exSubstitution
	substitution               *substitutionConfirm
	markdownRoleCache          markdownStyleCache
	deferMarkdown              bool
	realCursor                 bool
	editorFrame                editorProjection
	pointerFrame               pointerFrame
	pointerClick               mouseClick
	pointerDrag                mouseDrag
	paletteMouseRows           map[int]int
	paletteHistory             *paletteRecentsStore
	settingsMouseRows          map[int]int
	dialogCursor               *tea.Cursor
	terminalTheme              terminalThemeState
	markdownCompiling          bool
	markdownSyntaxCache        *markdownSyntaxCache
	TagPreview                 string
	help                       shortcutHelpState
	macros                     MacroState
	macroSteps                 int
	sessionTheme               string
	CommandPrompt              textinput.Model
	CommandSelection           int
	commandNotesOnly           bool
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
	m := &Model{Context: ctx, Config: c, Store: s, Sync: syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}, Width: 100, Height: 30, Focus: "search", SearchMode: "INPUT", Flavor: c.TUI.EditorMode, Query: q, Prompt: p, Notes: notes, SelectedTag: treeStateTag(selectedKey), SelectedTagKey: selectedKey, Expanded: expandedTreeState(c.TUI.TreeExpanded), realCursor: true}
	// The sync receipt only records this machine's last sync. Check the remote
	// once per launch so changes pushed from elsewhere arrive before editing.
	m.launchSyncDue = c.Git.AutoSync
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
	// Widgets are styled before the first frame is requested. View remains a
	// read-only projection and no longer needs to mutate widget styles while it
	// renders.
	m.refreshStyles()
	return m, nil
}
func (m *Model) Init() tea.Cmd {
	tick := tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
	return tea.Batch(tick, m.queueMarkdownCompile(), m.terminalThemeCommands())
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

type searchCandidate struct {
	note    notebook.Note
	score   int
	snippet string
}

// searchTerms accepts whitespace-separated terms and quoted phrases. Quoted
// phrases stay together, while an unmatched quote simply consumes the rest
// of the query. This keeps the global search forgiving and script-friendly.
func searchTerms(query string) []string {
	var terms []string
	var b strings.Builder
	quoted := false
	flush := func() {
		if b.Len() != 0 {
			terms = append(terms, strings.ToLower(b.String()))
			b.Reset()
		}
	}
	for _, r := range query {
		switch {
		case r == '"':
			quoted = !quoted
		case !quoted && unicode.IsSpace(r):
			flush()
		default:
			b.WriteRune(r)
		}
	}
	flush()
	return terms
}

func searchCandidateForNote(n notebook.Note, terms []string) (searchCandidate, bool) {
	if len(terms) == 0 {
		return searchCandidate{note: n}, true
	}
	title := strings.ToLower(n.Title)
	var content, body string
	bodyReady := false
	var snippetSource, snippetLower string
	snippetAt := -1
	score := 0
	for _, term := range terms {
		if titleAt := strings.Index(title, term); titleAt >= 0 {
			score++
			if snippetAt < 0 {
				snippetSource, snippetLower, snippetAt = n.Title, title, titleAt
			}
			continue
		}
		if !bodyReady {
			content = string(n.Content)
			body = strings.ToLower(content)
			bodyReady = true
		}
		bodyAt := strings.Index(body, term)
		if bodyAt < 0 {
			return searchCandidate{}, false
		}
		if snippetAt < 0 {
			snippetSource, snippetLower, snippetAt = content, body, bodyAt
		}
	}
	return searchCandidate{note: n, score: score, snippet: matchSnippet(snippetSource, snippetLower, snippetAt)}, true
}

// matchSnippet maps the match's line and character column back to the original
// text. Unicode lowercasing can change byte widths. Limit the excerpt near the
// match so a long source line doesn't crowd it out of the footer.
func matchSnippet(source, lower string, match int) string {
	if match < 0 {
		return ""
	}
	prefix := lower[:match]
	for line := strings.Count(prefix, "\n"); line > 0; line-- {
		_, source, _ = strings.Cut(source, "\n")
	}
	source, _, _ = strings.Cut(source, "\n")
	column := utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:])
	startColumn := max(0, column-20)
	start, end, current := 0, len(source), 0
	for offset := range source {
		if current == startColumn {
			start = offset
		}
		if current == startColumn+100 {
			end = offset
			break
		}
		current++
	}
	snippet := strings.TrimSpace(source[start:end])
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(source) {
		snippet += "…"
	}
	return snippet
}

// buildRowsForSelection builds the sidebar from the current notes and query.
// Every expanded section lists its own matching notes; the selected tag is
// navigation state and must not filter other sections or their counts.
func buildRowsForSelection(notes []notebook.Note, query string, expanded map[string]bool) []treeRow {
	counts, untagged := notebook.TagTree(notes)
	keys := make([]string, 0, len(counts))
	for tag := range counts {
		keys = append(keys, tag)
	}
	sort.Strings(keys)
	terms := searchTerms(query)
	searchResults := make([]searchCandidate, 0, len(notes))
	for _, n := range notes {
		candidate, ok := searchCandidateForNote(n, terms)
		if !ok {
			continue
		}
		searchResults = append(searchResults, candidate)
	}
	if len(terms) > 0 {
		sort.SliceStable(searchResults, func(i, j int) bool {
			if searchResults[i].score != searchResults[j].score {
				return searchResults[i].score > searchResults[j].score
			}
			return searchResults[i].note.ID < searchResults[j].note.ID
		})
	}
	matchingNotes := make([]notebook.Note, 0, len(searchResults))
	for _, candidate := range searchResults {
		matchingNotes = append(matchingNotes, candidate.note)
	}
	matchingTags, matchingUntagged := notebook.TagTree(matchingNotes)
	matchCount := func(key string) int {
		switch key {
		case allGroupKey:
			return len(matchingNotes)
		case untaggedGroupKey:
			return matchingUntagged
		default:
			return matchingTags[strings.TrimPrefix(key, "tag:")]
		}
	}
	countLabel := func(name string, total, matches int) string {
		if len(terms) == 0 {
			return fmt.Sprintf("%s (%d)", name, total)
		}
		return fmt.Sprintf("%s (%d/%d)", name, matches, total)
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
			for _, candidate := range searchResults {
				if noteInTagKey(candidate.note, key) {
					rows = append(rows, treeRow{Label: "  " + candidate.note.Title, ID: candidate.note.ID, Tag: tag, Key: key, Snippet: candidate.snippet})
				}
			}
		}
	}
	addRoot("all", allGroupKey, countLabel("All notes", len(notes), len(matchingNotes)))
	addRoot("untagged", untaggedGroupKey, countLabel("Untagged", untagged, matchCount(untaggedGroupKey)))
	for _, tag := range keys {
		label := countLabel("#"+tag, counts[tag], matchCount(actualTagKey(tag)))
		if strings.Contains(tag, "/") {
			label = strings.Repeat("  ", strings.Count(tag, "/")+1) + label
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
	rows := buildRowsForSelection(m.Notes, query, m.Expanded)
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
	if m.Overlay == "find" || m.Overlay == "substitute" {
		m.closeOverlay()
	}
	m.noteSearchInput = nil
	m.substitution = nil
	m.noteSearchHighlighted = false
	m.noteSearchCache = noteSearchCache{}
	m.Active = &n
	m.ActiveReloadError = ""
	m.ActiveReloadStamp = ""
	previous := m.Editor
	m.Editor = ptrEditor(NewEditor(m.Flavor, string(n.Content)))
	m.Editor.Area.SetVirtualCursor(!m.realCursor)
	if previous != nil {
		m.Editor.Register, m.Editor.RegisterLine = previous.Register, previous.RegisterLine
		m.Editor.registers.named = previous.registers.named
		m.Editor.registers.yank = previous.registers.yank
	}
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
	if m.Active == nil || m.Editor == nil || m.Dirty || m.notebookWrite != nil || m.noteSearchInput != nil || m.substitution != nil ||
		m.Editor.blockInput != nil {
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
	m.commitVisualBlockInput()
	if m.Dirty {
		return fmt.Errorf("save the active note before opening another")
	}
	n, e := m.Store.Read(m.Context, id)
	if e != nil {
		return e
	}
	if e := m.replaceActive(n); e != nil {
		return e
	}
	snapshotFound := false
	for _, note := range m.Notes {
		if note.ID == n.ID {
			snapshotFound = true
			break
		}
	}
	if !snapshotFound {
		m.upsertNoteSnapshot(n)
	}
	m.revealOpenNote(n)
	if recents := m.paletteRecents(); recents != nil {
		_ = recents.RecordNote(n.ID)
	}
	m.Message = "Opened " + n.ID
	return nil
}

func (m *Model) paletteRecents() *paletteRecentsStore {
	if m.paletteHistory == nil && m.Store != nil {
		m.paletteHistory = newPaletteRecentsStore(m.Store.StateDir, m.Store.Repo)
	}
	return m.paletteHistory
}
func ptrEditor(e Editor) *Editor { return &e }
func (m *Model) markChanged(id string) {
	m.SyncPending = true
	if m.Config.Git.AutoSync && !m.SyncFailed && !m.SyncBlocked {
		// A local write is an explicit due event. The worker still consults
		// Git's receipt, but the next idle tick should perform that check
		// instead of waiting for the previous due time.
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

func (m *Model) saveFailure(err error) {
	if errors.Is(err, notebook.ErrChanged) {
		m.setOverlay("conflict")
	} else {
		m.setOverlay("save-error")
	}
	m.DialogMessage = termtext.Line(err.Error())
	m.Message = m.DialogMessage
}

func (m *Model) maybeAutosave(now time.Time) tea.Cmd {
	// Visual Block insert stages its first row provisionally until Escape. Do
	// not save a partial block or advance it mid-edit.
	if m.Editor != nil && m.Editor.blockInput != nil {
		return nil
	}
	if m.notebookWrite != nil {
		return m.advanceNotebookWrite(now)
	}
	if !m.Dirty || m.hasOverlay("conflict") || m.hasOverlay("save-error") {
		return nil
	}
	delay, err := time.ParseDuration(m.Config.TUI.AutosaveDelay)
	if err != nil || now.Sub(m.LastEdit) < delay {
		return nil
	}
	return m.queueNotebookWrite(notebookAction{})
}

// dialogPausesSync reports whether an open dialog must finish before an
// automatic sync starts. Settings, help and the command palette leave the note
// alone, so sync runs behind them once the editor has no unsaved changes: a
// save owned by sync would otherwise hold that dialog's input.
func (m *Model) dialogPausesSync() bool {
	if m.Editor != nil && m.Editor.blockInput != nil {
		return true
	}
	if m.Overlay == "" {
		return false
	}
	if m.Dirty || !syncsBehind(m.Overlay) {
		return true
	}
	for _, frame := range m.OverlayStack {
		if frame.Overlay != "" && !syncsBehind(frame.Overlay) {
			return true
		}
	}
	return false
}

func syncsBehind(overlay string) bool {
	return overlay == "settings" || overlay == "help" || overlay == "command"
}

func (m *Model) startSync(force bool) tea.Cmd {
	if m.SyncRunning {
		return nil
	}
	return m.afterSave("sync", func() tea.Cmd { return m.beginSync(force) })
}

func (m *Model) beginSync(force bool) tea.Cmd {
	if m.SyncRunning {
		return nil
	}
	// Any sync checks the remote, but an exit sync keeps its usual due check
	// when Notes closes before the launch sync starts.
	launch := m.launchSyncDue && !m.ExitAfterSync
	m.launchSyncDue = false
	m.launchSyncRunning = launch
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
		if !force && !launch {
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
		result.noOrigin = !hasOrigin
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
	content := []byte(m.Editor.Value())
	bundle, e := m.Store.SaveRecoveryDraft(m.Context, m.Active.ID, m.Saved, content)
	if e != nil {
		m.saveFailure(fmt.Errorf("recovery draft failed: %w", e))
		return e
	}
	path := bundle.EntryPath(m.Active.ID)
	id := m.Active.ID
	m.Dirty = false
	m.closeOverlay()
	if e := m.open(id); e != nil {
		m.Dirty = true
		err := fmt.Errorf("buffer saved at %s; reload failed: %s", termtext.Line(path), termtext.Line(e.Error()))
		m.saveFailure(err)
		return err
	}
	m.Message = "Recovery draft saved outside Git: " + termtext.Line(path)
	return nil
}
func (m *Model) saveCopyAndQuit() error {
	if m.Editor == nil || m.Active == nil {
		return nil
	}
	content := []byte(m.Editor.Value())
	bundle, e := m.Store.SaveRecoveryDraft(m.Context, m.Active.ID, m.Saved, content)
	if e != nil {
		m.saveFailure(fmt.Errorf("recovery draft failed: %w", e))
		return e
	}
	path := bundle.EntryPath(m.Active.ID)
	m.ExitMessage = "Recovery draft saved outside Git: " + termtext.Line(path)
	return nil
}
func (m *Model) focus(area string) {
	if area != m.Focus {
		m.commitVisualBlockInput()
	}
	if m.Focus == "tree" && area != "tree" {
		m.treeSelection = treeSelection{}
	}
	if area != m.Focus {
		m.previousFocus = m.Focus
	}
	if area == "editor" || area == "tree" {
		m.lastBodyFocus = area
	}
	m.Focus = area
	m.Leader = false
	m.windowPending = false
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
func (m *Model) cycle(back bool) tea.Cmd {
	// Follow the visual reading order across the main panes. Search is the
	// top pane, the editor is the center pane, and the tree is the right pane.
	// Keeping this order shared by Tab and Ctrl+W w makes both navigation paths
	// land on the same component.
	order := []string{"search", "editor", "tree"}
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
	target := order[n]
	if target == "search" {
		return m.action("search")
	}
	m.focus(target)
	return nil
}

type overlayFrame struct {
	Overlay, Focus, SearchMode, EditorMode, Flavor string
	DialogMessage                                  string
	CommandPrompt                                  textinput.Model
	CommandSelection                               int
	CommandNotesOnly                               bool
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
		frame.CommandNotesOnly = m.commandNotesOnly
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
	if m.Overlay == "find" {
		m.cancelNoteSearch()
	}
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
		m.commandNotesOnly = f.CommandNotesOnly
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
		m.Editor.Area.SetVirtualCursor(!m.realCursor)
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
	m.openTagsFor(m.focusedNoteID())
}

func (m *Model) openTagsFor(id string) {
	if id == "" {
		m.Message = "Select or open a note first"
		return
	}
	if m.Active != nil && m.Active.ID == id {
		m.tagTarget = *m.Active
	} else {
		note, err := m.Store.Read(m.Context, id)
		if err != nil {
			m.Message = termtext.Line(err.Error())
			return
		}
		m.tagTarget = note
	}
	m.promptFor("tags", strings.Join(m.tagTarget.Tags, " "))
}

// gotoLine implements :N (line N) and :$ (last line).
func (m *Model) gotoLine(line int) {
	if m.Editor == nil || m.Active == nil {
		m.Message = "Open a note first"
		return
	}
	from := m.Editor.jumpPosition()
	m.Editor.jumpLine(line)
	m.Editor.recordJumpFrom(from)
	m.focus("editor")
}

// A user quit during sync waits for that worker to release the notebook
// before saving the final buffer. A quit from an idle session gets one due
// autosync attempt after the editor has saved. Interrupting the launch sync
// keeps that attempt for edits made while it ran.
func (m *Model) quitAfterSave() tea.Cmd {
	stopSync, launch := m.SyncRunning, m.launchSyncRunning
	return m.queueNotebookWrite(notebookAction{
		label:    "save and quit",
		stopSync: stopSync,
		after: func() tea.Cmd {
			pending := m.SyncPending
			if stopSync {
				pending = launch && len(m.PendingWrites) > 0
			}
			if pending && m.Config.Git.AutoSync && !m.SyncBlocked {
				m.ExitAfterSync = true
				m.ExitFailure = nil
				m.Message = "Syncing saved edits before exit"
				return m.beginSync(false)
			}
			return tea.Quit
		},
	})
}

func (m *Model) action(a string) tea.Cmd {
	switch a {
	case "settings":
		return m.openSettings(false)
	case "themes":
		return m.openSettings(true)
	case "help":
		m.openHelp("")
	case "warnings":
		if len(m.ScanIssues) == 0 {
			m.Message = "No scan warnings"
			return nil
		}
		m.setOverlay("warnings")
		m.ScanOffset = 0
	case "new":
		return m.afterSave("open new note form", func() tea.Cmd {
			m.openNew()
			return nil
		})
	case "duplicate":
		return m.openDuplicateNote()
	case "journal":
		return m.openJournal()
	case "tags":
		ids := m.focusedNoteIDs()
		if len(ids) > 1 {
			return m.openTreeBatch("Tags", ids)
		}
		m.treeSelection = treeSelection{}
		id := ""
		if len(ids) > 0 {
			id = ids[0]
		}
		return m.afterSave("edit tags", func() tea.Cmd {
			m.openTagsFor(id)
			return nil
		})
	case "copy-link":
		return m.copyNoteLink()
	case "move-note":
		return m.openTreeBatch("Move", m.focusedNoteIDs())
	case "delete-note":
		return m.openTreeBatch("Delete", m.focusedNoteIDs())
	case "restore-note":
		return m.openTreeBatch("Restore", nil)
	case "find":
		m.find(searchForward)
	case "search":
		return m.afterSave("focus search", func() tea.Cmd {
			m.focus("search")
			m.SearchMode = "INPUT"
			return nil
		})
	case "tree":
		m.focus("tree")
	case "editor":
		m.focus("editor")
	case "markdown":
		if m.Editor != nil {
			switch m.markdownViewMode() {
			case "rendered":
				m.setMarkdownView("highlighted")
			case "highlighted":
				m.setMarkdownView("source")
			default:
				m.setMarkdownView("rendered")
			}
		}
	case "markdown-rendered", "markdown-highlighted", "markdown-source":
		if m.Editor != nil {
			m.setMarkdownView(strings.TrimPrefix(a, "markdown-"))
		}
	case "save":
		return m.afterSave("save", nil)
	case "sync":
		return m.startSync(true)
	case "refresh":
		return m.afterSave("refresh notes", func() tea.Cmd {
			if err := m.refresh(); err != nil {
				m.Message = termtext.Line(err.Error())
			}
			return nil
		})
	case "quit", "save-quit":
		return m.quitAfterSave()
	case "command":
		m.openCommandPalette("")
	case "open-note":
		m.openNotePalette()
	}
	return nil
}
