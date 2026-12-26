package workspace

import (
	"cmp"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn-app/engine"
)

const (
	minSimilarity  = 0.6
	maxSimilarKeys = 5
)

// similarity compares two texts, from 0 for nothing in common to 1 for the same.
// It is 1 minus the edit distance divided by the longer length, in runes. Use a
// pattern to compare a text with many others.
func similarity(a, b string) float64 {
	symbols := make(alphabet)
	return symbols.pattern(a).similarity(symbols.encode(b), 0)
}

// symbol numbers the runes that patterns contain, from 1. 0 is any other rune.
type symbol int32

type alphabet map[rune]symbol

// pattern is a text prepared to be compared with others.
type pattern struct {
	length int // In runes.
	words  int
	// masks holds the positions of each symbol, words for each one. Symbols that the
	// alphabet got later have none.
	masks []uint64
}

// add numbers the runes of text and returns how many it has.
func (a alphabet) add(text string) (length int) {
	for _, r := range text {
		if _, ok := a[r]; !ok {
			a[r] = symbol(len(a) + 1)
		}
		length++
	}
	return length
}

// words is how many hold a bit for each rune of a text.
func words(length int) int { return (length + 63) / 64 }

// pattern adds text and prepares it. It is safe for concurrent use with texts that
// were added before.
func (a alphabet) pattern(text string) *pattern {
	runes := []rune(text)
	a.add(text)
	p := &pattern{length: len(runes), words: words(len(runes))}
	p.masks = make([]uint64, (len(a)+1)*p.words)
	for i, r := range runes {
		p.masks[int(a[r])*p.words+i/64] |= 1 << (i % 64)
	}
	return p
}

// encode prepares a text to be compared with the patterns made so far.
func (a alphabet) encode(text string) []symbol {
	symbols := make([]symbol, 0, len(text))
	for _, r := range text {
		symbols = append(symbols, a[r])
	}
	return symbols
}

// similarity is exact from minimum on. Below, it is only certain to be lower.
func (p *pattern) similarity(text []symbol, minimum float64) float64 {
	longer := max(p.length, len(text))
	if longer == 0 {
		return 1
	}
	// One more than needed, so that rounding cannot exclude a text.
	limit := int((1-minimum)*float64(longer)) + 1
	return 1 - float64(p.distance(text, limit))/float64(longer)
}

// distance counts the runes to insert, delete or replace to get from the pattern to
// text. It gives up with a number above limit as soon as it takes more than that.
//
// This is the bit-parallel algorithm of Myers (1999) with blocks as by Hyyrö (2003).
// The usual table has a column of distances for each start of text. Neighbours in it
// differ by at most 1, so two bits for each hold a column: whether a distance is
// higher or lower than the one above it.
func (p *pattern) distance(text []symbol, limit int) int {
	if difference := max(p.length, len(text)) - min(p.length, len(text)); difference > limit {
		return difference
	}
	if p.length == 0 {
		return len(text)
	}
	// On the stack for most keys. In the pattern, processors that compare different
	// ones would wait for each other's memory.
	var short [8]uint64
	column := short[:]
	if 2*p.words > len(short) {
		column = make([]uint64, 2*p.words)
	}
	higher, lower := column[:p.words], column[p.words:2*p.words]
	for i := range higher {
		higher[i], lower[i] = ^uint64(0), 0
	}
	last, end := p.words-1, (p.length-1)%64
	distance := p.length // The lowest one of the column.
	for i, s := range text {
		var masks []uint64 // None for a symbol newer than the pattern.
		if at := int(s) * p.words; at < len(p.masks) {
			masks = p.masks[at : at+p.words]
		}
		// How the distance above the block differs from the column before.
		up, down := uint64(1), uint64(0)
		for b := range higher {
			var equal uint64
			if masks != nil {
				equal = masks[b]
			}
			vertical := equal | lower[b]
			equal |= down
			horizontal := (((equal & higher[b]) + higher[b]) ^ higher[b]) | equal
			ups := lower[b] | ^(horizontal | higher[b])
			downs := higher[b] & horizontal
			if b == last {
				distance += int(ups>>end&1) - int(downs>>end&1)
			}
			nextUp, nextDown := ups>>63, downs>>63
			ups, downs = ups<<1|up, downs<<1|down
			higher[b], lower[b] = downs|^(vertical|ups), ups&vertical
			up, down = nextUp, nextDown
		}
		// Each rune that is left lowers it by at most 1.
		if least := distance - (len(text) - i - 1); least > limit {
			return least
		}
	}
	return distance
}

// similarKeys returns the keys that key may be a misspelling of, best first,
// without regard to case. One that only links name may be misspelt itself.
func (w *Workspace) similarKeys(key engine.Key) []engine.Key {
	type match struct {
		key   engine.Key
		score float64
	}
	var matches []match
	symbols := make(alphabet)
	wanted := symbols.pattern(strings.ToLower(string(key)))
	for _, row := range w.keyIndex().rows {
		if !w.confirmed(row.Key) {
			continue
		}
		known := symbols.encode(strings.ToLower(string(row.Key)))
		if score := wanted.similarity(known, minSimilarity); score >= minSimilarity {
			matches = append(matches, match{row.Key, score})
		}
	}
	slices.SortStableFunc(matches, func(a, b match) int { return cmp.Compare(b.score, a.score) })
	var keys []engine.Key
	for _, m := range matches[:min(len(matches), maxSimilarKeys)] {
		keys = append(keys, m.key)
	}
	return keys
}
