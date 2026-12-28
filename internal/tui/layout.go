//go:build !plan9

package tui

import (
	"charm.land/lipgloss/v2"
	"github.com/naterator/notes/internal/termtext"
)

// Two columns approximate the visual width of one terminal row.
const logoRightPadding = 2

const (
	// compactSidebarWidth leaves the sidebar heading readable while giving an
	// active editor as much room as possible.
	compactSidebarWidth = 18
	// A tree expansion must never squeeze the editor below this width. This is
	// also the minimum useful width for wrapped editor content.
	minimumEditorWidth = 24
)

// All panes share this cell budget so padding cannot hide the status/footer.
type screenLayout struct {
	width, bodyHeight, editorWidth, sidebarWidth int
}

// layoutFor gives the editor and tree the rows the retired permanent search
// bar used to reserve. The frame still has its top and bottom margins and the
// two blank separator rows around the body and footer.
func layoutFor(width, height int) screenLayout {
	width, height = max(80, width), max(16, height)
	inner := width - 4
	sidebar := min(34, max(24, inner/4))
	return screenLayout{inner, height - 6, inner - sidebar - 2, sidebar}
}

// paneAppearance describes the geometry and visual intensity of the two
// panes. Brightness is a multiplier: 1 is the normal appearance and .5 is the
// inactive/dimmed appearance.
type paneAppearance struct {
	sidebarWidth      int
	sidebarBrightness float64
}

func (m *Model) baseLayout() screenLayout {
	return layoutFor(m.Width, m.Height)
}

// treeViewport returns the rows visible in the tree for the given content
// height. Keeping this calculation in one place prevents width-fitting and
// rendering from disagreeing about which rows are currently on screen.
func (m *Model) treeViewport(height int) (start, end int) {
	if height <= 0 || len(m.Rows) == 0 {
		return 0, 0
	}
	selected := min(max(m.Selected, 0), len(m.Rows)-1)
	if selected >= height {
		start = selected - height + 1
	}
	end = min(len(m.Rows), start+height)
	return start, end
}

func (m *Model) treePaneTitle() string {
	// Keep the complete heading readable at the compact sidebar width. The
	// active tree order is shown in the footer status while the tree is focused.
	return "Tags / notes"
}

func (m *Model) desiredPaneAppearance() paneAppearance {
	base := m.baseLayout()
	sidebar := base.sidebarWidth
	switch m.Focus {
	case "editor":
		sidebar = compactSidebarWidth
	case "tree":
		// The tree has four horizontal padding cells plus a two-cell row
		// marker. Add the same six cells here so an untruncated visible label
		// remains untruncated after the row is rendered.
		start, end := m.treeViewport(base.treeHeight())
		maxLabel := lipgloss.Width(m.treePaneTitle())
		for _, row := range m.Rows[start:end] {
			maxLabel = max(maxLabel, lipgloss.Width(termtext.Line(row.Label)))
		}
		sidebar = max(sidebar, maxLabel+6)
		// Keep a real editor alongside a long tag or note title. The right
		// edge of the sidebar stays fixed; expansion therefore consumes the
		// editor's width from the left.
		sidebar = min(sidebar, base.width-2-minimumEditorWidth)
	}
	sidebarBrightness := .5
	if m.Focus == "tree" {
		sidebarBrightness = 1
	}
	return paneAppearance{sidebarWidth: sidebar, sidebarBrightness: sidebarBrightness}
}

// paneAppearance is deliberately the only read path for pane geometry. When
// animation is disabled (the default for tests and non-interactive callers),
// it returns the target exactly. During an enabled transition it exposes the
// interpolated frame held by paneTransition.
func (m *Model) paneAppearance() paneAppearance {
	if m.animatePanes && m.paneTransition.initialized {
		return m.paneTransition.frame
	}
	return m.desiredPaneAppearance()
}

func (m *Model) layout() screenLayout {
	base := m.baseLayout()
	appearance := m.paneAppearance()
	maxSidebar := base.width - 2 - minimumEditorWidth
	sidebar := min(maxSidebar, max(compactSidebarWidth, appearance.sidebarWidth))
	return screenLayout{base.width, base.bodyHeight, base.width - sidebar - 2, sidebar}
}

// The editor has a two-cell right inset and uses the first row for its
// heading. The sidebar retains its top inset and trailing blank row.
func (l screenLayout) editorSize() (int, int) { return l.editorWidth - 2, l.bodyHeight - 2 }

func (l screenLayout) treeHeight() int { return l.bodyHeight - 4 }

func (m *Model) sizeEditor() {
	if m.Editor != nil {
		width, height := m.layout().editorSize()
		compact := m.editorLayoutCompact()
		layoutChanged := m.Editor.layoutCompact != compact
		if layoutChanged {
			m.Editor.layoutCompact = compact
		}
		// Width-only pane frames arrive frequently during a transition. Avoid
		// rebuilding the editor's render buffer when neither dimension nor its
		// layout mode changed; this preserves the cursor/viewport and keeps a
		// resize animation cheap.
		if layoutChanged || m.Editor.Area.Width() != width || m.Editor.Area.Height() != height {
			m.Editor.SetSize(width, height)
		}
	}
}
