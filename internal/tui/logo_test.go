//go:build !plan9

package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"charm.land/lipgloss/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// The generated badge leaves half a row transparent above, below, and to its
// right, and paints the SVG's outline, face, and lettering at logoAlpha.
func TestLogoImageGeometry(t *testing.T) {
	for _, cell := range [][2]int{{14, 34}, {7, 16}, {10, 22}} {
		cw, ch := cell[0], cell[1]
		w, h := logoColumns(cw, ch)*cw, nativeLogoHeight*ch
		im, err := png.Decode(bytes.NewReader(logoImage(w, h, ch)))
		if err != nil || im.Bounds() != image.Rect(0, 0, w, h) {
			t.Fatalf("%v: image %v, %v", cell, im.Bounds(), err)
		}
		at := func(x, y int) color.NRGBA { return color.NRGBAModel.Convert(im.At(x, y)).(color.NRGBA) }
		margin := ch / 2
		for y := range h {
			for x := range w {
				if (y < margin-1 || y > h-margin || x > w-margin) && at(x, y).A != 0 {
					t.Fatalf("%v: margin pixel (%d,%d) is %v", cell, x, y, at(x, y))
				}
			}
		}
		scale := float64(h-2*margin) / logoSVGHeight
		left := float64(w-margin) - logoSVGWidth*scale
		svg := func(u, v float64) color.NRGBA { return at(int(left+u*scale), int(float64(margin)+v*scale)) }
		for _, sample := range []struct {
			u, v float64
			gray uint8
		}{{78, 0.6, logoEdgeGray}, {78, 5, logoFaceGray}, {13.5, 26.5, logoInkGray}} {
			if got := svg(sample.u, sample.v); got != (color.NRGBA{sample.gray, sample.gray, sample.gray, logoAlpha}) {
				t.Fatalf("%v: SVG point (%v,%v) is %v, want gray %d", cell, sample.u, sample.v, got, sample.gray)
			}
		}
	}
}

func TestTextLogoIsNotesOnABadge(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "never"
	if got := m.textLogo(1); got != "+-----------+\n|   NOTES   |\n+-----------+" {
		t.Fatalf("monochrome logo %q", got)
	}
	m.Config.Color = "always"
	for _, scheme := range []string{"default", "blueprint", "terminal-native"} {
		m.Config.Theme = scheme
		logo := m.textLogo(1)
		if got := ansi.Strip(logo); got != "             \n    NOTES    \n             " {
			t.Fatalf("%s: badge %q", scheme, got)
		}
		// Every cell, blank or lettered, carries the badge background.
		screen := uv.NewScreenBuffer(textLogoWidth, textLogoHeight)
		uv.NewStyledString(logo).Draw(&screen, screen.Bounds())
		want := screen.CellAt(0, 0).Style.Bg
		for y := range textLogoHeight {
			for x := range textLogoWidth {
				if bg := screen.CellAt(x, y).Style.Bg; want == nil || bg != want {
					t.Fatalf("%s: cell (%d,%d) background %v, want %v", scheme, x, y, bg, want)
				}
			}
		}
	}
}

func TestTextLogoUsesImageGrays(t *testing.T) {
	m := modelFixture(t, "vim")
	m.Config.Color = "always"
	screen := uv.NewScreenBuffer(textLogoWidth, textLogoHeight)
	uv.NewStyledString(m.textLogo(1)).Draw(&screen, screen.Bounds())
	field := color.RGBAModel.Convert(lipgloss.Color(m.fieldBackground())).(color.RGBA)
	n := screen.CellAt(4, 1)
	if n.Content != "N" || color.RGBAModel.Convert(n.Style.Fg) != logoGray(logoInkGray, field) ||
		color.RGBAModel.Convert(n.Style.Bg) != logoGray(logoFaceGray, field) {
		t.Fatalf("NOTES cell %q fg %v bg %v", n.Content, n.Style.Fg, n.Style.Bg)
	}
}
