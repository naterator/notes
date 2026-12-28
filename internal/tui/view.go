//go:build !plan9

package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/naterator/notes/internal/config"
	"github.com/naterator/notes/internal/syncgit"
	"github.com/naterator/notes/internal/termtext"
	"github.com/naterator/notes/pkg/notebook"
)

func (m *Model) panel(title, body string, width, height int, focused bool) string {
	background := m.fieldBackground()
	content := "\n" + m.paneTitle(title, width-4, focused, background) + "\n\n" + body
	return m.paddedBlock(content, width, height, background)
}

// Give the braces and their inactive spaces the same display width.
func focusLabel(label string, focused bool) string {
	if focused {
		return "{" + label + "}"
	}
	return " " + label + " "
}

func (m *Model) paneTitle(title string, width int, focused bool, background string) string {
	return m.paneTitleAt(title, width, focused, background, 1)
}

func (m *Model) paneTitleAt(title string, width int, focused bool, background string, brightness float64) string {
	title = termtext.Line(title)
	style := m.paneStyle(m.palette().Text, background, brightness)
	if m.colored() {
		style = style.Bold(true)
	}
	if focused && m.fixedColor() {
		style = style.Foreground(m.paneColor(m.palette().Accent, brightness, false))
	}
	return style.Render(focusLabel(clipText(title, width-2), focused))
}

func (m *Model) block(content string, width, height int, background string) string {
	return m.blockAt(content, width, height, background, 1)
}

func (m *Model) blockAt(content string, width, height int, background string, brightness float64) string {
	if !m.colored() {
		content = ansi.Strip(content)
	} else if base := m.paneResetStyle(background, brightness); base != "" {
		// Nested widgets reset SGR after their text. Restore this pane's
		// colors (and transient brightness) so subsequent spaces do not expose
		// the terminal background or pop back to full brightness.
		content = strings.NewReplacer(ansi.ResetStyle, ansi.ResetStyle+base, "\x1b[0m", "\x1b[0m"+base).Replace(content)
	}
	lines := strings.Split(content, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i := range lines {
		lines[i] = clipText(lines[i], width)
	}
	return m.paneStyle(m.palette().Text, background, brightness).Width(width).Height(height).Render(strings.Join(lines, "\n"))
}

// protectTrailingBackground keeps the final cell of each colored frame
// non-blank. Some terminals (notably Apple Terminal) ignore the current
// background while processing EL (Erase Line), so the renderer's normal
// trailing-space optimization can leave the terminal's default background in
// place. A non-breaking space has the same visual width as a space but makes
// the cell ineligible for that optimization; the renderer then writes the
// styled blank cells explicitly. The outer frame always reserves a trailing
// space, so replacing that literal byte preserves every existing SGR span.
func (m *Model) protectTrailingBackground(content string) string {
	if !m.fixedColor() {
		return content
	}
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if last := strings.LastIndexByte(line, ' '); last >= 0 {
			lines[i] = line[:last] + "\u00a0" + line[last+1:]
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Model) paddedBlock(content string, width, height int, background string) string {
	return m.paddedBlockAt(content, width, height, background, 1)
}

func (m *Model) paddedBlockAt(content string, width, height int, background string, brightness float64) string {
	lines := strings.Split(content, "\n")
	for i := range lines {
		lines[i] = "  " + clipText(lines[i], width-4) + "  "
	}
	return m.blockAt(strings.Join(lines, "\n"), width, height, background, brightness)
}

func inputRenderCopy(input *textinput.Model, width int) textinput.Model {
	// Bubbles' text input keeps its width and horizontal viewport on the
	// widget. Render a copy so a frame calculation cannot change the model's
	// cursor geometry merely because a pane was painted at a different width.
	render := *input
	// The widget's width excludes its prompt and cursor cell.
	width = max(1, width-lipgloss.Width(render.Prompt)-1)
	if render.Width() != width {
		pos := render.Position()
		render.SetWidth(width)
		// SetWidth alone leaves the widget's horizontal viewport unchanged.
		render.CursorStart()
		render.SetCursor(pos)
	}
	return render
}

func inputView(input *textinput.Model, width int) string {
	return safeInputView(inputRenderCopy(input, width))
}

// Render a copy so showing an unusual setting or query preserves its actual value.
func safeInputView(input textinput.Model) string {
	value := input.Value()
	if clean := termtext.Line(value); clean != value {
		pos := input.Position()
		input.SetValue(clean)
		input.SetCursor(pos)
	}
	return input.View()
}

func clipText(value string, width int) string {
	if lipgloss.Width(value) <= width {
		return value
	}
	return ansi.Truncate(value, max(0, width), "…")
}
func (m *Model) treeView(height, width int, level float64) string {
	if len(m.Rows) == 0 {
		return "(no notes)"
	}
	start, end := m.treeViewport(height)
	first, last, selecting := m.treeSelectionRange()
	lines := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		r := m.Rows[i]
		prefix := "  "
		if i == m.Selected {
			prefix = "› "
		}
		if m.Active != nil && r.ID == m.Active.ID {
			prefix = "● "
			if i == m.Selected {
				prefix = "◆ "
			}
		}
		selected := selecting && !r.Root && i >= first && i <= last
		if selected && !m.colored() {
			prefix = "* "
		}
		line := prefix + termtext.Line(r.Label)
		if r.Root {
			line = treeRootLine(prefix, termtext.Line(r.Label), width)
		}
		line = clipText(line, width)
		if i == m.Selected || selected {
			line = m.selectedPaneStyle(level).Width(width).Render(line)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// treeRootLine reserves the final count column before clipping a long tag
// label. Counts stay visible in the compact sidebar while the label absorbs
// truncation and preserves the tree's current prefix and indentation.
func treeRootLine(prefix, label string, width int) string {
	countStart := strings.LastIndex(label, " (")
	if countStart < 0 || !strings.HasSuffix(label, ")") {
		return prefix + label
	}
	name, count := label[:countStart], label[countStart+1:]
	countWidth := lipgloss.Width(count)
	available := max(1, width-lipgloss.Width(prefix)-countWidth-1)
	name = clipText(name, available)
	padding := max(1, width-lipgloss.Width(prefix)-lipgloss.Width(name)-countWidth)
	return prefix + name + strings.Repeat(" ", padding) + count
}
func (m *Model) overlayView() string {
	width := max(40, min(m.Width-4, 90))
	inner := width - 4
	title, body := "", ""
	switch m.Overlay {
	case "settings":
		return m.settingsView()
	case "choose":
		title = "Choose editor keys"
		markV, markT := "› ", "  "
		if m.Field == 1 {
			markV, markT = "  ", "› "
		}
		body = markV + "Vim (default)\n" + markT + "Traditional (nano-like)\n\n↑/↓ or j/k · Enter select · Esc quit"
		if m.DialogMessage != "" {
			body += "\n\n" + termtext.Line(m.DialogMessage)
		}
	case "help":
		return m.shortcutOverlayView()
	case "warnings":
		lines := scanWarningLines(m.ScanIssues)
		window := max(5, m.Height-10)
		offset := min(max(0, m.ScanOffset), max(0, len(lines)-window))
		end := min(len(lines), offset+window)
		title = fmt.Sprintf("Scan warnings (%d-%d/%d)", offset+1, end, len(lines))
		body = strings.Join(lines[offset:end], "\n") + "\n\nEsc close · j/k scroll · Ctrl+F/B page"
	case "new":
		title = "New note"
		for i, f := range m.Fields {
			label := focusLabel(f.Placeholder, i == m.Field) + " "
			field := f
			field.SetVirtualCursor(!m.realCursor || (i == m.Field && m.notebookWriteOwnsDialog()))
			m.styleInput(&field, m.panelBackground())
			body += label + inputView(&field, inner-lipgloss.Width(label)) + "\n"
		}
		body += "\nTab next field · Enter advance/create · Esc cancel"
		if m.DialogMessage != "" {
			body += "\n\n" + termtext.Line(m.DialogMessage)
		}
	case "tags":
		title = "Edit tags"
		prompt := m.Prompt
		prompt.SetVirtualCursor(!m.realCursor || m.notebookWriteOwnsDialog())
		m.styleInput(&prompt, m.panelBackground())
		body = "Tags: " + inputView(&prompt, inner-6) + "\n\nSpace-separated tags · Enter apply · Esc cancel"
		if m.DialogMessage != "" {
			body += "\n\n" + termtext.Line(m.DialogMessage)
		}
	case duplicateOverlay:
		title = "Duplicate note"
		prompt := m.Prompt
		prompt.Prompt = ""
		prompt.Placeholder = ""
		prompt.SetVirtualCursor(!m.realCursor || m.notebookWriteOwnsDialog())
		m.styleInput(&prompt, m.panelBackground())
		body = duplicateTitleLabel + inputView(&prompt, inner-lipgloss.Width(duplicateTitleLabel)) + "\n\nEnter create copy · Esc cancel"
		if m.DialogMessage != "" {
			body += "\n\n" + termtext.Line(m.DialogMessage)
		}
	case "note-batch":
		title, body = m.treeBatchView(inner)
	case "confirm-tags":
		title = "Confirm tag changes"
		body = m.TagPreview
		if m.DialogMessage != "" {
			body += "\n" + termtext.Line(m.DialogMessage)
		}
	case "command":
		return m.commandPaletteView()
	case "conflict":
		title = "Note changed outside Notes"
		body = termtext.Line(m.DialogMessage) + "\n\nr reload disk · c save recovery draft\nCtrl+X save draft and exit · Esc keep editing"
	case "save-error":
		title = "Could not save note"
		body = termtext.Line(m.DialogMessage) + "\n\nr retry · Ctrl+X save recovery draft and exit · Esc keep editing"
	}
	if m.notebookWriteOwnsDialog() {
		body = termtext.Line(m.notebookWriteStatus()) + " · Esc cancel\n\n" + body
	}
	return m.panel(title, body, width, min(m.Height-4, strings.Count(body, "\n")+5), true)
}

func scanWarningLines(issues []notebook.ScanIssue) []string {
	lines := make([]string, 0, len(issues))
	for _, issue := range issues {
		lines = append(lines, termtext.Line(issue.Error()))
	}
	return lines
}
func (m *Model) searchBar(width int, field string, level float64) string {
	// The native image includes its margins; the text badge needs them added.
	logo, rightPadding := m.nativeLogo(), 0
	if logo == "" {
		logo, rightPadding = "\n"+m.textLogo(level), logoRightPadding
	}
	height := m.searchBarHeight()
	leftWidth := width - lipgloss.Width(logo) - rightPadding
	textWidth := leftWidth - 4 // paddedBlock leaves two columns on each side.
	query := m.Query
	query.SetVirtualCursor(!m.realCursor)
	m.styleInputAt(&query, field, level)
	title := m.paneTitleAt("Search all notes", textWidth, m.Focus == "search", field, level)
	// Like the other panes, a taller card leaves a blank row under the title.
	gap := strings.Repeat("\n", height-3)
	left := m.paddedBlockAt("\n"+title+gap+inputView(&query, textWidth), leftWidth, height, field, level)
	row := lipgloss.JoinHorizontal(lipgloss.Top, left, logo)
	return m.blockAt(row, width, height, field, level)
}

func (m *Model) View() tea.View {
	m.editorFrame = editorProjection{}
	m.pointerFrame = pointerFrame{}
	m.dialogCursor = nil
	m.paletteMouseRows, m.settingsMouseRows = nil, nil
	if m.terminalTheme.pending {
		v := tea.NewView("")
		v.AltScreen = true
		return v
	}
	if m.Width < 80 || m.Height < 16 {
		v := tea.NewView("Resize terminal to at least 80×16. Your notes remain open.")
		v.AltScreen = true
		return v
	}
	if m.Overlay != "" && m.Overlay != "find" && m.Overlay != "substitute" {
		overlay := m.overlayView()
		width, height := overlayFrameSize(overlay)
		m.pointerFrame.overlay = centeredPointerOverlay(m.Width, m.Height, width, height)
		v := tea.NewView(m.finishView(m.leaderFrame(lipgloss.Place(m.Width, m.Height, lipgloss.Center, lipgloss.Center, overlay))))
		v.AltScreen = true
		if m.Config.TUI.Mouse {
			v.MouseMode = tea.MouseModeCellMotion
		}
		if m.realCursor && !m.leaderPopup {
			v.Cursor = m.frameCursor(m.layout(), nil)
		}
		return v
	}
	l := m.layout()
	treeFirst, treeLast := m.treeViewport(l.treeHeight())
	m.pointerFrame = l.pointerFrame(m.searchBarHeight(), treeFirst, treeLast)
	p := m.palette()
	appearance := m.paneAppearance()
	canvas, panel := m.canvasBackground(), m.panelBackground()
	field := m.fieldBackground()
	search := m.searchBar(l.width, field, appearance.searchBrightness)
	sidebarContent := "\n" + m.paneTitleAt("Tags / notes", l.sidebarWidth-4, m.Focus == "tree", panel, appearance.sidebarBrightness) + "\n\n" + m.treeView(l.treeHeight(), l.sidebarWidth-4, appearance.sidebarBrightness)
	sidebar := m.paddedBlockAt(sidebarContent, l.sidebarWidth, l.bodyHeight, panel, appearance.sidebarBrightness)
	editorWidth, _ := l.editorSize()
	empty := clipText("Open a note from the sidebar", editorWidth) + "\n" + clipText("Ctrl+G n creates a new note", editorWidth)
	content := m.textStyle(p.Muted, canvas).Render(empty)
	title := "Note editor"
	if m.Active != nil {
		title = m.Active.ID
		if m.Dirty {
			title += " *"
		}
		if m.SyncRunning {
			title += " [SYNCING]"
		}
		styles := m.markdownStyles()
		var projectionStyles *markdownStyles
		if m.markdownFormatting() && m.Editor.Mode != "VISUAL_BLOCK" {
			content = m.Editor.renderMarkdown(styles, !m.deferMarkdown)
			projectionStyles = &styles
		} else {
			content = m.Editor.view()
		}
		m.editorFrame = m.Editor.projectVisibleRows(content, projectionStyles)
		if m.Editor.Mode == "VISUAL_BLOCK" && m.colored() {
			selected := m.selectedStyle()
			content = paintSearchRows(content, m.editorFrame, m.Editor.visualBlockRanges(m.editorFrame), m.Editor.Pos, selected, selected)
		} else {
			content = m.searchView(content, m.editorFrame, styles.roles)
		}
		content = markSoftWrappedRowsExtra(content, m.Editor.Area, editorWidth, m.textStyle(p.Muted, canvas).Render(editorWrapMarker), m.Editor.layoutWrapContinuations(m.Editor.Area))
	}
	editorContent := m.paneTitle(title, editorWidth, m.Focus == "editor", canvas) + "\n\n" + content
	editor := m.block(editorContent, l.editorWidth, l.bodyHeight, canvas)
	status := m.footerStatus()
	hintsText := m.drawFooterHints(m.footerHints(), l.width)
	if input := m.noteSearchInput; m.Overlay == "find" && input != nil {
		field := input.field
		field.SetVirtualCursor(!m.realCursor)
		m.styleInput(&field, canvas)
		status = inputView(&field, l.width)
		hintsText = m.drawFooterHints([]footerHint{{"enter", "search"}, {"esc", "cancel"}, {"↑↓", "history"}}, l.width)
		if input.status != "" {
			hintsText = termtext.Line(input.status)
		}
	}
	if m.Overlay == "substitute" {
		status = m.substitutionPrompt()
		hintsText = "y Replace · n Skip · a Replace rest · q Stop · l Replace and stop"
	}
	if m.Leader {
		key := keyLabel(m.leaderKey)
		if m.Height < 20 || m.leaderKey == "" {
			status, hintsText = leaderHints(l.width)
			if key != "" {
				status = strings.Replace(status, "Ctrl+G", key, 1)
			}
		} else {
			status, hintsText = key, "Esc cancel"
			if m.leaderKey == "ctrl+g" {
				if position := m.leaderFilePosition(); position != "" {
					status += " · " + position
				}
			}
		}
	}
	footer := m.block(status+"\n"+hintsText, l.width, 2, canvas)
	body := lipgloss.JoinHorizontal(lipgloss.Top, editor, m.block("", 2, l.bodyHeight, canvas), sidebar)
	spacer := m.block("", l.width, 1, canvas)
	content = lipgloss.JoinVertical(lipgloss.Left, search, spacer, body, spacer, footer)
	frame := m.leaderFrame(m.paddedBlock("\n"+content+"\n", m.Width, m.Height, canvas))
	v := tea.NewView(m.protectTrailingBackground(frame))
	v.AltScreen = true
	if m.Config.TUI.Mouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	if m.realCursor && !m.leaderPopup && !m.Leader {
		v.Cursor = m.frameCursor(l, &m.editorFrame)
	}
	return v
}

// confirmRepository checks the notebook before Bubble Tea takes over the
// terminal. A missing repository is an explicit setup choice. Existing
// repositories, including malformed Git directories, are left to CheckRepo
// to validate and are never silently replaced.
func confirmRepository(ctx context.Context, client syncgit.Client, in io.Reader, out io.Writer) (bool, error) {
	s := client.Store
	if s == nil {
		return false, fmt.Errorf("notes repository is not configured")
	}
	if err := client.CheckRepo(ctx); err == nil {
		return true, nil
	} else if !errors.Is(err, syncgit.ErrNoRepo) {
		return false, err
	}
	if _, err := fmt.Fprintf(out, "\nNo Git repository exists at %s.\nInitialize a Notes repository here? [y/N] ", termtext.Line(s.Repo)); err != nil {
		return false, err
	}
	answer, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if errors.Is(err, io.EOF) {
		_, _ = fmt.Fprintln(out)
		return false, nil
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	if answer != "y" && answer != "yes" {
		_, _ = fmt.Fprintln(out)
		return false, nil
	}
	if err := client.EnsureRepo(ctx); err != nil {
		return false, err
	}
	return true, nil
}

// Interactive reports whether these streams can open the terminal UI.
func Interactive(in io.Reader, out io.Writer) bool {
	input, inputOK := in.(*os.File)
	output, outputOK := out.(*os.File)
	return inputOK && outputOK && term.IsTerminal(input.Fd()) && term.IsTerminal(output.Fd())
}

func Run(ctx context.Context, c config.Config, s *notebook.Store, start string, in io.Reader, out io.Writer) error {
	if !Interactive(in, out) {
		return fmt.Errorf("notes tui requires an interactive terminal")
	}
	ready, err := confirmRepository(ctx, syncgit.Client{Store: s, Timeout: c.Git.CommandTimeout()}, in, out)
	if err != nil {
		return fmt.Errorf("notes repository: %w", err)
	}
	if !ready {
		return nil
	}
	m, e := NewModel(ctx, c, s, start)
	if e != nil {
		return e
	}
	m.animatePanes = !strings.EqualFold(strings.TrimSpace(os.Getenv("TERM")), "dumb")
	m.realCursor = m.animatePanes
	m.enableTerminalThemeProbe()
	if m.terminalTheme.active {
		defer func() { _, _ = io.WriteString(out, ansi.ResetModeLightDark) }()
	}
	m.deferMarkdown = true
	m.syncCursorModes()
	m.sizeEditor()
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out))
	_, e = p.Run()
	if m.ExitMessage != "" {
		_, _ = fmt.Fprintln(out, termtext.Line(m.ExitMessage))
	}
	if e == nil {
		if stateErr := m.saveTreeState(); stateErr != nil {
			// Tree state is a convenience preference. A locked or read-only
			// config must not turn a successful note save/sync into a failed TUI
			// exit, but the user should still know that this session was not
			// remembered.
			_, _ = fmt.Fprintf(out, "Warning: could not save TUI tree state: %s\n", termtext.Line(stateErr.Error()))
		}
	}
	if m.ExitFailure != nil {
		return SyncExitError{Err: m.ExitFailure}
	}
	return e
}
