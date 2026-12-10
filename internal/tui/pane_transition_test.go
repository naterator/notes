//go:build !plan9

package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

func TestPaneLayoutFocusGeometry(t *testing.T) {
	m := &Model{
		Width:    100,
		Height:   30,
		Rows:     []treeRow{{Label: "short"}, {Label: "a deliberately long visible note title"}},
		Selected: 1,
	}
	base := layoutFor(m.Width, m.Height, m.searchBarHeight())

	m.Focus = "search"
	if got := m.layout(); got.sidebarWidth != base.sidebarWidth || got.editorWidth != base.editorWidth {
		t.Fatalf("search focus changed base geometry: got %+v, base %+v", got, base)
	}

	m.Focus = "editor"
	if got := m.layout(); got.sidebarWidth != compactSidebarWidth {
		t.Fatalf("editor focus sidebar width = %d, want %d", got.sidebarWidth, compactSidebarWidth)
	}
	if got := m.layout(); got.editorWidth < minimumEditorWidth {
		t.Fatalf("editor focus editor width = %d, below minimum %d", got.editorWidth, minimumEditorWidth)
	}

	m.Focus = "tree"
	got := m.layout()
	want := max(base.sidebarWidth, 38+6) // lipgloss width of the long label above.
	want = min(want, base.width-2-minimumEditorWidth)
	if got.sidebarWidth != want {
		t.Fatalf("tree focus sidebar width = %d, want %d", got.sidebarWidth, want)
	}
	if got.editorWidth < minimumEditorWidth {
		t.Fatalf("tree focus editor width = %d, below minimum %d", got.editorWidth, minimumEditorWidth)
	}
}

func TestTreeViewportKeepsSelectedRowVisible(t *testing.T) {
	m := &Model{Rows: make([]treeRow, 8), Selected: 6}
	start, end := m.treeViewport(3)
	if start != 4 || end != 7 {
		t.Fatalf("viewport = %d:%d, want 4:7", start, end)
	}
	m.Selected = -1
	if start, end = m.treeViewport(3); start != 0 || end != 3 {
		t.Fatalf("negative selection viewport = %d:%d, want 0:3", start, end)
	}
}

func TestPaneTransitionInterpolatesAndRetargetsFromVisibleFrame(t *testing.T) {
	from := paneAppearance{sidebarWidth: 24, searchBrightness: 1, sidebarBrightness: .5}
	to := paneAppearance{sidebarWidth: 18, searchBrightness: .5, sidebarBrightness: .5}
	var p paneTransition
	p.setImmediate(from)
	start := time.Unix(100, 0)
	if !p.retarget(to, start) || !p.active {
		t.Fatal("retarget did not start a transition")
	}
	mid := p.current(start.Add(paneTransitionDuration / 2))
	if mid.sidebarWidth <= to.sidebarWidth || mid.sidebarWidth >= from.sidebarWidth {
		t.Fatalf("mid-transition width = %d, want between %d and %d", mid.sidebarWidth, to.sidebarWidth, from.sidebarWidth)
	}
	if mid.searchBrightness <= to.searchBrightness || mid.searchBrightness >= from.searchBrightness {
		t.Fatalf("mid-transition search brightness = %v, want between %v and %v", mid.searchBrightness, to.searchBrightness, from.searchBrightness)
	}

	retargetAt := start.Add(paneTransitionDuration / 2)
	back := paneAppearance{sidebarWidth: 34, searchBrightness: 1, sidebarBrightness: 1}
	visible := p.current(retargetAt)
	p.frame = visible
	if !p.retarget(back, retargetAt) {
		t.Fatal("rapid retarget did not start a transition")
	}
	if p.from != visible {
		t.Fatalf("retarget started from %+v, want visible %+v", p.from, visible)
	}
	if !p.finish(retargetAt.Add(paneTransitionDuration+time.Nanosecond)) || p.active || p.to != back {
		t.Fatalf("transition did not settle at %+v: %+v", back, p)
	}
}

func TestFocusedTreeMeasuresOnlyVisibleRowsAndRespectsEditorMinimum(t *testing.T) {
	m := &Model{Width: 80, Height: 16, Focus: "tree", Rows: make([]treeRow, 8)}
	m.Rows[0].Label = strings.Repeat("界", 50)
	m.Selected = 7
	if got, want := m.layout().sidebarWidth, m.baseLayout().sidebarWidth; got != want {
		t.Fatalf("an offscreen label expanded the sidebar: got %d, want %d", got, want)
	}
	m.Selected = 0
	if got := m.layout(); got.editorWidth != minimumEditorWidth {
		t.Fatalf("wide label did not stop at the minimum editor width: %+v", got)
	}
}

func TestPaneTransitionUpdatesEditorAndIgnoresFramesFromBeforeResize(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Rows[0].Label = strings.Repeat("界", 20)
	m.animatePanes = true
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	start := m.layout().sidebarWidth

	press(m, tea.KeyTab, "", 0)
	if !m.paneTransition.active {
		t.Fatal("focus change did not start animation")
	}
	showFrame := paneTransitionTick{
		when:       m.paneTransition.startedAt.Add(paneTransitionDuration / 2),
		generation: m.paneTransition.generation,
	}
	m.Update(showFrame)
	visible := m.paneAppearance()
	if visible.sidebarWidth <= start || visible.sidebarWidth >= m.desiredPaneAppearance().sidebarWidth {
		t.Fatalf("sidebar did not slide through an intermediate width: %+v", visible)
	}
	if width, _ := m.layout().editorSize(); m.Editor.Area.Width() != width {
		t.Fatalf("editor still uses %d columns during slide, want %d", m.Editor.Area.Width(), width)
	}

	press(m, tea.KeyTab, "", tea.ModShift)
	if m.paneTransition.from != visible {
		t.Fatal("rapid focus change jumped away from the rendered frame")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 16})
	m.Update(showFrame)
	if m.paneTransition.active || m.layout().sidebarWidth != compactSidebarWidth {
		t.Fatal("a stale frame restarted the slide after resize")
	}
	if width, _ := m.layout().editorSize(); m.Editor.Area.Width() != width {
		t.Fatalf("editor still uses %d columns after resize, want %d", m.Editor.Area.Width(), width)
	}
}
