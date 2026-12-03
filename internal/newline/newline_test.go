package newline

import "testing"

func TestDetect(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"empty", "", LF},
		{"no break", "title", LF},
		{"bare CR only", "a\rb\rc\r", LF},
		{"LF", "a\nb\n", LF},
		{"CRLF", "a\r\nb\r\n", CRLF},
		{"mostly LF with one CRLF", "a\r\nb\nc\nd\n", LF},
		{"mostly CRLF with one LF", "a\nb\r\nc\r\nd\r\n", CRLF},
		{"tie goes to first CRLF", "a\r\nb\nc", CRLF},
		{"tie goes to first LF", "a\nb\r\nc", LF},
		{"CR before LF at start", "\r\nx", CRLF},
	} {
		if got := Detect(tc.in); got != tc.want {
			t.Errorf("%s: Detect(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
		if got := Detect([]byte(tc.in)); got != tc.want {
			t.Errorf("%s: Detect([]byte(%q)) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}
