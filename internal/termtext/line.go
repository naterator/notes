// Package termtext formats untrusted values for single-line terminal fields.
package termtext

import (
	"strings"
	"unicode"
)

// Visible maps control characters to printable placeholders before styling or clipping.
func Visible(r rune) rune {
	switch {
	case r < 0x20:
		return 0x2400 + r
	case r == 0x7f:
		return '␡'
	case unicode.IsControl(r), r == '\u2028', r == '\u2029', unicode.Is(unicode.Bidi_Control, r):
		return '␦'
	}
	return r
}

// Line preserves printable text and makes embedded line breaks and controls visible.
func Line(s string) string { return strings.Map(Visible, s) }
