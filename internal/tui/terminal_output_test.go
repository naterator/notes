//go:build !plan9

package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestSingleLineChromeWithAndWithoutColor(t *testing.T) {
	for _, color := range []string{"always", "never"} {
		t.Run(color, func(t *testing.T) {
			t.Setenv("NO_COLOR", "")
			m := modelFixture(t, "vim")
			m.Config.Color = color
			if err := m.open("question.md"); err != nil {
				t.Fatal(err)
			}
			m.Rows = []treeRow{{Label: "Heading\npart\tend"}}
			m.Active.ID = "id\r\u2028.md"
			m.Message = "failed\nagain\x1b[31m"
			v := m.View().Content
			plain := ansi.Strip(v)
			for _, want := range []string{"Heading␊part␉end", "id␍␦.md", "failed␊again␛[31m", "Tab editor"} {
				if !strings.Contains(plain, want) {
					t.Fatalf("missing %q in view:\n%s", want, plain)
				}
			}
			if strings.Contains(v, "\x1b[31m") || strings.ContainsAny(plain, "\r\t\u2028") || strings.Count(plain, "\n")+1 != m.Height {
				t.Fatalf("unexpected terminal framing: %q", v)
			}
		})
	}
}
