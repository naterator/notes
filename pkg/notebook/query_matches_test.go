package notebook

import (
	"regexp"
	"testing"
)

func TestMatchingLinesReturnsEveryCRLFMatch(t *testing.T) {
	matcher := regexp.MustCompile("^needle$")
	got := MatchingLines([]byte("needle\r\nmiss\r\nneedle\r\nneedle"), matcher)
	if len(got) != 3 {
		t.Fatalf("matching line count = %d, want 3: %#v", len(got), got)
	}
	wantNumbers := []int{1, 3, 4}
	for i, line := range got {
		if line.Number != wantNumbers[i] || string(line.Text) != "needle" {
			t.Fatalf("matching line %d = (%d, %q), want (%d, %q)", i, line.Number, line.Text, wantNumbers[i], "needle")
		}
	}
}

func TestMatchingLinesNilMatcherIsEmpty(t *testing.T) {
	if got := MatchingLines([]byte("needle\n"), nil); got != nil {
		t.Fatalf("nil matcher returned %#v", got)
	}
}
