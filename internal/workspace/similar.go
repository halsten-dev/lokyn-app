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
// It is 1 minus the edit distance divided by the longer length, in runes.
func similarity(a, b string) float64 {
	from, to := []rune(a), []rune(b)
	return runeSimilarity(from, to, max(len(from), len(to)))
}

// runeSimilarity is exact up to limit edits. Beyond, it is only certain to be lower
// than for limit edits.
func runeSimilarity(a, b []rune, limit int) float64 {
	longer := max(len(a), len(b))
	if longer == 0 {
		return 1
	}
	return 1 - float64(editDistance(a, b, limit))/float64(longer)
}

// editDistance counts the runes to insert, delete or replace to get from a to b. It
// gives up with a number above limit as soon as it takes more than that.
func editDistance(a, b []rune, limit int) int {
	for len(a) > 0 && len(b) > 0 && a[0] == b[0] {
		a, b = a[1:], b[1:]
	}
	for len(a) > 0 && len(b) > 0 && a[len(a)-1] == b[len(b)-1] {
		a, b = a[:len(a)-1], b[:len(b)-1]
	}
	if difference := max(len(a), len(b)) - min(len(a), len(b)); difference > limit {
		return difference
	}
	row := make([]int, len(b)+1) // Distances from the runes of a so far to each start of b.
	for j := range row {
		row[j] = j
	}
	for i, r := range a {
		// Further from the diagonal, every distance is above limit.
		from, to := max(0, i-limit), min(len(b), i+limit+1)
		diagonal := row[from]
		row[from] = limit + 1
		if from == 0 {
			row[from] = i + 1
		}
		lowest := row[from]
		for j := from; j < to; j++ {
			distance := diagonal
			if r != b[j] {
				distance = 1 + min(diagonal, row[j], row[j+1])
			}
			diagonal, row[j+1] = row[j+1], distance
			lowest = min(lowest, distance)
		}
		if lowest > limit {
			return lowest
		}
	}
	return row[len(b)]
}

// similarKeys returns the keys that key may be a misspelling of, best first,
// without regard to case. One that only links name may be misspelt itself.
func (w *Workspace) similarKeys(key engine.Key) []engine.Key {
	type match struct {
		key   engine.Key
		score float64
	}
	var matches []match
	wanted := []rune(strings.ToLower(string(key)))
	for _, row := range w.keyIndex().rows {
		if !w.confirmed(row.Key) {
			continue
		}
		known := []rune(strings.ToLower(string(row.Key)))
		// One more than needed, so that rounding cannot exclude a key.
		limit := int((1-minSimilarity)*float64(max(len(wanted), len(known)))) + 1
		if score := runeSimilarity(wanted, known, limit); score >= minSimilarity {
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
