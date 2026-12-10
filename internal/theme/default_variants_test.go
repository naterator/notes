package theme

import (
	"reflect"
	"testing"

	"github.com/charmbracelet/colorprofile"
)

func TestDefaultVariantIDsAndResolution(t *testing.T) {
	variants := DefaultVariantSchemes()
	if got, want := len(variants), 3; got != want {
		t.Fatalf("variant count = %d, want %d", got, want)
	}
	if got, want := []string{variants[0].ID, variants[1].ID, variants[2].ID}, []string{DefaultDarkID, DefaultLightID, ArcticID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("variant order = %v, want %v", got, want)
	}
	for _, test := range []struct {
		id   string
		dark bool
		want string
	}{
		{Default, true, DefaultDarkID},
		{Default, false, DefaultLightID},
		{DefaultDarkID, false, DefaultDarkID},
		{DefaultLightID, true, DefaultLightID},
		{"nord", true, "nord"},
	} {
		if got := ResolveDefaultID(test.id, test.dark); got != test.want {
			t.Errorf("ResolveDefaultID(%q, dark=%t) = %q, want %q", test.id, test.dark, got, test.want)
		}
	}
	if got, ok := LookupDefaultVariant(DefaultDarkID); !ok || got.Name != "Default Dark" {
		t.Fatalf("LookupDefaultVariant(default-dark) = %#v, %v", got, ok)
	}
	if _, ok := LookupDefaultVariant(Default); ok {
		t.Fatal("LookupDefaultVariant(default) unexpectedly resolved the alias")
	}
}

func TestDefaultVariantDataIsExactAndArcticPreservesBaseline(t *testing.T) {
	dark, ok := LookupDefaultVariant(DefaultDarkID)
	if !ok {
		t.Fatal("default-dark variant missing")
	}
	if dark.Kind != "dark" || !dark.Hues {
		t.Fatalf("default-dark metadata = kind %q hues %t", dark.Kind, dark.Hues)
	}
	if dark.Palette.Base != "#1A1D23" || dark.Palette.Text != "#D0D0D0" || dark.Palette.Markdown.H3 != "#5FD7FF" {
		t.Fatalf("default-dark exact data changed: %+v", dark.Palette)
	}

	light, ok := LookupDefaultVariant(DefaultLightID)
	if !ok {
		t.Fatal("default-light variant missing")
	}
	if light.Kind != "light" || !light.Hues {
		t.Fatalf("default-light metadata = kind %q hues %t", light.Kind, light.Hues)
	}
	if light.Palette.Base != "#FAFAFA" || light.Palette.Text != "#262626" || light.Palette.Markdown.H3 != "#0072B2" {
		t.Fatalf("default-light exact data changed: %+v", light.Palette)
	}

	arctic, ok := LookupDefaultVariant(ArcticID)
	if !ok {
		t.Fatal("arctic variant missing")
	}
	if arctic.Name != "Arctic" || arctic.Description != "Arctic blue-gray, the previous default" {
		t.Fatalf("arctic metadata = %#v", arctic)
	}
	legacy := qbitctlScheme(Default, "Default", "Arctic blue-gray", "#2E3440", "#3B4252", "#343C4C", "#ECEFF4", "#AAB4C3", "#8FBCBB", "#88C0D0", "#4C566A", "#1F2D37", "#8FBCBB", "#FF8F9C", "#EBCB8B")
	legacy.Palette.Markdown = deriveMarkdown(legacy)
	if !reflect.DeepEqual(arctic.Palette, legacy.Palette) {
		t.Fatalf("arctic palette differs from the legacy default:\n arctic=%+v\n legacy=%+v", arctic.Palette, legacy.Palette)
	}
}

func TestDefaultVariantsHaveProfileContrastAndSeparatedH3(t *testing.T) {
	for _, scheme := range DefaultVariantSchemes()[:2] {
		m := scheme.Palette.Markdown
		roles := []struct {
			name, foreground, background string
			minimum                      float64
		}{
			{"H1", m.H1, m.H1Background, readableContrast},
			{"H2", m.H2, scheme.Canvas(), readableContrast},
			{"H3", m.H3, scheme.Canvas(), readableContrast},
			{"H4", m.H4, scheme.Canvas(), readableContrast},
			{"Code", m.Code, m.CodeBackground, readableContrast},
			{"Link", m.Link, scheme.Canvas(), readableContrast},
			{"URL", m.URL, scheme.Canvas(), readableContrast},
			{"Tag", m.Tag, scheme.Canvas(), readableContrast},
			{"Emphasis", m.Emphasis, scheme.Canvas(), readableContrast},
			{"CodeLanguage", m.CodeLanguage, m.CodeBlockBackground, decorativeContrast},
		}
		for _, role := range roles {
			for _, profile := range []colorprofile.Profile{colorprofile.TrueColor, colorprofile.ANSI256} {
				if ratio := profileContrast(role.foreground, role.background, profile); ratio < role.minimum {
					t.Errorf("%s %s contrast in %s = %.2f, want >= %.2f", scheme.ID, role.name, profile, ratio, role.minimum)
				}
			}
		}

		h2, h2OK := parseColor(m.H2)
		h3, h3OK := parseColor(m.H3)
		if !h2OK || !h3OK {
			t.Fatalf("%s heading colors are not parseable", scheme.ID)
		}
		if got := distance(h2, h3); got < 0.06 {
			t.Errorf("%s H2/H3 OKLab distance = %.3f, want >= 0.06", scheme.ID, got)
		}
		ansiH2 := profileColor(h2, colorprofile.ANSI256)
		ansiH3 := profileColor(h3, colorprofile.ANSI256)
		if got := distance(ansiH2, ansiH3); got < 0.03 {
			t.Errorf("%s H2/H3 ANSI-256 distance = %.3f, want >= 0.03", scheme.ID, got)
		}
	}
}

func TestDefaultVariantSchemesAreDefensiveCopies(t *testing.T) {
	variants := DefaultVariantSchemes()
	variants[0].ID = "changed"
	variants[0].Palette.Markdown.H3 = "#000000"
	got, ok := LookupDefaultVariant(DefaultDarkID)
	if !ok || got.ID != DefaultDarkID || got.Palette.Markdown.H3 != "#5FD7FF" {
		t.Fatalf("mutating returned variants changed package data: %#v, %v", got, ok)
	}
}
