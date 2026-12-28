//go:build !plan9

package tui

import (
	"image"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// cursorWidget is the common part of Bubbles' text widgets needed by the
// real-cursor path. Keeping the interface here makes it possible to switch a
// widget to the native cursor at the call site while leaving the virtual
// cursor as an explicit fallback when a terminal cannot place one reliably.
type cursorWidget interface {
	SetVirtualCursor(bool)
	VirtualCursor() bool
	Cursor() *tea.Cursor
}

// cursorWidgetCursor selects the rendering path and returns the widget's
// checked native cursor when that path is enabled. A virtual cursor is drawn
// by the widget itself, so there is deliberately no tea.Cursor to add to the
// outer frame in that case.
func cursorWidgetCursor(widget cursorWidget, native bool) *tea.Cursor {
	if widget == nil {
		return nil
	}
	widget.SetVirtualCursor(!native)
	if !native {
		return nil
	}
	return widget.Cursor()
}

// syncCursorModes applies the terminal's cursor policy during the update
// phase. Rendering uses local widget copies for inputs, but the editor's
// Markdown projection needs its textarea's virtual-cursor flag while it
// paints the active source row, so that state cannot be derived inside View.
func (m *Model) syncCursorModes() {
	if m == nil {
		return
	}
	native := m.realCursor
	m.CommandPrompt.SetVirtualCursor(!native)
	m.Prompt.SetVirtualCursor(!native || m.notebookWriteOwnsDialog())
	for i := range m.Fields {
		m.Fields[i].SetVirtualCursor(!native || (m.Overlay == "new" && i == m.Field && m.notebookWriteOwnsDialog()))
	}
	if m.Editor != nil {
		m.Editor.Area.SetVirtualCursor(!native)
	}
	if m.noteSearchInput != nil {
		m.noteSearchInput.field.SetVirtualCursor(!native)
	}
}

// These compile-time assertions keep the API use pinned to the Bubbles
// versions selected by go.mod. In particular, both widgets expose the
// SetVirtualCursor/Cursor pair used by the phase-4 native cursor.
var (
	_ cursorWidget = (*textarea.Model)(nil)
	_ cursorWidget = (*textinput.Model)(nil)
)

// editorCursorFromProjection moves the widget cursor onto the cell that the
// frame actually displayed. A rendered Markdown row can conceal delimiters
// or insert a replacement cell, so Area.Cursor() alone is only correct for
// the source textarea. The projection is optional for source/virtual frames.
func editorCursorFromProjection(widget *tea.Cursor, editor *Editor, projection *editorProjection) *tea.Cursor {
	if widget == nil || editor == nil || projection == nil {
		return widget
	}
	x, y, ok := projection.cellAt(editor.Pos)
	if !ok {
		return widget
	}
	cursor := *widget
	cursor.Position = tea.Position{X: x, Y: y}
	return &cursor
}

// offsetFrameCursor copies a widget cursor before adding its frame origin.
// Never mutate a Bubbles cursor in place: a widget may be rendered again for
// a virtual fallback or a second view in the same update.
func offsetFrameCursor(widget *tea.Cursor, origin tea.Position, shape tea.CursorShape) *tea.Cursor {
	if widget == nil {
		return nil
	}
	cursor := *widget
	cursor.Position.X += origin.X
	cursor.Position.Y += origin.Y
	cursor.Shape = shape
	// The selected guicursor shapes are steady, matching Neovim's defaults.
	cursor.Blink = false
	return &cursor
}

// screenLayout owns the frame origins used by both View and the terminal
// cursor. The frame has a two-cell outer margin, a one-row top margin, a
// one-row spacer above the body, and a one-row spacer above the footer.
func (l screenLayout) editorCursorOrigin() tea.Position {
	// Top margin + spacer + title + blank title row.
	return tea.Position{X: 2, Y: 4}
}

func (l screenLayout) footerCursorOrigin() tea.Position {
	// Body starts at row 2 and the footer follows the body plus one spacer
	// row. The status/search line is the first footer row.
	return tea.Position{X: 2, Y: l.bodyHeight + 3}
}

func (l screenLayout) paletteCursorOrigin(overlay image.Rectangle, promptRow int) tea.Position {
	// The palette is centered and padded by two cells on each side.
	return tea.Position{X: overlay.Min.X + 2, Y: overlay.Min.Y + promptRow}
}

// cursorOwner identifies the frame input that owns the native cursor.
type cursorOwner uint8

const (
	cursorOwnerNone cursorOwner = iota
	cursorOwnerEditor
	cursorOwnerFooter
	cursorOwnerPalette
)

// cursorShapeForEditor follows the Neovim default guicursor mapping used by
// the color plan. Prefix is the Vim operator prefix, not an arbitrary pending
// key: only d/c/y/>/< (including a second motion/object key) use underline.
func cursorShapeForEditor(flavor, mode, prefix string) tea.CursorShape {
	if flavor == "vim" && pendingOperatorPrefix(prefix) {
		return tea.CursorUnderline
	}
	switch strings.ToUpper(mode) {
	case "INSERT", "ENTRY":
		return tea.CursorBar
	case "REPLACE":
		return tea.CursorUnderline
	default:
		// Vim NORMAL/VISUAL/VISUAL_LINE and Traditional COMMAND are blocks.
		return tea.CursorBlock
	}
}

func pendingOperatorPrefix(prefix string) bool {
	if prefix == "" {
		return false
	}
	return isOperator(prefix[:1]) || strings.HasPrefix(prefix, "gu") || strings.HasPrefix(prefix, "gU") || strings.HasPrefix(prefix, "g~")
}

// cursorShapeForOwner gives all text inputs the command/search block shape;
// editor modes use cursorShapeForEditor instead.
func cursorShapeForOwner(owner cursorOwner, flavor, mode, prefix string) tea.CursorShape {
	if owner != cursorOwnerEditor {
		return tea.CursorBlock
	}
	return cursorShapeForEditor(flavor, mode, prefix)
}

// frameCursor is the model-level wiring point for View. The caller must have
// selected the native cursor on the focused widget with cursorWidgetCursor;
// when the virtual fallback is active all widget Cursor methods return nil and
// this function consequently leaves View.Cursor hidden.
//
// projection is the exact editor frame used for the current View. Passing it
// is what makes concealed Markdown and wrapped rows use source/display
// mapping instead of guessing from a rendered column.
func (m *Model) frameCursor(l screenLayout, projection *editorProjection) *tea.Cursor {
	if m == nil {
		return nil
	}
	var (
		owner  cursorOwner
		widget *tea.Cursor
		origin tea.Position
		shape  tea.CursorShape
	)
	switch {
	case m.Overlay == "command":
		owner = cursorOwnerPalette
		prompt := m.CommandPrompt
		prompt.Prompt = "› "
		prompt.Placeholder = m.palettePlaceholder()
		prompt.SetVirtualCursor(false)
		widget = inputRenderCopy(&prompt, m.palettePromptWidth()).Cursor()
		origin = l.paletteCursorOrigin(m.pointerFrame.overlay, m.palettePromptRow())
	case m.Overlay == "new" && len(m.Fields) > 0:
		field := min(max(m.Field, 0), len(m.Fields)-1)
		owner = cursorOwnerPalette
		width := max(40, min(m.Width-4, 90))
		inner := width - 4
		input := m.Fields[field]
		label := focusLabel(input.Placeholder, true) + " "
		input.SetVirtualCursor(false)
		widget = inputRenderCopy(&input, inner-lipgloss.Width(label)).Cursor()
		_, height := overlayFrameSize(m.overlayView())
		origin = centeredOverlayInputOrigin(m.Width, m.Height, width, height, 2+lipgloss.Width(label), 3+field)
	case m.Overlay == "tags":
		owner = cursorOwnerPalette
		width := max(40, min(m.Width-4, 90))
		inner := width - 4
		prompt := m.Prompt
		prompt.SetVirtualCursor(false)
		widget = inputRenderCopy(&prompt, inner-6).Cursor()
		_, height := overlayFrameSize(m.overlayView())
		origin = centeredOverlayInputOrigin(m.Width, m.Height, width, height, 8, 3)
	case m.Overlay == duplicateOverlay && !m.notebookWriteOwnsDialog():
		owner = cursorOwnerPalette
		width := max(40, min(m.Width-4, 90))
		inner := width - 4
		prompt := m.Prompt
		prompt.Prompt = ""
		prompt.Placeholder = ""
		prompt.SetVirtualCursor(false)
		widget = inputRenderCopy(&prompt, inner-lipgloss.Width(duplicateTitleLabel)).Cursor()
		_, height := overlayFrameSize(m.overlayView())
		origin = centeredOverlayInputOrigin(m.Width, m.Height, width, height, 2+lipgloss.Width(duplicateTitleLabel), 3)
	case m.Overlay == "note-batch" && m.treeBatch.editingPrompt():
		owner = cursorOwnerPalette
		prompt := m.Prompt
		prompt.SetVirtualCursor(false)
		width := max(40, min(m.Width-4, 90)) - 4
		widget = inputRenderCopy(&prompt, width).Cursor()
		width, height := overlayFrameSize(m.overlayView())
		origin = centeredOverlayInputOrigin(m.Width, m.Height, width, height, 2, 4)
	case (m.Overlay == "settings" || m.Overlay == "help") && m.dialogCursor != nil:
		owner = cursorOwnerPalette
		widget = m.dialogCursor
		origin = tea.Position{X: m.pointerFrame.overlay.Min.X, Y: m.pointerFrame.overlay.Min.Y}
	case m.Overlay == "find" && m.noteSearchInput != nil:
		owner = cursorOwnerFooter
		field := m.noteSearchInput.field
		field.SetVirtualCursor(false)
		widget = inputRenderCopy(&field, l.width).Cursor()
		origin = l.footerCursorOrigin()
	case m.Overlay != "":
		// Substitute and the remaining dialogs are not text-input frames.
		return nil
	case m.Focus == "editor" && m.Editor != nil:
		owner = cursorOwnerEditor
		widget = m.Editor.Area.Cursor()
		widget = editorCursorFromProjection(widget, m.Editor, projection)
		origin = l.editorCursorOrigin()
	}
	if owner == cursorOwnerNone {
		return nil
	}
	if owner == cursorOwnerEditor {
		shape = cursorShapeForOwner(owner, m.Editor.Flavor, m.Editor.Mode, m.Editor.Prefix)
	} else {
		shape = cursorShapeForOwner(owner, "", "", "")
	}
	return offsetFrameCursor(widget, origin, shape)
}

func overlayFrameSize(content string) (width, height int) {
	return lipgloss.Width(content), lipgloss.Height(content)
}

func centeredOverlayInputOrigin(screenWidth, screenHeight, overlayWidth, overlayHeight, localX, localY int) tea.Position {
	return tea.Position{
		X: (screenWidth-overlayWidth)/2 + localX,
		Y: (screenHeight-overlayHeight)/2 + localY,
	}
}
