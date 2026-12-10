//go:build !plan9

package tui

import (
	"strings"
	"testing"
)

func TestExSubstitutionRangeCapturesAndSingleUndo(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	const original = "café café\r\ncafé café\r\nCAFE café\r\n"
	m.Editor.replaceText(original, 0)
	if err := m.startSubstitution(2, 3, exSubstitution{`\(café\)`, `\1-&\rnext`}, "gI"); err != nil {
		t.Fatal(err)
	}
	const want = "café café\r\ncafé-café\r\nnext café-café\r\nnext\r\nCAFE café-café\r\nnext\r\n"
	if got := m.Editor.Value(); got != want || !m.Dirty {
		t.Fatalf("substitution = %q, dirty=%t, want %q", got, m.Dirty, want)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("one undo restored %q, want %q", got, original)
	}
}

func TestExSubstitutionConfirmationAndRejectedSyntax(t *testing.T) {
	m := modelFixture(t, "vim")
	if err := m.open("question.md"); err != nil {
		t.Fatal(err)
	}
	m.focus("editor")
	const original = "foo foo\nfoo foo"
	m.Editor.replaceText(original, 0)
	for _, sub := range []exSubstitution{{`foo\@=`, `ok`}, {`foo`, `trailing\`}, {`foo`, `\a`}} {
		if err := m.startSubstitution(1, 2, sub, "g"); err == nil || m.Editor.Value() != original || m.Dirty || m.Overlay != "" {
			t.Fatalf("invalid substitution %+v produced error %v, text %q", sub, err, m.Editor.Value())
		}
	}
	if err := m.startSubstitution(1, 2, exSubstitution{"foo", "yes"}, "gc"); err != nil {
		t.Fatal(err)
	}
	if m.Overlay != "substitute" || !strings.Contains(m.View().Content, "replace with yes") {
		t.Fatal("confirmation prompt is not visible")
	}
	press(m, 'n', "n", 0)
	press(m, 'y', "y", 0)
	press(m, 'q', "q", 0)
	if got := m.Editor.Value(); got != "foo yes\nfoo foo" || m.Overlay != "" {
		t.Fatalf("confirm-and-stop = %q, overlay %q", got, m.Overlay)
	}
	press(m, 'u', "u", 0)
	if got := m.Editor.Value(); got != original {
		t.Fatalf("confirmation did not produce one undo change: %q", got)
	}
}
