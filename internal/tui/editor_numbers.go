//go:build !plan9

package tui

import (
	"math/big"
	"strings"
)

const (
	editorDecimalBase = 10
	editorBinaryBase  = 2
	editorHexBase     = 16
)

// editorNumber is a source span selected by CTRL-A/CTRL-X. start/end include
// a decimal sign, but deliberately exclude a sign before a binary or
// hexadecimal prefix: Vim treats those formats as unsigned and leaves the
// sign in place. digitsStart points at the first digit after a prefix/sign.
type editorNumber struct {
	start, end  int
	digitsStart int
	base        int
	signed      bool
	prefix      string
	width       int
	hexUpper    bool
}

// findEditorNumber returns the first number at or after pos on the current
// source line. A cursor in a number selects that whole number; a cursor on
// punctuation selects the next number, matching Vim's CTRL-A/CTRL-X motion.
func findEditorNumber(text []rune, pos int) (editorNumber, bool) {
	pos = max(0, min(pos, len(text)))
	lineStart := pos
	for lineStart > 0 && text[lineStart-1] != '\n' {
		lineStart--
	}
	lineEnd := pos
	for lineEnd < len(text) && text[lineEnd] != '\n' {
		lineEnd++
	}
	if lineEnd > lineStart && text[lineEnd-1] == '\r' {
		lineEnd--
	}
	for start := lineStart; start < lineEnd; start++ {
		n, ok := parseEditorNumberAt(text, start, lineEnd)
		if !ok || n.end <= pos {
			continue
		}
		return n, true
	}
	return editorNumber{}, false
}

func parseEditorNumberAt(text []rune, start, lineEnd int) (editorNumber, bool) {
	if start < 0 || start >= lineEnd {
		return editorNumber{}, false
	}
	r := text[start]
	if r == '+' || r == '-' {
		if start+2 < lineEnd && text[start+1] == '0' && (text[start+2] == 'x' || text[start+2] == 'X' || text[start+2] == 'b' || text[start+2] == 'B') {
			// A sign is not part of Vim's unsigned hex/binary number. Leave
			// it in the buffer and change the prefixed span after it.
			if number, ok := parseEditorPrefixedNumber(text, start+1, lineEnd); ok {
				return number, true
			}
		}
		if start+1 >= lineEnd || !isEditorDigit(text[start+1]) {
			return editorNumber{}, false
		}
		end := start + 2
		for end < lineEnd && isEditorDigit(text[end]) {
			end++
		}
		return editorNumber{
			start: start, end: end, digitsStart: start + 1,
			base: editorDecimalBase, signed: true, width: end - start - 1,
		}, true
	}
	if r == '0' && start+2 < lineEnd && (text[start+1] == 'x' || text[start+1] == 'X' || text[start+1] == 'b' || text[start+1] == 'B') {
		if number, ok := parseEditorPrefixedNumber(text, start, lineEnd); ok {
			return number, true
		}
	}
	if !isEditorDigit(r) {
		return editorNumber{}, false
	}
	end := start + 1
	for end < lineEnd && isEditorDigit(text[end]) {
		end++
	}
	return editorNumber{
		start: start, end: end, digitsStart: start,
		base: editorDecimalBase, signed: true, width: end - start,
	}, true
}

func parseEditorPrefixedNumber(text []rune, start, lineEnd int) (editorNumber, bool) {
	if start+2 >= lineEnd || text[start] != '0' {
		return editorNumber{}, false
	}
	prefix := string(text[start : start+2])
	base := editorDecimalBase
	switch text[start+1] {
	case 'b', 'B':
		base = editorBinaryBase
	case 'x', 'X':
		base = editorHexBase
	default:
		return editorNumber{}, false
	}
	end := start + 2
	for end < lineEnd && isEditorDigitForBase(text[end], base) {
		end++
	}
	if end == start+2 {
		return editorNumber{}, false
	}
	hexUpper := false
	if base == editorHexBase {
		// Vim follows the case of the rightmost hexadecimal letter when
		// formatting the result. Digits do not change the detected case.
		for i := end - 1; i >= start+2; i-- {
			if text[i] >= 'a' && text[i] <= 'f' {
				hexUpper = false
				break
			}
			if text[i] >= 'A' && text[i] <= 'F' {
				hexUpper = true
				break
			}
		}
	}
	return editorNumber{
		start: start, end: end, digitsStart: start + 2,
		base: base, prefix: prefix, width: end - start - 2,
		hexUpper: hexUpper,
	}, true
}

func isEditorDigit(r rune) bool { return r >= '0' && r <= '9' }

func editorDigitValue(r rune, base int) int {
	value := -1
	switch {
	case r >= '0' && r <= '9':
		value = int(r - '0')
	case r >= 'a' && r <= 'f':
		value = int(r-'a') + 10
	case r >= 'A' && r <= 'F':
		value = int(r-'A') + 10
	}
	if value >= base {
		return -1
	}
	return value
}

func isEditorDigitForBase(r rune, base int) bool {
	return editorDigitValue(r, base) >= 0
}

func formatEditorNumber(text []rune, number editorNumber, delta int) (string, bool) {
	raw := string(text[number.digitsStart:number.end])
	value := new(big.Int)
	if number.signed {
		if _, ok := value.SetString(string(text[number.start:number.end]), editorDecimalBase); !ok {
			return "", false
		}
	} else if _, ok := value.SetString(raw, number.base); !ok {
		return "", false
	}
	value.Add(value, big.NewInt(int64(delta)))
	if !number.signed {
		// Vim's unsigned formats wrap at 64 bits. The width is still retained
		// when possible, so 0x00-1 becomes sixteen f's and 0b00-1 becomes
		// sixty-four 1s.
		modulus := new(big.Int).Lsh(big.NewInt(1), 64)
		value.Mod(value, modulus)
	}

	negative := value.Sign() < 0
	digits := value.Text(number.base)
	if negative {
		digits = strings.TrimPrefix(digits, "-")
	}
	if number.base == editorHexBase && number.hexUpper {
		digits = strings.ToUpper(digits)
	}
	if len(digits) < number.width {
		digits = strings.Repeat("0", number.width-len(digits)) + digits
	}
	if !number.signed {
		return number.prefix + digits, true
	}
	sign := ""
	if negative {
		sign = "-"
	} else if text[number.start] == '+' {
		sign = "+"
	}
	return sign + digits, true
}

// changeNumber applies a signed CTRL-A/CTRL-X delta to the number at the
// cursor. It changes only source text and cursor state; callers own render,
// undo snapshots and repeat metadata, just like joinLines and shiftLines.
func (e *Editor) changeNumber(delta int) bool {
	number, ok := findEditorNumber(e.Text, e.clampPos(e.Pos))
	if !ok || delta == 0 {
		return false
	}
	replacement, ok := formatEditorNumber(e.Text, number, delta)
	if !ok {
		return false
	}
	runes := []rune(replacement)
	next := make([]rune, 0, len(e.Text)-number.end+number.start+len(runes))
	next = append(next, e.Text[:number.start]...)
	next = append(next, runes...)
	next = append(next, e.Text[number.end:]...)
	if runeBytes(next) > maxEditable {
		return false
	}
	if string(next) == e.Value() {
		return false
	}
	e.Text = next
	e.Pos = number.start + len(runes) - 1
	e.rev++
	return true
}

// joinLinesNoSpace implements gJ: remove each selected line break and leave
// the following line's indentation untouched. J uses a normalized separator
// and strips that indentation; gJ is intentionally the byte-preserving join.
func (e *Editor) joinLinesNoSpace(count int) bool {
	changed := false
	for i := 1; i < max(2, count); i++ {
		end := e.lineEnd(e.Pos)
		breakLen := e.lineBreakLenAt(end)
		if breakLen == 0 || end+breakLen >= len(e.Text) {
			break
		}
		next := make([]rune, 0, len(e.Text)-breakLen)
		next = append(next, e.Text[:end]...)
		next = append(next, e.Text[end+breakLen:]...)
		e.Text = next
		e.rev++
		e.Pos = end
		changed = true
	}
	if end := e.lineEnd(e.Pos); e.Pos == end && end > e.lineStart(end) {
		e.Pos = e.stepBackward(end)
	}
	return changed
}
