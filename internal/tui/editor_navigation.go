//go:build !plan9

package tui

import "unicode/utf8"

func (e *Editor) jumpPosition() JumpPosition {
	row, column := e.lineCol(e.Pos)
	return JumpPosition{Offset: e.Pos, Line: row, Column: column}
}

func (e *Editor) recordJumpFrom(from JumpPosition) {
	if to := e.jumpPosition(); !from.Equal(to) {
		e.jumps.RecordJumpTransition(from, to)
	}
}

func (e *Editor) applyJump(target JumpTarget) {
	position := target.Position
	e.Pos = e.clampPos(position.Offset)
	if target.Linewise {
		e.Pos = e.firstNonblank(e.lineStart(e.Pos))
	}
	e.render()
}

func (e *Editor) handleJumpKey(key string) bool {
	if e.Flavor != "vim" || e.Mode != "NORMAL" {
		return false
	}
	e.jumps.SetCurrent(e.jumpPosition())
	switch e.Prefix {
	case "m", "`", "'":
		prefix := e.Prefix
		e.Prefix, e.PendingCount = "", 0
		name, size := utf8.DecodeRuneInString(key)
		if size != len(key) {
			return true
		}
		if prefix == "m" {
			e.jumps.SetMarkCurrent(name)
		} else if key == prefix {
			if target, ok := e.jumps.JumpToPrevious(prefix == "'"); ok {
				e.applyJump(target)
			}
		} else if target, ok := e.jumps.JumpToMark(name, prefix == "'"); ok {
			e.applyJump(target)
		}
		return true
	case "g":
		switch key {
		case "i":
			e.Prefix, e.PendingCount = "", 0
			if target, ok := e.jumps.LastInsert(); ok {
				e.applyJump(JumpTarget{Position: target})
				e.beginInsert()
			}
			return true
		case ";", ",":
			e.Prefix = ""
			count := max(1, e.PendingCount)
			e.PendingCount = 0
			e.walkChangeList(key == ",", count)
			return true
		}
		return false
	case "":
	default:
		return false
	}
	switch key {
	case "m", "`", "'":
		e.Prefix, e.Count = key, 0
		return true
	case "ctrl+o", "ctrl+i", "tab":
		count := min(DefaultJumpListLimit, max(1, e.Count))
		e.Count = 0
		for range count {
			var target JumpPosition
			var ok bool
			if key == "ctrl+o" {
				target, ok = e.jumps.PreviousJump()
			} else {
				target, ok = e.jumps.NextJump()
			}
			if !ok {
				break
			}
			e.applyJump(JumpTarget{Position: target})
		}
		return true
	default:
		return false
	}
}

func (e *Editor) walkChangeList(forward bool, count int) {
	if len(e.jumps.changes) == 0 {
		return
	}
	for range min(count, DefaultChangeListLimit) {
		var target JumpPosition
		var ok bool
		if forward {
			target, ok = e.jumps.NextChange()
		} else if e.changeAtEnd {
			target, ok = e.jumps.changes[len(e.jumps.changes)-1], true
		} else {
			target, ok = e.jumps.PreviousChange()
		}
		e.changeAtEnd = false
		if !ok {
			return
		}
		e.applyJump(JumpTarget{Position: target})
	}
}

func (e *Editor) recordChange(before editorSnapshot) {
	if e.Flavor != "vim" {
		return
	}
	e.translateJumpPositions(before.Text)
	at := e.clampPos(min(before.Pos, e.Pos))
	line, column := e.lineCol(at)
	position := JumpPosition{Offset: at, Line: line, Column: column}
	last := len(e.jumps.changes) - 1
	if last >= 0 && e.jumps.changes[last].Line == line &&
		max(column-e.jumps.changes[last].Column, e.jumps.changes[last].Column-column) < 79 {
		e.jumps.changes[last] = position
		e.jumps.changeIndex = last
	} else {
		e.jumps.RecordChange(position)
	}
	e.changeAtEnd = true
}

func (e *Editor) translateJumpPositions(previous string) {
	s := &e.jumps
	if len(s.jumps)+len(s.changes) == 0 && !s.previousSet && !s.lastInsertSet {
		var hasMark bool
		for _, set := range s.markSet {
			hasMark = hasMark || set
		}
		if !hasMark {
			return
		}
	}
	before := []rune(previous)
	first := 0
	for first < min(len(before), len(e.Text)) && before[first] == e.Text[first] {
		first++
	}
	oldEnd, newEnd := len(before), len(e.Text)
	for oldEnd > first && newEnd > first && before[oldEnd-1] == e.Text[newEnd-1] {
		oldEnd--
		newEnd--
	}
	adjust := func(pos *JumpPosition) {
		switch {
		case pos.Offset >= oldEnd:
			pos.Offset += newEnd - oldEnd
		case pos.Offset >= first:
			pos.Offset = first
		}
		pos.Offset = e.clampPos(pos.Offset)
		pos.Line, pos.Column = e.lineCol(pos.Offset)
	}
	for i, set := range s.markSet {
		if set {
			adjust(&s.marks[i])
		}
	}
	for i := range s.jumps {
		adjust(&s.jumps[i])
	}
	for i := range s.changes {
		adjust(&s.changes[i])
	}
	if s.previousSet {
		adjust(&s.previous)
	}
	if s.lastInsertSet {
		adjust(&s.lastInsert)
	}
}
