//go:build !plan9

package tui

// Two columns approximate the visual width of one terminal row.
const logoRightPadding = 2

// The native image spans the four-row card and carries its own transparent
// margins. The three-row text badge gets one blank row above and below it.
func (m *Model) searchBarHeight() int {
	if m.nativeLogo() != "" {
		return nativeLogoHeight
	}
	return textLogoHeight + 2
}

// All panes share this cell budget so padding cannot hide the status/footer.
type screenLayout struct {
	width, bodyHeight, editorWidth, sidebarWidth int
}

func layoutFor(width, height, searchHeight int) screenLayout {
	width, height = max(80, width), max(16, height)
	inner := width - 4
	sidebar := min(34, max(24, inner/4))
	return screenLayout{inner, height - searchHeight - 5, inner - sidebar - 2, sidebar}
}

func (m *Model) layout() screenLayout { return layoutFor(m.Width, m.Height, m.searchBarHeight()) }

func (l screenLayout) editorSize() (int, int) { return l.editorWidth - 4, l.bodyHeight - 3 }

func (m *Model) sizeEditor() {
	m.searchHeight = m.searchBarHeight()
	if m.Editor != nil {
		m.Editor.SetSize(m.layout().editorSize())
	}
}
