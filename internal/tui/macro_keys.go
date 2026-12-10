//go:build !plan9

package tui

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

func (m *Model) macroKey(k tea.KeyPressMsg, key string) (tea.Cmd, bool) {
	if m.Focus != "editor" || m.Editor == nil || m.Flavor != "vim" || m.Leader {
		m.recordMacroKey(k, key)
		return nil, false
	}
	e := m.Editor
	_, recording := m.macros.Recording()
	normal := m.Overlay == "" && e.Mode == "NORMAL"
	if normal && e.Prefix == "" && !e.registers.selecting && key == "q" {
		if recording && m.macros.PlaybackDepth() == 0 {
			m.macros.Stop()
			m.Message = "Macro recorded"
			return nil, true
		}
		if !recording && m.macros.PlaybackDepth() == 0 {
			e.Prefix, e.Count = "record-macro", 0
			return nil, true
		}
	}
	m.recordMacroKey(k, key)
	if !normal {
		return nil, false
	}
	switch e.Prefix {
	case "record-macro":
		e.Prefix = ""
		name, size := utf8.DecodeRuneInString(key)
		if size == len(key) && m.macros.Start(name) {
			m.Message = "Recording @" + string(name)
		}
		return nil, true
	case "@":
		e.Prefix = ""
		count := e.PendingCount
		e.PendingCount = 0
		if key == "esc" {
			return nil, true
		}
		name, size := utf8.DecodeRuneInString(key)
		if size != len(key) {
			return nil, true
		}
		if m.macros.PlaybackDepth() == 0 {
			m.macroSteps = 0
		}
		var playback MacroPlayback
		var ok bool
		if name == '@' {
			playback, ok = m.macros.RepeatLast(count)
		} else {
			playback, ok = m.macros.BeginPlayback(name, count)
		}
		if !ok {
			m.Message = "No recorded macro or playback limit reached"
			return nil, true
		}
		defer m.macros.EndPlayback()
		commands := make([]tea.Cmd, 0)
		for range playback.Repeat {
			for _, token := range playback.Keys {
				if m.macroSteps >= 100_000 || m.Editor != e {
					m.Message = "Macro playback stopped"
					return tea.Sequence(commands...), true
				}
				m.macroSteps++
				press := pressForKeyName(token)
				if text, raw := strings.CutPrefix(token, "\x00"); raw {
					press = tea.KeyPressMsg{Text: text}
				}
				_, cmd := m.handleKey(press)
				if cmd != nil {
					commands = append(commands, cmd)
				}
			}
		}
		return tea.Sequence(commands...), true
	}
	if e.Prefix == "" && !e.registers.selecting && key == "@" {
		e.Prefix, e.PendingCount, e.Count = "@", max(1, e.Count), 0
		return nil, true
	}
	return nil, false
}

func (m *Model) recordMacroKey(k tea.KeyPressMsg, key string) {
	if _, recording := m.macros.Recording(); !recording || m.macros.PlaybackDepth() != 0 {
		return
	}
	if utf8.RuneCountInString(k.Text) > 1 {
		key = "\x00" + k.Text
	}
	if !m.macros.AppendKey(key) {
		m.Message = "Macro recording limit reached"
	}
}
