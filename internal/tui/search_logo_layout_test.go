//go:build !plan9

package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

func TestNotebookPickerHeaderColumnsAndLogoLayout(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	m := modelFixture(t, "vim")
	// Give the fixture a deterministic local date so the date column can be
	// compared with the Modified heading cell-for-cell.
	noon := time.Date(2026, 12, 27, 12, 0, 0, 0, time.Local)
	if err := m.Store.Save(t.Context(), "question.md", m.Notes[0].Revision(), []byte("# Question?\n\nBody\n")); err != nil {
		t.Fatal(err)
	}
	_ = m.refresh()
	for i := range m.Notes {
		if m.Notes[i].ID == "question.md" {
			m.Notes[i].ModifiedAt = noon
		}
	}
	m.openNotebookPicker(allGroupKey)

	for _, tc := range []struct {
		name          string
		width, height int
		color         string
		logo          logoPhase
		wantLogo      bool
		wantNative    bool
	}{
		{name: "tight text", width: 80, height: 24, color: "never", logo: logoUnavailable},
		{name: "medium text", width: 120, height: 36, color: "always", logo: logoUnavailable, wantLogo: true},
		{name: "wide text", width: 160, height: 50, color: "always", logo: logoUnavailable, wantLogo: true},
		{name: "wide native", width: 160, height: 50, color: "always", logo: logoVisible, wantLogo: true, wantNative: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.Config.Color = tc.color
			m.logoPhase = tc.logo
			m.logoCols = logoColumns(fallbackCellWidth, fallbackCellHeight)
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			rawView := m.View().Content
			plainFrame := ansi.Strip(rawView)
			lines := strings.Split(plainFrame, "\n")
			if len(lines) != tc.height {
				t.Fatalf("frame height = %d, want %d", len(lines), tc.height)
			}
			if strings.Contains(plainFrame, "Modif…") {
				t.Fatalf("Modified heading was cropped:\n%s", plainFrame)
			}
			headingRow := -1
			for i, line := range lines {
				if strings.Contains(line, "Modified") {
					headingRow = i
					break
				}
			}
			if headingRow < 0 {
				t.Fatalf("picker omitted the full Modified column heading:\n%s", plainFrame)
			}
			// The date for the selected note sits directly below the heading,
			// and the heading ends in the same column as the YYYY-MM-DD cell.
			date := formatNoteDate(noon)
			if headingRow+1 >= len(lines) || !strings.Contains(lines[headingRow+1], date) {
				t.Fatalf("first date row does not directly follow the Modified heading:\n%s", plainFrame)
			}
			headingLine := lines[headingRow]
			headingEnd := lipgloss.Width(headingLine[:strings.Index(headingLine, "Modified")]) + lipgloss.Width("Modified")
			dateLine := lines[headingRow+1]
			dateEnd := lipgloss.Width(dateLine[:strings.Index(dateLine, date)]) + lipgloss.Width(date)
			if headingEnd != dateEnd {
				t.Fatalf("Modified heading ends at column %d but date ends at %d:\n%q\n%q", headingEnd, dateEnd, lines[headingRow], dateLine)
			}
			hasBadge := strings.Contains(plainFrame, "NOTES") || strings.Contains(plainFrame, "+-----------+")
			hasNative := strings.Contains(rawView, string(kitty.Placeholder))
			if hasNative != tc.wantNative {
				t.Fatalf("native logo present = %t, want %t", hasNative, tc.wantNative)
			}
			if (hasBadge || hasNative) != tc.wantLogo {
				t.Fatalf("logo visible = %t, want %t:\n%s", hasBadge || hasNative, tc.wantLogo, plainFrame)
			}
			// The logo occupies the top-right rows above the column heading
			// and must never share a row with Modified.
			if tc.wantLogo {
				rawLines := strings.Split(rawView, "\n")
				for i, line := range lines {
					logoRow := hasNative && i < len(rawLines) && strings.Contains(rawLines[i], string(kitty.Placeholder))
					if logoRow || strings.Contains(line, "NOTES") || strings.Contains(line, "+-----------+") {
						if strings.Contains(line, "Modified") || i >= headingRow {
							t.Fatalf("logo row %d collided with the Modified heading/rows: %q", i, line)
						}
					}
				}
			}
			// Count and sort status stays readable on its own row.
			status := lines[headingRow-1]
			if !strings.Contains(status, "1 of 1") || !strings.Contains(status, "in all notes") || !strings.Contains(status, "Newest") {
				t.Fatalf("status row is missing count/scope/order: %q", status)
			}
			if lipgloss.Width(lines[0]) != tc.width && tc.color == "always" {
				// Styled lines still occupy exactly the frame width.
				fullWidth := true
				for _, line := range strings.Split(m.View().Content, "\n") {
					if lipgloss.Width(line) != tc.width {
						fullWidth = false
						break
					}
				}
				if !fullWidth {
					t.Fatalf("picker frame did not fill width %d", tc.width)
				}
			}
		})
	}
}

func TestNotebookPickerLongUnicodeQueryViewport(t *testing.T) {
	t.Setenv("LC_ALL", "en_US.UTF-8")
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	query := strings.Repeat("界", 80) + "-TAIL"
	m.openNotebookPicker(allGroupKey)
	m.CommandPrompt.SetValue(query)
	m.CommandPrompt.CursorEnd()
	m.pickerPromptChanged(true)
	for _, size := range [][2]int{{113, 44}, {120, 35}, {80, 24}, {96, 24}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		plain := ansi.Strip(m.View().Content)
		foundTail := false
		for _, line := range strings.Split(plain, "\n") {
			if strings.Contains(line, "› ") && strings.Contains(line, "-TAIL") {
				foundTail = true
				break
			}
		}
		if !foundTail || lipgloss.Width(m.View().Content) != m.Width || len(strings.Split(m.View().Content, "\n")) != m.Height ||
			m.CommandPrompt.Value() != query || m.CommandPrompt.Position() != len([]rune(query)) {
			t.Fatalf("picker query viewport or cursor changed incorrectly at %v", size)
		}
	}
}

func TestNarrowTreeKeepsFullTagsNotesHeading(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "never"
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.focus("editor")
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Tags / notes") || strings.Contains(plain, "Tags / note…") {
		t.Fatalf("compact sidebar cropped the Tags / notes heading:\n%s", plain)
	}
	// The active order remains visible in the footer while the tree is focused.
	m.focus("tree")
	if got := ansi.Strip(m.View().Content); !strings.Contains(got, "Tags / notes") || !strings.Contains(got, "sort: Title A–Z") {
		t.Fatalf("focused tree lost its heading or sort status:\n%s", got)
	}
}
