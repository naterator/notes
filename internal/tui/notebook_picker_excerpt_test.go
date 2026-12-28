//go:build !plan9

package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func excerptTestModel(t *testing.T, width, height int, files map[string]string) *Model {
	t.Helper()
	m := treeTestModel(t, files)
	m.Config.Theme, m.Config.Color = "default-dark", "always"
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	pressLeaderKey(m, 'a')
	if !m.picker.active || m.picker.kind != pickerNotebook || m.picker.scope != allGroupKey || m.Overlay != "command" {
		t.Fatalf("picker did not open: active=%t kind=%v scope=%q overlay=%q", m.picker.active, m.picker.kind, m.picker.scope, m.Overlay)
	}
	return m
}

func excerptTestQuery(t *testing.T, m *Model, query string) {
	t.Helper()
	m.CommandPrompt.SetValue(query)
	m.pickerPromptChanged(true)
	settlePicker(t, m)
	if m.picker.pending {
		t.Fatal("picker stayed pending after settle")
	}
}

func excerptTestStyles(m *Model) (muted, match lipgloss.Style) {
	background := m.fieldBackground()
	return m.textStyle(m.palette().Muted, background), m.textStyle(m.palette().Accent, background).Bold(true)
}

func excerptTestVisible(line string) string {
	return strings.Trim(ansi.Strip(line), " \u00a0")
}

func excerptTestLine(t *testing.T, view, contains string) string {
	t.Helper()
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(ansi.Strip(line), contains) {
			return line
		}
	}
	t.Fatalf("view has no line containing %q:\n%s", contains, ansi.Strip(view))
	return ""
}

func excerptTestFrameLine(t *testing.T, view, wantVisible string) string {
	t.Helper()
	for _, line := range strings.Split(view, "\n") {
		if excerptTestVisible(line) == wantVisible {
			return line
		}
	}
	t.Fatalf("view has no line with visible text %q:\n%s", wantVisible, ansi.Strip(view))
	return ""
}

// excerptTestPlainFrame re-renders with color disabled and asserts the colored
// frame kept identical visible text, line count and cell widths. Styling must
// never change wrapping, truncation or layout; it returns the no-color frame.
func excerptTestPlainFrame(t *testing.T, m *Model, colored string) string {
	t.Helper()
	m.Config.Color = "never"
	plain := m.View().Content
	m.Config.Color = "always"
	if strings.Contains(plain, "\x1b[") {
		t.Fatal("no-color picker emitted ANSI styling")
	}
	coloredLines, plainLines := strings.Split(colored, "\n"), strings.Split(plain, "\n")
	if len(coloredLines) != len(plainLines) {
		t.Fatalf("line count changed with color: %d vs %d", len(coloredLines), len(plainLines))
	}
	// The text logo legitimately differs between its no-color ASCII badge and
	// the colored badge (background fill vs box outline). Compare the picker
	// content outside that top-right logo region for excerpt assertions.
	logoStart, logoEnd, logoRows := 0, 0, [2]int{}
	if _, logoWidth, ok := m.paletteLogoLayout(m.palettePanelWidth()-4, m.commandPaletteHeight()); ok {
		panelLeft := (m.Width - m.palettePanelWidth()) / 2
		logoStart = panelLeft + m.palettePanelWidth() - 2 - logoWidth
		logoEnd = panelLeft + m.palettePanelWidth() - 2
		logoRows = [2]int{m.pointerFrame.overlay.Min.Y, m.pointerFrame.overlay.Min.Y + 4}
	}
	withoutLogo := func(line string, i int) string {
		if logoStart >= 0 && i >= logoRows[0] && i < logoRows[1] && logoEnd > logoStart {
			line = ansi.Cut(line, 0, logoStart) + ansi.Cut(line, logoEnd, ansi.StringWidth(line))
		}
		return line
	}
	for i := range coloredLines {
		got := strings.TrimRight(ansi.Strip(withoutLogo(coloredLines[i], i)), " \u00a0")
		want := strings.TrimRight(withoutLogo(plainLines[i], i), " \u00a0")
		if got != want {
			t.Fatalf("line %d visible text changed with color:\n colored %q\n plain   %q", i, got, want)
		}
		if gotWidth, wantWidth := ansi.StringWidth(coloredLines[i]), ansi.StringWidth(plainLines[i]); gotWidth != wantWidth {
			t.Fatalf("line %d width changed with color: %d vs %d", i, gotWidth, wantWidth)
		}
	}
	return plain
}

func TestNotebookHighlightExcerpt(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Theme, m.Config.Color = "default-dark", "always"
	muted, match := excerptTestStyles(m)
	for _, tc := range []struct {
		name       string
		line       string
		query      string
		hit        bool
		matches    []string // source spellings rendered with match, in order
		gaps       []string // surrounding text rendered with muted
		invalidUTF bool
	}{
		{
			name: "quoted phrase is one literal span", line: "Test the rollback procedure before the next release.",
			query: `"rollback procedure"`, hit: true, matches: []string{"rollback procedure"},
			gaps: []string{"Test the ", " before the next release."},
		},
		{
			name: "case insensitive keeps source spelling", line: "Run ROLLBACK now", query: "rollback", hit: true,
			matches: []string{"ROLLBACK"}, gaps: []string{"Run ", " now"},
		},
		{
			name: "wide characters", line: "前 東京 後", query: "東京", hit: true,
			matches: []string{"東京"}, gaps: []string{"前 ", " 後"},
		},
		{
			name: "unicode fold keeps original bytes", line: "Ⱥrc Ⱥ ok", query: "ⱥRC", hit: true,
			matches: []string{"Ⱥrc"}, gaps: []string{" Ⱥ ok"},
		},
		{
			name: "kelvin sign folds to k", line: "\u212A then k", query: "k", hit: true,
			matches: []string{"\u212A", "k"}, gaps: []string{" then "},
		},
		{name: "adjacent terms merge", line: "rollback", query: "roll back", hit: true, matches: []string{"rollback"}},
		{name: "longest term wins", line: "rollback", query: "roll rollback", hit: true, matches: []string{"rollback"}},
		{name: "no match falls back", line: "nothing here", query: "rollback"},
		{name: "empty quoted query", line: "rollback", query: `""`},
		{
			name: "invalid UTF-8 bytes preserved", line: "a\xffrollback", query: "rollback", hit: true,
			matches: []string{"rollback"}, invalidUTF: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, hit := notebookHighlightExcerpt(tc.line, notebookTerms(tc.query), muted, match)
			if hit != tc.hit {
				t.Fatalf("hit = %t, want %t (got %q)", hit, tc.hit, got)
			}
			if !tc.hit {
				if got != "" {
					t.Fatalf("miss returned %q, want empty fallback", got)
				}
				return
			}
			for _, span := range tc.matches {
				if !strings.Contains(got, match.Render(span)) {
					t.Fatalf("missing highlighted span %q in %q", span, got)
				}
			}
			for _, gap := range tc.gaps {
				if !strings.Contains(got, muted.Render(gap)) {
					t.Fatalf("gap %q is not muted in %q", gap, got)
				}
			}
			if tc.invalidUTF {
				if !strings.Contains(got, "a\xff") {
					t.Fatalf("invalid byte was not preserved: %q", got)
				}
				return
			}
			if visible := ansi.Strip(got); visible != tc.line {
				t.Fatalf("visible text = %q, want original %q", visible, tc.line)
			}
			if ansi.StringWidth(got) != ansi.StringWidth(tc.line) {
				t.Fatalf("width = %d, want %d", ansi.StringWidth(got), ansi.StringWidth(tc.line))
			}
		})
	}
}

func TestNotebookPickerExcerptHighlightInFrame(t *testing.T) {
	m := excerptTestModel(t, 120, 18, map[string]string{
		"work/phrase.md":  treeNote("Rollback plan", "#projects", "Run the rollback procedure and then stop."),
		"work/unicode.md": treeNote("Éclair review 東京 notes", "#projects", "Prefix 東京 rollback Éclair Ωmega suffix Ⱥ"),
	})
	muted, match := excerptTestStyles(m)
	for _, tc := range []struct {
		name, query, needle string
		want, gaps          []string
	}{
		{
			name: "quoted phrase", query: `"rollback procedure"`, needle: "Run the rollback procedure and then stop.",
			want: []string{"rollback procedure"}, gaps: []string{"Run the ", " and then stop."},
		},
		{name: "unicode fold keeps source spelling", query: "éCLAIR", needle: "Prefix 東京", want: []string{"Éclair"}},
		{name: "wide characters", query: "東京", needle: "Prefix 東京", want: []string{"東京"}},
		{name: "multiple unicode terms", query: "ΩMEGA Ⱥ", needle: "Ωmega suffix", want: []string{"Ωmega", "Ⱥ"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			excerptTestQuery(t, m, tc.query)
			colored := m.View().Content
			line := excerptTestLine(t, colored, tc.needle)
			for _, span := range tc.want {
				if !strings.Contains(line, match.Render(span)) {
					t.Fatalf("missing highlight for %q: %q", span, line)
				}
			}
			for _, gap := range tc.gaps {
				if !strings.Contains(line, muted.Render(gap)) || strings.Contains(line, match.Render(gap)) {
					t.Fatalf("text %q is not inactive muted text: %q", gap, line)
				}
			}
			excerptTestPlainFrame(t, m, colored)
		})
	}
}

func TestNotebookPickerExcerptWrappingAndTruncation(t *testing.T) {
	const frameWidth, frameHeight = 80, 20
	t.Run("wrapped excerpt highlights its matching row and keeps both rows", func(t *testing.T) {
		body := "Rollback " + strings.Repeat("alpha ", 14) + "omega"
		m := excerptTestModel(t, frameWidth, frameHeight, map[string]string{
			"work/wrap.md": treeNote("Rollback two line guide", "#projects", body),
		})
		excerptTestQuery(t, m, "rollback")
		_, match := excerptTestStyles(m)

		colored := m.View().Content
		first := excerptTestLine(t, colored, "Rollback alpha")
		if !strings.Contains(first, match.Render("Rollback")) {
			t.Fatalf("first wrapped row lost its highlight: %q", first)
		}
		second := excerptTestFrameLine(t, colored, "alpha alpha alpha alpha omega")
		if strings.Contains(second, match.Render("Rollback")) {
			t.Fatalf("plain second wrapped row was highlighted: %q", second)
		}
		if strings.HasSuffix(excerptTestVisible(second), "…") || strings.HasSuffix(excerptTestVisible(first), "…") {
			t.Fatalf("two-row excerpt was unexpectedly truncated: %q / %q", excerptTestVisible(first), excerptTestVisible(second))
		}
		excerptTestPlainFrame(t, m, colored)
	})

	t.Run("truncated excerpt keeps one ellipsis and highlights the visible match", func(t *testing.T) {
		body := "Rollback " + strings.Repeat("東京", 50)
		m := excerptTestModel(t, frameWidth, frameHeight, map[string]string{
			"work/truncate.md": treeNote("Rollback wrapping guide", "#projects", body),
		})
		excerptTestQuery(t, m, "rollback")
		_, match := excerptTestStyles(m)

		colored := m.View().Content
		first := excerptTestFrameLine(t, colored, "Rollback")
		if !strings.Contains(first, match.Render("Rollback")) {
			t.Fatalf("first truncated row lost its highlight: %q", first)
		}
		var truncated string
		for _, line := range strings.Split(colored, "\n") {
			if visible := excerptTestVisible(line); strings.Contains(visible, "東") && strings.HasSuffix(visible, "…") && !strings.Contains(visible, "Rollback") {
				truncated = line
				break
			}
		}
		if truncated == "" {
			t.Fatalf("frame has no truncated second excerpt row:\n%s", ansi.Strip(colored))
		}
		if strings.Contains(truncated, match.Render("Rollback")) {
			t.Fatalf("plain truncated row was highlighted: %q", truncated)
		}
		visible := excerptTestVisible(truncated)
		if strings.HasSuffix(visible, "……") || ansi.StringWidth(visible) > frameWidth-8 {
			t.Fatalf("truncated row width/ellipsis = %d cells, %q", ansi.StringWidth(visible), visible)
		}
		excerptTestPlainFrame(t, m, colored)
	})
}

func TestNotebookPickerExcerptSuppressedAndSafe(t *testing.T) {
	const snippet = "Test the rollback procedure before the next release."
	t.Run("empty pending stale and path fallback", func(t *testing.T) {
		m := excerptTestModel(t, 120, 18, map[string]string{
			"work/migration.md": treeNote("Database migration and rollback plan", "#projects", snippet),
		})
		muted, match := excerptTestStyles(m)

		// Empty query: no terms, no excerpt text, plain muted path.
		if m.pickerExcerptTerms() != nil {
			t.Fatal("empty query returned highlight terms")
		}
		empty := m.View().Content
		if strings.Contains(empty, "Test the rollback") || strings.Contains(empty, match.Render("rollback")) {
			t.Fatalf("empty query rendered or highlighted an excerpt:\n%s", ansi.Strip(empty))
		}
		if line := excerptTestLine(t, empty, "work/migration.md"); !strings.Contains(line, muted.Render("work/migration.md")) {
			t.Fatalf("empty-query path row is not muted: %q", line)
		}

		// Metadata hit with no matching body line falls back to the path and
		// adds no excerpt row or highlight.
		excerptTestQuery(t, m, "migration")
		items := m.pickerItems()
		selected := m.CommandSelection
		if selected < 0 || selected >= len(items) || items[selected].notebook.Snippet != "work/migration.md" {
			t.Fatalf("path fallback snippet unavailable: selection=%d items=%d", selected, len(items))
		}
		if fallback := m.View().Content; strings.Contains(fallback, match.Render("migration")) {
			t.Fatalf("path fallback was highlighted:\n%s", ansi.Strip(fallback))
		}

		// Settled query highlights its literal term.
		excerptTestQuery(t, m, "rollback")
		if line := excerptTestLine(t, m.View().Content, snippet); !strings.Contains(line, match.Render("rollback")) {
			t.Fatalf("settled excerpt is not highlighted: %q", line)
		}

		// Pending query keeps the previous cached excerpt on screen but plain
		// muted; no highlight from the new quoted query leaks onto it.
		m.CommandPrompt.SetValue(`"rollback procedure"`)
		m.pickerPromptChanged(true)
		if !m.picker.pending || m.pickerExcerptTerms() != nil {
			t.Fatalf("pending state: pending=%t terms=%+v, want pending with no highlight terms", m.picker.pending, m.pickerExcerptTerms())
		}
		pendingLine := excerptTestLine(t, m.View().Content, snippet)
		if strings.Contains(pendingLine, match.Render("rollback")) || !strings.Contains(pendingLine, muted.Render(snippet)) {
			t.Fatalf("pending cached excerpt is not plain muted: %q", pendingLine)
		}

		// Once settled, the quoted phrase highlights as one span.
		settlePicker(t, m)
		if m.picker.pending {
			t.Fatal("picker stayed pending after settle")
		}
		if line := excerptTestLine(t, m.View().Content, snippet); !strings.Contains(line, match.Render("rollback procedure")) {
			t.Fatalf("settled quoted phrase is not highlighted: %q", line)
		}

		// Stale or out-of-sync cached results suppress highlight.
		for _, breakState := range []func(){
			func() { m.picker.stale = true },
			func() { m.picker.stale = false; m.picker.matchedQuery = "other query" },
		} {
			breakState()
			if m.pickerExcerptTerms() != nil {
				t.Fatalf("unsettled picker returned highlight terms: stale=%t matchedQuery=%q query=%q", m.picker.stale, m.picker.matchedQuery, m.picker.query)
			}
			if line := excerptTestLine(t, m.View().Content, snippet); strings.Contains(line, match.Render("rollback")) || excerptTestVisible(line) != excerptTestVisible(pendingLine) {
				t.Fatalf("unsettled picker kept highlight: %q", line)
			}
		}
	})

	t.Run("raw escapes stay sanitized", func(t *testing.T) {
		m := excerptTestModel(t, 120, 18, map[string]string{
			"work/escape.md": treeNote("Rollback escalation", "#projects", "Run rollback \x1b[31mRED\x1b[0m now."),
		})
		excerptTestQuery(t, m, "rollback")
		_, match := excerptTestStyles(m)
		line := excerptTestLine(t, m.View().Content, "Run rollback")
		if got, want := excerptTestVisible(line), "Run rollback ␛[31mRED␛[0m now."; got != want {
			t.Fatalf("sanitized excerpt = %q, want %q", got, want)
		}
		if strings.Contains(line, "\x1b[31m") || strings.Contains(line, "\x1b[0mRED") {
			t.Fatalf("raw note escape reached the rendered frame: %q", line)
		}
		if !strings.Contains(line, match.Render("rollback")) {
			t.Fatalf("literal term in sanitized excerpt was not highlighted: %q", line)
		}
	})
}
