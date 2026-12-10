package theme

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

var updateMarkdownGolden = flag.Bool("update", false, "update the Markdown theme golden file")

func TestPaletteReadability(t *testing.T) {
	if len(List()) != 39 {
		t.Fatalf("expected 39 schemes, got %d", len(List()))
	}
	seen := map[string]bool{}
	for _, s := range List() {
		if seen[s.ID] {
			t.Fatal("duplicate scheme", s.ID)
		}
		seen[s.ID] = true
		p := s.Palette
		if s.Kind == "terminal" {
			if p.Base != "" || p.Text != "" {
				t.Fatal("terminal has fixed colors")
			}
			continue
		}
		for _, hex := range []string{p.Base, p.Surface, p.Text, p.Muted, p.Border, p.Selection, p.SelectionText, p.Accent, p.Success, p.Warning, p.Error} {
			if len(hex) != 7 || hex[0] != '#' {
				t.Fatalf("%s: invalid color %q", s.ID, hex)
			}
			if _, err := strconv.ParseUint(hex[1:], 16, 32); err != nil {
				t.Fatal(err)
			}
		}
		for _, pair := range [][2]string{{p.Text, p.Base}, {p.Text, p.Surface}, {p.SelectionText, p.Selection}} {
			if ratio := contrast(pair[0], pair[1]); ratio < 4.5 {
				t.Errorf("%s %v contrast %.2f", s.ID, pair, ratio)
			}
		}
	}
}

type markdownRoleCheck struct {
	name, foreground, background string
	minimum                      float64
	dim                          bool
}

func TestSchemeBackgroundFallbacks(t *testing.T) {
	for _, s := range List() {
		p := s.Palette
		wantCanvas, wantPanel := p.Surface, p.Base
		if p.Field != "" || s.Kind == "light" {
			wantCanvas, wantPanel = p.Base, p.Surface
		}
		if got := s.Canvas(); got != wantCanvas {
			t.Errorf("%s Canvas() = %q, want %q", s.ID, got, wantCanvas)
		}
		if got := s.Panel(); got != wantPanel {
			t.Errorf("%s Panel() = %q, want %q", s.ID, got, wantPanel)
		}
		wantField := p.Field
		if wantField == "" {
			wantField = wantPanel
		}
		if got := s.Field(); got != wantField {
			t.Errorf("%s Field() = %q, want %q", s.ID, got, wantField)
		}
	}
}

func profileContrast(foreground, background string, profile colorprofile.Profile) float64 {
	fg, fgOK := parseColor(foreground)
	bg, bgOK := parseColor(background)
	if !fgOK || !bgOK {
		return 0
	}
	return colorContrast(profileColor(fg, profile), profileColor(bg, profile))
}

func TestMarkdownRolesMeetProfileContrast(t *testing.T) {
	for _, scheme := range List() {
		if scheme.Kind == "terminal" {
			continue
		}
		p, m := scheme.Palette, scheme.Palette.Markdown
		canvas := scheme.Canvas()
		checks := []markdownRoleCheck{
			{"H1", m.H1, m.H1Background, readableContrast, false},
			{"H2", m.H2, canvas, readableContrast, false},
			{"H3", m.H3, canvas, readableContrast, false},
			{"H4", m.H4, canvas, readableContrast, false},
			{"H2Marker", m.H2Marker, canvas, dimContrast, true},
			{"H3Marker", m.H3Marker, canvas, dimContrast, true},
			{"H4Marker", m.H4Marker, canvas, dimContrast, true},
			{"Strong", m.Strong, canvas, readableContrast, false},
			{"Emphasis", m.Emphasis, canvas, readableContrast, false},
			{"Strike", m.Strike, canvas, readableContrast, false},
			{"Code", m.Code, m.CodeBackground, readableContrast, false},
			{"CodeLanguage", m.CodeLanguage, m.CodeBlockBackground, decorativeContrast, false},
			{"Link", m.Link, canvas, readableContrast, false},
			{"URL", m.URL, canvas, readableContrast, false},
			{"Image", m.Image, canvas, readableContrast, false},
			{"Tag", m.Tag, canvas, readableContrast, false},
			{"ListMarker", m.ListMarker, canvas, decorativeContrast, false},
			{"TaskOpen", m.TaskOpen, canvas, readableContrast, false},
			{"TaskDone", m.TaskDone, canvas, readableContrast, false},
			{"TaskDoneText", m.TaskDoneText, canvas, readableContrast, false},
			{"QuoteBar", m.QuoteBar, canvas, decorativeContrast, false},
			{"QuoteText", m.QuoteText, canvas, readableContrast, false},
			{"Rule", m.Rule, canvas, dimContrast, true},
			{"Marker", m.Marker, canvas, dimContrast, true},
			{"CodeFence", m.CodeFence, canvas, dimContrast, true},
			{"FrontMatterKey", m.FrontMatterKey, canvas, readableContrast, false},
			{"FrontMatterValue", m.FrontMatterValue, canvas, readableContrast, false},
			{"Search", m.Search, m.SearchBackground, readableContrast, false},
			{"CurSearch", m.CurSearch, m.CurSearchBackground, readableContrast, false},
			{"SyntaxKeyword", m.Syntax.Keyword, m.CodeBlockBackground, readableContrast, false},
			{"SyntaxString", m.Syntax.String, m.CodeBlockBackground, readableContrast, false},
			{"SyntaxNumber", m.Syntax.Number, m.CodeBlockBackground, readableContrast, false},
			{"SyntaxComment", m.Syntax.Comment, m.CodeBlockBackground, readableContrast, false},
			{"SyntaxFunction", m.Syntax.Function, m.CodeBlockBackground, readableContrast, false},
			{"SyntaxBuiltin", m.Syntax.Builtin, m.CodeBlockBackground, readableContrast, false},
			{"SyntaxType", m.Syntax.Type, m.CodeBlockBackground, readableContrast, false},
			{"SyntaxOperator", m.Syntax.Operator, m.CodeBlockBackground, readableContrast, false},
			{"SyntaxPunctuation", m.Syntax.Punctuation, m.CodeBlockBackground, readableContrast, false},
		}
		for _, role := range checks {
			for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
				ratio := profileContrast(role.foreground, role.background, profile)
				if ratio < role.minimum {
					t.Errorf("%s %s contrast in %s = %.2f, want >= %.2f (%s on %s)", scheme.ID, role.name, profile, ratio, role.minimum, role.foreground, role.background)
				}
				if role.dim {
					mutedRatio := profileContrast(p.Muted, canvas, profile)
					if ratio >= mutedRatio {
						t.Errorf("%s %s in %s = %.2f, want below Muted %.2f", scheme.ID, role.name, profile, ratio, mutedRatio)
					}
				}
			}
		}
		for _, background := range []struct {
			name, value string
			minimum     float64
		}{
			{"CodeBackground", m.CodeBackground, 1.05},
			{"CodeBlockBackground", m.CodeBlockBackground, 1.01},
			{"SearchBackground", m.SearchBackground, 1.8},
		} {
			for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
				if ratio := profileContrast(background.value, canvas, profile); ratio < background.minimum {
					t.Errorf("%s %s contrast in %s = %.2f, want >= %.2f", scheme.ID, background.name, profile, ratio, background.minimum)
				}
			}
		}
		if scheme.Hues {
			roles := []string{m.H2, m.H3, m.H4, m.Link, m.Code, m.Tag, m.Emphasis}
			for i, a := range roles {
				ca, ok := parseColor(a)
				if !ok {
					t.Fatalf("%s role %d is not a color: %q", scheme.ID, i, a)
				}
				for j := 0; j < i; j++ {
					cb, _ := parseColor(roles[j])
					if got := distance(ca, cb); got < 0.06 {
						t.Errorf("%s hue role pair %d/%d distance = %.3f, want >= 0.06", scheme.ID, j, i, got)
					}
				}
			}
		}
	}
}

func TestTerminalNativeMarkdownUsesIndexes(t *testing.T) {
	m := Get("terminal-native").Markdown
	values := []string{
		m.H1, m.H1Background, m.H2, m.H3, m.H4, m.H2Marker, m.H3Marker, m.H4Marker,
		m.Strong, m.Emphasis, m.Strike, m.Code, m.CodeBackground, m.CodeBlockBackground,
		m.CodeFence, m.CodeLanguage, m.Link, m.URL, m.Image, m.Tag, m.ListMarker,
		m.TaskOpen, m.TaskDone, m.TaskDoneText, m.QuoteBar, m.QuoteText, m.Rule, m.Marker,
		m.FrontMatterKey, m.FrontMatterValue, m.Search, m.SearchBackground, m.CurSearch, m.CurSearchBackground,
	}
	for i, value := range values {
		if value == "" || strings.HasPrefix(value, "#") {
			t.Errorf("terminal-native Markdown role %d = %q, want ANSI index", i, value)
			continue
		}
		index, err := strconv.Atoi(value)
		if err != nil || index < 0 || index > 15 {
			t.Errorf("terminal-native Markdown role %d = %q, want ANSI-16 index", i, value)
		}
	}
}

func TestMarkdownExplicitValuesWin(t *testing.T) {
	scheme := schemes[0]
	scheme.Palette.Markdown = Markdown{
		Code: "#010203",
		Tag:  "#040506",
		Syntax: Syntax{
			Keyword: "#070809",
		},
	}
	got := deriveMarkdown(scheme)
	if got.Code != "#010203" || got.Tag != "#040506" || got.Syntax.Keyword != "#070809" {
		t.Fatalf("explicit Markdown roles were not preserved: %+v", got)
	}
	if got.H2 == "" || got.Link == "" {
		t.Fatal("empty Markdown roles were not derived alongside explicit values")
	}
}

func markdownGolden() string {
	var out strings.Builder
	for _, scheme := range List() {
		m := scheme.Palette.Markdown
		fmt.Fprintf(&out, "[%s] kind=%s hues=%t canvas=%s panel=%s field=%s\n", scheme.ID, scheme.Kind, scheme.Hues, scheme.Canvas(), scheme.Panel(), scheme.Field())
		fmt.Fprintf(&out, "H1=%s H1Background=%s H2=%s H3=%s H4=%s\n", m.H1, m.H1Background, m.H2, m.H3, m.H4)
		fmt.Fprintf(&out, "H2Marker=%s H3Marker=%s H4Marker=%s\n", m.H2Marker, m.H3Marker, m.H4Marker)
		fmt.Fprintf(&out, "Strong=%s Emphasis=%s Strike=%s\n", m.Strong, m.Emphasis, m.Strike)
		fmt.Fprintf(&out, "Code=%s CodeBackground=%s CodeBlockBackground=%s CodeFence=%s CodeLanguage=%s\n", m.Code, m.CodeBackground, m.CodeBlockBackground, m.CodeFence, m.CodeLanguage)
		fmt.Fprintf(&out, "Link=%s URL=%s Image=%s Tag=%s\n", m.Link, m.URL, m.Image, m.Tag)
		fmt.Fprintf(&out, "ListMarker=%s TaskOpen=%s TaskDone=%s TaskDoneText=%s\n", m.ListMarker, m.TaskOpen, m.TaskDone, m.TaskDoneText)
		fmt.Fprintf(&out, "QuoteBar=%s QuoteText=%s Rule=%s Marker=%s\n", m.QuoteBar, m.QuoteText, m.Rule, m.Marker)
		fmt.Fprintf(&out, "FrontMatterKey=%s FrontMatterValue=%s\n", m.FrontMatterKey, m.FrontMatterValue)
		fmt.Fprintf(&out, "Search=%s SearchBackground=%s CurSearch=%s CurSearchBackground=%s\n", m.Search, m.SearchBackground, m.CurSearch, m.CurSearchBackground)
		fmt.Fprintf(&out, "Syntax=%s,%s,%s,%s,%s,%s,%s,%s,%s\n", m.Syntax.Keyword, m.Syntax.String, m.Syntax.Number, m.Syntax.Comment, m.Syntax.Function, m.Syntax.Builtin, m.Syntax.Type, m.Syntax.Operator, m.Syntax.Punctuation)
	}
	return out.String()
}

func TestMarkdownGolden(t *testing.T) {
	path := filepath.Join("testdata", "markdown.golden")
	want := markdownGolden()
	if *updateMarkdownGolden || os.Getenv("UPDATE_MARKDOWN_GOLDEN") == "1" {
		if err := os.WriteFile(path, []byte(want), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// A checkout can give the fixture CRLF endings on Windows.
	actual := strings.ReplaceAll(string(got), "\r\n", "\n")
	if actual != want {
		actualLines, wantLines := strings.Split(actual, "\n"), strings.Split(want, "\n")
		for i := range min(len(actualLines), len(wantLines)) {
			if actualLines[i] != wantLines[i] {
				t.Fatalf("Markdown golden differs at line %d\nfixture: %s\ncurrent: %s", i+1, actualLines[i], wantLines[i])
			}
		}
		t.Fatalf("Markdown golden has %d lines; current palette has %d", len(actualLines), len(wantLines))
	}
}
