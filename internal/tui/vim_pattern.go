//go:build !plan9

package tui

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const unsupportedVimPatternItem = "Notes doesn't support this pattern item"

type vimPattern struct {
	source     string
	caseMode   string
	wholeWord  bool
	wholeClass int
	variants   []vimPatternVariant
	captures   int
}

type vimPatternVariant struct {
	regex           *regexp.Regexp
	boundaryGroups  []vimBoundaryGroup
	startGroups     []int
	endGroups       []int
	captureGroups   []int
	captureStart    int
	totalCaptures   int
	trimCRBeforeEnd bool
}

type vimBoundaryGroup struct {
	group int
	left  bool
}

// vimPatternCapture is deliberately separate from searchMatch so ordinary
// incremental searches do not allocate capture slices. Found is false for an
// optional group that did not participate in the selected match.
type vimPatternCapture struct {
	searchMatch
	Found bool
}

type vimPatternMatch struct {
	searchMatch
	Captures []vimPatternCapture
}

// compileVimPattern translates Vim's default-magic search syntax to RE2. The
// returned matcher keeps source byte and rune ranges; callers that only need
// search highlights should use findVimPatternMatches to avoid capture slices.
func compileVimPattern(source, caseMode string, wholeWord bool) (*vimPattern, error) {
	if caseMode == "" {
		caseMode = "smart"
	}
	if caseMode != "smart" && caseMode != "ignore" && caseMode != "match" {
		return nil, fmt.Errorf("invalid search case %q (choose smart, ignore, or match)", caseMode)
	}
	if source == "" {
		return nil, fmt.Errorf("invalid search pattern: empty pattern")
	}

	original := source
	override := vimCaseOverride(original)
	// * and # are literal word searches, not Vim regexes. In particular a
	// punctuation word such as "--" must not become a malformed quantifier.
	if wholeWord {
		effective := effectiveVimCase(caseMode, false, override)
		prefix := "(?m)"
		if effective == "ignore" {
			prefix += "(?i)"
		}
		re, err := regexp.Compile(prefix + regexp.QuoteMeta(original))
		if err != nil {
			return nil, fmt.Errorf("invalid search pattern: %w", err)
		}
		queryRunes := []rune(original)
		wholeClass := 0
		if len(queryRunes) > 0 {
			wholeClass = wordClass(queryRunes[0])
		}
		return &vimPattern{source: original, caseMode: caseMode, wholeWord: true, wholeClass: wholeClass, variants: []vimPatternVariant{{regex: re}}, captures: 0}, nil
	}
	branches := splitTopLevelVimAlternatives(original)
	translated := make([]translatedVimPattern, len(branches))
	hasUpper := false
	captureCount := 0
	for i, branch := range branches {
		var err error
		translated[i], err = translateVimPattern(branch)
		if err != nil {
			return nil, err
		}
		hasUpper = hasUpper || translated[i].hasUpper
		captureCount += len(translated[i].captureGroups)
	}
	effective := effectiveVimCase(caseMode, hasUpper, override)
	prefix := "(?m)"
	if effective == "ignore" {
		prefix += "(?i)"
	}
	variants := make([]vimPatternVariant, 0, len(translated))
	captureStart := 0
	for _, branch := range translated {
		re, err := regexp.Compile(prefix + branch.regex)
		if err != nil {
			return nil, fmt.Errorf("invalid search pattern: %w", err)
		}
		variants = append(variants, vimPatternVariant{
			regex:           re,
			boundaryGroups:  branch.boundaryGroups,
			startGroups:     branch.startGroups,
			endGroups:       branch.endGroups,
			captureGroups:   branch.captureGroups,
			captureStart:    captureStart,
			totalCaptures:   captureCount,
			trimCRBeforeEnd: branch.trimCRBeforeEnd,
		})
		captureStart += len(branch.captureGroups)
	}
	return &vimPattern{source: original, caseMode: caseMode, wholeWord: false, variants: variants, captures: captureCount}, nil
}

// findVimPatternMatches is the allocation-bounded bridge used by the editor
// search cache. It returns sorted, non-overlapping source ranges and leaves
// capture extraction to findVimPatternMatchesWithCaptures.
func findVimPatternMatches(text, query, caseMode string, wholeWord bool) ([]searchMatch, error) {
	pattern, err := compileVimPattern(query, caseMode, wholeWord)
	if err != nil {
		return nil, err
	}
	all := pattern.findMatches(text, false)
	matches := make([]searchMatch, len(all))
	for i := range all {
		matches[i] = all[i].searchMatch
	}
	return matches, nil
}

func findVimPatternMatchesWithCaptures(text, query, caseMode string, wholeWord bool) ([]vimPatternMatch, error) {
	pattern, err := compileVimPattern(query, caseMode, wholeWord)
	if err != nil {
		return nil, err
	}
	return pattern.findMatches(text, true), nil
}

func effectiveVimCase(mode string, hasUpper bool, override string) string {
	if override != "" {
		return override
	}
	if mode == "smart" {
		if hasUpper {
			return "match"
		}
		return "ignore"
	}
	return mode
}

func vimCaseOverride(source string) string {
	override := ""
	runes := []rune(source)
	for i := 0; i+1 < len(runes); i++ {
		if runes[i] != '\\' {
			continue
		}
		switch runes[i+1] {
		case 'c':
			override = "ignore"
		case 'C':
			override = "match"
		}
		i++
	}
	return override
}

type translatedVimPattern struct {
	regex           string
	boundaryGroups  []vimBoundaryGroup
	startGroups     []int
	endGroups       []int
	captureGroups   []int
	hasUpper        bool
	trimCRBeforeEnd bool
}

type vimPatternBuilder struct {
	runes           []rune
	out             strings.Builder
	veryMagic       bool
	nomagic         bool
	groups          int
	groupDepth      int
	boundaryGroups  []vimBoundaryGroup
	startGroups     []int
	endGroups       []int
	captureGroups   []int
	canQuantify     bool
	hasUpper        bool
	trimCRBeforeEnd bool
}

func translateVimPattern(source string) (translatedVimPattern, error) {
	b := vimPatternBuilder{runes: []rune(source)}
	for i := 0; i < len(b.runes); i++ {
		r := b.runes[i]
		if r == '\\' {
			next, consumed, err := b.escape(i)
			if err != nil {
				return translatedVimPattern{}, err
			}
			i += consumed
			b.canQuantify = next
			continue
		}
		if b.nomagic {
			b.literal(r)
			continue
		}
		if b.veryMagic {
			next, consumed, err := b.veryMagicRune(i)
			if err != nil {
				return translatedVimPattern{}, err
			}
			i += consumed
			b.canQuantify = next
			continue
		}
		next, consumed, err := b.magicRune(i)
		if err != nil {
			return translatedVimPattern{}, err
		}
		i += consumed
		b.canQuantify = next
	}
	if b.groupDepth != 0 {
		return translatedVimPattern{}, malformedVimPattern("unclosed group")
	}
	return translatedVimPattern{
		regex:           b.out.String(),
		boundaryGroups:  b.boundaryGroups,
		startGroups:     b.startGroups,
		endGroups:       b.endGroups,
		captureGroups:   b.captureGroups,
		hasUpper:        b.hasUpper,
		trimCRBeforeEnd: b.trimCRBeforeEnd,
	}, nil
}

func (b *vimPatternBuilder) escape(i int) (bool, int, error) {
	if i+1 >= len(b.runes) {
		return false, 0, malformedVimPattern("trailing backslash")
	}
	x := b.runes[i+1]
	switch x {
	case 'c':
		return false, 1, nil
	case 'C':
		return false, 1, nil
	case 'v':
		b.veryMagic, b.nomagic = true, false
		return false, 1, nil
	case 'm':
		b.veryMagic, b.nomagic = false, false
		return false, 1, nil
	case 'M':
		b.veryMagic, b.nomagic = false, true
		return false, 1, nil
	case 'V':
		b.veryMagic, b.nomagic = false, true
		return false, 1, nil
	case '+', '?', '=':
		if !b.canQuantify {
			return false, 0, malformedVimPattern("quantifier without an atom")
		}
		b.out.WriteByte(map[rune]string{'+': "+", '?': "?", '=': "?"}[x][0])
		return true, 1, nil
	case '{':
		if !b.canQuantify {
			return false, 0, malformedVimPattern("counted quantifier without an atom")
		}
		quant, consumed, err := parseVimCount(b.runes, i+1)
		if err != nil {
			return false, 0, err
		}
		b.out.WriteString(quant)
		return true, consumed + 1, nil
	case '(':
		b.groups++
		b.groupDepth++
		b.captureGroups = append(b.captureGroups, b.groups)
		b.out.WriteByte('(')
		return false, 1, nil
	case ')':
		if b.groupDepth == 0 {
			return false, 0, malformedVimPattern("unmatched group close")
		}
		b.groupDepth--
		b.out.WriteByte(')')
		return true, 1, nil
	case '|':
		b.out.WriteByte('|')
		return false, 1, nil
	case '<', '>':
		b.groups++
		b.out.WriteString("()")
		b.boundaryGroups = append(b.boundaryGroups, vimBoundaryGroup{group: b.groups, left: x == '<'})
		return true, 1, nil
	case 's', 'S', 'd', 'D', 'w', 'W', 'a', 'l', 'u':
		b.out.WriteString(vimClassEscape(x))
		return true, 1, nil
	case 'n', 't', 'r':
		b.out.WriteString("\\" + string(x))
		return true, 1, nil
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return false, 0, unsupportedVimPattern("backreferences (\\" + string(x) + ")")
	case '@':
		return false, 0, unsupportedVimPattern("look-around (\\@)")
	case 'z':
		if i+2 < len(b.runes) && (b.runes[i+2] == 's' || b.runes[i+2] == 'e') {
			b.groups++
			b.out.WriteString("()")
			if b.runes[i+2] == 's' {
				b.startGroups = append(b.startGroups, b.groups)
			} else {
				b.endGroups = append(b.endGroups, b.groups)
			}
			// The marker consumes the complete three-rune item (\\zs or
			// \\ze) and is a zero-width atom, not a quantifiable one.
			return false, 2, nil
		}
		return false, 0, unsupportedVimPattern("\\z")
	case '%':
		return false, 0, unsupportedVimPattern("\\%")
	case '_':
		return false, 0, unsupportedVimPattern("\\_")
	case 'A':
		b.out.WriteString("\\A")
		return true, 1, nil
	default:
		if unicode.IsLetter(x) {
			return false, 0, unsupportedVimPattern("\\" + string(x))
		}
		b.literal(x)
		return true, 1, nil
	}
}

func (b *vimPatternBuilder) magicRune(i int) (bool, int, error) {
	r := b.runes[i]
	switch r {
	case '.':
		b.out.WriteByte('.')
		return true, 0, nil
	case '*':
		if !b.canQuantify {
			return false, 0, malformedVimPattern("quantifier without an atom")
		}
		b.out.WriteByte('*')
		return true, 0, nil
	case '^':
		b.out.WriteRune(r)
		return false, 0, nil
	case '$':
		b.out.WriteString(`\r?$`)
		b.trimCRBeforeEnd = true
		return false, 0, nil
	case '[':
		class, consumed, err := parseVimClass(b.runes, i)
		if err != nil {
			return false, 0, err
		}
		b.out.WriteString(class)
		b.markClassUpper(i, consumed)
		return true, consumed, nil
	default:
		b.literal(r)
		return true, 0, nil
	}
}

func (b *vimPatternBuilder) veryMagicRune(i int) (bool, int, error) {
	r := b.runes[i]
	switch r {
	case '.':
		b.out.WriteByte('.')
		return true, 0, nil
	case '*', '+', '?':
		if !b.canQuantify {
			return false, 0, malformedVimPattern("quantifier without an atom")
		}
		b.out.WriteRune(r)
		return true, 0, nil
	case '^':
		b.out.WriteRune(r)
		return false, 0, nil
	case '$':
		b.out.WriteString(`\r?$`)
		b.trimCRBeforeEnd = true
		return false, 0, nil
	case '|':
		b.out.WriteByte('|')
		return false, 0, nil
	case '(':
		b.groups++
		b.groupDepth++
		b.captureGroups = append(b.captureGroups, b.groups)
		b.out.WriteByte('(')
		return false, 0, nil
	case ')':
		if b.groupDepth == 0 {
			return false, 0, malformedVimPattern("unmatched group close")
		}
		b.groupDepth--
		b.out.WriteByte(')')
		return true, 0, nil
	case '{':
		if !b.canQuantify {
			return false, 0, malformedVimPattern("counted quantifier without an atom")
		}
		quant, consumed, err := parseVimCount(b.runes, i)
		if err != nil {
			return false, 0, err
		}
		b.out.WriteString(quant)
		return true, consumed, nil
	case '[':
		class, consumed, err := parseVimClass(b.runes, i)
		if err != nil {
			return false, 0, err
		}
		b.out.WriteString(class)
		b.markClassUpper(i, consumed)
		return true, consumed, nil
	default:
		b.literal(r)
		return true, 0, nil
	}
}

func (b *vimPatternBuilder) literal(r rune) {
	if unicode.IsUpper(r) {
		b.hasUpper = true
	}
	b.out.WriteString(regexp.QuoteMeta(string(r)))
}

func (b *vimPatternBuilder) markClassUpper(start, consumed int) {
	end := min(len(b.runes), start+consumed+1)
	escaped := false
	for _, r := range b.runes[start+1 : end] {
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if unicode.IsUpper(r) {
			b.hasUpper = true
			return
		}
	}
}

func vimClassEscape(r rune) string {
	switch r {
	case 'w':
		return `[\p{L}\p{N}\p{M}_]`
	case 'W':
		return `[^\p{L}\p{N}\p{M}_]`
	case 'a':
		return `\p{L}`
	case 'l':
		return `\p{Ll}`
	case 'u':
		return `\p{Lu}`
	default:
		return `\` + string(r)
	}
}

func parseVimCount(runes []rune, start int) (string, int, error) {
	end := start + 1
	for end < len(runes) && runes[end] != '}' {
		end++
	}
	if end >= len(runes) {
		return "", 0, malformedVimPattern("unclosed counted quantifier")
	}
	body := string(runes[start+1 : end])
	parts := strings.Split(body, ",")
	if len(parts) > 2 || body == "" {
		return "", 0, malformedVimPattern("invalid counted quantifier")
	}
	for _, part := range parts {
		if part == "" {
			continue
		}
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 || value > 1000 {
			return "", 0, malformedVimPattern("invalid counted quantifier")
		}
	}
	if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
		low, _ := strconv.Atoi(parts[0])
		high, _ := strconv.Atoi(parts[1])
		if low > high {
			return "", 0, malformedVimPattern("counted quantifier minimum exceeds maximum")
		}
	}
	return "{" + body + "}", end - start, nil
}

func parseVimClass(runes []rune, start int) (string, int, error) {
	end := start + 1
	escaped := false
	for end < len(runes) {
		if !escaped && runes[end] == ']' && end > start+1 {
			break
		}
		if !escaped && runes[end] == '\\' {
			escaped = true
		} else {
			escaped = false
		}
		end++
	}
	if end >= len(runes) {
		return "", 0, malformedVimPattern("unclosed character class")
	}
	var out strings.Builder
	out.WriteByte('[')
	for i := start + 1; i < end; i++ {
		r := runes[i]
		if r != '\\' {
			out.WriteRune(r)
			continue
		}
		if i+1 >= end {
			return "", 0, malformedVimPattern("trailing escape in character class")
		}
		x := runes[i+1]
		switch x {
		case 'a':
			out.WriteString(`\p{L}`)
		case 'l':
			out.WriteString(`\p{Ll}`)
		case 'u':
			out.WriteString(`\p{Lu}`)
		case 'w':
			out.WriteString(`\p{L}\p{N}\p{M}_`)
		case 'D', 'S', 'W':
			return "", 0, unsupportedVimPattern("negated class escape inside []")
		default:
			out.WriteByte('\\')
			out.WriteRune(x)
		}
		i++
	}
	out.WriteByte(']')
	return out.String(), end - start, nil
}

func splitTopLevelVimAlternatives(source string) []string {
	runes := []rune(source)
	branches := make([]string, 0, 1)
	depth := 0
	start := 0
	modePrefix := ""
	veryMagic := false
	for i := 0; i < len(runes); i++ {
		if runes[i] != '\\' || i+1 >= len(runes) {
			if veryMagic {
				switch runes[i] {
				case '(':
					depth++
				case ')':
					if depth > 0 {
						depth--
					}
				case '|':
					if depth == 0 {
						branches = append(branches, modePrefix+string(runes[start:i]))
						start = i + 1
						modePrefix = `\v`
					}
				}
			}
			continue
		}
		x := runes[i+1]
		switch x {
		case 'v':
			veryMagic = true
		case 'm', 'M', 'V':
			veryMagic = false
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case '|':
			if depth == 0 {
				branches = append(branches, modePrefix+string(runes[start:i]))
				start = i + 2
				modePrefix = ""
				if veryMagic {
					modePrefix = `\v`
				}
			}
		}
		i++
	}
	if len(branches) == 0 {
		return []string{source}
	}
	branches = append(branches, modePrefix+string(runes[start:]))
	return branches
}

func malformedVimPattern(detail string) error {
	return fmt.Errorf("invalid search pattern: %s", detail)
}

func unsupportedVimPattern(item string) error {
	return fmt.Errorf("%s: %s", unsupportedVimPatternItem, item)
}

func (p *vimPattern) findMatches(text string, withCaptures bool) []vimPatternMatch {
	if p == nil || text == "" {
		return nil
	}
	return p.matchText(text, withCaptures)
}

// findMatchesInLine retains zero-width matches on an empty logical line, which
// substitutions need for anchors such as ^ and $, without changing the
// existing empty-text behavior of ordinary editor search.
func (p *vimPattern) findMatchesInLine(text string, withCaptures bool) []vimPatternMatch {
	if p == nil {
		return nil
	}
	return p.matchText(text, withCaptures)
}

func (p *vimPattern) matchText(text string, withCaptures bool) []vimPatternMatch {
	candidates := make([]vimPatternMatchInternal, 0)
	for variantIndex, variant := range p.variants {
		for _, indexes := range variant.regex.FindAllStringSubmatchIndex(text, -1) {
			if !validVimPatternMatch(text, indexes, variant, p.wholeWord, p.wholeClass) {
				continue
			}
			candidate := vimPatternMatchInternal{indexes: indexes, variantSpec: variant, variant: variantIndex}
			// Variant index is retained through the stable sort below. A lower
			// branch wins when alternatives start at the same source offset.
			candidates = append(candidates, candidate)
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].indexes[0] != candidates[j].indexes[0] {
			return candidates[i].indexes[0] < candidates[j].indexes[0]
		}
		if candidates[i].variant != candidates[j].variant {
			return candidates[i].variant < candidates[j].variant
		}
		return candidates[i].indexes[1] > candidates[j].indexes[1]
	})
	selected := candidates[:0]
	lastEnd := -1
	for _, candidate := range candidates {
		if candidate.indexes[0] < lastEnd {
			continue
		}
		selected = append(selected, candidate)
		lastEnd = candidate.indexes[1]
		if lastEnd == candidate.indexes[0] {
			lastEnd++
		}
	}
	cursor := runeOffsetCursor{text: text}
	result := make([]vimPatternMatch, len(selected))
	for i := range selected {
		result[i] = makeVimPatternMatch(text, selected[i].indexes, selected[i].variantSpec, withCaptures, &cursor)
	}
	return result
}

type vimPatternMatchInternal struct {
	indexes     []int
	variantSpec vimPatternVariant
	variant     int
}

func validVimPatternMatch(text string, indexes []int, variant vimPatternVariant, wholeWord bool, wholeClass int) bool {
	if len(indexes) < 2 || indexes[0] < 0 || indexes[1] < 0 {
		return false
	}
	if wholeWord && !stringWordBoundaryClass(text, indexes[0], indexes[1], wholeClass) {
		return false
	}
	for _, marker := range variant.boundaryGroups {
		index := marker.group * 2
		if index+1 >= len(indexes) || indexes[index] < 0 {
			// A marker inside a nonparticipating alternation branch has no
			// boundary to validate; another participating marker on the chosen
			// branch still enforces the boundary.
			continue
		}
		pos := indexes[index]
		if marker.left {
			if !isVimKeywordStart(text, pos) {
				return false
			}
		} else if !isVimKeywordEnd(text, pos) {
			return false
		}
	}
	return true
}

func stringWordBoundary(text string, start, end int) bool {
	return stringWordBoundaryClass(text, start, end, 1)
}

func stringWordBoundaryClass(text string, start, end, class int) bool {
	left := runeBefore(text, start)
	right := runeAt(text, end)
	return (left < 0 || wordClass(left) != class) && (right < 0 || wordClass(right) != class)
}

func isVimKeywordStart(text string, bytePos int) bool {
	return !isKeywordRune(runeBefore(text, bytePos)) && isKeywordRune(runeAt(text, bytePos))
}

func isVimKeywordEnd(text string, bytePos int) bool {
	return isKeywordRune(runeBefore(text, bytePos)) && !isKeywordRune(runeAt(text, bytePos))
}

func isKeywordRune(r rune) bool {
	return r >= 0 && wordClass(r) == 1
}

func runeBefore(text string, bytePos int) rune {
	if bytePos <= 0 {
		return -1
	}
	r, _ := utf8.DecodeLastRuneInString(text[:bytePos])
	return r
}

func runeAt(text string, bytePos int) rune {
	if bytePos >= len(text) {
		return -1
	}
	r, _ := utf8.DecodeRuneInString(text[bytePos:])
	return r
}

func makeVimPatternMatch(text string, indexes []int, variant vimPatternVariant, withCaptures bool, cursor *runeOffsetCursor) vimPatternMatch {
	start, end := indexes[0], indexes[1]
	endMarked := false
	for _, group := range variant.startGroups {
		index := group * 2
		if index+1 < len(indexes) && indexes[index] >= 0 && indexes[index+1] >= 0 {
			start = indexes[index]
		}
	}
	for _, group := range variant.endGroups {
		index := group * 2
		if index+1 < len(indexes) && indexes[index] >= 0 && indexes[index+1] >= 0 {
			end = indexes[index]
			endMarked = true
		}
	}
	if start < 0 || end < start || end > len(text) {
		// A malformed marker range should never escape the RE2 result, but
		// retaining the raw range is safer than slicing with invalid offsets.
		start, end = indexes[0], indexes[1]
		endMarked = false
	}
	if variant.trimCRBeforeEnd && !endMarked && end > start && end <= len(text) && text[end-1] == '\r' {
		end--
	}
	m := vimPatternMatch{searchMatch: cursor.searchMatch(text, start, end)}
	if !withCaptures {
		return m
	}
	m.Captures = make([]vimPatternCapture, variant.totalCaptures)
	for i, group := range variant.captureGroups {
		index := group * 2
		if index+1 >= len(indexes) || indexes[index] < 0 || indexes[index+1] < 0 {
			continue
		}
		m.Captures[variant.captureStart+i] = vimPatternCapture{searchMatch: stringSearchMatch(text, indexes[index], indexes[index+1]), Found: true}
	}
	return m
}

type runeOffsetCursor struct {
	text         string
	bytePosition int
	runePosition int
}

func (c *runeOffsetCursor) offset(bytePosition int) int {
	if bytePosition < c.bytePosition {
		return utf8.RuneCountInString(c.text[:bytePosition])
	}
	for c.bytePosition < bytePosition {
		_, size := utf8.DecodeRuneInString(c.text[c.bytePosition:])
		if size == 0 {
			break
		}
		c.bytePosition += size
		c.runePosition++
	}
	return c.runePosition
}

func (c *runeOffsetCursor) searchMatch(text string, byteStart, byteEnd int) searchMatch {
	return searchMatch{
		Start:     c.offset(byteStart),
		End:       c.offset(byteEnd),
		ByteStart: byteStart,
		ByteEnd:   byteEnd,
	}
}

func stringSearchMatch(text string, byteStart, byteEnd int) searchMatch {
	return searchMatch{
		Start:     utf8.RuneCountInString(text[:byteStart]),
		End:       utf8.RuneCountInString(text[:byteEnd]),
		ByteStart: byteStart,
		ByteEnd:   byteEnd,
	}
}
