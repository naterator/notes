//go:build !plan9

package tui

import (
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/naterator/notes/internal/theme"
)

func TestBorderlessLayoutAndFooter(t *testing.T) {
	for _, mode := range []string{"vim", "traditional"} {
		m := modelFixture(t, mode)
		if err := m.open("question.md"); err != nil {
			t.Fatal(err)
		}
		// This matrix verifies geometry and palette framing. Keep Markdown
		// transformation out of it so each cell measures layout work instead
		// of rerunning syntax rendering for every focus and terminal size.
		m.Config.TUI.MarkdownFormatting = false
		for _, scheme := range theme.Names() {
			for _, size := range [][2]int{{80, 16}, {96, 28}, {100, 30}, {127, 40}} {
				t.Run(fmt.Sprintf("%s/%s/%dx%d", mode, scheme, size[0], size[1]), func(t *testing.T) {
					m.Config.Theme, m.Config.Color = scheme, "always"
					m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
					m.Message = strings.Repeat("status word ", size[0])
					for _, focus := range []string{"search", "tree", "editor"} {
						m.focus(focus)
						v := m.View().Content
						plain := ansi.Strip(v)
						if lipgloss.Width(v) != size[0] || lipgloss.Height(v) != size[1] {
							t.Fatalf("screen overflows or leaves unfilled cells: %dx%d", lipgloss.Width(v), lipgloss.Height(v))
						}
						if strings.ContainsAny(plain, "╭╮╰╯│─") {
							t.Fatal("box borders returned")
						}
						lines := strings.Split(plain, "\n")
						searchColumn := strings.Index(lines[2], "Search all notes")
						if searchColumn != 5 {
							t.Fatalf("search title moved from row 2, column 5: %q", lines[2])
						}
						if marked := strings.Contains(lines[2], "{Search all notes}"); marked != (focus == "search") {
							t.Fatalf("search marker incorrect with %s focused", focus)
						}
						bodyTop := m.searchBarHeight() + 2
						editorHeading, sidebarHeading := lines[bodyTop], lines[bodyTop+1]
						if column := strings.Index(editorHeading, "question.md"); column != 3 {
							t.Fatalf("editor heading should start at column 3, got %d: %q", column, editorHeading)
						}
						if column, want := strings.Index(sidebarHeading, "Tags / notes"), m.layout().editorWidth+7; column != want {
							t.Fatalf("sidebar heading should start at column %d, got %d: %q", want, column, sidebarHeading)
						}
						if marked := strings.Contains(editorHeading, "{question.md}"); marked != (focus == "editor") {
							t.Fatalf("editor marker incorrect with %s focused", focus)
						}
						if marked := strings.Contains(sidebarHeading, "{Tags / notes}"); marked != (focus == "tree") {
							t.Fatalf("tree marker incorrect with %s focused", focus)
						}
						if !strings.HasPrefix(lines[bodyTop+2], "  # Question?") {
							t.Fatalf("document did not start at the new top-left offset: %q", lines[bodyTop+2])
						}
						if gap := lines[size[1]-4]; strings.TrimSpace(gap) != "" {
							t.Fatalf("expected a blank row above the footer: %q", gap)
						}
						shortcuts, status := lines[size[1]-2], lines[size[1]-3]
						statusText := strings.TrimRightFunc(status, unicode.IsSpace)
						hints := m.footerHints()
						if len(hints) == 0 || !strings.HasPrefix(shortcuts, "  "+keyLabel(hints[0].key)+" "+hints[0].label) ||
							!strings.HasPrefix(statusText, "  "+ansi.Strip(m.modePill())+" · question.md") || !strings.HasSuffix(statusText, "…") ||
							lipgloss.Width(statusText) != size[0]-2 {
							t.Fatalf("footer does not use the full width inside the outer margins: %q / %q", status, shortcuts)
						}
					}
					m.Config.Color = "never"
					if strings.Contains(m.View().Content, "\x1b[") {
						t.Fatal("monochrome layout contains style escapes")
					}
				})
			}
		}
	}
}

func TestResizeKeepsEditingStateAndLastLine(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	m.Update(key('i', "i"))
	m.Editor.insert(strings.Repeat("line\n", 240) + "LAST_LINE")
	m.Dirty = true
	value, pos, history, mode := m.Editor.Value(), m.Editor.Pos, len(m.Editor.Undo), m.Editor.Mode
	for _, size := range [][2]int{{80, 16}, {127, 40}, {100, 30}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		v := ansi.Strip(m.View().Content)
		if !strings.Contains(v, "LAST_LINE") {
			t.Fatalf("cursor line disappeared after resize: pos=%d area row=%d area chars=%d\n%s", m.Editor.Pos, m.Editor.Area.Line(), len(m.Editor.Area.Value()), v)
		}
		if m.Editor.Value() != value || m.Editor.Pos != pos || len(m.Editor.Undo) != history || m.Editor.Mode != mode || !m.Dirty || m.Focus != "editor" {
			t.Fatal("resize changed editing state")
		}
	}
}

func TestBorderlessDialogsFit(t *testing.T) {
	m := modelFixture(t, "vim")
	for _, size := range [][2]int{{80, 16}, {100, 30}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for _, overlay := range []string{"help", "new", "choose", "tags", "command", "find"} {
			if overlay == "new" {
				m.openNew()
			} else {
				m.setOverlay(overlay)
			}
			v := m.View().Content
			if lipgloss.Width(v) > size[0] || lipgloss.Height(v) > size[1] || strings.ContainsAny(ansi.Strip(v), "╭╮╰╯│─") {
				t.Fatalf("dialog %s is not borderless or does not fit", overlay)
			}
			m.closeOverlay()
		}
	}
}

func TestDialogInputsFitBesideTheirLabels(t *testing.T) {
	m := modelFixture(t, "vim")
	for _, size := range [][2]int{{80, 16}, {100, 30}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.openNew()
		plain := ansi.Strip(m.View().Content)
		if strings.Contains(plain, "…") {
			t.Fatal("empty dialog fields overflow their card")
		}
		for i := range m.Fields {
			m.Fields[i].SetValue(strings.Repeat("long-value-", 15) + "TAIL")
			m.Fields[i].CursorEnd()
			plain = ansi.Strip(m.View().Content)
			if !strings.Contains(plain, "TAIL") {
				t.Fatalf("field %d clips the cursor end of its value", i)
			}
			m.Fields[i].SetValue("")
		}
		m.closeOverlay()
	}
}

func TestNestedWidgetRestoresCanvasBackground(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	canvas, panel := m.canvasBackground(), m.panelBackground()
	child := m.textStyle(m.palette().Accent, panel).Render("Child")
	v := m.block(child+" after", 20, 1, canvas)
	parent := ansi.Style{}.ForegroundColor(lipgloss.Color(m.palette().Text)).BackgroundColor(lipgloss.Color(canvas)).String()
	if !strings.Contains(v, "Child"+ansi.ResetStyle+parent+" after") {
		t.Fatal("nested style reset leaves subsequent cells on the terminal background")
	}
}

func TestColoredFrameProtectsTrailingBackgroundCells(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	m.Update(tea.WindowSizeMsg{Width: 113, Height: 44})
	for _, overlay := range []string{"", "help"} {
		m.setOverlay(overlay)
		lines := strings.Split(m.View().Content, "\n")
		if len(lines) != 44 {
			t.Fatalf("overlay %q: got %d frame rows", overlay, len(lines))
		}
		for row, line := range lines {
			plain := ansi.Strip(line)
			last, _ := utf8.DecodeLastRuneInString(plain)
			if last != '\u00a0' || lipgloss.Width(plain) != 113 {
				t.Fatalf("overlay %q row %d: expected a protected blank at column 113", overlay, row)
			}
		}
	}
}
