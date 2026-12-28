//go:build !plan9

package tui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
)

func (e *Editor) linkAtCursor() string {
	start, end := e.lineStart(e.Pos), e.lineEnd(e.Pos)
	line := string(e.Text[start:end])
	column := len(string(e.Text[start:min(e.Pos, end)]))
	if link := inlineLinkAt(line, column); link != "" {
		return link
	}
	return bareLinkAt(line, column)
}

func inlineLinkAt(line string, column int) string {
	label := -1
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '[':
			label = i
		case ']':
			if label < 0 || i+1 == len(line) || line[i+1] != '(' {
				continue
			}
			target, end := inlineDestination(line, i+2)
			if end > i && column >= label && column <= end {
				return target
			}
			label = -1
		}
	}
	return ""
}

func inlineDestination(line string, start int) (string, int) {
	if start >= len(line) {
		return "", -1
	}
	if line[start] == '<' {
		if stop := strings.IndexByte(line[start+1:], '>'); stop >= 0 {
			stop += start + 1
			return line[start+1 : stop], linkClosingParen(line, stop+1)
		}
		return "", -1
	}
	depth := 0
	for i := start; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return line[start:i], i
			}
			depth--
		case ' ', '\t':
			if depth == 0 {
				return line[start:i], linkClosingParen(line, i)
			}
		}
	}
	return "", -1
}

func linkClosingParen(line string, start int) int {
	suffix := strings.TrimLeft(line[start:], " \t")
	if strings.HasPrefix(suffix, ")") {
		return len(line) - len(suffix)
	}
	if len(suffix) > 0 && (suffix[0] == '"' || suffix[0] == '\'') {
		for i := 1; i < len(suffix); i++ {
			if suffix[i] == '\\' {
				i++
			} else if suffix[i] == suffix[0] {
				tail := strings.TrimLeft(suffix[i+1:], " \t")
				if strings.HasPrefix(tail, ")") {
					return len(line) - len(tail)
				}
				break
			}
		}
	}
	return -1
}

func bareLinkAt(line string, column int) string {
	start := 0
	for _, word := range strings.Fields(line) {
		at := strings.Index(line[start:], word) + start
		start = at + len(word)
		if column < at || column >= start {
			continue
		}
		if word[0] == '<' {
			if close := strings.IndexByte(word, '>'); close > 0 && column <= at+close {
				return word[1:close]
			}
		}
		word = strings.TrimLeftFunc(word, func(r rune) bool { return strings.ContainsRune("`'\"[{(<", r) })
		word = strings.TrimRightFunc(word, func(r rune) bool { return strings.ContainsRune("`'\">]}.,!?;", r) })
		for strings.Count(word, ")") > strings.Count(word, "(") && strings.HasSuffix(word, ")") {
			word = strings.TrimSuffix(word, ")")
		}
		if strings.Contains(word, ":") || strings.HasSuffix(strings.ToLower(word), ".md") {
			return word
		}
		return ""
	}
	return ""
}

func (m *Model) followNoteLink(target string) tea.Cmd {
	missing := fmt.Sprintf("Can't find file %q", target)
	if target == "" {
		m.Message = "No note link under cursor"
		return nil
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.Opaque != "" {
		m.Message = missing
		return nil
	}
	notePath := parsed.Path
	rootAnchored := strings.HasPrefix(notePath, "/")
	if rootAnchored {
		notePath = strings.TrimPrefix(notePath, "/")
		if notePath == "" || strings.HasPrefix(notePath, "/") {
			m.Message = missing
			return nil
		}
	}
	if !strings.EqualFold(path.Ext(notePath), ".md") {
		m.Message = missing
		return nil
	}
	// Copied links carry a leading slash so they always name a notebook ID,
	// never a same-named note beside whichever note they were pasted into.
	candidates := []string{path.Clean(notePath)}
	if !rootAnchored {
		candidates = []string{path.Join(path.Dir(m.activeID()), notePath), candidates[0]}
	}
	return m.afterSave("open linked note", func() tea.Cmd {
		tried := map[string]bool{}
		for _, candidate := range candidates {
			if candidate == "" || candidate == "." || candidate == ".." || strings.HasPrefix(candidate, "../") || tried[candidate] {
				continue
			}
			tried[candidate] = true
			if err := m.open(candidate); err == nil {
				m.focus("editor")
				return nil
			} else if !errors.Is(err, os.ErrNotExist) {
				m.Message = termtext.Line(err.Error())
				return nil
			}
		}
		m.Message = missing
		return nil
	})
}

type externalLinkDone struct{ err error }

func (m *Model) followExternalLink(target string) tea.Cmd {
	if target == "" {
		m.Message = "No URL under cursor"
		return nil
	}
	u, err := url.Parse(target)
	if err != nil || !allowedExternalURL(u) {
		m.Message = "Only HTTP, HTTPS and mailto links can be opened"
		return nil
	}
	if remoteSession() {
		if m.Config.TUI.Clipboard == "off" {
			m.Message = "Clipboard is disabled"
			return nil
		}
		m.Message = "Copied URL for the SSH session"
		return copyToClipboard(m.Context, m.Config.TUI.Clipboard, target)
	}
	var executable string
	switch runtime.GOOS {
	case "darwin":
		executable = "open"
	case "linux":
		executable = "xdg-open"
	default:
		m.Message = "No external URL opener is configured on this platform"
		return nil
	}
	parent := m.Context
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, clipboardTimeout)
		defer cancel()
		return externalLinkDone{err: exec.CommandContext(ctx, executable, target).Run()}
	}
}

func allowedExternalURL(u *url.URL) bool {
	if strings.IndexFunc(u.String(), unicode.IsControl) >= 0 || !utf8.ValidString(u.String()) {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.Hostname() != ""
	case "mailto":
		return u.Opaque != ""
	}
	return false
}
