//go:build !plan9

package tui

import "slices"

// Replace mode remembers each overwritten character so Backspace can restore
// it, including after an insertion at the end of a line.
type replaceStep struct {
	start, length int
	previous      string
}

func (e *Editor) beginReplace() {
	e.insertBase = e.snapshot()
	e.replaceHistory = e.replaceHistory[:0]
	e.replaceMoved = false
	e.Mode = "REPLACE"
}

func (e *Editor) replaceInput(text string) bool {
	input := []rune(text)
	if len(input) == 0 {
		return false
	}
	pos := e.clampPos(e.Pos)
	remaining := e.Text[pos:]
	offset := 0
	steps := make([]replaceStep, 0, len(input))
	for i := 0; i < len(input); {
		length := 1
		previous := ""
		switch {
		case input[i] == '\r' && i+1 < len(input) && input[i+1] == '\n':
			length = 2
		case input[i] != '\n' && offset < len(remaining) && e.lineBreakLenAt(pos+offset) == 0:
			previous = string(remaining[offset])
			offset++
		}
		steps = append(steps, replaceStep{start: pos + i, length: length, previous: previous})
		i += length
	}
	if runeBytes(e.Text)-runeBytes(remaining[:offset])+len(text) > maxEditable {
		return false
	}
	changed := string(remaining[:offset]) != text
	e.Text = slices.Replace(e.Text, pos, pos+offset, input...)
	e.Pos = pos + len(input)
	e.replaceHistory = append(e.replaceHistory, steps...)
	if changed {
		e.rev++
	}
	e.render()
	return changed
}

func (e *Editor) handleReplace(key, text string) bool {
	switch key {
	case "enter":
		return e.replaceInput(e.newlineFor(e.Pos))
	case "tab":
		return e.replaceInput("\t")
	case "backspace":
		if len(e.replaceHistory) == 0 {
			return false
		}
		step := e.replaceHistory[len(e.replaceHistory)-1]
		e.replaceHistory = e.replaceHistory[:len(e.replaceHistory)-1]
		before := string(e.Text[step.start : step.start+step.length])
		e.Text = slices.Replace(e.Text, step.start, step.start+step.length, []rune(step.previous)...)
		e.Pos = step.start
		changed := before != step.previous
		if changed {
			e.rev++
		}
		e.render()
		return changed
	case "left", "right", "up", "down", "home", "end":
		e.replaceMoved = true
		e.replaceHistory = e.replaceHistory[:0]
		e.move(key, 1)
		return false
	}
	return e.Paste(text)
}

func (e *Editor) finishReplace() {
	if e.insertBase.Text != e.Value() {
		e.lastEdit = ""
		if !e.replaceMoved && len(e.replaceHistory) > 0 {
			e.lastEdit = "replace:" + string(e.Text[e.replaceHistory[0].start:e.Pos])
		}
	}
	e.pushUndo(e.insertBase)
	e.jumps.RecordInsert(e.jumpPosition())
	e.replaceHistory = nil
	e.Mode = "NORMAL"
	if e.Pos > e.lineStart(e.Pos) {
		e.Pos = e.stepBackward(e.Pos)
	}
}
