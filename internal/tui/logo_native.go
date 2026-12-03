//go:build !plan9

package tui

import (
	"encoding/base64"
	"fmt"
	"math"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/blang/semver/v4"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
)

// The native logo's placement covers the full search card height. The badge
// inside it is three rows tall and centered, with transparent margins.
const nativeLogoHeight = 4

// Until the terminal reports its cell size, assume a typical 1:2.2 cell; the
// terminal then scales the image to fit while keeping its proportions.
const fallbackCellWidth, fallbackCellHeight = 10, 22

type logoPhase uint8

const (
	logoIdle logoPhase = iota
	logoProbing
	logoUploading
	logoVisible
	logoUnavailable
)

// Encoding the low byte as an indexed foreground color also works on 256-color
// connections. The third combining mark carries the high byte of the image ID.
var logoIndex = 16 + os.Getpid()%240
var logoHigh = 1 + (os.Getpid()/240)%127
var logoID = logoHigh<<24 | logoIndex

func (m *Model) probeLogo() tea.Cmd {
	if m.logoPhase != logoIdle || !m.colored() {
		return nil
	}
	// Apple Terminal identifies itself as xterm-256color but does not
	// understand Kitty's APC graphics query. Keep the probe out of the
	// terminal that is known to echo unsupported control strings into the UI.
	if strings.EqualFold(strings.TrimSpace(os.Getenv("TERM_PROGRAM")), "Apple_Terminal") {
		m.logoPhase = logoUnavailable
		return nil
	}
	m.logoPhase = logoProbing
	// CSI 16 t asks for the cell size in pixels so the image can match its
	// cells exactly; the reply may arrive before or after the upload.
	query := ansi.KittyGraphics(nil, "a=q", fmt.Sprintf("i=%d", logoID+1), "e=T", "U=1")
	return tea.Batch(tea.Raw(requestCellSize+query), tea.RequestTerminalVersion)
}

// Kitty and Ghostty supported placeholders before the protocol had feature
// queries. Use the terminal's own XTVERSION response on those versions.
func supportsLegacyPlaceholders(name string) bool {
	fields := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == ' ' || r == '(' || r == ')' })
	if len(fields) < 2 {
		return false
	}
	v, err := semver.ParseTolerant(fields[1])
	if err != nil {
		return false
	}
	switch fields[0] {
	case "ghostty":
		return v.Major >= 1
	case "kitty":
		return v.Major > 0 || v.Minor >= 28
	}
	return false
}

func (m *Model) logoResponse(event uv.KittyGraphicsEvent) tea.Cmd {
	ok := string(event.Payload) == "OK"
	if event.Options.ID == logoID+1 && ok && event.Options.VirtualPlacement {
		return m.uploadLogo()
	}
	if event.Options.ID == logoID && m.logoPhase == logoUploading {
		m.logoPhase = logoUnavailable
		if ok {
			m.logoPhase = logoVisible
		}
	}
	return nil
}

const requestCellSize = "\x1b[16t"

// logoColumns is the placement width that holds a three-row badge with a
// half-row margin on its right.
func logoColumns(cellWidth, cellHeight int) int {
	badge := 3 * float64(cellHeight) * logoSVGWidth / logoSVGHeight
	return int(math.Ceil((badge + float64(cellHeight)/2) / float64(cellWidth)))
}

func (m *Model) uploadLogo() tea.Cmd {
	if m.logoPhase != logoProbing {
		return nil
	}
	m.logoPhase = logoUploading
	return m.transmitLogo()
}

// cellSize records the terminal's cell size and redraws an uploaded logo
// whose pixels no longer match its cells, such as after a font size change.
func (m *Model) cellSize(event uv.CellSizeEvent) tea.Cmd {
	if event.Width <= 0 || event.Height <= 0 {
		return nil
	}
	m.cellPixels = [2]int{event.Width, event.Height}
	if (m.logoPhase == logoUploading || m.logoPhase == logoVisible) && m.logoPixels != m.cellPixels {
		return m.transmitLogo()
	}
	return nil
}

// Transmitting with the same image ID replaces the previous image and its
// virtual placement.
func (m *Model) transmitLogo() tea.Cmd {
	m.logoPixels = m.cellPixels
	cellWidth, cellHeight := m.cellPixels[0], m.cellPixels[1]
	if cellWidth == 0 {
		cellWidth, cellHeight = fallbackCellWidth, fallbackCellHeight
	}
	m.logoCols = logoColumns(cellWidth, cellHeight)
	image := logoImage(m.logoCols*cellWidth, nativeLogoHeight*cellHeight, cellHeight)
	options := kitty.Options{Action: kitty.TransmitAndPut, Format: kitty.PNG, ID: logoID,
		VirtualPlacement: true, DoNotMoveCursor: true, Columns: m.logoCols, Rows: nativeLogoHeight}
	chunkOptions := options.Options()
	data := []byte(base64.StdEncoding.EncodeToString(image))
	var sequence strings.Builder
	for len(data) > kitty.MaxChunkSize {
		sequence.WriteString(ansi.KittyGraphics(data[:kitty.MaxChunkSize], append(chunkOptions, "m=1")...))
		chunkOptions = nil
		data = data[kitty.MaxChunkSize:]
	}
	sequence.WriteString(ansi.KittyGraphics(data, append(chunkOptions, "m=0")...))
	return tea.Raw(sequence.String())
}

func logoCells(columns int) string {
	var cells strings.Builder
	for row := range nativeLogoHeight {
		if row > 0 {
			cells.WriteByte('\n')
		}
		fmt.Fprintf(&cells, "\x1b[38;5;%dm", logoIndex)
		for col := range columns {
			cells.WriteRune(kitty.Placeholder)
			cells.WriteRune(kitty.Diacritic(row))
			cells.WriteRune(kitty.Diacritic(col))
			cells.WriteRune(kitty.Diacritic(logoHigh))
		}
		cells.WriteString(ansi.ResetStyle)
	}
	return cells.String()
}

func (m *Model) nativeLogo() string {
	if m.logoPhase == logoVisible && m.colored() {
		return logoCells(m.logoCols)
	}
	return ""
}
