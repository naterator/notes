//go:build !plan9

package tui

import (
	"strings"

	"github.com/naterator/notes/internal/config"
)

const themeSample = `---
title: Theme sample
color: "#fff"
---
# Writing in Notes

## Heading two
### Heading three
#### Heading four

**Strong**, _emphasis_, ~~removed~~ and ` + "`inline code`" + `.
[Notes](https://github.com/naterator/notes) and [local](work/plan.md).

- [ ] Draft #work/notes
- [x] Finish the outline

> A quotation with an inline [link](https://example.org).

---

` + "```go" + `
func greet() string {
    return "hello"
}
` + "```" + `

| Word | Meaning |
|------|---------|
| Note | Markdown |
`

// RenderThemeSample renders a fixed Markdown fixture with the same preview
// used by the editor. The final source row is empty, leaving all sample
// text available to the formatter.
func RenderThemeSample(scheme string, width int) string {
	settings := config.Defaults("")
	settings.Theme, settings.Color = scheme, "always"
	m := Model{Config: settings}
	e := NewEditor("vim", themeSample)
	e.Pos = len(e.Text)
	e.SetSize(width, 128)
	rows := strings.Split(e.markdownView(m.markdownStyles()), "\n")
	end := len(rows)
	for end > 0 {
		position := e.Area.PositionAt(0, end-1)
		if position.Row < e.Area.LineCount()-1 {
			break
		}
		end--
	}
	return strings.Join(rows[:end], "\n") + "\n"
}
