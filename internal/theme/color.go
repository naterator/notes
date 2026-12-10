package theme

import (
	"math"

	"github.com/charmbracelet/colorprofile"
	"github.com/lucasb-eyer/go-colorful"
)

const (
	readableContrast   = 4.5
	decorativeContrast = 3.0
	dimContrast        = 2.0
)

// parseColor and formatColor are the one place where palette strings cross
// into color math. Schemes use #RGB/#RRGGBB; terminal-native is handled by
// indexed role values before these helpers are called.
func parseColor(value string) (colorful.Color, bool) {
	c, err := colorful.Hex(value)
	return c, err == nil
}

func canonicalColor(value colorful.Color) colorful.Color {
	if parsed, ok := parseColor(value.Clamped().Hex()); ok {
		return parsed
	}
	return value.Clamped()
}

func formatColor(value colorful.Color) string { return canonicalColor(value).Hex() }

// Keep generated colors off the ANSI-256 cube boundaries where fused
// floating-point arithmetic can truncate into the previous cell and change
// whether a contrast candidate passes across architectures.
func contrastCandidate(value colorful.Color) colorful.Color {
	r, g, b := value.Clamped().RGB255()
	return colorful.Color{
		R: float64(awayFromCubeBoundary(r)) / 255,
		G: float64(awayFromCubeBoundary(g)) / 255,
		B: float64(awayFromCubeBoundary(b)) / 255,
	}
}

func awayFromCubeBoundary(channel uint8) uint8 {
	switch channel {
	case 155, 195, 235:
		return channel + 1
	default:
		return channel
	}
}

func relativeLuminance(value colorful.Color) float64 {
	r, g, b := value.LinearRgb()
	return 0.2126*r + 0.7152*g + 0.0722*b
}

// These string helpers retain the small API that the original theme tests
// used, while the derivation below works with parsed colors to avoid repeated
// parsing.
func luminance(value string) float64 {
	c, ok := parseColor(value)
	if !ok {
		return 0
	}
	return relativeLuminance(c)
}

func contrast(a, b string) float64 {
	ca, oka := parseColor(a)
	cb, okb := parseColor(b)
	if !oka || !okb {
		return 0
	}
	return colorContrast(ca, cb)
}

func colorContrast(a, b colorful.Color) float64 {
	x, y := relativeLuminance(a), relativeLuminance(b)
	if x < y {
		x, y = y, x
	}
	return (x + 0.05) / (y + 0.05)
}

func profileColor(value colorful.Color, profile colorprofile.Profile) colorful.Color {
	if profile == colorprofile.TrueColor {
		return value
	}
	converted := profile.Convert(value)
	if converted == nil {
		return value
	}
	if result, ok := colorful.MakeColor(converted); ok {
		return result
	}
	return value
}

func minimumContrast(a, b colorful.Color) float64 {
	return min(colorContrast(a, b), colorContrast(
		profileColor(a, colorprofile.ANSI256),
		profileColor(b, colorprofile.ANSI256),
	))
}

// mix uses OKLab so role derivation changes lightness without the muddy
// midpoint that ordinary sRGB interpolation can produce.
func mix(a, b colorful.Color, amount float64) colorful.Color {
	return a.BlendOkLab(b, amount).Clamped()
}

func rotateHue(value colorful.Color, degrees float64) colorful.Color {
	l, c, h := value.OkLch()
	h = math.Mod(h+degrees, 360)
	if h < 0 {
		h += 360
	}
	return colorful.OkLch(l, c, h).Clamped()
}

func lightnessStep(value colorful.Color, amount float64) colorful.Color {
	l, c, h := value.OkLch()
	l = max(0.0, min(1.0, l+amount))
	return colorful.OkLch(l, c, h).Clamped()
}

func distance(a, b colorful.Color) float64 {
	al, aa, ab := a.OkLab()
	bl, ba, bb := b.OkLab()
	dl, da, db := al-bl, aa-ba, ab-bb
	return math.Sqrt(dl*dl + da*da + db*db)
}

// ensureContrast moves the foreground in OKLCH lightness away from the
// background. It checks truecolor and the actual pinned ANSI-256 conversion
// together, and is bounded to 24 attempts as specified by the palette plan.
func ensureContrast(foreground, background colorful.Color, minimum float64) colorful.Color {
	foreground = contrastCandidate(foreground)
	background = canonicalColor(background)
	if minimumContrast(foreground, background) >= minimum {
		return foreground
	}

	l, c, h := foreground.OkLch()
	backgroundL, _, _ := background.OkLch()
	direction := 1.0
	if l < backgroundL || l == backgroundL && backgroundL >= 0.5 {
		direction = -1
	}
	target := 1.0
	if direction < 0 {
		target = 0
	}
	for step := 1; step <= 24; step++ {
		candidateL := l + (target-l)*float64(step)/24
		candidate := contrastCandidate(colorful.OkLch(candidateL, c, h))
		if minimumContrast(candidate, background) >= minimum {
			return candidate
		}
	}

	black, white := canonicalColor(colorful.Color{}), canonicalColor(colorful.Color{R: 1, G: 1, B: 1})
	if minimumContrast(white, background) >= minimumContrast(black, background) {
		return white
	}
	return black
}

func readable(value, background colorful.Color) colorful.Color {
	return ensureContrast(value, background, readableContrast)
}

func decorative(value, background colorful.Color) colorful.Color {
	return ensureContrast(value, background, decorativeContrast)
}

// dimmed keeps a role readable while placing it below Muted's contrast. It
// walks from the background toward the proposed role and takes the first
// color that reaches the requested floor.
func dimmed(value, background, muted colorful.Color, minimum float64) colorful.Color {
	mutedContrast := minimumContrast(muted, background)
	for step := 1; step <= 96; step++ {
		candidate := contrastCandidate(mix(background, value, float64(step)/96))
		contrast := minimumContrast(candidate, background)
		if contrast >= minimum && contrast < mutedContrast-0.001 {
			return candidate
		}
	}
	return ensureContrast(mix(value, background, 0.45), background, minimum)
}

func bestContrast(candidates []colorful.Color, background colorful.Color) colorful.Color {
	best := contrastCandidate(candidates[0])
	bestRatio := minimumContrast(best, background)
	for _, candidate := range candidates[1:] {
		candidate = contrastCandidate(candidate)
		if ratio := minimumContrast(candidate, background); ratio > bestRatio {
			best, bestRatio = candidate, ratio
		}
	}
	return best
}

// ensureForegroundContrast nudges a generated background when neither black
// nor white can remain readable on the first mix. This matters for warning
// search backgrounds in the middle of a lightness ramp; the background still
// keeps its own minimum separation from the canvas.
func ensureForegroundContrast(foreground, background, canvas colorful.Color, minimum, backgroundMinimum float64) (colorful.Color, colorful.Color) {
	foreground, background, canvas = contrastCandidate(foreground), contrastCandidate(background), canonicalColor(canvas)
	if minimumContrast(foreground, background) >= minimum {
		return foreground, background
	}
	l, c, h := background.OkLch()
	direction := 1.0
	if relativeLuminance(foreground) > relativeLuminance(background) {
		direction = -1
	}
	target := 1.0
	if direction < 0 {
		target = 0
	}
	for step := 1; step <= 24; step++ {
		candidate := contrastCandidate(colorful.OkLch(l+(target-l)*float64(step)/24, c, h))
		if minimumContrast(candidate, canvas) >= backgroundMinimum && minimumContrast(foreground, candidate) >= minimum {
			return foreground, candidate
		}
	}
	return ensureContrast(foreground, background, minimum), background
}

func colorForRole(value, fallback string) colorful.Color {
	if c, ok := parseColor(value); ok {
		return c
	}
	if c, ok := parseColor(fallback); ok {
		return c
	}
	return colorful.Color{}
}

func adjustedHue(value colorful.Color, degrees float64, hues, light bool) colorful.Color {
	if hues {
		return rotateHue(value, degrees)
	}
	if light {
		return lightnessStep(value, -0.14)
	}
	return lightnessStep(value, 0.14)
}

type markdownHueRole struct {
	color, background colorful.Color
	minimum           float64
}

func separateMarkdownHues(roles []markdownHueRole, hues, light bool) {
	if !hues {
		return
	}
	for i := range roles {
		for j := 0; j < i; j++ {
			if distance(roles[i].color, roles[j].color) >= 0.061 {
				continue
			}
			base := roles[i].color
			found := false
			for step := 1; step <= 24 && !found; step++ {
				for _, candidate := range []colorful.Color{
					adjustedHue(base, float64(step)*15, true, light),
					adjustedHue(base, -float64(step)*15, true, light),
					adjustedHue(base, float64(step)*15, false, light),
				} {
					candidate = ensureContrast(candidate, roles[i].background, roles[i].minimum)
					valid := true
					for k := 0; k < i; k++ {
						if distance(candidate, roles[k].color) < 0.061 {
							valid = false
							break
						}
					}
					if valid {
						roles[i].color = candidate
						found = true
						break
					}
				}
			}
		}
	}
}

func terminalMarkdown() Markdown {
	return Markdown{
		// Several terminal palettes map normal and bright blue to the same
		// color. Use the opposite neutral indexes for the badge.
		H1: "15", H1Background: "0", H2: "12", H3: "12", H4: "4",
		H2Marker: "8", H3Marker: "8", H4Marker: "8",
		Strong: "15", Emphasis: "5", Strike: "8",
		Code: "1", CodeBackground: "0", CodeBlockBackground: "0",
		CodeFence: "8", CodeLanguage: "8",
		Link: "2", URL: "2", Image: "1", Tag: "3",
		ListMarker: "8", TaskOpen: "3", TaskDone: "2", TaskDoneText: "8",
		QuoteBar: "8", QuoteText: "7", Rule: "8", Marker: "8",
		FrontMatterKey: "4", FrontMatterValue: "7",
		Search: "7", SearchBackground: "0", CurSearch: "7", CurSearchBackground: "0",
		Syntax: Syntax{Keyword: "12", String: "2", Number: "3", Comment: "7", Function: "6", Builtin: "5", Type: "14", Operator: "1", Punctuation: "7"},
	}
}

func deriveMarkdown(s Scheme) Markdown {
	explicit := s.Palette.Markdown
	if s.Kind == "terminal" {
		return applyMarkdownOverrides(terminalMarkdown(), explicit)
	}

	p := s.Palette
	canvas := colorForRole(s.Canvas(), p.Base)
	text := colorForRole(p.Text, "#ffffff")
	muted := colorForRole(p.Muted, p.Text)
	accent := colorForRole(p.Accent, p.Text)
	key := colorForRole(p.Key, p.Accent)
	success := colorForRole(p.Success, p.Text)
	warning := colorForRole(p.Warning, p.Text)
	errorColor := colorForRole(p.Error, p.Text)
	base := colorForRole(p.Base, p.Text)
	black, white := colorful.Color{}, colorful.Color{R: 1, G: 1, B: 1}
	light := s.Kind == "light"

	accent2 := key
	if p.Key == "" || distance(key, accent) < 0.06 {
		accent2 = adjustedHue(accent, 25, s.Hues, light)
	}
	h2 := readable(accent, canvas)
	h3 := readable(accent2, canvas)
	h4 := readable(mix(accent, text, 0.45), canvas)
	h1Background := setMarkdownLightness(h2, 0.42)
	if light {
		h1Background = setMarkdownLightness(h2, 0.58)
	}
	h1Background = contrastCandidate(h1Background)
	h1 := bestContrast([]colorful.Color{text, base, white, black}, h1Background)
	h1, h1Background = ensureForegroundContrast(h1, h1Background, canvas, readableContrast, 1.0)
	h1 = ensureContrast(h1, h1Background, readableContrast)

	codeBackground := ensureContrast(mix(canvas, text, 0.07), canvas, 1.15)
	codeBlockBackground := ensureContrast(mix(canvas, text, 0.04), canvas, 1.05)
	code := readable(mix(errorColor, text, 0.25), codeBackground)
	marker := dimmed(mix(muted, canvas, 0.45), canvas, muted, dimContrast)
	codeLanguage := decorative(adjustedHue(code, 40, s.Hues, light), codeBlockBackground)

	link := readable(success, canvas)
	url := dimmed(mix(success, canvas, 0.35), canvas, muted, readableContrast)
	image := readable(adjustedHue(code, 40, s.Hues, light), canvas)
	tag := readable(warning, canvas)
	listMarker := decorative(mix(accent, muted, 0.5), canvas)
	taskOpen := readable(mix(warning, text, 0.3), canvas)
	taskDone := readable(success, canvas)
	strike := dimmed(mix(muted, canvas, 0.45), canvas, muted, readableContrast)
	quoteBar := decorative(mix(accent, canvas, 0.25), canvas)
	quoteText := readable(mix(text, muted, 0.5), canvas)
	rule := contrastCandidate(colorForRole(p.Border, p.Muted))
	if minimumContrast(rule, canvas) < dimContrast {
		rule = dimmed(mix(muted, canvas, 0.5), canvas, muted, dimContrast)
	}
	rule = ensureContrast(rule, canvas, dimContrast)
	frontMatterKey := readable(key, canvas)
	frontMatterValue := readable(muted, canvas)
	searchBackground := ensureContrast(mix(warning, canvas, 0.7), canvas, 1.8)
	search := bestContrast([]colorful.Color{text, base, white, black}, searchBackground)
	search, searchBackground = ensureForegroundContrast(search, searchBackground, canvas, readableContrast, 1.8)
	search = ensureContrast(search, searchBackground, readableContrast)
	curSearchBackground := readable(warning, canvas)
	curSearch := bestContrast([]colorful.Color{base, white, black}, curSearchBackground)
	curSearch, curSearchBackground = ensureForegroundContrast(curSearch, curSearchBackground, canvas, readableContrast, 1.8)
	curSearch = ensureContrast(curSearch, curSearchBackground, readableContrast)

	derived := Markdown{
		H1: formatColor(h1), H1Background: formatColor(h1Background),
		H2: formatColor(h2), H3: formatColor(h3), H4: formatColor(h4),
		H2Marker: formatColor(dimmed(mix(h2, canvas, 0.6), canvas, muted, dimContrast)),
		H3Marker: formatColor(dimmed(mix(h3, canvas, 0.6), canvas, muted, dimContrast)),
		H4Marker: formatColor(dimmed(mix(h4, canvas, 0.6), canvas, muted, dimContrast)),
		Strong: formatColor(readable(mix(text, func() colorful.Color {
			if light {
				return black
			}
			return white
		}(), func() float64 {
			if light {
				return 0.5
			}
			return 0.6
		}()), canvas)),
		Emphasis: formatColor(readable(mix(adjustedHue(accent, 60, s.Hues, light), text, 0.5), canvas)),
		Strike:   formatColor(strike),
		Code:     formatColor(code), CodeBackground: formatColor(codeBackground), CodeBlockBackground: formatColor(codeBlockBackground),
		CodeFence: formatColor(marker), CodeLanguage: formatColor(codeLanguage),
		Link: formatColor(link), URL: formatColor(url), Image: formatColor(image), Tag: formatColor(tag),
		ListMarker: formatColor(listMarker), TaskOpen: formatColor(taskOpen), TaskDone: formatColor(taskDone), TaskDoneText: formatColor(strike),
		QuoteBar: formatColor(quoteBar), QuoteText: formatColor(quoteText), Rule: formatColor(rule), Marker: formatColor(marker),
		FrontMatterKey: formatColor(frontMatterKey), FrontMatterValue: formatColor(frontMatterValue),
		Search: formatColor(search), SearchBackground: formatColor(searchBackground),
		CurSearch: formatColor(curSearch), CurSearchBackground: formatColor(curSearchBackground),
	}
	band := colorForRole(explicit.CodeBlockBackground, derived.CodeBlockBackground)
	token := func(color colorful.Color) string {
		if !s.Hues {
			color = mix(text, muted, 0.35)
		}
		return formatColor(readable(color, band))
	}
	derived.Syntax = Syntax{
		Keyword: token(accent), String: token(success), Number: token(warning), Comment: token(muted),
		Function: token(accent2), Builtin: token(adjustedHue(accent, 65, s.Hues, light)),
		Type: token(adjustedHue(accent, -30, s.Hues, light)), Operator: token(errorColor), Punctuation: token(text),
	}

	roles := []markdownHueRole{
		{colorForRole(derived.H2, p.Accent), canvas, readableContrast},
		{colorForRole(derived.H3, p.Accent), canvas, readableContrast},
		{colorForRole(derived.H4, p.Accent), canvas, readableContrast},
		{colorForRole(derived.Link, p.Success), canvas, readableContrast},
		{colorForRole(derived.Code, p.Error), codeBackground, readableContrast},
		{colorForRole(derived.Tag, p.Warning), canvas, readableContrast},
		{colorForRole(derived.Emphasis, p.Accent), canvas, readableContrast},
	}
	separateMarkdownHues(roles, s.Hues, light)
	derived.H2, derived.H3, derived.H4 = formatColor(roles[0].color), formatColor(roles[1].color), formatColor(roles[2].color)
	derived.Link, derived.Code, derived.Tag, derived.Emphasis = formatColor(roles[3].color), formatColor(roles[4].color), formatColor(roles[5].color), formatColor(roles[6].color)
	return applyMarkdownOverrides(derived, explicit)
}

func setMarkdownLightness(value colorful.Color, lightness float64) colorful.Color {
	_, c, h := value.OkLch()
	return colorful.OkLch(lightness, c, h).Clamped()
}

func applyMarkdownOverrides(derived, explicit Markdown) Markdown {
	if explicit.H1 != "" {
		derived.H1 = explicit.H1
	}
	if explicit.H1Background != "" {
		derived.H1Background = explicit.H1Background
	}
	if explicit.H2 != "" {
		derived.H2 = explicit.H2
	}
	if explicit.H3 != "" {
		derived.H3 = explicit.H3
	}
	if explicit.H4 != "" {
		derived.H4 = explicit.H4
	}
	if explicit.H2Marker != "" {
		derived.H2Marker = explicit.H2Marker
	}
	if explicit.H3Marker != "" {
		derived.H3Marker = explicit.H3Marker
	}
	if explicit.H4Marker != "" {
		derived.H4Marker = explicit.H4Marker
	}
	if explicit.Strong != "" {
		derived.Strong = explicit.Strong
	}
	if explicit.Emphasis != "" {
		derived.Emphasis = explicit.Emphasis
	}
	if explicit.Strike != "" {
		derived.Strike = explicit.Strike
	}
	if explicit.Code != "" {
		derived.Code = explicit.Code
	}
	if explicit.CodeBackground != "" {
		derived.CodeBackground = explicit.CodeBackground
	}
	if explicit.CodeBlockBackground != "" {
		derived.CodeBlockBackground = explicit.CodeBlockBackground
	}
	if explicit.CodeFence != "" {
		derived.CodeFence = explicit.CodeFence
	}
	if explicit.CodeLanguage != "" {
		derived.CodeLanguage = explicit.CodeLanguage
	}
	if explicit.Link != "" {
		derived.Link = explicit.Link
	}
	if explicit.URL != "" {
		derived.URL = explicit.URL
	}
	if explicit.Image != "" {
		derived.Image = explicit.Image
	}
	if explicit.Tag != "" {
		derived.Tag = explicit.Tag
	}
	if explicit.ListMarker != "" {
		derived.ListMarker = explicit.ListMarker
	}
	if explicit.TaskOpen != "" {
		derived.TaskOpen = explicit.TaskOpen
	}
	if explicit.TaskDone != "" {
		derived.TaskDone = explicit.TaskDone
	}
	if explicit.TaskDoneText != "" {
		derived.TaskDoneText = explicit.TaskDoneText
	}
	if explicit.QuoteBar != "" {
		derived.QuoteBar = explicit.QuoteBar
	}
	if explicit.QuoteText != "" {
		derived.QuoteText = explicit.QuoteText
	}
	if explicit.Rule != "" {
		derived.Rule = explicit.Rule
	}
	if explicit.Marker != "" {
		derived.Marker = explicit.Marker
	}
	if explicit.FrontMatterKey != "" {
		derived.FrontMatterKey = explicit.FrontMatterKey
	}
	if explicit.FrontMatterValue != "" {
		derived.FrontMatterValue = explicit.FrontMatterValue
	}
	if explicit.Search != "" {
		derived.Search = explicit.Search
	}
	if explicit.SearchBackground != "" {
		derived.SearchBackground = explicit.SearchBackground
	}
	if explicit.CurSearch != "" {
		derived.CurSearch = explicit.CurSearch
	}
	if explicit.CurSearchBackground != "" {
		derived.CurSearchBackground = explicit.CurSearchBackground
	}
	if explicit.Syntax.Keyword != "" {
		derived.Syntax.Keyword = explicit.Syntax.Keyword
	}
	if explicit.Syntax.String != "" {
		derived.Syntax.String = explicit.Syntax.String
	}
	if explicit.Syntax.Number != "" {
		derived.Syntax.Number = explicit.Syntax.Number
	}
	if explicit.Syntax.Comment != "" {
		derived.Syntax.Comment = explicit.Syntax.Comment
	}
	if explicit.Syntax.Function != "" {
		derived.Syntax.Function = explicit.Syntax.Function
	}
	if explicit.Syntax.Builtin != "" {
		derived.Syntax.Builtin = explicit.Syntax.Builtin
	}
	if explicit.Syntax.Type != "" {
		derived.Syntax.Type = explicit.Syntax.Type
	}
	if explicit.Syntax.Operator != "" {
		derived.Syntax.Operator = explicit.Syntax.Operator
	}
	if explicit.Syntax.Punctuation != "" {
		derived.Syntax.Punctuation = explicit.Syntax.Punctuation
	}
	return derived
}

func init() {
	schemes = append(append([]Scheme{schemes[0]}, defaultVariants...), schemes[1:]...)
	for i := range schemes {
		if schemes[i].ID == "mono" || schemes[i].ID == "graphite" || schemes[i].ID == "terminal" {
			schemes[i].Hues = false
		} else if !schemes[i].Hues {
			schemes[i].Hues = true
		}
		schemes[i].Palette.Markdown = deriveMarkdown(schemes[i])
	}
}
