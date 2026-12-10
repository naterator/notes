//go:build !plan9

package tui

import (
	"bytes"

	"github.com/yuin/goldmark/text"
)

type fenceSourceLine struct {
	row, source, local, cursor, end int
	spans                           markdownLine
}

func (s markdownSource) highlightFence(info string, segments *text.Segments) {
	if segments.Len() == 0 || markdownSyntaxLanguage(info) == "" {
		return
	}
	start := segments.At(0).Start
	if segments.At(segments.Len()-1).Stop-start > markdownSyntaxBlockLimit {
		return
	}
	var body bytes.Buffer
	lines := make([]fenceSourceLine, segments.Len())
	for i := 0; i < segments.Len(); i++ {
		segment := segments.At(i)
		row := s.row(segment.Start)
		if row < 0 {
			return
		}
		lines[i] = fenceSourceLine{
			row: row, source: segment.Start, local: body.Len(), cursor: s.starts[row],
			end: s.starts[row] + len(s.rawLine(row)),
		}
		fragment := s.data[segment.Start:segment.Stop]
		body.Write(fragment)
		if i+1 < segments.Len() && !bytes.HasSuffix(fragment, []byte("\n")) {
			body.WriteByte('\n')
		}
	}
	result := s.syntax.Tokenize(info, body.Bytes(), 0)
	if result.Plain {
		return
	}
	for _, token := range result.Tokens {
		if token.Role == markdownSyntaxText || token.Line < 0 || token.Line >= len(lines) {
			continue
		}
		line := &lines[token.Line]
		start := min(line.end, max(line.cursor, line.source+token.Start-line.local))
		end := min(line.end, line.source+token.End-line.local)
		if start >= end {
			continue
		}
		if start > line.cursor {
			line.spans = append(line.spans, s.span(line.cursor, start, string(s.data[line.cursor:start]), mdCodeBlock))
		}
		span := s.span(start, end, string(s.data[start:end]), mdCodeBlock)
		span.syntax = token.Role
		line.spans = append(line.spans, span)
		line.cursor = end
	}
	for _, line := range lines {
		if len(line.spans) == 0 {
			continue
		}
		if line.cursor < line.end {
			line.spans = append(line.spans, s.span(line.cursor, line.end, string(s.data[line.cursor:line.end]), mdCodeBlock))
		}
		s.lines[line.row] = line.spans
	}
}
