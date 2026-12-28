//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"testing"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func compactMarkdownModel(t *testing.T, content string, width, height int) *Model {
	return compactMarkdownModelMode(t, content, width, height, "vim")
}

func compactMarkdownModelMode(t *testing.T, content string, width, height int, flavor string) *Model {
	t.Helper()
	m := markdownViewModel(t, content)
	if flavor != "vim" {
		m.Flavor = flavor
		m.Config.TUI.EditorMode = flavor
		e := ptrEditor(NewEditor(flavor, content))
		e.Area.SetVirtualCursor(!m.realCursor)
		m.Editor = e
	}
	m.Config.Color = "always"
	m.setMarkdownView("rendered")
	_, _ = m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	m.focus("editor")
	return m
}

func compactTopSourceRow(m *Model) int {
	top := m.Editor.Area.ScrollYOffset()
	visual := 0
	for i, row := range m.Editor.layoutRows {
		height := 1
		if i < len(m.Editor.layoutHeights) {
			height = max(1, m.Editor.layoutHeights[i])
		}
		if top < visual+height {
			return row.sourceRow
		}
		visual += height
	}
	return -1
}

func compactFrameText(m *Model, row int) string {
	if row < 0 || row >= len(m.editorFrame.rows) {
		return ""
	}
	return strings.TrimRight(m.editorFrame.rows[row].text, " ")
}

// compactFrameDisplayText also removes traditional selection markers.
func compactFrameDisplayText(m *Model, row int) string {
	text := compactFrameText(m, row)
	text = strings.ReplaceAll(text, "⟦", "")
	return strings.ReplaceAll(text, "⟧", "")
}

func compactRowMarker(m *Model, view tea.View, row int) bool {
	lines := strings.Split(ansi.Strip(view.Content), "\n")
	y := m.pointerFrame.editor.Min.Y + row
	if y < 0 || y >= len(lines) {
		return false
	}
	left, _, ok := strings.Cut(lines[y], editorWrapMarker)
	return ok && ansi.StringWidth(left) == m.pointerFrame.editor.Max.X+1
}

func compactSourceRowFor(m *Model, sourceRow int) []editorLayoutRow {
	var rows []editorLayoutRow
	for _, row := range m.Editor.layoutRows {
		if row.sourceRow == sourceRow && row.kind == layoutRenderedRow {
			rows = append(rows, row)
		}
	}
	return rows
}

func TestCompactMarkdownBulletLinkOnlyReservesVisibleRows(t *testing.T) {
	url := "https://example.invalid/" + strings.Repeat("a-very-long-path-", 8)
	content := "# Notes\n\n- [training guide](" + url + ") and trailing text\n\n- second bullet\n- third bullet\n"
	m := compactMarkdownModel(t, content, 96, 32)
	if wrap := textareaLineHeight("- [training guide]("+url+") and trailing text", m.Editor.Area.Width()); wrap < 3 {
		t.Fatalf("fixture source wraps into %d rows, want several hidden URL rows", wrap)
	}
	m.Editor.Pos = 0
	m.Editor.render()
	view := m.View()
	if !m.Editor.compactWindow {
		t.Fatal("colored rendered view did not use the compact layout")
	}
	want := []string{
		"# Notes",
		"",
		"• training guide ↗ example.invalid and trailing text",
		"",
		"• second bullet",
		"• third bullet",
	}
	for i, row := range want {
		if got := compactFrameText(m, i); got != row {
			t.Fatalf("editor row %d = %q, want %q", i, got, row)
		}
		if compactRowMarker(m, view, i) {
			t.Fatalf("editor row %d has a continuation marker: compact rows must follow immediately", i)
		}
	}
	if rows := compactSourceRowFor(m, 2); len(rows) != 1 || rows[0].renderCount != 1 {
		t.Fatalf("rendered bullet rows = %+v, want one visible row", rows)
	}
	if m.Editor.Value() != content {
		t.Fatalf("rendered layout changed stored bytes: %q", m.Editor.Value())
	}
	if m.Dirty {
		t.Fatal("rendering compact Markdown marked the note dirty")
	}
}

func TestCompactMarkdownEnterClickLeaveAndCollapse(t *testing.T) {
	url := "https://example.invalid/" + strings.Repeat("a-very-long-path-", 8)
	content := "# Notes\n\n- [training guide](" + url + ") and trailing text\n\n- second bullet\n- third bullet\n"
	m := compactMarkdownModel(t, content, 96, 32)
	m.Editor.Pos = 0
	m.Editor.render()
	view := m.View()
	lines := strings.Split(ansi.Strip(view.Content), "\n")
	y := m.pointerFrame.editor.Min.Y + 2
	at := strings.Index(lines[y], "trailing")
	if at < 0 {
		t.Fatalf("compact rendered row missing trailing text: %q", lines[y])
	}
	wantPos := len([]rune(content[:strings.Index(content, "trailing")]))
	m.Update(tea.MouseClickMsg{X: ansi.StringWidth(lines[y][:at]), Y: y, Button: tea.MouseLeft})
	if m.Focus != "editor" || m.Editor.Pos != wantPos {
		t.Fatalf("click on compact rendered row reached %s/%d, want editor/%d", m.Focus, m.Editor.Pos, wantPos)
	}
	if m.Editor.Value() != content || m.Dirty {
		t.Fatal("clicking a compact rendered row changed stored bytes or dirtied the note")
	}

	view = m.View()
	if m.Editor.layoutRows[2].kind != layoutSourceRow || m.Editor.layoutRows[2].sourceRow != 2 {
		t.Fatalf("active bullet row = %+v, want editable source row 2", m.Editor.layoutRows[2])
	}
	sourceStart := -1
	for row := 0; row < len(m.editorFrame.rows); row++ {
		if strings.HasPrefix(compactFrameText(m, row), "- [") {
			sourceStart = row
			break
		}
	}
	if sourceStart < 0 {
		t.Fatal("entering the bullet row did not show the full source URL")
	}
	sourceEnd := -1
	for row := sourceStart; row < len(m.editorFrame.rows); row++ {
		if strings.Contains(compactFrameText(m, row), ") and trailing text") {
			sourceEnd = row
			break
		}
	}
	if sourceEnd < sourceStart {
		t.Fatalf("active source URL did not continue across wrapped rows from row %d", sourceStart)
	}
	if sourceEnd-sourceStart+1 < 3 {
		t.Fatalf("active source URL spans %d rows, want several visible source wrap rows", sourceEnd-sourceStart+1)
	}
	for row := sourceStart; row <= sourceEnd; row++ {
		has := compactRowMarker(m, view, row)
		if row < sourceEnd && !has {
			t.Fatalf("active source row %d lacks its continuation marker", row)
		}
		if row == sourceEnd && has {
			t.Fatalf("last active source row %d has a continuation marker", row)
		}
	}
	if compactFrameText(m, sourceEnd+1) != "" || compactFrameText(m, sourceEnd+2) != "• second bullet" {
		t.Fatalf("after active source rows: row %d=%q row %d=%q; want one authored blank row then the next bullet",
			sourceEnd+1, compactFrameText(m, sourceEnd+1), sourceEnd+2, compactFrameText(m, sourceEnd+2))
	}
	x, cursorRow, ok := m.editorFrame.cellAt(m.Editor.Pos)
	editor := m.pointerFrame.editor
	if !ok || view.Cursor == nil || view.Cursor.Position != (tea.Position{X: editor.Min.X + x, Y: editor.Min.Y + cursorRow}) {
		t.Fatalf("cursor projection = %+v, frame cell = %d,%d ok=%t", view.Cursor, x, cursorRow, ok)
	}

	// Leave the logical line: it collapses back to one rendered row and the
	// next bullets follow after the authored blank line.
	press(m, 'j', "j", 0)
	press(m, 'j', "j", 0)
	view = m.View()
	for row, want := range map[int]string{
		2: "• training guide ↗ example.invalid and trailing text",
		3: "",
		4: "- second bullet",
		5: "• third bullet",
	} {
		if got := compactFrameText(m, row); got != want {
			t.Fatalf("after leaving, editor row %d = %q, want %q", row, got, want)
		}
		if compactRowMarker(m, view, row) {
			t.Fatalf("after leaving, editor row %d still has a continuation marker", row)
		}
	}
	if m.Editor.Value() != content || m.Dirty {
		t.Fatal("entering and leaving the rendered line changed stored bytes or dirtied the note")
	}
}

func TestCompactMarkdownManyConsecutiveLinksFillViewport(t *testing.T) {
	var b strings.Builder
	b.WriteString("# Links\n\n")
	for i := 0; i < 15; i++ {
		fmt.Fprintf(&b, "- [Item %02d](https://example.invalid/%s) done\n", i, strings.Repeat("path-segment-", 16))
	}
	b.WriteString("\nEnd\n")
	content := b.String()
	m := compactMarkdownModel(t, content, 104, 28)
	if wrap := textareaLineHeight(fmt.Sprintf("- [Item 00](https://example.invalid/%s) done", strings.Repeat("path-segment-", 16)), m.Editor.Area.Width()); wrap < 4 {
		t.Fatalf("fixture URL source wraps into %d rows, want several hidden rows per link", wrap)
	}
	m.Editor.Pos = 0
	m.Editor.render()
	view := m.View()
	height := m.Editor.Area.Height()
	lastLinkRow := min(height, 17)
	visible := 0
	for row := 2; row < lastLinkRow; row++ {
		want := fmt.Sprintf("• Item %02d ↗ example.invalid done", row-2)
		if got := compactFrameText(m, row); got != want {
			t.Fatalf("editor row %d = %q, want compact link %q", row, got, want)
		}
		if compactRowMarker(m, view, row) {
			t.Fatalf("compact link row %d has a phantom continuation marker", row)
		}
		visible++
	}
	if visible < 8 {
		t.Fatalf("only %d compact links fit in the %d-row viewport; blank rows still consume space", visible, height)
	}
	if m.Editor.Value() != content {
		t.Fatal("compact link list changed stored bytes")
	}
}

func TestCompactMarkdownNarrowWrappedRenderedRowResizeAndTransitions(t *testing.T) {
	url := "https://example.invalid/" + strings.Repeat("a-very-long-path-", 8)
	content := "# Notes\n\n- [training guide](" + url + ") and trailing text that keeps going for several words to wrap\n\n- second bullet\n"
	m := compactMarkdownModel(t, content, 80, 30)
	m.Editor.Pos = 0
	m.Editor.render()
	view := m.View()
	renderedRows := compactSourceRowFor(m, 2)
	if len(renderedRows) < 2 {
		t.Fatalf("narrow rendered bullet rows = %d, want visible wrapping across multiple rows", len(renderedRows))
	}
	renderedCount := len(renderedRows)
	if renderedCount != renderedRows[0].renderCount || renderedRows[len(renderedRows)-1].renderIndex != renderedCount-1 {
		t.Fatalf("rendered row indices = %+v, want a complete visual row sequence", renderedRows)
	}
	if compactFrameText(m, 0) != "# Notes" || compactFrameText(m, 1) != "" {
		t.Fatalf("prefix rows = %q, %q", compactFrameText(m, 0), compactFrameText(m, 1))
	}
	for row := 2; row < 2+renderedCount; row++ {
		text := compactFrameText(m, row)
		if strings.Contains(text, "https://") || strings.Contains(text, "](") {
			t.Fatalf("inactive rendered row %d leaked hidden URL source: %q", row, text)
		}
		has := compactRowMarker(m, view, row)
		if row < 1+renderedCount && !has {
			t.Fatalf("wrapped rendered row %d lacks its continuation marker", row)
		}
		if row == 1+renderedCount && has {
			t.Fatalf("last wrapped rendered row %d has a continuation marker", row)
		}
	}
	if !strings.Contains(compactFrameText(m, 2), "• training guide ↗ example.invalid") {
		t.Fatalf("first rendered row = %q", compactFrameText(m, 2))
	}
	if compactFrameText(m, 2+renderedCount) != "" || compactFrameText(m, 3+renderedCount) != "• second bullet" {
		t.Fatalf("after wrapped rendered rows: row %d=%q row %d=%q", 2+renderedCount, compactFrameText(m, 2+renderedCount), 3+renderedCount, compactFrameText(m, 3+renderedCount))
	}

	// Enter the logical line: full source with its own, larger wrap height.
	press(m, 'j', "j", 0)
	press(m, 'j', "j", 0)
	if got, want := m.Editor.Pos, len([]rune("# Notes\n\n")); got != want {
		t.Fatalf("j j landed at %d, want source row start %d", got, want)
	}
	view = m.View()
	sourceStart := -1
	for row := 0; row < len(m.editorFrame.rows); row++ {
		if strings.HasPrefix(compactFrameText(m, row), "- [") {
			sourceStart = row
			break
		}
	}
	sourceEnd := -1
	for row := sourceStart; sourceStart >= 0 && row < len(m.editorFrame.rows); row++ {
		if strings.Contains(compactFrameText(m, row), "words to wrap") {
			sourceEnd = row
			break
		}
	}
	sourceRows := sourceEnd - sourceStart + 1
	if sourceStart < 0 || sourceRows <= renderedCount {
		t.Fatalf("active source rows = %d (start %d), want more than %d rendered rows", sourceRows, sourceStart, renderedCount)
	}
	for row := sourceStart; row <= sourceEnd; row++ {
		has := compactRowMarker(m, view, row)
		if row < sourceEnd && !has {
			t.Fatalf("active source row %d lacks a continuation marker", row)
		}
		if row == sourceEnd && has {
			t.Fatalf("last active source row %d has a continuation marker", row)
		}
	}
	if compactFrameText(m, sourceEnd+1) != "" || compactFrameText(m, sourceEnd+2) != "• second bullet" {
		t.Fatalf("after source rows: %q, %q", compactFrameText(m, sourceEnd+1), compactFrameText(m, sourceEnd+2))
	}
	if view.Cursor == nil {
		t.Fatal("missing native cursor while the active source row is shown")
	}
	cursorRow := view.Cursor.Position.Y - m.pointerFrame.editor.Min.Y
	if cursorRow != sourceStart {
		t.Fatalf("active cursor row = %d (cursor %+v), want source start row %d", cursorRow, view.Cursor, sourceStart)
	}

	// Resize while the long source line is active: it stays active, editable
	// and its wrap rows, arrows and trailing content track the new width.
	_, _ = m.Update(tea.WindowSizeMsg{Width: 104, Height: 30})
	view = m.View()
	if m.Editor.Pos != len([]rune("# Notes\n\n")) || m.Editor.Value() != content {
		t.Fatal("resize moved the source cursor or changed stored bytes")
	}
	wideEnd := -1
	wideStart := -1
	for row := 0; row < len(m.editorFrame.rows); row++ {
		if wideStart < 0 && strings.HasPrefix(compactFrameText(m, row), "- [") {
			wideStart = row
		}
		if wideStart >= 0 && strings.Contains(compactFrameText(m, row), "words to wrap") {
			wideEnd = row
			break
		}
	}
	wideRows := wideEnd - wideStart + 1
	if wideStart < 0 || wideRows >= sourceRows || wideRows < 2 {
		t.Fatalf("wide active source rows = %d, want fewer than %d and at least 2", wideRows, sourceRows)
	}
	for row := wideStart; row <= wideEnd; row++ {
		has := compactRowMarker(m, view, row)
		if row < wideEnd && !has {
			t.Fatalf("resized source row %d lacks a continuation marker", row)
		}
		if row == wideEnd && has {
			t.Fatalf("last resized source row %d has a continuation marker", row)
		}
	}
	if compactFrameText(m, wideEnd+1) != "" || compactFrameText(m, wideEnd+2) != "• second bullet" {
		t.Fatalf("after resized source: %q, %q", compactFrameText(m, wideEnd+1), compactFrameText(m, wideEnd+2))
	}
	if view.Cursor == nil {
		t.Fatal("resize hid the native cursor")
	}
	if y := view.Cursor.Position.Y - m.pointerFrame.editor.Min.Y; y < 0 || y >= m.Editor.Area.Height() {
		t.Fatalf("resized cursor row %d is outside the %d-row viewport", y, m.Editor.Area.Height())
	}

	// Back to the narrow viewport and leave the logical line: it collapses to
	// its rendered wrap rows again and the next bullet follows the blank line.
	_, _ = m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	press(m, 'j', "j", 0)
	press(m, 'j', "j", 0)
	m.View()
	if got, want := m.Editor.Pos, len([]rune(content[:strings.Index(content, "- second bullet")])); got != want {
		t.Fatalf("leaving landed at %d, want second bullet start %d", got, want)
	}
	collapsed := compactSourceRowFor(m, 2)
	if len(collapsed) != renderedCount {
		t.Fatalf("collapsed rendered rows = %d, want %d", len(collapsed), renderedCount)
	}
	second := -1
	for row := 0; row < len(m.editorFrame.rows); row++ {
		if compactFrameText(m, row) == "- second bullet" {
			second = row
			break
		}
	}
	if second < 0 || compactFrameText(m, second-1) != "" {
		t.Fatalf("second bullet row = %d, previous row = %q; want active source after the authored blank row", second, compactFrameText(m, second-1))
	}
	for row := 2; row < 2+renderedCount; row++ {
		if text := compactFrameText(m, row); strings.Contains(text, "https://") || strings.Contains(text, "](") || text == "" {
			t.Fatalf("collapsed rendered row %d = %q, want visible rendered text", row, text)
		}
	}
	if m.Editor.Value() != content {
		t.Fatal("narrow/resize transitions changed stored bytes")
	}
}

func TestCompactMarkdownExactWidthRowsHaveNoPhantomCursorRow(t *testing.T) {
	t.Run("rules", func(t *testing.T) {
		content := "# Heading\n\nFirst paragraph\n\n---\n\nNext paragraph\n\nTitle\n=======\n\n- [Short](https://example.org/long) the end\n\nAfter\n"
		m := compactMarkdownModel(t, content, 102, 36)
		m.Editor.Pos = len(m.Editor.Text)
		m.Editor.render()
		view := m.View()
		width := m.Editor.Area.Width()
		want := []string{
			" Heading", "", "First paragraph", "", strings.Repeat("─", width), "",
			"Next paragraph", "", "Title", strings.Repeat("═", width), "",
			"• Short ↗ example.org the end", "", "After",
		}
		for row, expected := range want {
			if got := compactFrameText(m, row); got != expected {
				t.Fatalf("editor row %d = %q, want %q", row, got, expected)
			}
			if compactRowMarker(m, view, row) {
				t.Fatalf("exact-width rendered row %d has a phantom continuation marker", row)
			}
		}
		for _, row := range []int{4, 9} {
			layout := m.Editor.layoutRows[row]
			if layout.kind != layoutRenderedRow || layout.renderCount != 1 || ansi.StringWidth(layout.fullText) != width || ansi.StringWidth(layout.text) >= width {
				t.Fatalf("rule layout row %d = %+v, want one full-width rendered row without the cursor cell", row, layout)
			}
			if got := compactFrameText(m, row+1); got != "" {
				t.Fatalf("row after full-width rule = %q, want authored blank row", got)
			}
		}
	})

	t.Run("full width link", func(t *testing.T) {
		url := "https://example.org/" + strings.Repeat("a", 200)
		content := fmt.Sprintf("- [Go](%s) %s\n\nAfter\n", url, strings.Repeat("x", 61))
		m := compactMarkdownModel(t, content, 106, 32)
		width := m.Editor.Area.Width()
		const prefix = "• Go ↗ example.org "
		if extra := width - ansi.StringWidth(prefix) - 61; extra != 0 {
			content = fmt.Sprintf("- [Go](%s) %s\n\nAfter\n", url, strings.Repeat("x", 61+extra))
			m.Editor.replaceText(content, len(m.Editor.Text))
		}
		m.Editor.Pos = len(m.Editor.Text)
		m.Editor.render()
		view := m.View()
		expected := prefix + strings.Repeat("x", width-ansi.StringWidth(prefix))
		if got := compactFrameText(m, 0); got != expected {
			t.Fatalf("full-width rendered row = %q, want %q", got, expected)
		}
		if ansi.StringWidth(expected) != width {
			t.Fatalf("fixture rendered row width = %d cells, want widget width %d", ansi.StringWidth(expected), width)
		}
		if got := compactFrameText(m, 1); got != "" {
			t.Fatalf("row after full-width rendered row = %q, want authored blank row", got)
		}
		if got := compactFrameText(m, 2); got != "After" {
			t.Fatalf("row after authored blank = %q, want After immediately", got)
		}
		for row := 0; row <= 2; row++ {
			if compactRowMarker(m, view, row) {
				t.Fatalf("row %d has a phantom continuation marker", row)
			}
		}
		layout := m.Editor.layoutRows[0]
		if layout.kind != layoutRenderedRow || layout.renderCount != 1 || ansi.StringWidth(layout.fullText) != width || ansi.StringWidth(layout.text) >= width {
			t.Fatalf("full-width link layout = %+v, want shortened textarea row with full rendered text", layout)
		}
		lastX := len([]rune(content[:strings.LastIndex(content, "x")]))
		if x, y, ok := m.editorFrame.cellAt(lastX); !ok || y != 0 || x != width-1 {
			t.Fatalf("final cell projection = %d,%d ok=%t, want %d,0", x, y, ok, width-1)
		}
		editor := m.pointerFrame.editor
		m.Update(tea.MouseClickMsg{X: editor.Min.X + width - 1, Y: editor.Min.Y, Button: tea.MouseLeft})
		if m.Focus != "editor" || m.Editor.Pos != lastX {
			t.Fatalf("click on final cell reached %s/%d, want editor/%d", m.Focus, m.Editor.Pos, lastX)
		}
	})
}

func TestCompactMarkdownTrailingSpacesStayVisibleAndCompact(t *testing.T) {
	url := "https://example.org/" + strings.Repeat("abc/def/", 48) + "?p=FIRST"
	const renderedLine = "• Read training guide ↗ example.org now."
	for spaces := 0; spaces <= 4; spaces++ {
		t.Run(fmt.Sprintf("%d trailing spaces", spaces), func(t *testing.T) {
			content := fmt.Sprintf("- Read [training guide](%s) now.%s\n\nAfter\n", url, strings.Repeat(" ", spaces))
			m := compactMarkdownModel(t, content, 110, 30)
			m.Editor.Pos = len(m.Editor.Text)
			m.Editor.render()
			view := m.View()
			width := m.Editor.Area.Width()
			if wrap := textareaLineHeight(fmt.Sprintf("- Read [training guide](%s) now.%s", url, strings.Repeat(" ", spaces)), width); wrap < 4 {
				t.Fatalf("fixture hidden source wraps into %d rows, want several", wrap)
			}
			rows := compactSourceRowFor(m, 0)
			if len(rows) != 1 || rows[0].renderCount != 1 {
				t.Fatalf("trailing spaces %d rendered rows = %+v, want one compact visible row", spaces, rows)
			}
			if !strings.HasSuffix(rows[0].fullText, renderedLine+strings.Repeat(" ", spaces)) {
				t.Fatalf("rendered text %q lost its %d authored trailing spaces", rows[0].fullText, spaces)
			}
			if got := compactFrameText(m, 0); got != renderedLine {
				t.Fatalf("row 0 = %q, want %q", got, renderedLine)
			}
			if compactFrameText(m, 1) != "" || compactFrameText(m, 2) != "After" {
				t.Fatalf("rows after compact link = %q, %q; want authored blank row then After", compactFrameText(m, 1), compactFrameText(m, 2))
			}
			for row := 0; row <= 2; row++ {
				if compactRowMarker(m, view, row) {
					t.Fatalf("row %d has a continuation marker with %d trailing spaces", row, spaces)
				}
			}
			for row := 0; row < min(len(m.editorFrame.rows), 8); row++ {
				if strings.Contains(compactFrameText(m, row), "https://") || strings.Contains(compactFrameText(m, row), "abc/def") {
					t.Fatalf("row %d leaked the hidden URL source: %q", row, compactFrameText(m, row))
				}
			}
			if m.Editor.Value() != content {
				t.Fatal("trailing-space rendering changed stored bytes")
			}
		})
	}

	t.Run("whitespace-only wrap keeps visible rows", func(t *testing.T) {
		content := fmt.Sprintf("- Read [training guide](%s) now.%s\n\nAfter\n", url, strings.Repeat(" ", 300))
		m := compactMarkdownModel(t, content, 110, 30)
		m.Editor.Pos = len(m.Editor.Text)
		m.Editor.render()
		view := m.View()
		width := m.Editor.Area.Width()
		sourceWrap := textareaLineHeight(fmt.Sprintf("- Read [training guide](%s) now.%s", url, strings.Repeat(" ", 300)), width)
		rows := compactSourceRowFor(m, 0)
		if len(rows) < 2 {
			t.Fatalf("visible whitespace-only wrap rows = %d, want wrapping from the visible text", len(rows))
		}
		if len(rows) >= sourceWrap {
			t.Fatalf("trailing-space wrap rows = %d, source URL rows = %d; trailing spaces kept the hidden source budget", len(rows), sourceWrap)
		}
		for row := 0; row < len(rows); row++ {
			if row == 0 && !strings.HasPrefix(rows[row].fullText, renderedLine) {
				t.Fatalf("first visible row = %q, want %q prefix", rows[row].fullText, renderedLine)
			}
			if row > 0 && strings.TrimSpace(rows[row].fullText) != "" {
				t.Fatalf("whitespace continuation row %d = %q, want only authored trailing spaces", row, rows[row].fullText)
			}
			has := compactRowMarker(m, view, row)
			if row < len(rows)-1 && !has {
				t.Fatalf("visible whitespace continuation row %d lacks a marker", row)
			}
			if row == len(rows)-1 && has {
				t.Fatalf("last whitespace wrap row %d has a continuation marker", row)
			}
		}
		if compactFrameText(m, len(rows)) != "" || compactFrameText(m, len(rows)+1) != "After" {
			t.Fatalf("rows after trailing-space wrap = %q, %q; want authored blank row then After", compactFrameText(m, len(rows)), compactFrameText(m, len(rows)+1))
		}
		for row := 0; row < min(len(m.editorFrame.rows), len(rows)+2); row++ {
			if strings.Contains(compactFrameText(m, row), "https://") || strings.Contains(compactFrameText(m, row), "abc/def") {
				t.Fatalf("row %d leaked the hidden URL source: %q", row, compactFrameText(m, row))
			}
		}
	})
}

func TestCompactMarkdownOversizedParagraphStaysVisibleAsSourceRow(t *testing.T) {
	words := strings.TrimSuffix(strings.Repeat("word ", 600), " ")
	paragraph := "**" + words + "**"
	content := "# Top\n\n" + paragraph + "\n\nAfter\n"
	m := compactMarkdownModel(t, content, 80, 20)
	span := min(10000, max(64, 4*max(1, m.Editor.Area.Height())))
	maxRendered := max(1, span-span/2-1)
	if ansi.StringWidth(words) <= maxRendered*m.Editor.Area.Width() {
		t.Fatalf("fixture rendered width %d does not exceed compact budget %d", ansi.StringWidth(words), maxRendered*m.Editor.Area.Width())
	}
	m.Editor.Pos = 0
	m.Editor.render()
	view := m.View()
	found := false
	for _, row := range m.Editor.layoutRows {
		if row.sourceRow == 2 && row.kind == layoutSourceRow {
			found = true
		}
	}
	if !found {
		t.Fatalf("oversized rendered paragraph vanished from the compact window: %+v", m.Editor.layoutRows)
	}
	if got := compactFrameText(m, 2); !strings.HasPrefix(got, "**word word") {
		t.Fatalf("oversized paragraph row = %q, want its visible source fallback", got)
	}
	if !compactRowMarker(m, view, 2) {
		t.Fatal("oversized source fallback lost its continuation marker")
	}

	// With the cursor after the paragraph, it remains in the window as a
	// visible source row instead of disappearing at the window edge.
	m.Editor.Pos = strings.Index(content, "After")
	if m.Editor.Pos < 0 {
		t.Fatal("fixture lost the trailing line")
	}
	m.Editor.render()
	view = m.View()
	if len(m.Editor.layoutRows) == 0 || m.Editor.layoutRows[len(m.Editor.layoutRows)-1].sourceRow < 4 {
		t.Fatalf("cursor after the oversized paragraph lost trailing rows: %+v", m.Editor.layoutRows)
	}
	afterRow := -1
	for row := 0; row < len(m.editorFrame.rows); row++ {
		if compactFrameText(m, row) == "After" {
			afterRow = row
			break
		}
	}
	if afterRow <= 0 {
		t.Fatalf("After row = %d, want visible after its preceding paragraph source rows", afterRow)
	}
	visibleTail := false
	for row := 0; row < afterRow; row++ {
		if strings.Contains(compactFrameText(m, row), "word") {
			visibleTail = true
			break
		}
	}
	if !visibleTail {
		t.Fatalf("rows before After lack the visible oversized paragraph: %+v", m.editorFrame.rows[:afterRow])
	}
	if view.Cursor == nil {
		t.Fatal("missing cursor on After")
	}
	if cursorRow := view.Cursor.Position.Y - m.pointerFrame.editor.Min.Y; cursorRow < 0 || cursorRow >= m.Editor.Area.Height() {
		t.Fatalf("cursor on After is outside the viewport at row %d", cursorRow)
	}
	if m.Editor.Value() != content {
		t.Fatal("oversized paragraph fallback changed stored bytes")
	}
}

func TestCompactMarkdownModesSelectionAndSourceStayFull(t *testing.T) {
	url := "https://example.invalid/" + strings.Repeat("a-very-long-path-", 8)
	content := "# Notes\n\n- [training guide](" + url + ") and trailing text\n\n- second bullet\n"
	m := compactMarkdownModel(t, content, 80, 30)
	m.Editor.Pos = 0
	m.Editor.render()
	m.View()
	if !m.Editor.compactWindow || !strings.HasPrefix(compactFrameText(m, 2), "• training guide ↗ example.invalid") {
		t.Fatalf("rendered view did not compact: row2=%q", compactFrameText(m, 2))
	}

	checkSourceMode := func(name string) {
		t.Helper()
		m.View()
		if m.Editor.compactWindow {
			t.Fatalf("%s mode kept the compact window", name)
		}
		foundPrefix, foundURL := false, false
		for row := 0; row < len(m.editorFrame.rows); row++ {
			text := compactFrameText(m, row)
			if strings.HasPrefix(text, "- [") || strings.HasPrefix(text, "• [") {
				foundPrefix = true
			}
			if strings.Contains(text, "guide](https://example.invalid/") {
				foundURL = true
			}
		}
		if !foundPrefix || !foundURL || !strings.Contains(m.Editor.Area.Value(), "- [training guide]("+url+") and trailing text") {
			t.Fatalf("%s mode did not show the full source URL across its wrapped rows", name)
		}
		if m.Editor.Value() != content {
			t.Fatalf("%s mode changed stored bytes", name)
		}
	}

	m.setMarkdownView("highlighted")
	checkSourceMode("highlighted")
	m.setMarkdownView("source")
	checkSourceMode("source")
	m.setMarkdownView("rendered")
	m.View()
	if !m.Editor.compactWindow || compactFrameText(m, 2) != "• training guide ↗ example.invalid and trailing text" {
		t.Fatalf("returning to rendered mode row2 = %q compact=%t", compactFrameText(m, 2), m.Editor.compactWindow)
	}

	// Visual selection shows the selected line as source without expanding
	// unrelated compact rows; selecting into the URL row shows its source.
	press(m, 'v', "v", 0)
	m.View()
	if m.Editor.Mode != "VISUAL" {
		t.Fatalf("mode = %s, want VISUAL", m.Editor.Mode)
	}
	if !m.Editor.compactWindow || compactFrameText(m, 0) != "# Notes" || compactFrameText(m, 2) != "• training guide ↗ example.invalid and trailing text" {
		t.Fatalf("visual selection layout: compact=%t row0=%q row2=%q", m.Editor.compactWindow, compactFrameText(m, 0), compactFrameText(m, 2))
	}
	press(m, 'j', "j", 0)
	press(m, 'j', "j", 0)
	m.View()
	foundSource := false
	for row := 0; row < len(m.editorFrame.rows); row++ {
		text := compactFrameText(m, row)
		if strings.HasPrefix(text, "- [") || strings.Contains(text, "guide](https://example.invalid/") {
			foundSource = true
		}
	}
	if !m.Editor.compactWindow || !foundSource {
		t.Fatalf("visual selection into the URL row did not show its source: compact=%t", m.Editor.compactWindow)
	}
	press(m, 'k', "k", 0)
	press(m, 'k', "k", 0)
	press(m, tea.KeyEsc, "", 0)
	m.View()
	if m.Editor.Mode != "NORMAL" || !m.Editor.compactWindow || compactFrameText(m, 2) != "• training guide ↗ example.invalid and trailing text" {
		t.Fatalf("leaving visual selection: mode=%s compact=%t row2=%q", m.Editor.Mode, m.Editor.compactWindow, compactFrameText(m, 2))
	}

	// Colorless previews keep syntax and source layout, then compact when
	// colors return.
	m.Config.Color = "never"
	m.syncEditorLayout()
	checkSourceMode("colorless rendered")
	m.Config.Color = "always"
	m.syncEditorLayout()
	m.View()
	if !m.Editor.compactWindow || compactFrameText(m, 2) != "• training guide ↗ example.invalid and trailing text" {
		t.Fatalf("color rendered mode row2 = %q compact=%t", compactFrameText(m, 2), m.Editor.compactWindow)
	}
	if compactFrameText(m, 3) != "" || compactFrameText(m, 4) != "• second bullet" {
		t.Fatalf("color rendered rows = %q, %q, %q", compactFrameText(m, 2), compactFrameText(m, 3), compactFrameText(m, 4))
	}
}

func TestCompactMarkdownScreenMotionKeepsContinuationSourcePosition(t *testing.T) {
	var words strings.Builder
	for i := 0; i < 48; i++ {
		fmt.Fprintf(&words, "word%02d ", i)
	}
	content := "# Title\n\n- Go to [training guide](https://example.org/" + strings.Repeat("abc/def/", 48) + "?p=FIRST) now. " +
		strings.TrimSuffix(words.String(), " ") + "\n\n- Next item\n"
	m := compactMarkdownModel(t, content, 106, 38)
	m.Editor.Pos = 0
	m.Editor.render()
	m.View()
	wordRow := -1
	for row, entry := range m.Editor.layoutRows {
		if entry.kind == layoutRenderedRow && strings.HasPrefix(entry.fullText, "word16") {
			wordRow = row
			break
		}
	}
	if wordRow < 0 {
		t.Fatalf("fixture word16 row missing from compact layout: %+v", m.Editor.layoutRows)
	}
	visualRow := 0
	for row := 0; row < wordRow; row++ {
		visualRow += max(1, m.Editor.layoutHeights[row])
	}
	if visualRow >= m.Editor.Area.Height() {
		t.Fatalf("word16 visual row %d is outside the %d-row viewport", visualRow, m.Editor.Area.Height())
	}
	word16 := len([]rune(content[:strings.Index(content, "word16")]))
	pressKeys(m.Editor, fmt.Sprintf("%d H", visualRow+1))
	if m.Editor.Pos != word16 || m.Editor.Text[m.Editor.Pos] != 'w' {
		t.Fatalf("H on continuation row landed at %d (%q), want source offset %d (word16), not the logical line start %d",
			m.Editor.Pos, string(m.Editor.Text[m.Editor.Pos]), word16, m.Editor.lineStart(word16))
	}
	pressKeys(m.Editor, "r Z")
	line := string(m.Editor.Text[m.Editor.lineStart(word16):])
	if !strings.HasPrefix(line, "- Go to [training guide](https://example.org/") || !strings.Contains(line, "Zord16") {
		t.Fatalf("rZ on the continuation row changed %q, want only word16's first letter", line[:min(len(line), 80)])
	}
}

func TestCompactMarkdownMouseDragSelectsClickedText(t *testing.T) {
	urls := []struct{ name, url string }{
		{"long URL", "https://example.org/" + strings.Repeat("abc/def/", 48) + "?p=FIRST"},
		{"short URL", "https://example.org/x"},
	}
	for _, url := range urls {
		content := "# Notes\n\n- See [guide](" + url.url + ") over there.\n\nSELECTED is the target.\n\nFOLLOW line.\n\nEnd.\n"
		for _, flavor := range []string{"vim", "traditional"} {
			for _, direction := range []string{"right", "left"} {
				t.Run(url.name+"/"+flavor+"/"+direction, func(t *testing.T) {
					m := compactMarkdownModelMode(t, content, 110, 35, flavor)
					m.Editor.Pos = 0
					m.Editor.render()
					view := m.View()
					lines := strings.Split(ansi.Strip(view.Content), "\n")
					editor := m.pointerFrame.editor
					row := -1
					for y := editor.Min.Y; y < editor.Max.Y && y < len(lines); y++ {
						if strings.Contains(lines[y], "SELECTED is the target.") {
							row = y
							break
						}
					}
					if row < 0 {
						t.Fatal("compact view did not show SELECTED on one screen row")
					}
					col := strings.Index(lines[row], "SELECTED")
					startX := ansi.StringWidth(lines[row][:col])
					lastX := startX + ansi.StringWidth("SELECTED") - 1
					clickX, endX := startX, lastX
					if direction == "left" {
						clickX, endX = lastX, startX
					}
					m.Update(tea.MouseClickMsg{X: clickX, Y: row, Button: tea.MouseLeft})
					m.View()
					steps := 3
					for step := 1; step <= steps; step++ {
						x := clickX + (endX-clickX)*step/steps
						m.Update(tea.MouseMotionMsg{X: x, Y: row, Button: tea.MouseLeft})
						view = m.View()
						if got := compactFrameDisplayText(m, row-editor.Min.Y); got != "SELECTED is the target." {
							t.Fatalf("after drag step %d, clicked screen row = %q; layout moved under the pointer", step, got)
						}
					}
					m.Update(tea.MouseReleaseMsg{X: endX, Y: row, Button: tea.MouseLeft})
					a, b, selected := m.Editor.selectionRange()
					if !selected || string(m.Editor.Text[a:b]) != "SELECTED" {
						t.Fatalf("drag selection = %q (selected=%t), want exactly SELECTED", string(m.Editor.Text[a:b]), selected)
					}
					if m.Editor.Value() != content {
						t.Fatal("mouse drag before editing changed stored bytes")
					}
					if flavor == "vim" {
						press(m, 'd', "d", 0)
					} else {
						press(m, 'X', "X", 0)
					}
					got := m.Editor.Value()
					if !strings.Contains(got, "- See [guide]("+url.url+") over there.") {
						t.Fatalf("%s drag edit damaged URL source: %q", flavor, got)
					}
					if !strings.Contains(got, " is the target.") || strings.Contains(got, "SELECTED is the target.") {
						t.Fatalf("%s drag edit changed the wrong part of SELECTED: %q", flavor, got)
					}
				})
			}
		}
	}
}

func TestCompactMarkdownMouseDragExtendsToNextLines(t *testing.T) {
	urls := []struct{ name, url string }{
		{"long URL", "https://example.org/" + strings.Repeat("abc/def/", 48) + "?p=FIRST"},
		{"short URL", "https://example.org/x"},
	}
	for _, url := range urls {
		content := "# Notes\n\n- See [guide](" + url.url + ") over there.\n\nSELECTED is the target.\n\nFOLLOW line.\n\nEnd.\n"
		for _, flavor := range []string{"vim", "traditional"} {
			t.Run(url.name+"/"+flavor, func(t *testing.T) {
				m := compactMarkdownModelMode(t, content, 110, 35, flavor)
				m.Editor.Pos = 0
				m.Editor.render()
				view := m.View()
				lines := strings.Split(ansi.Strip(view.Content), "\n")
				editor := m.pointerFrame.editor
				findRow := func(text string) int {
					for y := editor.Min.Y; y < editor.Max.Y && y < len(lines); y++ {
						if strings.Contains(lines[y], text) {
							return y
						}
					}
					return -1
				}
				startRow, followRow := findRow("SELECTED is the target."), findRow("FOLLOW line.")
				if startRow < 0 || followRow < 0 {
					t.Fatal("compact view did not show SELECTED and FOLLOW")
				}
				startX := ansi.StringWidth(lines[startRow][:strings.Index(lines[startRow], "SELECTED")])
				followX := ansi.StringWidth(lines[followRow][:strings.Index(lines[followRow], "FOLLOW")])
				followEndX := followX + ansi.StringWidth("FOLLOW") - 1
				m.Update(tea.MouseClickMsg{X: startX, Y: startRow, Button: tea.MouseLeft})
				m.View()
				m.Update(tea.MouseMotionMsg{X: followEndX, Y: followRow, Button: tea.MouseLeft})
				view = m.View()
				if got := compactFrameDisplayText(m, startRow-editor.Min.Y); got != "SELECTED is the target." {
					t.Fatalf("drag to next line moved the clicked row to %q", got)
				}
				m.Update(tea.MouseReleaseMsg{X: followEndX, Y: followRow, Button: tea.MouseLeft})
				a, b, selected := m.Editor.selectionRange()
				text := string(m.Editor.Text[a:b])
				if !selected || text != "SELECTED is the target.\n\nFOLLOW" {
					t.Fatalf("multiline drag selection = %q, want SELECTED through FOLLOW", text)
				}
				if strings.Contains(text, "https://") || strings.Contains(text, "guide") || strings.Contains(text, "over there") {
					t.Fatalf("multiline drag picked up earlier URL text: %q", text)
				}
				if m.Editor.Value() != content {
					t.Fatal("multiline drag changed stored bytes")
				}
			})
		}
	}
}

func TestCompactMarkdownMultiClickPinsClickedRow(t *testing.T) {
	url := "https://example.org/" + strings.Repeat("abc/def/", 48) + "?p=FIRST"
	content := "# Notes\n\n- See [guide](" + url + ") over there.\n\nSELECTED is the target.\n\nEnd.\n"
	selStart := len([]rune(content[:strings.Index(content, "SELECTED")]))
	selEnd := selStart + len([]rune("SELECTED is the target."))
	for _, flavor := range []string{"vim", "traditional"} {
		for _, clicks := range []int{2, 3} {
			t.Run(fmt.Sprintf("%s %d clicks", flavor, clicks), func(t *testing.T) {
				m := compactMarkdownModelMode(t, content, 110, 35, flavor)
				m.Editor.Pos = 0
				m.Editor.render()
				view := m.View()
				lines := strings.Split(ansi.Strip(view.Content), "\n")
				editor := m.pointerFrame.editor
				row := -1
				for y := editor.Min.Y; y < editor.Max.Y && y < len(lines); y++ {
					if strings.Contains(lines[y], "SELECTED is the target.") {
						row = y
						break
					}
				}
				if row < 0 {
					t.Fatal("compact view did not show SELECTED on one screen row")
				}
				col := strings.Index(lines[row], "SELECTED is the target.")
				x := ansi.StringWidth(lines[row][:col])
				for range clicks {
					m.Update(tea.MouseClickMsg{X: x, Y: row, Button: tea.MouseLeft})
					m.View()
				}
				if got := compactFrameDisplayText(m, row-editor.Min.Y); got != "SELECTED is the target." {
					t.Fatalf("after %d clicks, clicked screen row = %q; layout moved under the pointer", clicks, got)
				}
				if _, _, selected := m.Editor.selectionRange(); !selected {
					t.Fatalf("after %d clicks no selection range is active", clicks)
				}
				source, ok := m.editorFrame.sourceAt(x-editor.Min.X, row-editor.Min.Y)
				if !ok || source.runeOffset < selStart || source.runeOffset > selEnd {
					t.Fatalf("after %d clicks, pointer maps to source %d ok=%t, want within SELECTED [%d,%d]", clicks, source.runeOffset, ok, selStart, selEnd)
				}
				if m.Editor.Value() != content {
					t.Fatalf("after %d clicks stored bytes changed", clicks)
				}
			})
		}
	}
}

func TestCompactMarkdownResizeKeepsViewportAnchorAndCursor(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 70; i++ {
		fmt.Fprintf(&b, "- [Link %02d](https://example.invalid/%s) tail %02d\n", i, strings.Repeat("segment-", 12), i)
		if i%3 == 2 {
			b.WriteString("\n")
		}
	}
	content := b.String()
	m := compactMarkdownModel(t, content, 156, 34)
	lineStart := 0
	for i := 0; i < 41; i++ {
		lineStart = m.Editor.nextLine(lineStart)
	}
	m.Editor.Pos = lineStart
	m.Editor.render()
	m.View()
	if !m.Editor.handleScrollMotion("zz", 1) {
		t.Fatal("zz was not handled")
	}
	m.View()
	height := m.Editor.Area.Height()
	beforeRow := m.Editor.areaCursorRow()
	if beforeRow != (height-1)/2 {
		t.Fatalf("zz cursor row = %d, want centered %d of %d rows", beforeRow, (height-1)/2, height)
	}
	beforeTop := compactTopSourceRow(m)
	if beforeTop <= 0 {
		t.Fatalf("fixture did not scroll below the top: top source row %d", beforeTop)
	}

	_, _ = m.Update(tea.WindowSizeMsg{Width: 108, Height: 34})
	m.View()
	if m.Editor.Pos != lineStart || !m.Editor.compactWindow {
		t.Fatal("narrowing moved the cursor or left the compact layout")
	}
	if got := compactTopSourceRow(m); got != beforeTop {
		t.Fatalf("after narrowing, top source row = %d, want anchored %d", got, beforeTop)
	}
	if got := m.Editor.areaCursorRow(); got < 0 || got >= m.Editor.Area.Height() || got != beforeRow {
		t.Fatalf("after narrowing, cursor row = %d, want %d within %d rows", got, beforeRow, m.Editor.Area.Height())
	}

	_, _ = m.Update(tea.WindowSizeMsg{Width: 156, Height: 34})
	m.View()
	if m.Editor.Pos != lineStart || m.Editor.Value() != content {
		t.Fatal("widening moved the cursor or changed stored bytes")
	}
	if got := compactTopSourceRow(m); got != beforeTop {
		t.Fatalf("after widening back, top source row = %d, want anchored %d; content above cursor was lost", got, beforeTop)
	}
	wideRow := m.Editor.areaCursorRow()
	if wideRow != beforeRow || wideRow <= 0 || wideRow >= m.Editor.Area.Height() {
		t.Fatalf("after widening back, cursor row = %d, want centered %d", wideRow, beforeRow)
	}
}

func TestCompactMarkdownWindowFitsViewportOnBothSidesOfStraddlingParagraph(t *testing.T) {
	m := compactMarkdownModel(t, "# init\n", 80, 38)
	width, height := m.Editor.Area.Width(), m.Editor.Area.Height()
	span := min(10000, max(64, 4*max(1, height)))
	beforeBudget := max(1, span/2)
	maxRendered := max(1, span-beforeBudget-1)
	// The paragraph wraps into exactly maxRendered visible rows: it fits the
	// compact budget but straddles beforeBudget once the one-row line above the
	// cursor is counted.
	paragraph := "**" + strings.Repeat("a", maxRendered*width-5) + "**"
	var b strings.Builder
	for i := 0; i < 48; i++ {
		fmt.Fprintf(&b, "intro %02d\n", i)
	}
	b.WriteString(paragraph + "\n")
	b.WriteString("one row line\n")
	b.WriteString("cursor line\n")
	for i := 0; i < 120; i++ {
		fmt.Fprintf(&b, "short %03d\n", i)
	}
	content := b.String()
	m.Editor.replaceText(content, 0)
	m.Editor.Pos = len([]rune(content[:strings.Index(content, "cursor line")]))
	m.Editor.render()
	m.View()
	m.View()
	if wrap := textareaLineHeight(paragraph, width); wrap <= height {
		t.Fatalf("fixture paragraph source height = %d, want more than viewport height %d", wrap, height)
	}
	cursorRow := 50
	paragraphRows := compactSourceRowFor(m, 48)
	if len(paragraphRows) != maxRendered {
		t.Fatalf("straddling paragraph layout rows = %d, want %d", len(paragraphRows), maxRendered)
	}
	target := -1
	for row, entry := range m.Editor.layoutRows {
		if entry.sourceRow == cursorRow && entry.kind == layoutSourceRow {
			target = row
			break
		}
	}
	if target < 0 {
		t.Fatalf("cursor source row %d missing from compact window: %+v", cursorRow, m.Editor.layoutRows)
	}
	beforeRows, afterRows := 0, 0
	for i := 0; i < target; i++ {
		beforeRows += max(1, m.Editor.layoutHeights[i])
	}
	for i := target + 1; i < len(m.Editor.layoutHeights); i++ {
		afterRows += max(1, m.Editor.layoutHeights[i])
	}
	if beforeRows < height || afterRows < height {
		t.Fatalf("window rows around cursor = %d before, %d after; want at least one viewport (%d) on each side", beforeRows, afterRows, height)
	}
	pressKeys(m.Editor, "z z")
	if got := m.Editor.areaCursorRow(); got != (height-1)/2 {
		t.Fatalf("zz cursor row = %d, want centered %d", got, (height-1)/2)
	}
	pressKeys(m.Editor, "z b")
	if got := m.Editor.areaCursorRow(); got != height-1 {
		t.Fatalf("zb cursor row = %d, want bottom row %d", got, height-1)
	}
	top := m.Editor.Area.ScrollYOffset()
	if top <= 0 {
		t.Fatalf("fixture did not scroll after zb: top=%d", top)
	}
	pressKeys(m.Editor, "ctrl+y")
	if got := m.Editor.Area.ScrollYOffset(); got != top-1 {
		t.Fatalf("ctrl+y top = %d, want %d", got, top-1)
	}
}

func TestCompactMarkdownRenderedSourcePositionUsesCurrentRowAfterShift(t *testing.T) {
	original := "# Title\n\n- [Link A](https://example.invalid/long-path-for-stale-preview) tail A\n\n- [Link B](https://example.invalid/other-path) tail B\n\nEnd\n"
	m := compactMarkdownModel(t, original, 110, 30)
	m.Editor.Pos = 0
	m.Editor.render()
	_ = m.View() // compile the preview at the original revision
	if m.Editor.markdown == nil {
		t.Fatal("fixture did not compile a Markdown preview")
	}
	// Insert a source line before the suffix without letting the async preview
	// catch up. compiledRow remaps the shifted suffix to the old preview row.
	m.deferMarkdown = true
	m.Editor.insert("Intro\n")
	view := m.View()
	if view.Cursor == nil {
		t.Fatal("missing cursor after stale-preview insertion")
	}
	linkStart := m.Editor.lineStartAt(4) // current source row 3: "- [Link A]..."
	if got := m.Editor.lineStart(linkStart); got != linkStart {
		t.Fatalf("Link A row start = %d, want %d", got, linkStart)
	}
	windowRow := -1
	compiled := -1
	for row, entry := range m.Editor.layoutRows {
		if entry.kind == layoutRenderedRow && entry.sourceRow == 3 {
			windowRow, compiled = row, entry.compiled
			break
		}
	}
	if windowRow < 0 {
		t.Fatalf("shifted Link A rendered row missing from compact layout: %+v", m.Editor.layoutRows)
	}
	if compiled != 2 {
		t.Fatalf("fixture did not shift preview row: compiled=%d, want old preview index 2", compiled)
	}
	pos := m.Editor.sourcePosition(editorLayoutPosition(windowRow, 2))
	want := linkStart + len("- [")
	if pos != want {
		t.Fatalf("rendered source position = %d, want %d (current Link A label, not shifted source row %d)", pos, want, m.Editor.lineStartAt(compiled+1))
	}
	if m.Editor.Value() != "Intro\n"+original {
		t.Fatal("stale-preview layout changed stored bytes")
	}
}

// editorLayoutPosition builds the textarea position used by motion and mouse
// fallbacks for a compact window row.
func editorLayoutPosition(row, col int) textarea.Position {
	return textarea.Position{Row: row, Col: col}
}
