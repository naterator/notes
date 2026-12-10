//go:build !plan9

package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The text badge is as wide as the native logo's original 13-column placement.
const (
	textLogoWidth  = 13
	textLogoHeight = 3
)

// Every surface of the image badge is drawn at logoAlpha over the search
// field. Text terminals need the final color of each surface.
func logoGray(gray uint8, field color.RGBA) color.RGBA {
	over := func(c uint8) uint8 {
		return uint8((uint32(gray)*logoAlpha + uint32(c)*(255-logoAlpha) + 127) / 255)
	}
	return color.RGBA{R: over(field.R), G: over(field.G), B: over(field.B), A: 255}
}

// textLogo is the wordmark for terminals without inline images: NOTES on a
// solid badge. The badge is drawn only with cell backgrounds, which every
// terminal fills edge to edge in any font; line and block glyphs leave gaps
// wherever a font does not fill the line height.
// Without color, a plain ASCII box stands in.
func (m *Model) textLogo(level float64) string {
	pad := strings.Repeat(" ", (textLogoWidth-len("NOTES"))/2)
	if !m.colored() {
		rule := "+" + strings.Repeat("-", textLogoWidth-2) + "+"
		return rule + "\n|" + pad[1:] + "NOTES" + pad[1:] + "|\n" + rule
	}
	badge := ansi.Style{}.BackgroundColor(ansi.BrightBlack)
	ink := badge.Bold()
	if m.fixedColor() {
		field := color.RGBAModel.Convert(lipgloss.Color(m.fieldBackground())).(color.RGBA)
		badgeColor := m.fadePaneRGBA(logoGray(logoFaceGray, field), level, true)
		inkColor := m.fadePaneRGBA(logoGray(logoInkGray, field), level, false)
		badge = ansi.Style{}.BackgroundColor(badgeColor)
		ink = badge.Bold().ForegroundColor(inkColor)
	} else if level < 1 {
		badge = badge.Faint()
		ink = ink.Faint()
	}
	blank := badge.String() + strings.Repeat(" ", textLogoWidth) + ansi.ResetStyle
	return blank + "\n" + ink.String() + pad + "NOTES" + pad + ansi.ResetStyle + "\n" + blank
}
