//go:build !plan9

package tui

import (
	"strings"

	"charm.land/bubbles/v2/textarea"
	"github.com/charmbracelet/x/ansi"
)

const editorWrapMarker = "↳"

// markSoftWrappedRows puts a small continuation marker in the last cell of a
// rendered editor row when the textarea has more screen rows for that logical
// source line. The textarea still owns wrapping, cursor movement, and mouse
// coordinates. This function only decorates the already-rendered frame, so
// concealed Markdown, search highlights, and source offsets retain their
// existing geometry.
//
// A rendered Markdown line can be shorter than its source line after syntax
// markers are concealed. Padding before the marker makes that case visible,
// including a continuation row whose rendered text is entirely whitespace.
// The editor pane has a two-cell right inset beyond the textarea width. Keep
// the marker in that inset so a full source row never loses its final cell.
func markSoftWrappedRows(content string, area textarea.Model, width int, marker string) string {
	return markSoftWrappedRowsExtra(content, area, width, marker, nil)
}

// markSoftWrappedRowsExtra also decorates viewport rows flagged in extra.
// Compact rendered rows are separate textarea logical rows, so their wrapped
// continuation arrows come from the layout instead of widget soft wrapping.
func markSoftWrappedRowsExtra(content string, area textarea.Model, width int, marker string, extra []bool) string {
	if width < 1 || marker == "" {
		return content
	}
	lines := strings.Split(content, "\n")
	lastLine := area
	lastRow := area.LineCount() - 1
	current := area.PositionAt(0, 0)
	for i := range lines {
		next := area.PositionAt(0, i+1)
		continues := next.Row == current.Row && next.Col > current.Col
		if continues && current.Row == lastRow {
			// PositionAt clamps below the buffer to EOF. Check the actual
			// wrap geometry to tell a continuation from viewport padding.
			if lastLine.Line() != lastRow {
				lastLine.MoveToEnd()
			}
			lastLine.SetCursorColumn(current.Col)
			info := lastLine.LineInfo()
			continues = info.RowOffset+1 < info.Height
		}
		if continues || i < len(extra) && extra[i] {
			lines[i] = appendWrapMarker(lines[i], width, marker)
		}
		current = next
	}
	return strings.Join(lines, "\n")
}

func appendWrapMarker(line string, width int, marker string) string {
	markerWidth := ansi.StringWidth(marker)
	// The marker sits in the second cell of the pane's two-cell right inset.
	target := width + 2
	if markerWidth < 1 || markerWidth > target {
		return line
	}
	lineWidth := ansi.StringWidth(line)
	if lineWidth > target-markerWidth {
		// The pane inset is unavailable when a caller supplies a line that
		// already exceeds the textarea width. Keeping source text is safer
		// than truncating it for decoration.
		return line
	}
	return line + strings.Repeat(" ", target-markerWidth-lineWidth) + marker
}
