//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestMouseClickResolvesDisplayedMarkdownBeforeChangingFocus(t *testing.T) {
	for _, mode := range []string{"rendered", "highlighted", "source"} {
		t.Run(mode, func(t *testing.T) {
			m := modelFixture(t, "vim")
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.Config.Color = "always"
			m.setMarkdownView(mode)
			m.Editor.replaceText("first\r\n**bold** tail\r\nthird", 0)
			m.focus("tree")
			plain := ansi.Strip(m.View().Content)
			found := false
			for y, line := range strings.Split(plain, "\n") {
				i := strings.Index(line, "tail")
				if i < 0 || y < m.pointerFrame.editor.Min.Y {
					continue
				}
				x := ansi.StringWidth(line[:i])
				m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
				found = true
				break
			}
			if !found || m.Focus != "editor" || m.Editor.Pos != len([]rune("first\r\n**bold** ")) {
				t.Fatalf("click addressed %s/%d in %q", m.Focus, m.Editor.Pos, m.Editor.Value())
			}
		})
	}
}

func TestMouseDragCopiesCRLFSelectionWithoutChangingRegister(t *testing.T) {
	for _, mode := range []string{"vim", "traditional"} {
		t.Run(mode, func(t *testing.T) {
			m := modelFixture(t, mode)
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.focus("editor")
			m.Editor.replaceText("abc\r\ndef\r\n", 0)
			m.Editor.Register = "existing-register"
			m.Config.TUI.Clipboard = "osc52"
			if got := m.View().MouseMode; got != tea.MouseModeCellMotion {
				t.Fatalf("mouse mode = %d", got)
			}
			origin := m.pointerFrame.editor.Min
			m.Update(tea.MouseClickMsg{X: origin.X + 1, Y: origin.Y, Button: tea.MouseLeft})
			_, cmd := m.Update(tea.MouseReleaseMsg{X: origin.X + 1, Y: origin.Y, Button: tea.MouseLeft})
			if cmd != nil {
				t.Fatal("click without motion copied text")
			}
			m.pointerClick = mouseClick{}
			m.Update(tea.MouseClickMsg{X: origin.X + 1, Y: origin.Y, Button: tea.MouseLeft})
			// A terminal can report the final cell only on release.
			m.Update(tea.MouseMotionMsg{X: origin.X, Y: origin.Y + 1, Button: tea.MouseLeft})
			_, cmd = m.Update(tea.MouseReleaseMsg{X: origin.X + 1, Y: origin.Y + 1, Button: tea.MouseLeft})
			if cmd == nil {
				t.Fatal("drag release did not copy text")
			}
			if got, want := fmt.Sprint(cmd()), fmt.Sprint(tea.SetClipboard("bc\nde")()); got != want {
				t.Fatalf("clipboard command = %q, want %q", got, want)
			}
			if m.Editor.Register != "existing-register" || m.Message != "Copied 2 lines" {
				t.Fatalf("drag changed the register or footer: %q / %q", m.Editor.Register, m.Message)
			}
			m.Config.TUI.Mouse = false
			if got := m.View().MouseMode; got != tea.MouseModeNone {
				t.Fatalf("mouse mode with capture disabled = %d", got)
			}
		})
	}
}

func TestMouseProjectionAfterDisplayWindowWrappedLinkAndTab(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.Config.Color = "always"
	m.focus("editor")
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 26})
	head := strings.Repeat("placeholder\r\n", 100)
	prefix := strings.Repeat("entry ", 18)
	line := prefix + "[target label](path.md)\r\n"
	raw := head + line + "界\ttail\r\nlast"
	m.NoteSearch, m.noteSearchHighlighted = "target", true
	for _, mode := range []string{"rendered", "highlighted", "source"} {
		m.setMarkdownView(mode)
		m.Editor.replaceText(raw, len([]rune(head))+len([]rune(line))+len([]rune("界\ttail\r\n")))
		if m.Editor.displayFirst == 0 {
			t.Fatal("fixture did not trigger the editor's source window")
		}
		for _, target := range []struct {
			label string
			want  int
		}{
			{"target", len([]rune(head + prefix + "["))},
			{"tail", len([]rune(head + line + "界\t"))},
		} {
			found := false
			plain := ansi.Strip(m.View().Content)
			for y, row := range strings.Split(plain, "\n") {
				if i := strings.Index(row, target.label); i >= 0 && y >= m.pointerFrame.editor.Min.Y && y < m.pointerFrame.editor.Max.Y {
					m.Update(tea.MouseClickMsg{X: ansi.StringWidth(row[:i]), Y: y, Button: tea.MouseLeft})
					found = true
					break
				}
			}
			if !found || m.Editor.Pos != target.want {
				t.Fatalf("%s click on %q reached %d, want %d", mode, target.label, m.Editor.Pos, target.want)
			}
		}
	}
}

func TestMouseEditorDragScrollsBothEdgesAndClickKeepsInsert(t *testing.T) {
	for _, down := range []bool{false, true} {
		m := modelFixture(t, "vim")
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		m.focus("editor")
		raw := strings.Repeat("row\n", 100)
		m.Editor.replaceText(raw, len([]rune(raw))/2)
		m.Config.TUI.Clipboard = "off"
		m.View()
		frame := m.pointerFrame.editor
		x, y := frame.Min.X+1, frame.Min.Y+frame.Dy()/2
		press(m, 'i', "i", 0)
		_, _ = m.Update(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
		if m.Editor.Mode != "INSERT" {
			t.Fatal("click left INSERT")
		}
		edge := frame.Min.Y - 1
		if down {
			edge = frame.Max.Y + 1
		}
		_, cmd := m.Update(tea.MouseMotionMsg{X: x, Y: edge, Button: tea.MouseLeft})
		if cmd == nil {
			t.Fatal("offscreen drag did not schedule an edge tick")
		}
		m.View()
		before := m.Editor.positionAtCell(0, 0)
		_, _ = m.Update(mouseEdgeTick(m.pointerDrag.epoch))
		after := m.Editor.positionAtCell(0, 0)
		if down && after <= before || !down && after >= before {
			t.Fatalf("drag down=%t scrolled from %d to %d", down, before, after)
		}
		if _, _, ok := m.Editor.selectionRange(); !ok {
			t.Fatal("edge scroll discarded the selection")
		}
		_, cmd = m.Update(tea.MouseReleaseMsg{X: x, Y: edge, Button: tea.MouseLeft})
		if cmd != nil {
			t.Fatal("clipboard off still copied the drag")
		}
	}
}

func TestMouseTreeAndOverlayRowsUseDisplayedGeometry(t *testing.T) {
	m := modelFixture(t, "vim")
	other := treeFixtureNote(t, m, "other.md")
	if err := m.refresh(); err != nil {
		t.Fatal(err)
	}
	m.focus("tree")
	m.View()
	var treeIndex int
	for i, row := range m.Rows {
		if row.ID == other.ID {
			treeIndex = i
			break
		}
	}
	frame := m.pointerFrame
	click := tea.MouseClickMsg{X: frame.tree.Min.X + 2, Y: frame.tree.Min.Y + treeIndex - frame.treeStart, Button: tea.MouseLeft}
	m.Update(click)
	if m.Active != nil || m.Selected != treeIndex {
		t.Fatal("first tree click did not just select its displayed row")
	}
	m.View()
	m.Update(click)
	if m.Active == nil || m.Active.ID != other.ID || m.Focus != "editor" {
		t.Fatal("second click did not open the selected note")
	}
	m.openNotePalette()
	m.View()
	m.Update(tea.MouseWheelMsg{X: m.pointerFrame.overlay.Min.X + 3, Y: m.pointerFrame.overlay.Min.Y + 5, Button: tea.MouseWheelDown})
	if m.CommandSelection == 0 {
		t.Fatal("palette wheel did not move selection")
	}
	m.View()
	items := m.matchingCommands(m.paletteCommands(), m.CommandPrompt.Value())
	for row, index := range m.paletteMouseRows {
		if items[index].noteID != "question.md" {
			continue
		}
		click = tea.MouseClickMsg{X: m.pointerFrame.overlay.Min.X + 4, Y: m.pointerFrame.overlay.Min.Y + row, Button: tea.MouseLeft}
		m.Update(click)
		m.View()
		m.Update(click)
		break
	}
	if m.Overlay != "" || m.Active.ID != "question.md" {
		t.Fatal("double click on a palette row did not open its note")
	}
	m.openHelp("")
	m.View()
	m.Update(tea.MouseWheelMsg{X: m.pointerFrame.overlay.Min.X + 3, Y: m.pointerFrame.overlay.Min.Y + 5, Button: tea.MouseWheelDown})
	if m.help.Offset != 3 {
		t.Fatalf("help wheel offset = %d", m.help.Offset)
	}
}
