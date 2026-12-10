package tui

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// ExParseKind describes what ParseEx recognized. Plain text is deliberately
// kept separate from Ex so the command palette can continue to fuzzy-match
// ordinary words without stealing editor commands.
type ExParseKind uint8

const (
	ExParsePlain ExParseKind = iota
	ExParseAddress
	ExParseCommand
	ExParseSubstitute
	ExParseUnsupported
	ExParseError
)

// ExAddressKind is the part of an address that is resolved against the active
// buffer. Offset is applied after the base address is resolved.
type ExAddressKind uint8

const (
	ExAddressCurrent ExAddressKind = iota
	ExAddressLine
	ExAddressLast
)

// ExAddress is a one-based line address, except that line 0 is retained for
// Vim's useful "before the first line" address. Relative addresses use the
// current line as their base.
type ExAddress struct {
	Kind   ExAddressKind
	Line   int
	Offset int
}

// ExRange is the syntactic range. Resolution against a buffer is intentionally
// left to the caller, because the current line and last line are model state.
// A single address has Single=true; % has All=true.
type ExRange struct {
	Present   bool
	Single    bool
	All       bool
	Start     ExAddress
	End       ExAddress
	Separator rune
}

// ExSubstituteFlags contains the flags supported by Notes' planned
// substitute command. The raw flag spelling is also retained in FlagText so
// the command line can be echoed without losing the user's case choice.
type ExSubstituteFlags struct {
	Global        bool
	IgnoreCase    bool
	CaseSensitive bool
	Confirm       bool
}

// ExSubstitute is syntactic data only. Pattern and Replacement retain escaped
// delimiters (for example, `\#`) for the substitution engine to interpret.
type ExSubstitute struct {
	Repeat      bool
	Delimiter   rune
	Pattern     string
	Replacement string
	Flags       ExSubstituteFlags
	FlagText    string
}

// ExParseErrorKind categorizes an error without making callers match text.
type ExParseErrorKind uint8

const (
	ExErrorUnknown ExParseErrorKind = iota
	ExErrorMalformed
	ExErrorArguments
	ExErrorUnsupported
)

var (
	ErrExUnknown     = errors.New("not an editor command")
	ErrExMalformed   = errors.New("malformed Ex command")
	ErrExArguments   = errors.New("invalid Ex arguments")
	ErrExUnsupported = errors.New("unsupported Ex command")
)

// ExError carries a stable category and the user-facing Vim-style message.
type ExError struct {
	Kind    ExParseErrorKind
	Input   string
	Command string
	Message string
}

func (e *ExError) Error() string { return e.Message }

func (e *ExError) Unwrap() error {
	switch e.Kind {
	case ExErrorMalformed:
		return ErrExMalformed
	case ExErrorArguments:
		return ErrExArguments
	case ExErrorUnsupported:
		return ErrExUnsupported
	default:
		return ErrExUnknown
	}
}

// ExParseResult is the complete, side-effect-free result of parsing one
// command-palette input. Command is the canonical action name; Alias is what
// the user typed. Args excludes the command, range and attached bang.
type ExParseResult struct {
	Raw         string
	Body        string
	Explicit    bool
	Kind        ExParseKind
	Command     string
	Alias       string
	Bang        bool
	Args        string
	Range       ExRange
	Substitute  *ExSubstitute
	Unsupported string
	Err         error
}

// ParseEx parses a command-palette value. A leading colon marks explicit Ex
// input, but the parser also recognizes bare addresses and exact command names
// so callers can use it before deciding whether the palette was opened with
// ':' or as a general command picker.
func ParseEx(input string) ExParseResult {
	raw := strings.TrimSpace(input)
	explicit := strings.HasPrefix(raw, ":")
	body := raw
	if explicit {
		body = strings.TrimSpace(strings.TrimPrefix(body, ":"))
	}
	result := ExParseResult{Raw: raw, Body: body, Explicit: explicit, Kind: ExParsePlain}
	if body == "" {
		return result
	}

	rng, consumed, attempted, rangeErr := parseExRange(body)
	if rangeErr != nil {
		return result.withError(exError(ExErrorMalformed, raw, "", rangeErr.Error()))
	}
	result.Range = rng
	rest := strings.TrimSpace(body[consumed:])
	if rest == "" {
		if attempted {
			result.Kind = ExParseAddress
			return result
		}
		if explicit {
			return result.withError(exError(ExErrorUnknown, raw, "", unknownMessage(raw)))
		}
		return result
	}

	alias, bang, args := splitExCommand(rest)
	if alias == "" {
		if explicit || attempted || looksLikeEx(rest) {
			return result.withError(exError(ExErrorUnknown, raw, "", unknownMessage(raw)))
		}
		return result
	}

	// Substitution has a delimiter immediately after the short command, so it
	// must be recognized before ordinary command argument validation.
	isSubstitute := alias == "&" || alias == "s" || alias == "substitute" ||
		len(alias) >= 2 && strings.HasPrefix("substitute", alias)
	if isSubstitute {
		if alias == "&" && strings.TrimSpace(args) != "" {
			return result.withError(exError(ExErrorArguments, raw, alias, "& does not take arguments"))
		}
		sub, err := parseSubstitute(strings.TrimSpace(args))
		if err != nil {
			return result.withError(exError(err.Kind, raw, alias, err.Message))
		}
		if bang {
			return result.withError(exError(ExErrorArguments, raw, alias, "substitute does not take !"))
		}
		if alias == "&" && rng.Present && !rng.All && !rng.Single {
			// This is valid Vim syntax, so retain the range for the engine.
		}
		result.Kind = ExParseSubstitute
		result.Command = "substitute"
		result.Alias = alias
		result.Bang = false
		result.Args = strings.TrimSpace(args)
		result.Substitute = sub
		return result
	}

	def, ok := lookupExCommand(alias)
	if !ok {
		if unsupported, found := lookupUnsupportedEx(alias); found {
			result.Kind = ExParseUnsupported
			result.Unsupported = unsupported
			result.Alias = alias
			result.Bang = bang
			result.Args = strings.TrimSpace(args)
			result.Err = exError(ExErrorUnsupported, raw, alias, fmt.Sprintf("Notes doesn't support :%s", unsupported))
			return result
		}
		if !attempted && !bang && !looksLikeEx(rest) {
			return result
		}
		return result.withError(exError(ExErrorUnknown, raw, alias, unknownMessage(raw)))
	}

	args = strings.TrimSpace(args)
	if rng.Present && !def.allowRange {
		return result.withError(exError(ExErrorArguments, raw, alias, fmt.Sprintf(":%s does not accept a range", alias)))
	}
	if bang && !def.allowBang {
		return result.withError(exError(ExErrorArguments, raw, alias, fmt.Sprintf(":%s does not accept !", alias)))
	}
	if def.args == exArgsNone && args != "" {
		return result.withError(exError(ExErrorArguments, raw, alias, fmt.Sprintf(":%s does not take arguments", alias)))
	}
	if def.args == exArgsRequired && args == "" {
		return result.withError(exError(ExErrorArguments, raw, alias, fmt.Sprintf(":%s requires an argument", alias)))
	}
	if def.bangNeedsNoArgs && bang && args != "" {
		return result.withError(exError(ExErrorArguments, raw, alias, fmt.Sprintf(":%s! does not take an argument", alias)))
	}

	result.Kind = ExParseCommand
	result.Command = def.canonical
	result.Alias = alias
	result.Bang = bang
	result.Args = args
	return result
}

// ParseExCommand is a descriptive alias for callers that use command-parser
// terminology. It intentionally returns the same pure result as ParseEx.
func ParseExCommand(input string) ExParseResult { return ParseEx(input) }

func (r ExParseResult) withError(err *ExError) ExParseResult {
	r.Kind = ExParseError
	r.Err = err
	return r
}

func unknownMessage(raw string) string {
	if strings.HasPrefix(raw, ":") {
		return "Not an editor command: " + raw
	}
	return "Not an editor command: :" + raw
}

func exError(kind ExParseErrorKind, input, command, message string) *ExError {
	return &ExError{Kind: kind, Input: input, Command: command, Message: message}
}

type exArgsKind uint8

const (
	exArgsNone exArgsKind = iota
	exArgsOptional
	exArgsRequired
)

type exCommandDef struct {
	canonical       string
	exact           []string
	minAbbrev       int
	args            exArgsKind
	allowBang       bool
	allowRange      bool
	bangNeedsNoArgs bool
}

// The exact table is intentionally independent of bindings and palette
// ranking. Vim aliases therefore win over Notes labels before fuzzy matching.
var exCommandDefs = []exCommandDef{
	{canonical: "quit", exact: []string{"q", "quit"}, minAbbrev: 1, allowBang: true, bangNeedsNoArgs: true},
	{canonical: "update", exact: []string{"up", "update"}, minAbbrev: 2, allowBang: true},
	{canonical: "xit", exact: []string{"x", "xit", "exit"}, minAbbrev: 1, allowBang: true},
	{canonical: "write", exact: []string{"w", "write", "save"}, minAbbrev: 1, allowBang: true},
	{canonical: "wq", exact: []string{"wq"}, allowBang: true},
	{canonical: "wall", exact: []string{"wa", "wall"}, minAbbrev: 2, allowBang: true},
	{canonical: "quitall", exact: []string{"qa", "qall", "quitall"}, minAbbrev: 2, allowBang: true},
	{canonical: "wqa", exact: []string{"wqa"}, allowBang: true},
	{canonical: "xa", exact: []string{"xa"}, allowBang: true},
	{canonical: "edit", exact: []string{"e", "edit"}, minAbbrev: 1, args: exArgsOptional, allowBang: true, bangNeedsNoArgs: true},
	{canonical: "enew", exact: []string{"enew"}, minAbbrev: 2, allowBang: true},
	{canonical: "nohlsearch", exact: []string{"noh", "nohlsearch"}, minAbbrev: 3},
	{canonical: "colorscheme", exact: []string{"colo", "colorscheme"}, minAbbrev: 4, args: exArgsOptional},
	{canonical: "help", exact: []string{"h", "help"}, minAbbrev: 1, args: exArgsOptional},
	{canonical: "find", exact: []string{"find"}, minAbbrev: 3, args: exArgsOptional},
	{canonical: "set", exact: []string{"set"}, minAbbrev: 2, args: exArgsOptional},
	// Notes commands are exact-only unless explicitly listed above. This keeps
	// :editor from being stolen by :edit's abbreviation while preserving the
	// existing palette commands as real commands when typed after :.
	{canonical: "new", exact: []string{"new"}, args: exArgsOptional},
	{canonical: "journal", exact: []string{"journal"}, args: exArgsOptional},
	{canonical: "tags", exact: []string{"tags"}, args: exArgsOptional},
	{canonical: "search", exact: []string{"search"}, args: exArgsOptional},
	{canonical: "settings", exact: []string{"settings", "config"}, args: exArgsOptional},
	{canonical: "markdown", exact: []string{"markdown"}},
	{canonical: "themes", exact: []string{"themes"}, args: exArgsOptional},
	{canonical: "editor", exact: []string{"editor"}},
	{canonical: "tree", exact: []string{"tree"}},
	{canonical: "sync", exact: []string{"sync"}},
	{canonical: "refresh", exact: []string{"refresh"}},
	{canonical: "warnings", exact: []string{"warnings"}},
	{canonical: "copy-link", exact: []string{"copylink"}},
	{canonical: "move-note", exact: []string{"movenote"}},
	{canonical: "delete-note", exact: []string{"deletenote"}},
	{canonical: "restore-note", exact: []string{"restorenote"}},
}

func lookupExCommand(alias string) (exCommandDef, bool) {
	for _, def := range exCommandDefs {
		for _, exact := range def.exact {
			if alias == exact {
				return def, true
			}
		}
	}
	var found *exCommandDef
	for i := range exCommandDefs {
		def := &exCommandDefs[i]
		if def.minAbbrev == 0 || len(alias) < def.minAbbrev {
			continue
		}
		for _, exact := range def.exact {
			if strings.HasPrefix(exact, alias) {
				if found != nil && found.canonical != def.canonical {
					return exCommandDef{}, false
				}
				found = def
				break
			}
		}
	}
	if found == nil {
		return exCommandDef{}, false
	}
	return *found, true
}

type exUnsupportedDef struct {
	name      string
	aliases   []string
	minAbbrev int
}

var exUnsupportedDefs = []exUnsupportedDef{
	{name: "read", aliases: []string{"r", "read"}, minAbbrev: 1},
	{name: "global", aliases: []string{"g", "global"}, minAbbrev: 1},
	{name: "vglobal", aliases: []string{"v", "vglobal"}, minAbbrev: 1},
	{name: "split", aliases: []string{"sp", "split"}, minAbbrev: 2},
	{name: "vsplit", aliases: []string{"vs", "vsplit"}, minAbbrev: 2},
	{name: "tabnew", aliases: []string{"tabnew"}, minAbbrev: 3},
	{name: "buffer", aliases: []string{"b", "buffer", "bn", "bnext", "bp", "bprevious"}, minAbbrev: 1},
	{name: "bdelete", aliases: []string{"bd", "bdelete"}, minAbbrev: 2},
	{name: "ls", aliases: []string{"ls", "buffers"}, minAbbrev: 2},
	{name: "normal", aliases: []string{"norm", "normal"}, minAbbrev: 4},
	{name: "source", aliases: []string{"so", "source"}, minAbbrev: 2},
	{name: "map", aliases: []string{"map", "nmap", "imap", "vmap", "xmap", "cmap"}, minAbbrev: 1},
	{name: "let", aliases: []string{"let"}, minAbbrev: 3},
	{name: "cd", aliases: []string{"cd", "lcd", "tcd"}, minAbbrev: 2},
	{name: "terminal", aliases: []string{"term", "terminal"}, minAbbrev: 4},
	{name: "!", aliases: []string{"!"}, minAbbrev: 1},
}

func lookupUnsupportedEx(alias string) (string, bool) {
	for _, def := range exUnsupportedDefs {
		for _, exact := range def.aliases {
			if alias == exact {
				return def.name, true
			}
		}
	}
	for _, def := range exUnsupportedDefs {
		if len(alias) < def.minAbbrev {
			continue
		}
		for _, exact := range def.aliases {
			if strings.HasPrefix(exact, alias) {
				return def.name, true
			}
		}
	}
	return "", false
}

func splitExCommand(s string) (alias string, bang bool, args string) {
	s = strings.TrimLeftFunc(s, unicode.IsSpace)
	if s == "" {
		return "", false, ""
	}
	if s[0] == '&' || s[0] == '!' {
		alias = s[:1]
		return alias, false, s[1:]
	}
	i := 0
	for i < len(s) {
		r := rune(s[i])
		if !(unicode.IsLetter(r) || unicode.IsDigit(r)) {
			break
		}
		i++
	}
	if i == 0 {
		return s[:1], false, s[1:]
	}
	alias = s[:i]
	if i < len(s) && s[i] == '!' {
		bang = true
		i++
	}
	return alias, bang, s[i:]
}

func looksLikeEx(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	if s[0] == ':' || s[0] == '!' || s[0] == '&' {
		return true
	}
	if strings.ContainsRune(s, '!') {
		return true
	}
	return false
}

func parseExRange(s string) (ExRange, int, bool, *ExError) {
	var zero ExRange
	if s == "" {
		return zero, 0, false, nil
	}
	first := s[0]
	if first == ',' || first == ';' {
		return zero, 0, true, exError(ExErrorMalformed, s, "", "range is missing its first address")
	}
	if first == '%' {
		if len(s) > 1 && (s[1] == ',' || s[1] == ';' || s[1] == '+' || s[1] == '-') {
			return zero, 0, true, exError(ExErrorMalformed, s, "", "% cannot have an address or offset")
		}
		return ExRange{Present: true, All: true}, 1, true, nil
	}
	if !startsAddress(first) {
		return zero, 0, false, nil
	}
	start, consumed, ok, err := parseExAddress(s)
	if err != nil {
		return zero, 0, true, err
	}
	if !ok {
		return zero, 0, true, exError(ExErrorMalformed, s, "", "malformed address")
	}
	rng := ExRange{Present: true, Single: true, Start: start, End: start}
	if consumed >= len(s) || (s[consumed] != ',' && s[consumed] != ';') {
		return rng, consumed, true, nil
	}
	separator := rune(s[consumed])
	if start.Kind == ExAddressLine && start.Line < 0 {
		return zero, 0, true, exError(ExErrorMalformed, s, "", "invalid range start")
	}
	end, endConsumed, endOK, endErr := parseExAddress(s[consumed+1:])
	if endErr != nil {
		return zero, 0, true, endErr
	}
	if !endOK {
		return zero, 0, true, exError(ExErrorMalformed, s, "", "range is missing its second address")
	}
	consumed += 1 + endConsumed
	if consumed < len(s) && (s[consumed] == ',' || s[consumed] == ';') {
		return zero, 0, true, exError(ExErrorMalformed, s, "", "range has more than two addresses")
	}
	rng.Single = false
	rng.End = end
	rng.Separator = separator
	return rng, consumed, true, nil
}

func startsAddress(first byte) bool {
	return first == '.' || first == '$' || first == '+' || first == '-' || first >= '0' && first <= '9'
}

func parseExAddress(s string) (ExAddress, int, bool, *ExError) {
	if s == "" {
		return ExAddress{}, 0, false, nil
	}
	i := 0
	addr := ExAddress{Kind: ExAddressCurrent}
	switch s[0] {
	case '.':
		i = 1
	case '$':
		addr.Kind = ExAddressLast
		i = 1
	case '+', '-':
		// A leading sign is an offset from the current line.
		addr.Kind = ExAddressCurrent
	default:
		if s[0] < '0' || s[0] > '9' {
			return ExAddress{}, 0, false, nil
		}
		start := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		line, err := strconv.Atoi(s[start:i])
		if err != nil {
			return ExAddress{}, 0, true, exError(ExErrorMalformed, s, "", "line address is too large")
		}
		addr.Kind = ExAddressLine
		addr.Line = line
	}
	for i < len(s) && (s[i] == '+' || s[i] == '-') {
		sign := 1
		if s[i] == '-' {
			sign = -1
		}
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		amount := 1
		if start != i {
			var err error
			amount, err = strconv.Atoi(s[start:i])
			if err != nil {
				return ExAddress{}, 0, true, exError(ExErrorMalformed, s, "", "address offset is too large")
			}
		}
		addr.Offset += sign * amount
	}
	return addr, i, true, nil
}

func parseSubstitute(s string) (*ExSubstitute, *ExError) {
	s = strings.TrimSpace(s)
	if s == "" {
		return &ExSubstitute{Repeat: true}, nil
	}
	runes := []rune(s)
	delimiter := runes[0]
	if unicode.IsLetter(delimiter) || unicode.IsDigit(delimiter) || unicode.IsSpace(delimiter) || delimiter == '\\' {
		return nil, exError(ExErrorMalformed, s, "substitute", "substitute delimiter must be punctuation")
	}
	pattern, next, err := parseDelimited(runes[1:], delimiter, false)
	if err != nil {
		return nil, err
	}
	replacement, tail, err := parseDelimited(runes[1+next:], delimiter, true)
	if err != nil {
		return nil, err
	}
	flags := ExSubstituteFlags{}
	flagText := string(runes[1+next+tail:])
	for _, flag := range flagText {
		switch flag {
		case 'g':
			if flags.Global {
				return nil, exError(ExErrorMalformed, s, "substitute", "duplicate substitute flag g")
			}
			flags.Global = true
		case 'i':
			if flags.IgnoreCase || flags.CaseSensitive {
				return nil, exError(ExErrorMalformed, s, "substitute", "conflicting substitute case flags")
			}
			flags.IgnoreCase = true
		case 'I':
			if flags.IgnoreCase || flags.CaseSensitive {
				return nil, exError(ExErrorMalformed, s, "substitute", "conflicting substitute case flags")
			}
			flags.CaseSensitive = true
		case 'c':
			if flags.Confirm {
				return nil, exError(ExErrorMalformed, s, "substitute", "duplicate substitute flag c")
			}
			flags.Confirm = true
		default:
			return nil, exError(ExErrorMalformed, s, "substitute", fmt.Sprintf("unsupported substitute flag %q", string(flag)))
		}
	}
	return &ExSubstitute{Delimiter: delimiter, Pattern: pattern, Replacement: replacement, Flags: flags, FlagText: flagText}, nil
}

func parseDelimited(runes []rune, delimiter rune, allowUnterminated bool) (string, int, *ExError) {
	var b strings.Builder
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '\\' {
			if i+1 >= len(runes) {
				return "", 0, exError(ExErrorMalformed, string(runes), "substitute", "substitute has a trailing escape")
			}
			b.WriteRune(r)
			i++
			b.WriteRune(runes[i])
			continue
		}
		if r == delimiter {
			return b.String(), i + 1, nil
		}
		b.WriteRune(r)
	}
	if allowUnterminated {
		return b.String(), len(runes), nil
	}
	return "", 0, exError(ExErrorMalformed, string(runes), "substitute", "substitute is missing a delimiter")
}
