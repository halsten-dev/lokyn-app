package workspace

import (
	"cmp"
	"maps"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/halsten-dev/lokyn-app/engine"
)

const (
	// minRenameSimilarity is for keys of at least minRenameLength runes: in a short
	// one, a single letter can make another word.
	minRenameSimilarity = 0.85
	minRenameLength     = 8
	// minReplacedSimilarity is for a key that took the place of the other one.
	minReplacedSimilarity = 0.5
	// maxRenameWork limits the comparisons to a fraction of a second. It counts the
	// steps of pattern.distance: one for each word of the pattern and rune of the
	// text. Above it, only keys that took the place of another one are compared, and
	// none if that is too much as well.
	maxRenameWork = 200_000_000
)

// Rename is a new key that an unused one seems to have been renamed to.
type Rename struct {
	Old, New engine.Key
	// Uncertain means that some expressions are unresolved or to review: one of them
	// may still need Old.
	Uncertain bool
}

// renames holds the suggestions for some keys. The texts of the keys do not matter,
// so that typing does not compare all of them again.
type renames struct {
	index    *index // The last one that the keys were taken from.
	old, new []renameKey
	pairs    []renamePair
}

type renameKey struct {
	key    engine.Key
	plural bool
}

// Renames returns the likely renames, sorted by the old key, with each key in one at
// most. There are none after an incomplete scan, since the old keys may be in a file
// that could not be read. Nothing is renamed until the user confirms it.
//
// Comparing many keys takes long, so nothing waits for it: it uses copies, and starts
// again if an edit or a scan has made its result outdated.
func (w *Workspace) Renames() []Rename {
	for {
		w.mu.Lock()
		next := w.nextRenames()
		if next == nil {
			var all []Rename
			for _, pair := range w.renames.pairs {
				all = append(all, Rename{Old: pair.old, New: pair.new, Uncertain: w.usages().undecided > 0})
			}
			w.mu.Unlock()
			return all
		}
		search, round := w.renameSearch(next.old, next.new), w.renameRound
		w.mu.Unlock()

		if w.matching != nil {
			w.matching()
		}
		next.pairs = search.match()

		w.mu.Lock()
		if w.renameRound == round {
			w.renames = next // It fits these keys. The next turn checks whether they are still the ones.
		}
		w.mu.Unlock()
	}
}

// renamePairs is for operations that hold the lock and need the renames now.
func (w *Workspace) renamePairs() []renamePair {
	if next := w.nextRenames(); next != nil {
		next.pairs = w.renameSearch(next.old, next.new).match()
		w.renames = next
	}
	return w.renames.pairs
}

// forgetRenames is to be called when places or dismissed changes.
func (w *Workspace) forgetRenames() {
	w.renames = nil
	w.renameRound++
}

// nextRenames returns the keys to compare, without the pairs, or nil if w.renames is up
// to date.
func (w *Workspace) nextRenames() *renames {
	x := w.keyIndex()
	if w.renames != nil && w.renames.index == x {
		return nil
	}
	next := &renames{index: x}
	for _, row := range x.rows {
		switch {
		case w.canRenameFrom(row):
			next.old = append(next.old, renameKey{row.Key, row.Plural})
		case w.canRenameTo(row):
			next.new = append(next.new, renameKey{row.Key, row.Plural})
		}
	}
	if w.renames != nil && slices.Equal(w.renames.old, next.old) && slices.Equal(w.renames.new, next.new) {
		w.renames.index = x
		return nil
	}
	return next
}

// canRenameFrom reports whether a key has text to move and is certainly unused.
func (w *Workspace) canRenameFrom(row KeyRow) bool {
	if !row.Unused || len(w.found.Broken) > 0 || !w.current.keys[row.Key].hasText() {
		return false
	}
	hasSingular, hasPlural := w.storedTypes(row.Key)
	return !hasSingular || !hasPlural
}

// canRenameTo reports whether a key is new in the code itself, rather than only in a
// link, and has no text to lose.
func (w *Workspace) canRenameTo(row KeyRow) bool {
	return row.New && w.canTakeTexts(row)
}

func (w *Workspace) canTakeTexts(row KeyRow) bool {
	used := w.usages().keys[row.Key]
	return used != nil && used.literal && !row.Problem &&
		!w.current.keys[row.Key].hasTextOtherThan(string(row.Key))
}

// hasTextOtherThan reports whether e, which may be nil, has any text but this one.
func (e *entry) hasTextOtherThan(text string) bool {
	if e == nil {
		return false
	}
	other := func(t string) bool { return t != "" && t != text }
	for _, t := range e.texts {
		if other(t.OneValue) || other(t.OtherValue) {
			return true
		}
		for _, extra := range t.Extra {
			if other(extra) {
				return true
			}
		}
	}
	return false
}

// bestMatch is the best partner that a key has so far.
type bestMatch struct {
	index    int
	score    float64
	replaced bool // At the same place, which decides between equal scores.
	tied     bool // Another one is as good, so nothing tells which is meant.
}

func (b *bestMatch) offer(index int, score float64, replaced bool) {
	order := cmp.Compare(score, b.score)
	if order == 0 && replaced != b.replaced {
		order = -1
		if replaced {
			order = 1
		}
	}
	switch order {
	case 1:
		*b = bestMatch{index: index, score: score, replaced: replaced}
	case 0:
		b.tied = true
	}
}

// merge adds the best match among other partners.
func (b *bestMatch) merge(other bestMatch) {
	if other.score == 0 {
		return
	}
	b.offer(other.index, other.score, other.replaced)
	if b.index == other.index { // It won.
		b.tied = other.tied
	}
}

// renameSearch is what match needs, apart from the workspace.
type renameSearch struct {
	old, new []renameKey
	// replacements holds, for each old key, the indexes of the new ones that took its
	// place, one list for each place.
	replacements [][][]int
	dismissed    map[renamePair]bool
}

func (w *Workspace) renameSearch(old, new []renameKey) renameSearch {
	s := renameSearch{old: old, new: new, replacements: make([][][]int, len(old)), dismissed: maps.Clone(w.dismissed)}
	finder := w.places.replacementsAmong(new)
	for i, key := range old {
		s.replacements[i] = finder.of(key.key)
	}
	return s
}

// match returns the pairs whose keys are each other's best match.
func (s renameSearch) match() []renamePair {
	old, new, replacements := s.old, s.new, s.replacements
	symbols := make(alphabet)
	oldWords, allWords := make([]int, len(old)), 0
	for i, key := range old {
		oldWords[i] = words(symbols.add(string(key.key)))
		allWords += oldWords[i]
	}
	texts, allRunes := make([][]symbol, len(new)), 0
	for j, key := range new {
		texts[j] = symbols.encode(string(key.key))
		allRunes += len(texts[j])
	}
	replacedWork := 0
	for i := range old {
		for _, list := range replacements[i] {
			for _, j := range list {
				replacedWork += oldWords[i] * len(texts[j])
			}
		}
	}
	onlyReplaced := allWords*allRunes > maxRenameWork
	if onlyReplaced && replacedWork > maxRenameWork {
		return nil
	}

	bestOld, bestNew := make([]bestMatch, len(new)), make([]bestMatch, len(old))
	// compare finds the best match of old[i] and offers it to those in best.
	compare := func(i int, replaced []bool, best []bestMatch) {
		// Made here and not kept: with a large alphabet, all of them take much memory.
		from := symbols.pattern(string(old[i].key))
		clear(replaced)
		for _, list := range replacements[i] {
			for _, j := range list {
				replaced[j] = true
			}
		}
		for j, to := range new {
			minimum := minRenameSimilarity
			if replaced[j] {
				minimum = minReplacedSimilarity
			} else if onlyReplaced || min(from.length, len(texts[j])) < minRenameLength {
				continue
			}
			if old[i].plural != to.plural {
				continue
			}
			// A pair that is worse than the best of both keys changes nothing.
			useful := max(minimum, min(bestNew[i].score, best[j].score))
			score := from.similarity(texts[j], useful)
			if score >= useful && !s.dismissed[renamePair{old[i].key, to.key}] {
				bestNew[i].offer(j, score, replaced[j])
				best[j].offer(i, score, replaced[j])
			}
		}
	}
	// On all processors, since renamePairs holds the lock meanwhile.
	var (
		workers sync.WaitGroup
		merging sync.Mutex
		next    atomic.Int64
	)
	for range min(runtime.GOMAXPROCS(0), len(old)) {
		workers.Go(func() {
			replaced, best := make([]bool, len(new)), make([]bestMatch, len(new))
			for i := int(next.Add(1)) - 1; i < len(old); i = int(next.Add(1)) - 1 {
				if !onlyReplaced || len(replacements[i]) > 0 {
					compare(i, replaced, best)
				}
			}
			merging.Lock()
			defer merging.Unlock()
			for j := range best {
				bestOld[j].merge(best[j])
			}
		})
	}
	workers.Wait()

	var pairs []renamePair
	for i, to := range bestNew {
		if to.score == 0 || to.tied {
			continue
		}
		if from := bestOld[to.index]; from.index == i && !from.tied {
			pairs = append(pairs, renamePair{old[i].key, new[to.index].key})
		}
	}
	return pairs
}
