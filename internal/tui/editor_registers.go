//go:build !plan9

package tui

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/naterator/notes/internal/termtext"
)

type vimRegister struct {
	text     string
	linewise bool
}

type editorRegisters struct {
	named     [26]vimRegister
	yank      vimRegister
	selected  rune
	selecting bool
	copy      *vimRegister
	clipboard *vimRegister
}

func (e *Editor) registerKey(key string) bool {
	r := &e.registers
	if r.selecting {
		r.selecting = false
		if len(key) == 1 {
			name := rune(key[0])
			if name >= 'a' && name <= 'z' || strings.ContainsRune(`"0_+*`, name) {
				r.selected = name
				return true
			}
		}
		r.selected = 0
		return true
	}
	if key == `"` && e.Prefix == "" {
		r.selecting = true
		return true
	}
	return false
}

func (e *Editor) finishRegisterCommand() {
	if e.Prefix == "" && e.Count == 0 {
		e.registers.selected = 0
	}
}

func (e *Editor) recordRegister(text string, linewise, yank bool) {
	r := &e.registers
	if r.selected == '_' {
		return
	}
	value := vimRegister{text, linewise}
	e.Register, e.RegisterLine = text, linewise
	switch name := r.selected; {
	case name >= 'a' && name <= 'z':
		r.named[name-'a'] = value
	case yank && (name == 0 || name == '"' || name == '0'):
		r.yank = value
	}
	if r.selected == '+' || r.selected == '*' {
		r.clipboard = &value
	}
	r.copy = &value
}

func (e *Editor) registerForPut() vimRegister {
	r := &e.registers
	switch name := r.selected; {
	case name >= 'a' && name <= 'z':
		return r.named[name-'a']
	case name == '0':
		return r.yank
	case name == '_':
		return vimRegister{}
	case name == '+' || name == '*':
		if r.clipboard != nil {
			return *r.clipboard
		}
		return vimRegister{}
	}
	return vimRegister{e.Register, e.RegisterLine}
}

type clipboardPasteDone struct {
	editor   *Editor
	revision uint64
	position int
	mode     string
	key      tea.KeyPressMsg
	count    int
	text     string
	err      error
}

func (m *Model) wantsClipboardPut(key string) bool {
	e := m.Editor
	if e.Flavor != "vim" || e.Mode != "NORMAL" && !e.inVisual() || e.Prefix != "" || e.registers.selecting || key != "p" && key != "P" {
		return false
	}
	name := e.registers.selected
	return name == '+' || name == '*' || (name == 0 || name == '"') && m.Config.TUI.YankToClipboard && m.Config.TUI.Clipboard != "off"
}

func (m *Model) readClipboardRegister(k tea.KeyPressMsg) tea.Cmd {
	e := m.Editor
	request := clipboardPasteDone{editor: e, revision: e.Revision(), position: e.Pos, mode: e.Mode, key: k, count: e.Count}
	e.Count = 0
	e.registers.selected = 0
	ctx, mode := m.Context, m.Config.TUI.Clipboard
	return func() tea.Msg {
		request.text, request.err = readSystemClipboard(ctx, mode)
		return request
	}
}

func (m *Model) applyClipboardRegister(result clipboardPasteDone) tea.Cmd {
	e := m.Editor
	if e == nil || e != result.editor || e.Revision() != result.revision || e.Pos != result.position || e.Mode != result.mode || m.Focus != "editor" || m.Overlay != "" || m.afterWriteDiscard != nil {
		return nil
	}
	if result.err != nil {
		m.Message = termtext.Line(result.err.Error())
		return nil
	}
	temporary := vimRegister{normalizeNewlines(result.text, e.newlineFor(e.Pos)), strings.HasSuffix(result.text, "\n")}
	previous := e.registers.clipboard
	e.registers.selected, e.registers.clipboard, e.Count = '+', &temporary, result.count
	e.Handle(result.key)
	e.registers.clipboard = previous
	if e.Revision() != result.revision {
		m.Dirty = true
		m.LastEdit = time.Now()
	}
	return m.flushClipboardYank()
}

func (m *Model) flushClipboardYank() tea.Cmd {
	r := &m.Editor.registers
	value := r.copy
	explicit := value != nil && value == r.clipboard
	r.copy = nil
	if value == nil || !explicit && !m.Config.TUI.YankToClipboard {
		return nil
	}
	if explicit && m.Config.TUI.Clipboard == "off" {
		m.Message = "Clipboard is disabled"
		return nil
	}
	return copyToClipboard(m.Context, m.Config.TUI.Clipboard, value.text)
}
