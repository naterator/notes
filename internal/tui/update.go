//go:build !plan9

package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	model, cmd := m.update(msg)
	return model, tea.Batch(cmd, m.updatePaneTransition(msg), m.queueMarkdownCompile())
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case leaderPopupDue:
		if m.Leader && uint64(v) == m.leaderGeneration {
			m.leaderPopup = true
		}
		return m, nil
	case markdownCompiled:
		m.markdownCompiling = false
		if m.Editor == v.editor && m.Editor.Revision() == v.preview.revision {
			m.Editor.markdown = v.preview
		}
		return m, nil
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
	case clipboardCopyDone:
		if v.err != nil {
			m.Message = "Clipboard: " + termtext.Line(v.err.Error())
		}
		return m, nil
	case clipboardPasteDone:
		return m, m.applyClipboardRegister(v)
	case externalLinkDone:
		if v.err != nil {
			m.Message = "Could not open link: " + termtext.Line(v.err.Error())
		}
		return m, nil
	case tea.WindowSizeMsg:
		m.Width, m.Height = v.Width, v.Height
		m.Prompt.SetWidth(max(20, v.Width-12))
		if m.Settings != nil {
			m.Settings.Input.SetWidth(max(10, min(v.Width-12, 84)))
			m.Settings.Filter.SetWidth(max(10, min(v.Width-26, 70)))
		}
		if m.logoPhase == logoUploading || m.logoPhase == logoVisible {
			return m, tea.Raw(requestCellSize) // A font size change resizes cells.
		}
		return m, nil
	case notebookWriteDone:
		cmd := m.finishNotebookWrite(v)
		if m.afterWriteDiscard != nil && m.notebookWrite == nil {
			discard := m.afterWriteDiscard
			m.afterWriteDiscard = nil
			return m, tea.Batch(cmd, discard())
		}
		return m, cmd
	case tickMsg:
		now := time.Time(v)
		cmd := m.maybeAutosave(now)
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
			cmd = tea.Batch(cmd, tea.Batch(commands...))
		}
		if m.Config.Git.AutoSync && m.Overlay == "" && m.notebookWrite == nil && !m.SyncRunning && !m.SyncBlocked && !now.Before(m.NextDue) {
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
		if cmd := m.finishSync(v); cmd != nil {
			return m, cmd
		}
		return m, m.advanceNotebookWrite(time.Now())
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
		if m.afterWriteDiscard != nil || m.notebookWriteOwnsDialog() {
			return m, nil
		}
		if m.Overlay == "settings" {
			return m, m.settingsPaste(v)
		}
		if m.Overlay != "" {
			if m.Overlay == "new" && len(m.Fields) > 0 {
				field, cmd := m.Fields[m.Field].Update(v)
				m.Fields[m.Field] = field
				return m, cmd
			} else if m.Overlay == "command" {
				return m, m.updateCommandFilter(v)
			} else if m.Overlay == "find" {
				return m, m.updateNoteSearchInput(v)
			} else if m.Overlay == "tags" {
				prompt, cmd := m.Prompt.Update(v)
				m.Prompt = prompt
				return m, cmd
			}
			return m, nil
		}
		if m.Focus == "editor" && m.Editor != nil && (m.Editor.Mode == "INSERT" || m.Editor.Mode == "ENTRY" || m.Editor.Mode == "REPLACE") {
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
func (m *Model) finishSync(v syncMsg) tea.Cmd {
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
		return nil
	}
	if v.skipped {
		m.NextDue = time.Now().Add(v.dueAfter)
		if changedDuringSync {
			m.SyncPending = true
		}
		if exitAfterSync {
			m.ExitMessage = "Saved locally; sync deferred until the next due check"
			return tea.Quit
		}
		return nil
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
			return tea.Quit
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
			return tea.Quit
		}
	} else {
		m.SyncPending = m.Dirty || len(m.PendingWrites) > 0
		m.NextDue = time.Time{}
		m.lastSyncSuccess = time.Now()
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
			return tea.Quit
		}
	}
	return nil
}

func (m *Model) handleKey(k tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.afterWriteDiscard != nil {
		return m, nil
	}
	key := keyName(k)
	if key == "ctrl+c" && !m.Quoted && m.cancelNotebookWrite() {
		return m, nil
	}
	if m.notebookWriteOwnsDialog() {
		if key == "esc" {
			m.cancelNotebookWrite()
		}
		return m, nil
	}
	// A pending literal quote bypasses all ordinary key bindings.
	if m.Quoted {
		vimLiteral := m.quotedVim
		m.Quoted, m.quotedVim = false, false
		if !vimLiteral && (key == "esc" || key == "ctrl+c") {
			return m, nil
		}
		if m.Focus == "search" && m.Overlay == "" {
			q, _ := m.Query.Update(k)
			m.Query = q
			m.normalizeQueryInput()
			return m, m.scheduleSearch()
		} else if m.Focus == "editor" && m.Editor != nil && m.Overlay == "" {
			text := k.Text
			if vimLiteral {
				text = vimLiteralText(k)
			}
			if m.Editor.Paste(text) {
				m.Dirty = true
				m.LastEdit = time.Now()
			}
		}
		return m, nil
	}
	if key == "ctrl+g" || !m.Leader && m.leaderForKey(key) {
		return m, m.startLeader(key)
	}
	if m.Leader {
		return m, m.resolveLeaderKey(key)
	}
	if key == "ctrl+z" {
		return m, tea.Suspend
	}
	if key == "ctrl+p" && m.Flavor == "traditional" && m.Overlay != "command" {
		if m.Overlay != "settings" || m.Settings == nil || settingsAction(m.Settings, key) != "previous" {
			return m, m.action("command")
		}
	}
	if m.Overlay != "" {
		return m.handleOverlay(k)
	}
	if m.windowPending {
		return m, m.resolveWindowKey(key)
	}
	if key == "ctrl+w" && m.canStartWindowCommand() {
		if m.Focus == "editor" && m.Editor != nil && m.Editor.inVisual() {
			m.Editor.Escape()
		}
		m.windowPending = true
		return m, nil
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
	entry := m.Focus == "search" && m.SearchMode == "INPUT" || m.Focus == "editor" && m.Editor != nil && (m.Editor.Mode == "INSERT" || m.Editor.Mode == "ENTRY" || m.Editor.Mode == "REPLACE")
	// After r, f, F, t or T the next key is a literal character, even / or :.
	replacing := m.Focus == "editor" && m.Editor != nil && (m.Editor.AwaitingChar() || m.Editor.registers.selecting)
	if m.Focus == "search" && !entry && m.QueryVim != nil {
		replacing = m.QueryVim.AwaitingChar()
	}
	if m.Focus == "editor" && m.Editor != nil && m.Editor.Flavor == "vim" && m.Editor.Mode == "NORMAL" {
		if m.Editor.Prefix == "g" && (key == "f" || key == "x") {
			m.Editor.Prefix, m.Editor.Count = "", 0
			target := m.Editor.linkAtCursor()
			if key == "f" {
				return m, m.followNoteLink(target)
			}
			return m, m.followExternalLink(target)
		}
		if m.Editor.Prefix == "Z" && key != "esc" {
			m.Editor.Prefix, m.Editor.Count = "", 0
			switch key {
			case "Z":
				return m, m.exQuit(false, true)
			case "Q":
				return m, m.exQuit(true, false)
			default:
				return m, nil
			}
		}
		if m.Editor.Prefix == "" && key == "Z" && !replacing {
			m.Editor.Prefix = "Z"
			return m, nil
		}
	}
	if key == "?" && !entry && !replacing {
		if m.Focus == "editor" && m.Editor != nil && m.Editor.Flavor == "vim" && m.Editor.Mode == "NORMAL" {
			m.find(searchBackward)
			return m, nil
		}
		return m, m.action(actionForSequence("?"))
	}
	if entry && (key == "ctrl+v" || key == "ctrl+q" && m.Focus == "editor" && m.Flavor == "vim") {
		m.Quoted = true
		m.quotedVim = m.Focus == "editor" && m.Flavor == "vim"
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
		if m.Focus == "editor" && m.Editor != nil && (m.Editor.Mode == "INSERT" || m.Editor.Mode == "ENTRY" || m.Editor.Mode == "REPLACE") {
			if key == "tab" {
				if m.Editor.Paste("\t") {
					m.Dirty = true
					m.LastEdit = time.Now()
				}
			} else {
				m.Message = "Esc, then Shift+Tab to move focus"
			}
			return m, nil
		}
		return m, m.cycle(key == "shift+tab")
	}
	if key == "ctrl+s" {
		return m, m.action(actionForSequence(key))
	}
	if key == "ctrl+o" && m.Focus == "editor" && m.Editor != nil && m.Flavor == "traditional" {
		return m, m.action(actionForSequence(key))
	}
	if key == "ctrl+q" && m.Flavor == "traditional" {
		return m, m.action(actionForSequence(key))
	}
	if key == "/" && m.Focus == "search" {
		return m, m.action(actionForSequence(key))
	}
	if !entry && !replacing && key == ":" {
		m.openCommandPalette(":")
		return m, nil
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
				return m, m.openSelected()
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
			return m, m.openSelected()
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
			return m, m.openSelected()
		} else if key == "h" || key == "left" {
			m.collapseSelected()
		}
	case "editor":
		if m.Editor == nil {
			m.Message = "Open a note from the tree"
			return m, nil
		}
		if m.wantsClipboardPut(key) {
			return m, m.readClipboardRegister(k)
		}
		if !replacing && (m.Editor.Mode == "NORMAL" || m.Editor.Mode == "COMMAND") {
			switch key {
			case "/":
				m.find(searchForward)
				return m, nil
			case "n", "N":
				m.match(repeatSearchDirection(m.noteSearchDirection, key == "n"))
				return m, nil
			case "*":
				m.searchWord(searchForward)
				return m, nil
			case "#":
				m.searchWord(searchBackward)
				return m, nil
			}
		}
		rev := m.Editor.Revision()
		m.Editor.Handle(k)
		if m.Editor.Revision() != rev {
			m.Dirty = true
			m.LastEdit = time.Now()
		}
		return m, m.flushClipboardYank()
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
func (m *Model) openSelected() tea.Cmd {
	if len(m.Rows) == 0 {
		return nil
	}
	r := m.Rows[m.Selected]
	if r.Root {
		m.SelectedTag = r.Tag
		m.SelectedTagKey = r.Key
		m.Expanded[r.Key] = true
		m.rebuildRows()
		return nil
	}
	return m.openAfterSave(r.ID)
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
	if m.Overlay == "substitute" {
		return m, m.substitutionKey(key)
	}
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
		} else if key == "ctrl+x" {
			if e := m.saveCopyAndQuit(); e != nil {
				return m, nil
			} else {
				return m, tea.Quit
			}
		}
	case "save-error":
		if key == "ctrl+x" {
			if e := m.saveCopyAndQuit(); e != nil {
				return m, nil
			} else {
				return m, tea.Quit
			}
		} else if key == "r" {
			return m, m.afterSave("retry save", func() tea.Cmd {
				if m.Overlay == "save-error" {
					m.closeOverlay()
				}
				return nil
			})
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
			return m, m.createNote(notebook.NewOptions{
				Title:    m.Fields[0].Value(),
				Category: m.Fields[1].Value(),
				Tags:     strings.Fields(m.Fields[2].Value()),
			})
		}
		field, cmd := m.Fields[m.Field].Update(k)
		m.Fields[m.Field] = field
		return m, cmd
	case "tags", "confirm-tags":
		if m.Overlay == "confirm-tags" {
			if key == "enter" {
				return m, m.applyTags()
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
			return m, m.applyTags()
		}
		p, cmd := m.Prompt.Update(k)
		m.Prompt = p
		return m, cmd
	case "find":
		return m, m.noteSearchKey(k)
	case "command":
		return m, m.commandPaletteKey(k)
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
func (m *Model) applyTags() tea.Cmd {
	if m.Active == nil {
		return nil
	}
	content, _, err := notebook.ReplaceTags(m.Active.Content, strings.Fields(m.Prompt.Value()))
	if err != nil {
		m.showNotebookWriteNotice(err.Error(), m.Overlay)
		return nil
	}
	store, id, expected := m.Store, m.Active.ID, m.Saved
	return m.queueNotebookWrite(notebookAction{
		label: "apply tags to " + termtext.Line(id),
		mutate: func(ctx context.Context) notebookWriteResult {
			return writeNoteContent(ctx, store, id, expected, content)
		},
		finish: func(note notebook.Note) tea.Cmd {
			if revision := note.Revision(); revision != m.Saved {
				m.Active = &note
				w, h := m.layout().editorSize()
				m.Editor = editorAfterTagEdit(m.Editor, string(note.Content), w, h)
				m.Saved = revision
			}
			m.closeOverlay()
			return nil
		},
	})
}
