//go:build !plan9

package tui

import (
	"fmt"
	"regexp"
	"strconv"
)

// searchOffsetKind identifies the position from which a search offset moves.
// Line offsets are relative to the line containing the match; character
// offsets are relative to the start or end character of the match.
type searchOffsetKind uint8

const (
	searchOffsetNone searchOffsetKind = iota
	searchOffsetLine
	searchOffsetStart
	searchOffsetEnd
)

// searchOffset is the parsed suffix after a Vim search delimiter. Delta is a
// signed line or character displacement. A suffix such as "e" has Delta 0;
// "e+" and "e-" use the Vim default displacement of one character.
type searchOffset struct {
	Kind     searchOffsetKind
	Delta    int
	Explicit bool
}

// searchCommand is the syntax-bearing part of a / or ? search. Pattern is
// retained exactly as typed, including backslash-escaped delimiters, so the
// Vim pattern translator can interpret those escapes later.
type searchCommand struct {
	Direction searchDirection
	Pattern   string
	Offset    searchOffset
	Delimiter byte
}

// parseSearchCommand parses a Vim-style /pattern/offset or ?pattern?offset
// command without performing a search. A missing closing delimiter is valid
// and means that the whole remainder is the pattern with no offset. This is
// useful while the command line is being edited incrementally.
//
// Supported offsets are the deterministic character forms from |{offset}|:
// e[+num], s[+num], b[+num], with optional signed displacement, and the line
// forms [num], +[num], and -[num]. A bare '+' or '-' means one line or one
// character, matching Vim. The compound ';{pattern}' offset is deliberately
// rejected until chained searches have a stateful implementation.
func parseSearchCommand(input string) (searchCommand, error) {
	if input == "" {
		return searchCommand{}, fmt.Errorf("invalid search command: empty command")
	}
	var direction searchDirection
	var delimiter byte
	switch input[0] {
	case '/':
		direction, delimiter = searchForward, '/'
	case '?':
		direction, delimiter = searchBackward, '?'
	default:
		return searchCommand{}, fmt.Errorf("invalid search command: expected / or ?")
	}

	closing := -1
	for i := 1; i < len(input); i++ {
		if input[i] == '\\' {
			// Delimiters escaped in the pattern remain escaped for the Vim
			// translator. Skip the escaped byte while locating the suffix.
			if i+1 < len(input) {
				i++
			}
			continue
		}
		if input[i] == delimiter {
			closing = i
			break
		}
	}

	patternEnd := len(input)
	offsetText := ""
	if closing >= 0 {
		patternEnd = closing
		offsetText = input[closing+1:]
	}
	offset, err := parseSearchOffset(offsetText)
	if err != nil {
		return searchCommand{}, err
	}
	return searchCommand{
		Direction: direction,
		Pattern:   input[1:patternEnd],
		Offset:    offset,
		Delimiter: delimiter,
	}, nil
}

// parseVimSearchCommand is an explicit alias for callers that want to make
// the Vim grammar visible at integration points. Keep parseSearchCommand as
// the short package-local API used by the editor.
func parseVimSearchCommand(input string) (searchCommand, error) {
	return parseSearchCommand(input)
}

func parseSearchOffset(source string) (searchOffset, error) {
	if source == "" {
		return searchOffset{Kind: searchOffsetNone}, nil
	}
	if source[0] == ';' {
		return searchOffset{}, fmt.Errorf("Notes doesn't support chained search offsets")
	}

	switch source[0] {
	case 'e', 's', 'b':
		kind := searchOffsetEnd
		if source[0] != 'e' {
			kind = searchOffsetStart
		}
		delta, err := parseCharacterOffset(source[1:])
		if err != nil {
			return searchOffset{}, err
		}
		return searchOffset{Kind: kind, Delta: delta, Explicit: true}, nil
	default:
		delta, err := parseLineOffset(source)
		if err != nil {
			return searchOffset{}, err
		}
		return searchOffset{Kind: searchOffsetLine, Delta: delta, Explicit: true}, nil
	}
}

func parseCharacterOffset(source string) (int, error) {
	if source == "" {
		return 0, nil
	}
	sign := 1
	digits := source
	switch source[0] {
	case '+':
		digits = source[1:]
	case '-':
		sign, digits = -1, source[1:]
	}
	if digits == "" {
		return sign, nil
	}
	if source[0] != '+' && source[0] != '-' {
		return 0, fmt.Errorf("invalid search offset %q: expected + or -", source)
	}
	value, err := parseOffsetNumber(digits, source)
	if err != nil {
		return 0, err
	}
	return sign * value, nil
}

func parseLineOffset(source string) (int, error) {
	if source == "" {
		return 0, fmt.Errorf("invalid search offset: empty line offset")
	}
	sign := 1
	digits := source
	switch source[0] {
	case '+':
		digits = source[1:]
	case '-':
		sign, digits = -1, source[1:]
	}
	if digits == "" {
		return sign, nil
	}
	value, err := parseOffsetNumber(digits, source)
	if err != nil {
		return 0, err
	}
	return sign * value, nil
}

func parseOffsetNumber(digits, source string) (int, error) {
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("invalid search offset %q", source)
		}
	}
	value, err := strconv.Atoi(digits)
	if err != nil {
		return 0, fmt.Errorf("invalid search offset %q: %w", source, err)
	}
	return value, nil
}

// findLiteralSearchMatches implements the query form used by g* and g#.
// Unlike * and # it does not require word boundaries, but it still uses the
// configured explicit case mode. Vim's star searches do not apply smartcase,
// so smart is treated as ignore here. The query is quoted before compiling;
// punctuation and backslashes are data rather than Vim pattern syntax.
func findLiteralSearchMatches(text, query, caseMode string) ([]searchMatch, error) {
	if query == "" {
		return nil, fmt.Errorf("invalid search pattern: empty pattern")
	}
	if caseMode == "" {
		caseMode = "smart"
	}
	if caseMode != "smart" && caseMode != "ignore" && caseMode != "match" {
		return nil, fmt.Errorf("invalid search case %q (choose smart, ignore, or match)", caseMode)
	}
	prefix := "(?m)"
	if effectiveVimCase(caseMode, false, "") == "ignore" {
		prefix += "(?i)"
	}
	re, err := regexp.Compile(prefix + regexp.QuoteMeta(query))
	if err != nil {
		return nil, fmt.Errorf("invalid search pattern: %w", err)
	}
	indexes := re.FindAllStringIndex(text, -1)
	if len(indexes) == 0 {
		return nil, nil
	}
	cursor := runeOffsetCursor{text: text}
	matches := make([]searchMatch, len(indexes))
	for i, index := range indexes {
		matches[i] = cursor.searchMatch(text, index[0], index[1])
	}
	return matches, nil
}

// findVimLiteralMatches is the descriptive alias used by search dispatch
// code; both names intentionally share the same allocation-bounded path.
func findVimLiteralMatches(text, query, caseMode string) ([]searchMatch, error) {
	return findLiteralSearchMatches(text, query, caseMode)
}
