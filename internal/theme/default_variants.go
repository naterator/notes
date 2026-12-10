package theme

// IDs for the explicit variants of the terminal-aware default theme. The
// existing Default ID remains the user-facing choice; phase-5 integration can
// resolve it to one of these IDs after the terminal reports its background.
const (
	DefaultDarkID  = "default-dark"
	DefaultLightID = "default-light"
	ArcticID       = "arctic"
)

// defaultDarkVariant is the glow-inspired dark palette from the color plan.
// Markdown values are explicit here so the variant is stable when derivation
// coefficients evolve for the other schemes.
var defaultDarkVariant = Scheme{
	ID:          DefaultDarkID,
	Name:        "Default Dark",
	Description: "Glow-inspired: bright headings on charcoal",
	Kind:        "dark",
	Hues:        true,
	Palette: Palette{
		Base:          "#1A1D23",
		Surface:       "#23262D",
		Field:         "#1F2228",
		Text:          "#D0D0D0",
		Muted:         "#8A8F99",
		Border:        "#3A404C",
		Selection:     "#2A3352",
		SelectionText: "#F2F4FA",
		Accent:        "#5F87FF",
		Key:           "#00AFFF",
		Success:       "#5FD787",
		Warning:       "#FFAF5F",
		Error:         "#FF5F87",
		Markdown: Markdown{
			H1: "#FFFF87", H1Background: "#5F5FD7", H2: "#00AFFF", H3: "#5FD7FF", H4: "#87AFD7",
			H2Marker: "#1F5878", H3Marker: "#2D5680", H4Marker: "#45586B",
			Strong: "#FFFFFF", Emphasis: "#D7AFFF", Strike: "#878787",
			Code: "#FF8787", CodeBackground: "#2C2F36", CodeBlockBackground: "#23262D",
			CodeFence: "#555B66", CodeLanguage: "#FF87D7",
			Link: "#5FD787", URL: "#5FAFAF", Image: "#FF87D7", Tag: "#FFAF5F",
			ListMarker: "#767676", TaskOpen: "#FFD75F", TaskDone: "#5FD787", TaskDoneText: "#878787",
			QuoteBar: "#5F5FFF", QuoteText: "#B2B2B2", Rule: "#585858", Marker: "#555B66",
			FrontMatterKey: "#00AFFF", FrontMatterValue: "#D0D0D0",
			Search: "#D0D0D0", SearchBackground: "#5F4935",
			CurSearch: "#1A1D23", CurSearchBackground: "#FFAF5F",
			Syntax: Syntax{
				Keyword: "#00AAFF", String: "#C69669", Number: "#6EEFC0", Comment: "#949494",
				Function: "#00D787", Builtin: "#FF8EC7", Type: "#8787FF", Operator: "#EF8080", Punctuation: "#E8E8A8",
			},
		},
	},
}

// defaultLightVariant is the light counterpart of defaultDarkVariant. It
// keeps the same H1 badge and role families while using the measured light
// profile values from the color plan.
var defaultLightVariant = Scheme{
	ID:          DefaultLightID,
	Name:        "Default Light",
	Description: "Glow-inspired: deep blue headings on paper",
	Kind:        "light",
	Hues:        true,
	Palette: Palette{
		Base:          "#FAFAFA",
		Surface:       "#EFF0F2",
		Field:         "#F4F5F7",
		Text:          "#262626",
		Muted:         "#5F6670",
		Border:        "#C6CAD1",
		Selection:     "#D0DAF5",
		SelectionText: "#1A1D23",
		Accent:        "#005FD7",
		Key:           "#005F87",
		Success:       "#007A4D",
		Warning:       "#9E5500",
		Error:         "#D7005F",
		Markdown: Markdown{
			H1: "#FFFF87", H1Background: "#5F5FD7", H2: "#005FD7", H3: "#0072B2", H4: "#4E6A8A",
			H2Marker: "#8FB4E8", H3Marker: "#88AFCF", H4Marker: "#A7B4C2",
			Strong: "#000000", Emphasis: "#8700AF", Strike: "#6C6C6C",
			Code: "#AF005F", CodeBackground: "#EAEBEE", CodeBlockBackground: "#EFF0F2",
			CodeFence: "#A3A8B0", CodeLanguage: "#AF00AF",
			Link: "#007A4D", URL: "#005F5F", Image: "#AF00AF", Tag: "#9E5500",
			ListMarker: "#8A8A8A", TaskOpen: "#875F00", TaskDone: "#007A4D", TaskDoneText: "#6C6C6C",
			QuoteBar: "#5F5FD7", QuoteText: "#4E4E4E", Rule: "#A8A8A8", Marker: "#A3A8B0",
			FrontMatterKey: "#005F87", FrontMatterValue: "#262626",
			Search: "#262626", SearchBackground: "#D7AF87",
			CurSearch: "#FFFFFF", CurSearchBackground: "#9E5500",
			Syntax: Syntax{
				Keyword: "#005FD7", String: "#875F00", Number: "#005F5F", Comment: "#6C6C6C",
				Function: "#005F00", Builtin: "#AF005F", Type: "#5F00D7", Operator: "#AF0000", Punctuation: "#4E4E4E",
			},
		},
	},
}

// arcticVariant preserves the pre-phase-5 qbitctl default values under a new
// stable ID. Keep this construction independent of schemes[0] so integration
// can replace the old default entry without changing Arctic's appearance.
var arcticVariant = func() Scheme {
	scheme := qbitctlScheme("arctic", "Arctic", "Arctic blue-gray, the previous default", "#2E3440", "#3B4252", "#343C4C", "#ECEFF4", "#AAB4C3", "#8FBCBB", "#88C0D0", "#4C566A", "#1F2D37", "#8FBCBB", "#FF8F9C", "#EBCB8B")
	scheme.Palette.Markdown = deriveMarkdown(scheme)
	return scheme
}()

var defaultVariants = []Scheme{defaultDarkVariant, defaultLightVariant, arcticVariant}

func automaticDefault(dark bool) Scheme {
	variant := defaultDarkVariant
	if !dark {
		variant = defaultLightVariant
	}
	variant.ID = Default
	variant.Name = "Default (matches terminal)"
	variant.Description = "Uses the dark or light palette for the terminal background"
	return variant
}

// DefaultVariantSchemes returns defensive copies of the phase-5 explicit
// variants. Existing List and Lookup intentionally do not include these until
// the runtime integration changes the public theme catalogue.
func DefaultVariantSchemes() []Scheme {
	return append([]Scheme(nil), defaultVariants...)
}

// LookupDefaultVariant finds one of the explicit phase-5 variants without
// consulting the legacy catalogue.
func LookupDefaultVariant(id string) (Scheme, bool) {
	for _, scheme := range defaultVariants {
		if scheme.ID == id {
			return scheme, true
		}
	}
	return Scheme{}, false
}

// ResolveDefaultID maps only the terminal-aware default alias. Explicit
// variants and unrelated theme IDs pass through unchanged, making the helper
// safe for config and CLI code before catalogue integration lands.
func ResolveDefaultID(id string, dark bool) string {
	if id != Default {
		return id
	}
	if dark {
		return DefaultDarkID
	}
	return DefaultLightID
}
