//go:build !plan9

package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
)

// logoGlyphs is the lettering of assets/logo.svg on its unit grid, starting
// at the t's ascender (SVG letter row 1). '#' is ink, 'F' the notebook's
// folded corner, and 'R' its binding rings.
var logoGlyphs = [...]string{
	"......................##.....................",
	"......................##.....................",
	"##.##.....####F.....######...#####....######.",
	"######....####FF....######..#######..#######.",
	"###.###..RR#..FFF.....##....##...##..##......",
	"##...##...##....##....##....#######...#####..",
	"##...##..RR#....##....##....##............##.",
	"##...##...########....####..#######..#######.",
	"##...##....######......###...#####...######..",
}

// Badge geometry in SVG units: a 156x48 rounded rectangle with a two-unit
// outline, and letters drawn at three units per grid cell from (12, 7).
const (
	logoSVGWidth  = 156
	logoSVGHeight = 48
)

// Grays of the badge, drawn translucent so the color scheme's field shows
// through, tints it, and keeps it light.
var logoTones = map[byte]uint8{'#': logoInkGray, 'F': 191, 'R': 201}

const (
	logoEdgeGray = 84
	logoFaceGray = 33
	logoInkGray  = 202
	logoAlpha    = 108 // about 42%: 65% of the earlier 65% (166)
)

// inRoundRect reports whether (x, y) lies inside the rectangle with corner
// radius r.
func inRoundRect(x, y, x0, y0, x1, y1, r float64) bool {
	if x < x0 || x > x1 || y < y0 || y > y1 {
		return false
	}
	cx := math.Max(x0+r, math.Min(x, x1-r))
	cy := math.Max(y0+r, math.Min(y, y1-r))
	return (x-cx)*(x-cx)+(y-cy)*(y-cy) <= r*r
}

// logoImage draws the badge for a w x h pixel placement whose cells are
// cellHeight pixels tall. The badge spans the middle of the placement: half a
// row stays transparent above and below it and the same margin is kept on its
// right, so the search field's color fills the rest of the reserved cells.
func logoImage(w, h, cellHeight int) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	margin := float64(cellHeight) / 2
	scale := (float64(h) - 2*margin) / logoSVGHeight
	right := float64(w) - margin
	left := right - logoSVGWidth*scale

	// Outline and face, antialiased with 4x4 supersampling.
	const samples = 4
	x0 := max(0, int(left))
	for py := range h {
		for px := x0; px < w; px++ {
			edge, face := 0, 0
			for i := range samples * samples {
				u := (float64(px) + (float64(i%samples)+0.5)/samples - left) / scale
				v := (float64(py) + (float64(i/samples)+0.5)/samples - margin) / scale
				switch {
				case inRoundRect(u, v, 2, 2, logoSVGWidth-2, logoSVGHeight-2, 7):
					face++
				case inRoundRect(u, v, 0, 0, logoSVGWidth, logoSVGHeight, 9):
					edge++
				}
			}
			if covered := edge + face; covered > 0 {
				gray := uint8((logoEdgeGray*edge + logoFaceGray*face + covered/2) / covered)
				alpha := uint8((logoAlpha*covered + samples*samples/2) / (samples * samples))
				img.SetNRGBA(px, py, color.NRGBA{gray, gray, gray, alpha})
			}
		}
	}

	// Letters snap to whole pixels so the pixel lettering stays crisp.
	snap := func(origin, units float64) int { return int(math.Round(origin + units*scale)) }
	for row, line := range logoGlyphs {
		for col := range len(line) {
			gray, ok := logoTones[line[col]]
			if !ok {
				continue
			}
			ux, uy := 12+3*float64(col), 7+3*float64(row+1)
			ink := color.NRGBA{gray, gray, gray, logoAlpha}
			for py := snap(margin, uy); py < snap(margin, uy+3); py++ {
				for px := snap(left, ux); px < snap(left, ux+3); px++ {
					img.SetNRGBA(px, py, ink)
				}
			}
		}
	}

	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		panic(err) // Encoding an in-memory NRGBA image cannot fail.
	}
	return out.Bytes()
}
