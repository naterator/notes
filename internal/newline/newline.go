// Package newline chooses the line ending for text added to an existing note.
package newline

const (
	LF   = "\n"
	CRLF = "\r\n"
)

// Detect returns the line ending a note uses most: CRLF or LF. A tie goes to
// the note's first line break, and text without one gets LF. A standalone CR
// is not counted as a line break, so classic Mac CR-only text also gets LF.
// The CLI, the Go API and the terminal editor all use this policy, so new
// lines match regardless of where an edit is made.
func Detect[T ~string | ~[]byte](s T) string {
	crlf, lf := 0, 0
	first := ""
	for i := 0; i < len(s); i++ {
		if s[i] != '\n' {
			continue
		}
		ending := LF
		if i > 0 && s[i-1] == '\r' {
			ending = CRLF
			crlf++
		} else {
			lf++
		}
		if first == "" {
			first = ending
		}
	}
	switch {
	case crlf > lf:
		return CRLF
	case lf > crlf:
		return LF
	case first != "":
		return first
	}
	return LF
}
