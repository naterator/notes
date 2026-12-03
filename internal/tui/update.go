//go:build !plan9

package tui

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/naterator/notes/internal/syncgit"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.ColorProfileMsg:
		if v.Profile >= colorprofile.ANSI256 {
			return m, m.probeLogo()
		}
		return m, nil
	case tea.TerminalVersionMsg:
		if supportsLegacyPlaceholders(v.Name) {
			return m, m.uploadLogo()
		}
		return m, nil
	case uv.KittyGraphicsEvent:
		return m, m.logoResponse(v)
	case uv.CellSizeEvent:
		return m, m.cellSize(v)
	case settingsLoadedMsg:
		return m, m.settingsLoaded(v)
	case settingsSavedMsg:
		return m, m.settingsSaved(v)
	case tea.WindowSizeMsg:
		m.Width, m.Height = v.Width, v.Height
		m.Prompt.SetWidth(max(20, v.Width-12))
		m.sizeEditor()
		if m.Settings != nil {
			m.Settings.Input.SetWidth(max(10, min(v.Width-12, 84)))
			m.Settings.Filter.SetWidth(max(10, min(v.Width-26, 70)))
		}
		if m.logoPhase == logoUploading || m.logoPhase == logoVisible {
			return m, tea.Raw(requestCellSize) // A font size change resizes cells.
		}
		return m, nil
	case tickMsg:
		now := time.Time(v)
		m.maybeAutosave(now)
		var cmd tea.Cmd
		if m.Overlay == "" && !m.Dirty {
			if err := m.reconcileActive(); err != nil {
				m.Message = termtext.Line(err.Error())
			}
		}
		if len(m.IgnoredChecks) > 0 {
			checks := append([]ignoredCheck(nil), m.IgnoredChecks...)
			m.IgnoredChecks = nil
			commands := make([]tea.Cmd, 0, len(checks))
			for _, id := range checks {
				commands = append(commands, m.checkIgnored(id))
			}
			cmd = tea.Batch(commands...)
		}
		if m.Config.Git.AutoSync && m.Overlay == "" && !m.SyncRunning && !m.SyncBlocked && !now.Before(m.NextDue) {
			interval, _ := time.ParseDuration(m.Config.Git.MaxInterval)
			if m.SyncFailed {
				interval = time.Minute
			}
			if m.LastSyncAttempt.IsZero() || now.Sub(m.LastSyncAttempt) >= interval || m.SyncPending && !m.SyncFailed {
				// Automatic checks always consult Git's receipt. Manual sync is
				// the only force-immediate path; a clean launch must not fetch
				// merely because the first tick arrived.
				cmd = tea.Batch(cmd, m.startSync(false))
			}
		}
		return m, tea.Batch(cmd, tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) }))
	case ignoredMsg:
		if v.Err != nil {
			return m, nil
		}
		if v.Ignored && m.PendingWrites[v.ID] == v.Generation {
			delete(m.PendingWrites, v.ID)
			m.SyncPending = m.Dirty || m.SyncFailed || len(m.PendingWrites) > 0
			m.Message = termtext.Line(v.ID + " is ignored by Git and will not sync")
		}
		return m, nil
	case syncMsg:
		exitAfterSync := m.ExitAfterSync
		m.ExitAfterSync = false
		changedDuringSync := m.Dirty || m.WriteGeneration != m.SyncGeneration
		if v.err == nil && !v.skipped && !v.noOrigin {
			for id, generation := range m.PendingWrites {
				if generation <= m.SyncGeneration {
					delete(m.PendingWrites, id)
				}
			}
		}
		m.SyncRunning = false
		m.SyncCancel = nil
		if exitAfterSync && changedDuringSync {
			// The user can still type while the network worker runs. Do not
			// quit over bytes written after this sync's snapshot; leave the
			// editor in place and let the next explicit/idle attempt handle it.
			m.Message = "Exit canceled; edits made while syncing remain in the editor"
			return m, nil
		}
		if v.skipped {
			m.NextDue = time.Now().Add(v.dueAfter)
			if changedDuringSync {
				m.SyncPending = true
			}
			if exitAfterSync {
				m.ExitMessage = "Saved locally; sync deferred until the next due check"
				return m, tea.Quit
			}
			return m, nil
		}
		m.SyncFailed = v.err != nil
		m.SyncBlocked = errors.Is(v.err, syncgit.ErrConflict)
		if v.err != nil {
			m.SyncPending = true
			m.NextDue = time.Now().Add(m.originRetryDelay())
			m.Message = termtext.Line("Sync pending: " + v.err.Error())
			if exitAfterSync {
				m.ExitFailure = v.err
				m.ExitMessage = termtext.Line("Saved locally; sync failed: " + v.err.Error())
				return m, tea.Quit
			}
		} else if v.noOrigin {
			m.SyncPending = m.Dirty || len(m.PendingWrites) > 0
			m.SyncFailed = false
			m.SyncBlocked = false
			m.NextDue = time.Now().Add(m.originRetryDelay())
			if v.force {
				m.Message = "Local Git repo ready; add origin to enable sync"
			}
			if exitAfterSync {
				m.ExitMessage = "Saved locally; no Git origin is configured, so sync was deferred"
				return m, tea.Quit
			}
		} else {
			m.SyncPending = m.Dirty || len(m.PendingWrites) > 0
			m.NextDue = time.Time{}
			m.Message = "Synced with origin"
			if m.SyncPending {
				m.Message += "; local edits pending"
			}
			if e := m.refresh(); e != nil {
				m.Message = e.Error()
			}
			if exitAfterSync {
				if m.SyncPending {
					m.ExitMessage = "Saved locally; newer edits remain pending sync"
				} else {
					m.ExitMessage = "Saved and synced before exit"
				}
				return m, tea.Quit
			}
		}
		return m, nil
	case searchDueMsg:
		if v.Generation == m.SearchGeneration {
			rows := buildRowsForSelection(m.Notes, m.Query.Value(), m.selectedTagKey(), m.Expanded)
			m.applyRows(rows)
			m.SearchApplied = v.Generation
		}
		return m, nil
	case searchMsg:
		if v.Generation == m.SearchGeneration {
			m.applyRows(v.Rows)
			m.SearchApplied = v.Generation
		}
		return m, nil
	case tea.PasteMsg:
		if m.Overlay == "settings" {
			return m, m.settingsPaste(v)
		}
		if m.Overlay != "" {
			if m.Overlay == "new" && len(m.Fields) > 0 {
				field, cmd := m.Fields[m.Field].Update(v)
				m.Fields[m.Field] = field
				return m, cmd
			} else if m.Overlay == "tags" || m.Overlay == "find" || m.Overlay == "command" {
				prompt, cmd := m.Prompt.Update(v)
				m.Prompt = prompt
				return m, cmd
			}
			return m, nil
		}
		if m.Focus == "editor" && m.Editor != nil && (m.Editor.Mode == "INSERT" || m.Editor.Mode == "ENTRY") {
			if m.Editor.Paste(v.Content) {
				m.Dirty = true
				m.LastEdit = time.Now()
			}
		} else if m.Focus == "search" && m.SearchMode == "INPUT" {
			query, cmd := m.Query.Update(v)
			m.Query = query
			m.normalizeQueryInput()
			return m, tea.Batch(cmd, m.scheduleSearch())
		} else if m.Focus == "search" && m.QueryVim != nil && (m.QueryVim.Mode == "INSERT" || m.QueryVim.Mode == "ENTRY") {
			e := m.ensureQueryEditor()
			if e.Paste(v.Content) {
				m.syncQueryInput()
				return m, m.scheduleSearch()
			}
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(v)
	}
	return m, nil
}
func (m *Model) handleKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := keyName(k)
	// A pending literal quote bypasses all ordinary key bindings.
	if m.Quoted {
		m.Quoted = false
		if key == "esc" || key == "ctrl+c" {
			return m, nil
		}
		if m.Focus == "search" && m.Overlay == "" {
			q, _ := m.Query.Update(k)
			m.Query = q
			m.normalizeQueryInput()
			return m, m.scheduleSearch()
		} else if m.Focus == "editor" && m.Editor != nil && m.Overlay == "" {
			if m.Editor.Paste(k.Text) {
				m.Dirty = true
				m.LastEdit = time.Now()
			}
		}
		return m, nil
	}
	if key == "ctrl+g" {
		m.Leader = true
		return m, nil
	}
	if m.Leader {
		m.Leader = false
		if key == "esc" || key == "ctrl+c" {
			return m, nil
		}
		sequence := "ctrl+g " + key
		if actionForSequence(sequence) == "help" {
			return m, m.action("help")
		}
		if m.Overlay != "" {
			m.Message = "Close the dialog first"
			m.DialogMessage = termtext.Line(m.Message)
			if m.Settings != nil && m.hasOverlay("settings") {
				m.Settings.Error = m.Message
			}
			return m, nil
		}
		if action := actionForSequence(sequence); action != "" {
			return m, m.action(action)
		}
		m.Message = "Unknown Ctrl+G shortcut"
		return m, nil
	}
	if m.Overlay != "" {
		return m.handleOverlay(k)
	}
	if key == "ctrl+c" {
		m.Quoted = false
		m.NavPrefix = ""
		m.NavCount = 0
		if m.Focus == "editor" && m.Editor != nil {
			m.Editor.Escape()
		} else if m.Focus == "search" {
			m.leaveSearchInput()
		}
		return m, nil
	}
	entry := m.Focus == "search" && m.SearchMode == "INPUT" || m.Focus == "editor" && m.Editor != nil && (m.Editor.Mode == "INSERT" || m.Editor.Mode == "ENTRY")
	// After r, f, F, t or T the next key is a literal character, even / or :.
	replacing := m.Focus == "editor" && m.Editor != nil && m.Editor.AwaitingChar()
	if key == "?" && !entry && !replacing {
		return m, m.action(actionForSequence("?"))
	}
	if key == "ctrl+v" && entry {
		m.Quoted = true
		return m, nil
	}
	if key == "esc" {
		m.NavPrefix = ""
		m.NavCount = 0
		if m.Focus == "editor" && m.Editor != nil {
			m.Editor.Escape()
		} else if m.Focus == "search" {
			m.leaveSearchInput()
		} else {
			m.SelectedTag = "all"
			m.SelectedTagKey = allGroupKey
			m.rebuildRows()
		}
		return m, nil
	}
	if key == "tab" || key == "shift+tab" {
		if m.Focus == "editor" && m.Editor != nil && (m.Editor.Mode == "INSERT" || m.Editor.Mode == "ENTRY") {
			if key == "tab" {
				m.Editor.insert("\t")
				m.Dirty = true
				m.LastEdit = time.Now()
			} else {
				m.Message = "Esc, then Shift+Tab to move focus"
			}
			return m, nil
		}
		if e := m.cycle(key == "shift+tab"); e != nil {
			m.Message = e.Error()
		}
		return m, nil
	}
	if key == "ctrl+s" {
		return m, m.action(actionForSequence(key))
	}
	if key == "ctrl+o" && m.Focus == "editor" && m.Editor != nil && m.Flavor == "traditional" {
		return m, m.action(actionForSequence(key))
	}
	if key == "ctrl+q" {
		return m, m.action(actionForSequence(key))
	}
	if key == "/" && m.Focus == "search" {
		return m, m.action(actionForSequence(key))
	}
	if !entry && !replacing && key == ":" {
		return m, m.action(actionForSequence(key))
	}
	switch m.Focus {
	case "search":
		if m.SearchMode == "INPUT" {
			if key == "up" || key == "down" {
				m.stepResult(key == "down", 1)
				return m, nil
			}
			if key == "enter" {
				if m.SearchApplied != m.SearchGeneration {
					m.rebuildRows()
				}
				m.openSelected()
				return m, nil
			}
			q, cmd := m.Query.Update(k)
			m.Query = q
			m.normalizeQueryInput()
			return m, tea.Batch(cmd, m.scheduleSearch())
		}
		if m.listKey(key) {
			return m, nil
		}
		if key == "enter" {
			if m.SearchApplied != m.SearchGeneration {
				m.rebuildRows()
			}
			m.openSelected()
		} else {
			m.syncQueryEditor()
			if m.QueryVim.Flavor == "vim" && (key == "o" || key == "O") {
				// A global search is intentionally one line.  These Vim commands
				// would otherwise create a hidden newline in QueryVim.
				return m, nil
			}
			if m.NavCount > 0 {
				m.QueryVim.Count = m.NavCount
				m.NavCount = 0
			}
			m.QueryVim.Handle(k)
			m.syncQueryInput()
			if m.QueryVim.Mode == "INSERT" {
				m.SearchMode = "INPUT"
			}
			return m, m.scheduleSearch()
		}
	case "tree":
		if m.listKey(key) {
			return m, nil
		}
		if key == "enter" || key == "l" || key == "right" {
			m.openSelected()
		} else if key == "h" || key == "left" {
			m.collapseSelected()
		}
	case "editor":
		if m.Editor == nil {
			m.Message = "Open a note from the tree"
			return m, nil
		}
		if !replacing && (m.Editor.Mode == "NORMAL" || m.Editor.Mode == "COMMAND") {
			if key == "/" {
				m.find()
				return m, nil
			}
			if key == "n" {
				m.match(true)
				return m, nil
			}
			if key == "N" {
				m.match(false)
				return m, nil
			}
			if key == "*" || key == "#" {
				m.searchWord(key == "*")
				return m, nil
			}
		}
		rev := m.Editor.Revision()
		m.Editor.Handle(k)
		if m.Editor.Revision() != rev {
			m.Dirty = true
			m.LastEdit = time.Now()
		}
	}
	return m, nil
}
func (m *Model) stepResult(down bool, count int) {
	for count > 0 {
		next := m.Selected
		for {
			if down {
				next++
			} else {
				next--
			}
			if next < 0 || next >= len(m.Rows) {
				return
			}
			if !m.Rows[next].Root {
				m.Selected = next
				break
			}
		}
		count--
	}
}
func (m *Model) jumpResult(last bool) {
	if last {
		for i := len(m.Rows) - 1; i >= 0; i-- {
			if !m.Rows[i].Root {
				m.Selected = i
				return
			}
		}
		return
	}
	for i, row := range m.Rows {
		if !row.Root {
			m.Selected = i
			return
		}
	}
}
func (m *Model) listKey(key string) bool {
	if m.NavPrefix == "g" {
		m.NavPrefix = ""
		if key == "g" {
			if m.Focus == "search" {
				m.jumpResult(false)
			} else {
				m.Selected = 0
			}
			m.NavCount = 0
			return true
		}
	}
	if key == "g" {
		m.NavPrefix = "g"
		return true
	}
	if len(key) == 1 && key[0] >= '1' && key[0] <= '9' || m.NavCount > 0 && key == "0" {
		m.NavCount = min(9999, m.NavCount*10+int(key[0]-'0'))
		return true
	}
	hadCount := m.NavCount > 0
	count := max(1, m.NavCount)
	m.NavCount = 0
	switch key {
	case "j", "down", "ctrl+f", "ctrl+d":
		if key == "ctrl+f" {
			count *= max(1, m.Height-10)
		} else if key == "ctrl+d" {
			count *= max(1, (m.Height-10)/2)
		}
		if m.Focus == "search" {
			m.stepResult(true, count)
		} else {
			m.Selected = min(max(0, len(m.Rows)-1), m.Selected+count)
		}
		return true
	case "k", "up", "ctrl+b", "ctrl+u":
		if key == "ctrl+b" {
			count *= max(1, m.Height-10)
		} else if key == "ctrl+u" {
			count *= max(1, (m.Height-10)/2)
		}
		if m.Focus == "search" {
			m.stepResult(false, count)
		} else {
			m.Selected = max(0, m.Selected-count)
		}
		return true
	case "G":
		if m.Focus == "search" {
			m.jumpResult(true)
		} else {
			m.Selected = max(0, len(m.Rows)-1)
		}
		return true
	}
	if m.Focus == "search" && hadCount {
		m.NavCount = count
	}
	return false
}
func (m *Model) openSelected() {
	if len(m.Rows) == 0 {
		return
	}
	r := m.Rows[m.Selected]
	if r.Root {
		m.SelectedTag = r.Tag
		m.SelectedTagKey = r.Key
		m.Expanded[r.Key] = true
		m.rebuildRows()
		return
	}
	if e := m.open(r.ID); e != nil {
		m.Message = e.Error()
	} else {
		m.focus("editor")
	}
}
func (m *Model) collapseSelected() {
	if len(m.Rows) == 0 {
		return
	}
	r := m.Rows[m.Selected]
	if !r.Root {
		for i, row := range m.Rows {
			if row.Root && row.Key == r.Key {
				m.Selected = i
				return
			}
		}
	}
	if m.Expanded[r.Key] {
		m.Expanded[r.Key] = false
		m.rebuildRows()
	} else {
		m.SelectedTag = "all"
		m.SelectedTagKey = allGroupKey
		m.rebuildRows()
	}
}
func (m *Model) handleOverlay(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.Overlay == "settings" {
		return m, m.settingsKey(k)
	}
	key := keyName(k)
	if key == "esc" || key == "ctrl+c" {
		if m.Overlay == "choose" {
			return m, tea.Quit
		}
		m.closeOverlay()
		return m, nil
	}
	if key == "?" && m.Overlay != "help" && m.Overlay != "new" && m.Overlay != "tags" && m.Overlay != "find" && m.Overlay != "command" {
		return m, m.action("help")
	}
	switch m.Overlay {
	case "choose":
		if key == "j" || key == "down" {
			m.Field = 1
		} else if key == "k" || key == "up" {
			m.Field = 0
		} else if key == "enter" {
			if m.Field == 1 {
				m.choose("traditional")
			} else {
				m.choose("vim")
			}
		}
	case "help":
		if key == "enter" || key == "?" {
			m.closeOverlay()
		} else if key == "j" || key == "down" {
			m.HelpOffset++
		} else if key == "k" || key == "up" {
			m.HelpOffset = max(0, m.HelpOffset-1)
		} else if key == "ctrl+f" {
			m.HelpOffset += max(1, m.Height-10)
		} else if key == "ctrl+b" {
			m.HelpOffset = max(0, m.HelpOffset-max(1, m.Height-10))
		} else if key == "G" {
			m.HelpOffset = len(helpLines(m))
		} else if key == "g" {
			m.HelpOffset = 0
		}
	case "warnings":
		window := max(5, m.Height-10)
		switch key {
		case "enter":
			m.closeOverlay()
		case "j", "down":
			m.ScanOffset = min(m.ScanOffset+1, max(0, len(m.ScanIssues)-window))
		case "k", "up":
			m.ScanOffset = max(0, m.ScanOffset-1)
		case "ctrl+f":
			m.ScanOffset = min(m.ScanOffset+window, max(0, len(m.ScanIssues)-window))
		case "ctrl+b":
			m.ScanOffset = max(0, m.ScanOffset-window)
		case "G":
			m.ScanOffset = max(0, len(m.ScanIssues)-window)
		case "g":
			m.ScanOffset = 0
		}
	case "conflict":
		if key == "r" {
			n, e := m.Store.Read(m.Context, m.Active.ID)
			if e != nil {
				m.DialogMessage = termtext.Line(e.Error())
			} else if e = m.replaceActive(n); e != nil {
				m.DialogMessage = termtext.Line(e.Error())
			} else {
				m.closeOverlay()
			}
		} else if key == "c" {
			if e := m.saveCopy(); e != nil {
				return m, nil
			}
		} else if key == "x" || key == "q" {
			if e := m.saveCopyAndQuit(); e != nil {
				return m, nil
			} else {
				return m, tea.Quit
			}
		}
	case "save-error":
		if key == "x" || key == "q" {
			if e := m.saveCopyAndQuit(); e != nil {
				return m, nil
			} else {
				return m, tea.Quit
			}
		} else if key == "r" {
			if e := m.save(); e != nil {
				m.Message = termtext.Line(e.Error())
			} else {
				m.closeOverlay()
			}
		}
	case "new":
		if key == "tab" || key == "shift+tab" {
			m.Fields[m.Field].Blur()
			if key == "tab" {
				m.Field = (m.Field + 1) % 3
			} else {
				m.Field = (m.Field + 2) % 3
			}
			m.Fields[m.Field].Focus()
			return m, nil
		}
		if key == "enter" {
			if m.Field < 2 {
				m.Fields[m.Field].Blur()
				m.Field++
				m.Fields[m.Field].Focus()
				return m, nil
			}
			title := m.Fields[0].Value()
			cat := m.Fields[1].Value()
			tags := strings.Fields(m.Fields[2].Value())
			ctx, cancel := m.writeContext()
			n, e := m.Store.Create(ctx, notebook.NewOptions{Title: title, Category: cat, Tags: tags})
			cancel()
			if e != nil {
				m.Message = termtext.Line(e.Error())
				m.DialogMessage = m.Message
				return m, nil
			}
			m.markChanged(n.ID)
			m.closeOverlay()
			if e = m.refresh(); e != nil {
				m.Message = e.Error()
			}
			if e = m.open(n.ID); e != nil {
				m.Message = e.Error()
			} else {
				m.focus("editor")
			}
			return m, nil
		}
		field, cmd := m.Fields[m.Field].Update(k)
		m.Fields[m.Field] = field
		return m, cmd
	case "tags", "confirm-tags":
		if m.Overlay == "confirm-tags" {
			if key == "enter" {
				if m.applyTags() {
					m.closeOverlay()
				}
			}
			return m, nil
		}
		if key == "enter" {
			_, removed, err := notebook.ReplaceTags(m.Active.Content, strings.Fields(m.Prompt.Value()))
			if err != nil {
				m.Message = termtext.Line(err.Error())
				m.DialogMessage = m.Message
				return m, nil
			}
			if len(removed) > 0 {
				m.Overlay = "confirm-tags"
				m.TagPreview = tagRemovalPreview(m.Active.Content, removed)
				m.Message = ""
				m.DialogMessage = ""
				return m, nil
			}
			if m.applyTags() {
				m.closeOverlay()
			}
			return m, nil
		}
		p, cmd := m.Prompt.Update(k)
		m.Prompt = p
		return m, cmd
	case "find":
		if key == "enter" {
			m.NoteSearch, m.NoteSearchWord = m.Prompt.Value(), false
			m.closeOverlay()
			m.focus("editor")
			if m.Editor != nil {
				m.Editor.Escape()
			}
			m.match(true)
			return m, nil
		}
		p, cmd := m.Prompt.Update(k)
		m.Prompt = p
		return m, cmd
	case "command":
		if key == "tab" {
			prefix := strings.TrimSpace(strings.TrimPrefix(m.Prompt.Value(), ":"))
			matches := []string{}
			for _, b := range bindings {
				for _, alias := range b.Commands {
					if strings.HasPrefix(alias, prefix) && !slices.Contains(matches, alias) {
						matches = append(matches, alias)
					}
				}
			}
			if len(matches) == 1 {
				m.Prompt.SetValue(matches[0])
			} else if len(matches) > 1 {
				m.DialogMessage = termtext.Line("Commands: " + strings.Join(matches, ", "))
			}
			return m, nil
		}
		if key == "enter" {
			name := strings.TrimSpace(strings.TrimPrefix(m.Prompt.Value(), ":"))
			if name == "$" {
				m.closeOverlay()
				m.gotoLine(0)
				return m, nil
			}
			if line, err := strconv.Atoi(name); err == nil {
				m.closeOverlay()
				m.gotoLine(max(1, line))
				return m, nil
			}
			if a := actionForCommand(name); a != "" {
				m.closeOverlay()
				return m, m.action(a)
			}
			m.DialogMessage = termtext.Line("Unknown command: " + name)
			return m, nil
		}
		p, cmd := m.Prompt.Update(k)
		m.Prompt = p
		return m, cmd
	}
	return m, nil
}
func tagRemovalPreview(content []byte, removed []string) string {
	want := map[string]bool{}
	for _, tag := range removed {
		want[tag] = true
	}
	lines := []string{fmt.Sprintf("Remove %s?", strings.Join(removed, ", "))}
	occurrences := 0
	managedStart, managedEnd, hasManaged := notebook.ManagedTagRange(content)
	for _, span := range notebook.TagSpans(content) {
		if !want[span.Tag] {
			continue
		}
		occurrences++
		if occurrences > 5 {
			continue
		}
		lineNo := bytes.Count(content[:span.Start], []byte("\n")) + 1
		start := bytes.LastIndexByte(content[:span.Start], '\n') + 1
		end := len(content)
		if next := bytes.IndexByte(content[span.End:], '\n'); next >= 0 {
			end = span.End + next
		}
		preview := termtext.Line(strings.TrimSpace(string(content[start:end])))
		kind := "prose: remove #"
		if hasManaged && span.Start >= managedStart && span.End <= managedEnd {
			kind = "managed: remove token"
		}
		lines = append(lines, fmt.Sprintf("line %d (%s): %s", lineNo, kind, clipText(preview, 55)))
	}
	if occurrences > 5 {
		lines = append(lines, fmt.Sprintf("...and %d more occurrences", occurrences-5))
	}
	lines = append(lines, "Enter applies · Esc keeps the note unchanged")
	return strings.Join(lines, "\n")
}
func remapEditorPosition(before, after []rune, pos int) int {
	sharedStart := 0
	for sharedStart < len(before) && sharedStart < len(after) && before[sharedStart] == after[sharedStart] {
		sharedStart++
	}
	sharedEnd := 0
	for sharedEnd < len(before)-sharedStart && sharedEnd < len(after)-sharedStart && before[len(before)-1-sharedEnd] == after[len(after)-1-sharedEnd] {
		sharedEnd++
	}
	if pos < sharedStart {
		return pos
	}
	if pos >= len(before)-sharedEnd {
		return min(len(after), pos+len(after)-len(before))
	}
	return sharedStart
}
func editorAfterTagEdit(previous *Editor, content string, width, height int) *Editor {
	next := NewEditor(previous.Flavor, content)
	next.Mode = previous.Mode
	next.Pos = next.clampPos(remapEditorPosition(previous.Text, next.Text, previous.Pos))
	next.VisualStart = next.clampPos(remapEditorPosition(previous.Text, next.Text, previous.VisualStart))
	next.SelectionStart = next.clampPos(remapEditorPosition(previous.Text, next.Text, previous.SelectionStart))
	next.Selecting = previous.Selecting
	next.Register, next.RegisterLine, next.CutBuffer = previous.Register, previous.RegisterLine, previous.CutBuffer
	next.Undo = append(next.Undo, previous.Undo...)
	if (previous.Mode == "INSERT" || previous.Mode == "ENTRY") && previous.insertBase.Text != previous.Value() {
		next.Undo = append(next.Undo, previous.insertBase)
	}
	next.Undo = append(next.Undo, previous.snapshot())
	if len(next.Undo) > 200 {
		next.Undo = next.Undo[len(next.Undo)-200:]
	}
	if next.Mode == "INSERT" || next.Mode == "ENTRY" {
		next.insertBase = next.snapshot()
		next.insertStart = next.insertBase
	}
	next.SetSize(width, height)
	return &next
}
func (m *Model) applyTags() bool {
	if m.Active == nil {
		return false
	}
	b, _, e := notebook.ReplaceTags(m.Active.Content, strings.Fields(m.Prompt.Value()))
	if e != nil {
		m.Message = termtext.Line(e.Error())
		m.DialogMessage = m.Message
		return false
	}
	changed := !bytes.Equal(b, m.Active.Content)
	ctx, cancel := m.writeContext()
	defer cancel()
	if e = m.Store.Save(ctx, m.Active.ID, m.Saved, b); e != nil {
		m.Message = termtext.Line(e.Error())
		m.DialogMessage = m.Message
		return false
	}
	if !changed {
		return true
	}
	m.markChanged(m.Active.ID)
	n, e := m.Store.Read(m.Context, m.Active.ID)
	if e != nil {
		m.Message = termtext.Line(e.Error())
		m.DialogMessage = m.Message
		return false
	}
	m.Active = &n
	m.upsertNoteSnapshot(n)
	w, h := m.layout().editorSize()
	m.Editor = editorAfterTagEdit(m.Editor, string(n.Content), w, h)
	m.Saved = n.Revision()
	m.Dirty = false
	return true
}
