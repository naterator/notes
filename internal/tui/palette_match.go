//go:build !plan9

package tui

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// paletteMatchItem is deliberately independent of commandItem. The command
// palette will eventually add notes, tags and headings beside commands, but
// the matcher should only need a stable key, display text and deterministic
// tie-break metadata.
type paletteMatchItem struct {
	Key    string
	Text   string
	Group  int
	Recent int // lower values are more recently used
	Order  int // source order, used as the final stable tie-break
	// RankTier optionally overrides the matcher tier for an alias. Zero uses
	// the matcher's exact/prefix/fuzzy tier; positive values are explicit
	// prefix (1) or fuzzy (2) tiers. The zero value is therefore safe for
	// callers building items incrementally.
	RankTier int
}

type fuzzyMatchResult struct {
	Score     int
	Positions []int // rune indexes in the original candidate, never byte offsets
	Tier      int   // 0 exact, 1 prefix, 2 fuzzy
}

type paletteMatchResult struct {
	Item      paletteMatchItem
	Score     int
	Positions []int
	Tier      int
}

type fuzzyPath struct {
	score     int
	positions []int
	valid     bool
}

func foldedRunes(value string) []rune {
	runes := []rune(value)
	for i, r := range runes {
		runes[i] = unicode.ToLower(r)
	}
	return runes
}

func paletteWordStart(candidate []rune, index int) bool {
	return index == 0 || candidate[index-1] == ' ' || candidate[index-1] == '/' ||
		candidate[index-1] == '-' || candidate[index-1] == '_'
}

func betterFuzzyPath(candidate, current fuzzyPath) bool {
	if !candidate.valid {
		return false
	}
	if !current.valid || candidate.score > current.score {
		return true
	}
	if candidate.score < current.score {
		return false
	}
	return slices.Compare(candidate.positions, current.positions) < 0
}

// fuzzyMatch scores an ordered, case-insensitive subsequence. Prefixes and
// word starts receive strong bonuses, consecutive characters receive a run
// bonus, and gaps are penalized. Dynamic programming chooses the best path so
// a later word start can beat an early incidental character. Returned
// positions are rune indexes in candidate, suitable for Unicode highlighting.
func fuzzyMatch(query, candidate string) (fuzzyMatchResult, bool) {
	queryRunes := foldedRunes(strings.TrimSpace(query))
	candidateRunes := foldedRunes(candidate)
	if len(queryRunes) == 0 {
		return fuzzyMatchResult{Score: 0, Tier: 2}, true
	}
	if len(candidateRunes) == 0 || len(queryRunes) > len(candidateRunes) {
		return fuzzyMatchResult{}, false
	}

	paths := make([][]fuzzyPath, len(queryRunes))
	for i := range paths {
		paths[i] = make([]fuzzyPath, len(candidateRunes))
	}
	for j, candidateRune := range candidateRunes {
		if candidateRune != queryRunes[0] {
			continue
		}
		score := 100 - j*3
		if j == 0 {
			score += 300
		}
		if paletteWordStart(candidateRunes, j) {
			score += 125
		}
		paths[0][j] = fuzzyPath{score: score, positions: []int{j}, valid: true}
	}

	for i := 1; i < len(queryRunes); i++ {
		for j, candidateRune := range candidateRunes {
			if candidateRune != queryRunes[i] {
				continue
			}
			var best fuzzyPath
			for previous := 0; previous < j; previous++ {
				prior := paths[i-1][previous]
				if !prior.valid {
					continue
				}
				gap := j - previous - 1
				score := prior.score + 100 - min(gap*9, 90)
				if gap == 0 {
					score += 85
				}
				if paletteWordStart(candidateRunes, j) {
					score += 125
				}
				path := fuzzyPath{score: score, positions: append(slices.Clone(prior.positions), j), valid: true}
				if betterFuzzyPath(path, best) {
					best = path
				}
			}
			paths[i][j] = best
		}
	}

	var best fuzzyPath
	for _, path := range paths[len(paths)-1] {
		if betterFuzzyPath(path, best) {
			best = path
		}
	}
	if !best.valid {
		return fuzzyMatchResult{}, false
	}

	tier := 2
	foldedQuery := string(queryRunes)
	foldedCandidate := string(candidateRunes)
	if foldedQuery == foldedCandidate {
		tier = 0
	} else if strings.HasPrefix(foldedCandidate, foldedQuery) {
		tier = 1
	}
	return fuzzyMatchResult{Score: best.score, Positions: best.positions, Tier: tier}, true
}

// rankPaletteMatches applies the palette's deterministic ordering around the
// pure matcher: exact/prefix tiers first, then fuzzy score, recent use, group,
// source order and finally the stable key/text pair.
func rankPaletteMatches(query string, items []paletteMatchItem) []paletteMatchResult {
	foldedQuery := foldedRunes(strings.TrimSpace(query))
	results := make([]paletteMatchResult, 0, len(items))
	for _, item := range items {
		score, tier, ok := fuzzyMatchScoreRunes(foldedQuery, item.Text)
		if !ok {
			continue
		}
		if item.RankTier > 0 {
			tier = item.RankTier
		}
		results = append(results, paletteMatchResult{
			Item: item, Score: score, Tier: tier,
		})
	}
	slices.SortStableFunc(results, func(a, b paletteMatchResult) int {
		if a.Tier != b.Tier {
			return a.Tier - b.Tier
		}
		if a.Score != b.Score {
			return b.Score - a.Score
		}
		if a.Item.Recent != b.Item.Recent {
			return a.Item.Recent - b.Item.Recent
		}
		if a.Item.Group != b.Item.Group {
			return a.Item.Group - b.Item.Group
		}
		if a.Item.Order != b.Item.Order {
			return a.Item.Order - b.Item.Order
		}
		if a.Item.Key != b.Item.Key {
			return strings.Compare(a.Item.Key, b.Item.Key)
		}
		return strings.Compare(a.Item.Text, b.Item.Text)
	})
	return results
}

// fuzzyMatchScoreRunes is the allocation-light matcher used by large result
// lists such as the help index. The interactive palette uses fuzzyMatch below
// when it needs highlight positions; ranking does not, so retaining a path for
// every candidate would spend most of the keystroke budget on dead state.
func fuzzyMatchScoreRunes(query []rune, candidate string) (score, tier int, ok bool) {
	if len(query) == 0 {
		return 0, 2, true
	}
	var candidateBuf [128]rune
	candidateRunes := candidateBuf[:0]
	if utf8.RuneCountInString(candidate) > len(candidateBuf) {
		candidateRunes = make([]rune, 0, utf8.RuneCountInString(candidate))
	}
	for _, r := range candidate {
		candidateRunes = append(candidateRunes, unicode.ToLower(r))
	}
	if len(candidateRunes) == 0 || len(query) > len(candidateRunes) {
		return 0, 0, false
	}

	var previousBuf, currentBuf [128]int
	var previous, current []int
	if len(candidateRunes) > len(previousBuf) {
		previous = make([]int, len(candidateRunes))
		current = make([]int, len(candidateRunes))
	} else {
		previous = previousBuf[:len(candidateRunes)]
		current = currentBuf[:len(candidateRunes)]
	}
	const unreachable = -1 << 30
	for i := range previous {
		previous[i] = unreachable
	}
	for j, candidateRune := range candidateRunes {
		if candidateRune != query[0] {
			continue
		}
		value := 100 - j*3
		if j == 0 {
			value += 300
		}
		if paletteWordStart(candidateRunes, j) {
			value += 125
		}
		previous[j] = value
	}
	for i := 1; i < len(query); i++ {
		for j := range current {
			current[j] = unreachable
		}
		for j, candidateRune := range candidateRunes {
			if candidateRune != query[i] {
				continue
			}
			best := unreachable
			for prior := 0; prior < j; prior++ {
				if previous[prior] == unreachable {
					continue
				}
				gap := j - prior - 1
				value := previous[prior] + 100 - min(gap*9, 90)
				if gap == 0 {
					value += 85
				}
				if paletteWordStart(candidateRunes, j) {
					value += 125
				}
				if value > best {
					best = value
				}
			}
			current[j] = best
		}
		previous, current = current, previous
	}
	score = unreachable
	for _, value := range previous {
		if value > score {
			score = value
		}
	}
	if score == unreachable {
		return 0, 0, false
	}
	tier = 2
	if len(query) == len(candidateRunes) {
		exact := true
		for i := range query {
			if query[i] != candidateRunes[i] {
				exact = false
				break
			}
		}
		if exact {
			tier = 0
			return score, tier, true
		}
	}
	if len(query) <= len(candidateRunes) {
		prefix := true
		for i := range query {
			if query[i] != candidateRunes[i] {
				prefix = false
				break
			}
		}
		if prefix {
			tier = 1
		}
	}
	return score, tier, true
}
