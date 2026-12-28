//go:build !plan9

package tui

import (
	"fmt"
	"image"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/naterator/notes/internal/termtext"
)

const (
	doubleClickWindow = 400 * time.Millisecond
	mouseEdgeInterval = 50 * time.Millisecond
)

// Mouse events refer to the last frame, which may have a different editor
// width or visible source from the frame drawn after changing focus.
type pointerFrame struct {
	editor, tree, overlay image.Rectangle
	treeStart             int
}

func centeredPointerOverlay(screenWidth, screenHeight, width, height int) image.Rectangle {
	x, y := (screenWidth-width)/2, (screenHeight-height)/2
	return image.Rect(x, y, x+width, y+height)
}

func (l screenLayout) pointerFrame(first, last int) pointerFrame {
	editor := l.editorCursorOrigin()
	width, height := l.editorSize()
	treeX, treeY := editor.X+l.editorWidth+2, editor.Y+1
	return pointerFrame{
		editor:    image.Rect(editor.X, editor.Y, editor.X+width, editor.Y+height),
		tree:      image.Rect(treeX, treeY, treeX+l.sidebarWidth, treeY+last-first),
		treeStart: first,
	}
}

type mouseClick struct {
	pane       string
	point      image.Point
	row, count int
	when       time.Time
}

type mouseDrag struct {
	editor *Editor
	anchor int
	point  image.Point
	count  int
	moved  bool
	armed  bool
	epoch  uint64
}

type mouseEdgeTick uint64

func (m *Model) registerClick(pane string, point image.Point, row int) int {
	now := time.Now()
	previous := m.pointerClick
	count := 1
	if pane == previous.pane && row == previous.row && now.Sub(previous.when) <= doubleClickWindow &&
		(pane != "editor" || point == previous.point) && previous.count < 3 {
		count = previous.count + 1
	}
	m.pointerClick = mouseClick{pane, point, row, count, now}
	return count
}

func (e *Editor) positionAtCell(x, y int) int {
	return e.clampPos(e.sourcePosition(e.Area.PositionAt(max(0, x), max(0, y))))
}

func (m *Model) positionAtPointer(point image.Point) (int, bool) {
	editor := m.Editor
	if editor == nil || m.editorFrame.editor != editor || m.editorFrame.revision != editor.Revision() {
		return 0, false
	}
	origin := m.pointerFrame.editor.Min
	x, y := point.X-origin.X, point.Y-origin.Y
	if editor.Flavor == "traditional" && editor.Selecting && m.pointerDrag.editor == editor {
		if source, ok := m.editorFrame.sourceAtWithoutMarkers(x, y); ok {
			return editor.clampPos(source.runeOffset), true
		}
	}
	if source, ok := m.editorFrame.sourceAt(x, y); ok {
		return editor.clampPos(source.runeOffset), true
	}
	return editor.positionAtCell(x, y), true
}

func (m *Model) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if !m.Config.TUI.Mouse || m.afterWriteDiscard != nil || m.notebookWriteOwnsDialog() {
		m.pointerDrag.editor = nil
		return nil
	}
	event := msg.Mouse()
	point := image.Pt(event.X, event.Y)
	if m.leaderPopup && m.Leader {
		return nil
	}
	if m.Overlay != "" {
		m.pointerDrag.editor = nil
		if !point.In(m.pointerFrame.overlay) {
			return nil
		}
		return m.overlayMouse(msg, point)
	}
	switch msg.(type) {
	case tea.MouseClickMsg:
		if event.Button == tea.MouseLeft {
			m.commitVisualBlockInput()
			return m.clickFrame(point)
		}
	case tea.MouseMotionMsg:
		return m.extendPointerDrag(point, true)
	case tea.MouseReleaseMsg:
		if event.Button == tea.MouseLeft || event.Button == tea.MouseNone {
			return m.finishPointerDrag(point)
		}
	case tea.MouseWheelMsg:
		return m.scrollPointer(event, point)
	}
	return nil
}

// treeDisclosureColumn returns the cell offset, relative to the tree content
// start, of a group row's disclosure arrow (▾ or ▸). Rows without an arrow
// return -1.
func treeDisclosureColumn(row treeRow) int {
	if !row.Root {
		return -1
	}
	column := 0
	for _, r := range termtext.Line(row.Label) {
		if r == '▾' || r == '▸' {
			return column
		}
		column += lipgloss.Width(string(r))
	}
	return -1
}

func (m *Model) clickFrame(point image.Point) tea.Cmd {
	frame := m.pointerFrame
	switch {
	case point.In(frame.tree):
		rowIndex := frame.treeStart + point.Y - frame.tree.Min.Y
		if rowIndex < 0 || rowIndex >= len(m.Rows) {
			return nil
		}
		row := m.Rows[rowIndex]
		m.focus("tree")
		m.Selected = rowIndex
		if row.Root {
			// Two content cells precede the label: the selection marker and a
			// space. A click on the disclosure arrow folds inline; any click on
			// the label opens the picker scoped to that group.
			relative := point.X - (frame.tree.Min.X + 2)
			if arrow := treeDisclosureColumn(row); arrow >= 0 {
				arrowColumn := 2 + arrow
				if relative >= arrowColumn && relative < arrowColumn+1 {
					m.toggleTreeGroupRow(row)
					return nil
				}
			}
			m.openGroupPicker(row)
			return nil
		}
		if m.registerClick("tree", point, rowIndex) == 2 {
			return m.openSelected()
		}
	case point.In(frame.editor):
		pos, ok := m.positionAtPointer(point)
		if !ok {
			return nil
		}
		editor := m.Editor
		if editor.inVisual() {
			editor.leaveVisual()
		}
		editor.Selecting = false
		editor.completion.Cancel()
		if editor.Mode == "REPLACE" && pos != editor.Pos {
			editor.replaceHistory = editor.replaceHistory[:0]
			editor.replaceMoved = true
		}
		editor.Pos = pos
		editor.render()
		m.focus("editor")
		count := m.registerClick("editor", point, -1)
		m.pointerDrag = mouseDrag{editor: editor, anchor: pos, point: point, count: count, epoch: m.pointerDrag.epoch + 1}
		switch count {
		case 2:
			a, b, ok := editor.wordObjectRange(pos, wordClass, false, 1)
			if ok && a < b {
				m.selectPointerRange(a, editor.stepBackward(b), false)
			}
		case 3:
			m.selectPointerRange(editor.lineStart(pos), pos, true)
		}
	}
	return nil
}

func (m *Model) selectPointerRange(anchor, head int, linewise bool) {
	m.commitVisualBlockInput()
	e := m.Editor
	if e.Flavor == "traditional" {
		if linewise {
			anchor, head = e.lineStart(anchor), e.nextLine(head)
		} else if head < anchor {
			anchor = e.stepForward(anchor)
		} else {
			head = e.stepForward(head)
		}
		if e.Mode != "ENTRY" {
			e.beginInsert()
		}
		e.Selecting, e.SelectionStart = true, anchor
	} else {
		if e.Mode == "INSERT" || e.Mode == "REPLACE" {
			e.Escape()
		}
		e.Mode, e.VisualStart = "VISUAL", anchor
		if linewise {
			e.Mode = "VISUAL_LINE"
		}
	}
	e.Pos = head
	e.render()
	m.pointerDrag.moved = true
}

func (m *Model) extendPointerDrag(point image.Point, allowEdgeScroll bool) tea.Cmd {
	drag := &m.pointerDrag
	if drag.editor == nil || drag.editor != m.Editor || drag.point == point {
		return nil
	}
	drag.point = point
	frame := m.pointerFrame.editor
	if frame.Empty() {
		return nil
	}
	target := image.Pt(max(frame.Min.X, min(point.X, frame.Max.X-1)), max(frame.Min.Y, min(point.Y, frame.Max.Y-1)))
	if pos, ok := m.positionAtPointer(target); ok && (pos != drag.anchor || drag.moved) {
		m.selectPointerRange(drag.anchor, pos, drag.count == 3)
	}
	if allowEdgeScroll && !drag.armed && target.Y != point.Y {
		return m.armPointerEdge()
	}
	return nil
}

func (m *Model) armPointerEdge() tea.Cmd {
	m.pointerDrag.armed = true
	epoch := m.pointerDrag.epoch
	return tea.Tick(mouseEdgeInterval, func(time.Time) tea.Msg { return mouseEdgeTick(epoch) })
}

func (m *Model) scrollPointerEdge(epoch mouseEdgeTick) tea.Cmd {
	drag := &m.pointerDrag
	if drag.editor == nil || drag.editor != m.Editor || !m.Config.TUI.Mouse || drag.epoch != uint64(epoch) {
		return nil
	}
	drag.armed = false
	frame := m.pointerFrame.editor
	if frame.Empty() || drag.point.Y >= frame.Min.Y && drag.point.Y < frame.Max.Y {
		return nil
	}
	y, direction := 0, "ctrl+y"
	if drag.point.Y >= frame.Max.Y {
		y, direction = frame.Dy()-1, "ctrl+e"
	}
	e := drag.editor
	e.scrollBy(direction, 1)
	head := e.positionAtCell(drag.point.X-frame.Min.X, y)
	m.selectPointerRange(drag.anchor, head, drag.count == 3)
	return m.armPointerEdge()
}

func (m *Model) finishPointerDrag(point image.Point) tea.Cmd {
	drag := m.pointerDrag
	// Terminals can coalesce motion events. Finish a character drag at
	// the reported release cell while preserving word and line clicks.
	if drag.moved && drag.count == 1 {
		m.extendPointerDrag(point, false)
	}
	m.pointerDrag.editor = nil
	if drag.editor == nil || drag.editor != m.Editor || !drag.moved || m.Config.TUI.Clipboard == "off" {
		return nil
	}
	a, b, ok := m.Editor.selectionRange()
	if !ok || a >= b {
		return nil
	}
	copyText := strings.ReplaceAll(string(m.Editor.Text[a:b]), "\r\n", "\n")
	if lines := strings.Count(strings.TrimSuffix(copyText, "\n"), "\n") + 1; lines > 1 || strings.HasSuffix(copyText, "\n") || drag.count == 3 {
		m.Message = fmt.Sprintf("Copied %d lines", lines)
	} else {
		m.Message = fmt.Sprintf("Copied %d characters", len([]rune(copyText)))
	}
	return copyToClipboard(m.Context, m.Config.TUI.Clipboard, copyText)
}

func (m *Model) scrollPointer(event tea.Mouse, point image.Point) tea.Cmd {
	if event.Button != tea.MouseWheelUp && event.Button != tea.MouseWheelDown {
		return nil
	}
	down := event.Button == tea.MouseWheelDown
	switch {
	case point.In(m.pointerFrame.tree):
		step := -3
		if down {
			step = 3
		}
		m.Selected = min(max(0, m.Selected+step), max(0, len(m.Rows)-1))
	case point.In(m.pointerFrame.editor) && m.Editor != nil:
		key := "ctrl+y"
		if down {
			key = "ctrl+e"
		}
		m.Editor.scrollBy(key, 3)
	}
	return nil
}

func (m *Model) overlayMouse(msg tea.MouseMsg, point image.Point) tea.Cmd {
	row := point.Y - m.pointerFrame.overlay.Min.Y
	localX := point.X - m.pointerFrame.overlay.Min.X
	switch event := msg.(type) {
	case tea.MouseWheelMsg:
		if event.Button != tea.MouseWheelUp && event.Button != tea.MouseWheelDown {
			return nil
		}
		step := -3
		if event.Button == tea.MouseWheelDown {
			step = 3
		}
		switch m.Overlay {
		case "help":
			m.help.Offset = max(0, m.help.Offset+step)
		case "warnings":
			m.ScanOffset = max(0, m.ScanOffset+step)
		case "command":
			m.movePickerSelection(step, false)
		}
	case tea.MouseClickMsg:
		if event.Button != tea.MouseLeft {
			return nil
		}
		switch m.Overlay {
		case "command":
			if hit := m.picker.scopeHit; hit.valid && row == hit.row && localX >= hit.start && localX < hit.end {
				return m.removePickerScope()
			}
			if index, ok := m.paletteMouseRows[row]; ok {
				items := m.pickerItems()
				if index < 0 || index >= len(items) {
					return nil
				}
				m.setPickerSelection(index)
				if m.registerClick("palette", point, index) == 2 {
					return m.commandPaletteKey(pressForKeyName("enter"))
				}
			}
		case "settings":
			if index, ok := m.settingsMouseRows[row]; ok && m.Settings != nil {
				m.Settings.Selected = index
				m.previewSetting()
			}
		}
	}
	return nil
}
