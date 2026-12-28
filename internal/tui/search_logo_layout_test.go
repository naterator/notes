//go:build !plan9

package tui

import (
	"fmt"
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
		{name: "screenshot text 99x41", width: 99, height: 41, color: "always", logo: logoUnavailable, wantLogo: true},
		{name: "screenshot native 99x41", width: 99, height: 41, color: "always", logo: logoVisible, wantLogo: true, wantNative: true},
		{name: "tall text 95x43", width: 95, height: 43, color: "always", logo: logoUnavailable, wantLogo: true},
		{name: "tall native 95x43", width: 95, height: 43, color: "always", logo: logoVisible, wantLogo: true, wantNative: true},
		{name: "compact monochrome text 80x24", width: 80, height: 24, color: "never", logo: logoUnavailable, wantLogo: true},
		{name: "compact native 80x24", width: 80, height: 24, color: "always", logo: logoVisible, wantLogo: true, wantNative: true},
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
			// and must never share a row with Modified or reach the editor
			// column/list rows.
			if tc.wantLogo {
				rawLines := strings.Split(rawView, "\n")
				logoRows := 0
				for i, line := range lines {
					logoRow := hasNative && i < len(rawLines) && strings.Contains(rawLines[i], string(kitty.Placeholder))
					if logoRow || strings.Contains(line, "NOTES") || strings.Contains(line, "+-----------+") {
						logoRows++
						if strings.Contains(line, "Modified") || i >= headingRow {
							t.Fatalf("logo row %d collided with the Modified heading/rows: %q", i, line)
						}
					}
				}
				if hasNative && logoRows != 4 {
					t.Fatalf("native logo used %d rows, want the existing 4 header rows", logoRows)
				}
				if !hasNative && logoRows == 0 {
					t.Fatal("text logo was reported visible but no badge row was found")
				}
			} else if hasNative || hasBadge {
				t.Fatalf("hidden logo still drew pixels:\n%s", plainFrame)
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

func TestPaletteLogoUsesActualHeaderCellsAndTightCases(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.openNotebookPicker(allGroupKey)

	// A wide native logo hides rather than eating query/status cells.
	m.logoPhase = logoVisible
	m.logoCols = 60
	raw := m.View().Content
	if strings.Contains(raw, string(kitty.Placeholder)) || m.logoOnScreen || m.pickerLogoWillShow() {
		t.Fatal("wide native logo was drawn beyond the available header cells at 80x24")
	}
	if _, _, ok := m.paletteLogoLayout(72, 24); ok {
		t.Fatal("layout accepted a 60-column logo with only 12 columns left")
	}
	// The same wide logo fits once the panel has enough actual cells.
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	raw = m.View().Content
	if !strings.Contains(raw, string(kitty.Placeholder)) || !m.logoOnScreen || !m.pickerLogoWillShow() {
		t.Fatal("wide native logo stayed hidden at 160x50 despite enough header cells")
	}

	// Without native graphics the text badge uses the same fit check.
	m.logoPhase = logoUnavailable
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "NOTES") || !m.pickerLogoWillShow() {
		t.Fatalf("text badge did not fit in the 80x24 header:\n%s", plain)
	}
	if _, _, ok := m.paletteLogoLayout(40, 20); ok {
		t.Fatal("tiny panel accepted a logo without 32 content columns")
	}
	if _, _, ok := m.paletteLogoLayout(80, 8); ok {
		t.Fatal("short palette accepted a logo without full header rows")
	}
}

func TestPaletteLogoNativeResizeBelowMinimumToScreenshotSize(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	m.logoPhase = logoVisible
	m.logoCols = logoColumns(fallbackCellWidth, fallbackCellHeight)
	m.Update(tea.WindowSizeMsg{Width: 99, Height: 41})
	m.openNotebookPicker(allGroupKey)
	if raw := m.View().Content; !strings.Contains(raw, string(kitty.Placeholder)) || !m.logoOnScreen {
		t.Fatal("native logo missing on the 99x41 startup picker")
	}
	// Shrinking below 80x16 clears the native placement and yields the resize screen.
	m.Update(tea.WindowSizeMsg{Width: 79, Height: 24})
	if m.logoOnScreen || m.pickerLogoWillShow() || !m.logoCleared {
		t.Fatalf("below-minimum resize did not clear logo state: onScreen=%t willShow=%t cleared=%t", m.logoOnScreen, m.pickerLogoWillShow(), m.logoCleared)
	}
	plain := ansi.Strip(m.View().Content)
	if !strings.Contains(plain, "Resize terminal") || strings.Contains(plain, "NOTES") || strings.Contains(plain, "+-----------+") {
		t.Fatalf("resize screen drew the editor or logo:\n%s", plain)
	}
	// Returning to the screenshot size re-transmits and redraws the native logo.
	m.Update(tea.WindowSizeMsg{Width: 99, Height: 41})
	raw := m.View().Content
	if m.logoCleared || !m.logoOnScreen || !strings.Contains(raw, string(kitty.Placeholder)) || !m.pickerLogoWillShow() {
		t.Fatal("native logo did not return after resizing from below minimum to 99x41")
	}
}

func TestPaletteLogoPrefixModesDoNotLingerOrRedundantDelete(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	m.logoPhase = logoVisible
	// 40 columns fits the wider notebook picker's 72 inner cells (32 left)
	// but not the command palette's at-most-68 inner cells at 80 columns.
	m.logoCols = 40
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.openNotebookPicker(allGroupKey)
	if raw := m.View().Content; !strings.Contains(raw, string(kitty.Placeholder)) || !m.logoOnScreen {
		t.Fatal("wide logo missing from notebook picker header at 80x24")
	}
	if cmd := m.logoMaintenanceCmd(nil); cmd != nil {
		t.Fatal("steady notebook picker queued a redundant logo delete/transmit")
	}
	// Switching to command/tag/prefix modes re-evaluates the same fit rule.
	m.Update(pressForKeyName("#"))
	if m.picker.mode != '#' {
		t.Fatalf("mode = %q, want tag prefix", m.picker.mode)
	}
	raw := m.View().Content
	if strings.Contains(raw, string(kitty.Placeholder)) || m.logoOnScreen || m.pickerLogoWillShow() {
		t.Fatal("prefix mode drew a logo that does not fit its header")
	}
	if !strings.Contains(ansi.Strip(raw), "Tags") || !strings.Contains(ansi.Strip(raw), "› #") {
		t.Fatalf("prefix mode header or query missing:\n%s", ansi.Strip(raw))
	}
	if m.logoMaintenanceCmd(nil) != nil {
		t.Fatal("prefix mode queued a redundant second logo delete")
	}
	// Switching directly to another prefix mode stays quiet while hidden.
	m.CommandPrompt.SetValue(">")
	m.CommandPrompt.CursorEnd()
	m.pickerPromptChanged(true)
	if m.picker.mode != '>' {
		t.Fatalf("mode = %q, want command prefix", m.picker.mode)
	}
	if strings.Contains(m.View().Content, string(kitty.Placeholder)) || m.logoMaintenanceCmd(nil) != nil {
		t.Fatal("command prefix mode lingered with a logo delete/transmit")
	}
	if m.logoCleared != true || m.logoOnScreen {
		t.Fatalf("hidden prefix mode logo state: cleared=%t onScreen=%t", m.logoCleared, m.logoOnScreen)
	}
	// Returning to the plain notes picker re-transmits once and shows it again.
	m.CommandPrompt.SetValue("")
	m.CommandPrompt.CursorEnd()
	m.pickerPromptChanged(true)
	if m.picker.mode != 0 {
		t.Fatalf("mode = %q, want plain notes mode", m.picker.mode)
	}
	if cmd := m.logoMaintenanceCmd(nil); cmd == nil {
		t.Fatal("returning to plain mode did not re-transmit the native logo")
	}
	raw = m.View().Content
	if !strings.Contains(raw, string(kitty.Placeholder)) || !m.logoOnScreen || m.logoCleared {
		t.Fatal("plain notes mode did not restore the native logo")
	}
}

func TestNotebookPickerLogoKeepsScopeChipCursorAndMouseAligned(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height int
		phase         logoPhase
		wantNative    bool
	}{
		{"screenshot native", 99, 41, logoVisible, true},
		{"compact text", 80, 24, logoUnavailable, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := pickerProjectFixture(t)
			m.Config.Color = "always"
			m.logoPhase = tc.phase
			m.logoCols = logoColumns(fallbackCellWidth, fallbackCellHeight)
			m.Update(tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m.focus("tree")
			selectTreeRoot(t, m, "projects")
			press(m, tea.KeyEnter, "", 0)
			raw := m.View().Content
			plain := ansi.Strip(raw)
			if !strings.Contains(plain, "[#projects ×]") || !strings.Contains(plain, "Modified") || !strings.Contains(plain, "1 of 5 in #projects · A–Z") {
				t.Fatalf("logo displaced header/status cells:\n%s", plain)
			}
			if tc.wantNative != strings.Contains(raw, string(kitty.Placeholder)) || tc.wantNative != m.logoOnScreen {
				t.Fatalf("native logo mismatch: onScreen=%t view=%t", m.logoOnScreen, strings.Contains(raw, string(kitty.Placeholder)))
			}
			if !tc.wantNative && !strings.Contains(plain, "NOTES") {
				t.Fatalf("text logo missing while scoped chip and status are visible:\n%s", plain)
			}
			view := m.View()
			cursor := view.Cursor
			if cursor == nil {
				t.Fatal("picker lost its cursor with the logo visible")
			}
			rows := strings.Split(ansi.Strip(view.Content), "\n")
			prefix, _, found := strings.Cut(rows[cursor.Position.Y], m.palettePlaceholder())
			if !found || lipgloss.Width(prefix) != cursor.Position.X {
				t.Fatalf("cursor %+v does not align with query prompt in %q", cursor.Position, rows[cursor.Position.Y])
			}
			// Clicking the far right of a note row still selects that row.
			overlay := m.pointerFrame.overlay
			target := -1
			for rowIndex, itemIndex := range m.paletteMouseRows {
				items := m.pickerItems()
				if itemIndex >= 0 && itemIndex < len(items) && items[itemIndex].noteID == "build/setup.md" {
					target = rowIndex
					break
				}
			}
			if target < 0 {
				t.Fatalf("mouse row mapping missing build/setup.md: %+v", m.paletteMouseRows)
			}
			m.Update(tea.MouseClickMsg{X: overlay.Min.X + overlay.Dx() - 6, Y: overlay.Min.Y + target, Button: tea.MouseLeft})
			if got := m.pickerItems()[m.CommandSelection].noteID; got != "build/setup.md" {
				t.Fatalf("mouse click selected %q, want build/setup.md", got)
			}
		})
	}
}

func TestNotebookPickerLongTagPreservesRemoveControlAndOrder(t *testing.T) {
	checkChip := func(t *testing.T, tag string, notes int) {
		t.Helper()
		files := map[string]string{}
		for i := 1; i <= notes; i++ {
			id := fmt.Sprintf("notes/note-%02d.md", i)
			files[id] = treeNote(fmt.Sprintf("Note %02d", i), "#"+tag, "body")
		}
		m := treeTestModel(t, files)
		m.Config.Color = "always"
		m.logoPhase = logoUnavailable
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		m.focus("tree")
		selectTreeRoot(t, m, actualTagKey(tag))
		press(m, tea.KeyEnter, "", 0)
		if m.Overlay != "command" || m.picker.scope != actualTagKey(tag) {
			t.Fatalf("long-tag scope not open: overlay=%q scope=%q", m.Overlay, m.picker.scope)
		}
		view := m.View()
		plain := ansi.Strip(view.Content)
		rows := strings.Split(plain, "\n")
		overlay := m.pointerFrame.overlay
		if !m.picker.scopeHit.valid {
			t.Fatal("long-tag scope chip lost its remove target")
		}
		hit := m.picker.scopeHit
		header := rows[overlay.Min.Y+hit.row]
		if got := ansi.Cut(header, overlay.Min.X+hit.start, overlay.Min.X+hit.end); !strings.Contains(got, "×") {
			t.Fatalf("remove hitbox does not cover the visible ×: %q from %q", got, header)
		}
		if !strings.Contains(header, " ×]") || !strings.Contains(header, "… ×]") && len(tag) > 60 {
			t.Fatalf("scope chip did not keep its × control: %q", header)
		}
		if !strings.Contains(plain, "· A–Z") {
			t.Fatalf("long scope hid the sort order:\n%s", plain)
		}
		if strings.Contains(plain, "NOTES") || strings.Contains(plain, "+-----------+") || m.logoOnScreen {
			t.Fatalf("logo squeezed out the long-tag scope controls:\n%s", plain)
		}
		if notes == 80 && !strings.Contains(plain, "1 of 80 in #"+tag) {
			t.Fatalf("ordinary long-tag count/scope is not readable:\n%s", plain)
		}
		m.Update(tea.MouseClickMsg{X: overlay.Min.X + hit.start, Y: overlay.Min.Y + hit.row, Button: tea.MouseLeft})
		if m.picker.scope != allGroupKey {
			t.Fatalf("clicking the visible × left scope %q", m.picker.scope)
		}
	}

	t.Run("screenshot tag with 80 notes", func(t *testing.T) {
		checkChip(t, "project-briefings-and-meeting-notes-for-next-week", 80)
	})
	t.Run("tag longer than the header shortens before the controls", func(t *testing.T) {
		checkChip(t, strings.Repeat("very-long-tag-name-", 5)+"end", 1)
	})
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
