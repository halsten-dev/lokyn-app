package workspace

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

const (
	// minRenameSimilarity is for keys of at least minRenameLength runes: in a short
	// one, a single letter can make another word.
	minRenameSimilarity = 0.85
	minRenameLength     = 8
	// minReplacedSimilarity is for a key that took the place of the other one.
	minReplacedSimilarity = 0.5
	// maxRenamePairs keeps the comparison to a fraction of a second. With more, only
	// keys that took the place of another one are suggested.
	maxRenamePairs = 250_000
)

// Rename is a new key that an unused one seems to have been renamed to.
type Rename struct {
	Old, New engine.Key
	// Uncertain means that some expressions are unresolved or to review: one of them
	// may still need Old.
	Uncertain bool
}

type renamePair struct{ old, new engine.Key }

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
func (w *Workspace) Renames() []Rename {
	w.mu.Lock()
	defer w.mu.Unlock()
	var all []Rename
	for _, pair := range w.renamePairs() {
		all = append(all, Rename{Old: pair.old, New: pair.new, Uncertain: w.usages().undecided > 0})
	}
	return all
}

func (w *Workspace) renamePairs() []renamePair {
	x := w.keyIndex()
	if w.renames != nil && w.renames.index == x {
		return w.renames.pairs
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
		return w.renames.pairs
	}
	next.pairs = w.matchRenames(next.old, next.new)
	w.renames = next
	return next.pairs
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
	return row.New && !row.Problem && w.usages().keys[row.Key].literal &&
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

// matchRenames returns the pairs whose keys are each other's best match.
func (w *Workspace) matchRenames(old, new []renameKey) []renamePair {
	bestOld, bestNew := make([]bestMatch, len(new)), make([]bestMatch, len(old))
	newRunes := make([][]rune, len(new))
	for j := range new {
		newRunes[j] = []rune(string(new[j].key))
	}
	tooMany := len(old)*len(new) > maxRenamePairs
	for i, from := range old {
		fromRunes := []rune(string(from.key))
		replacements := w.places.replacements(from.key)
		if tooMany && len(replacements) == 0 {
			continue
		}
		for j, to := range new {
			if from.plural != to.plural {
				continue
			}
			replaced := replacements[to.key]
			minimum := minRenameSimilarity
			if replaced {
				minimum = minReplacedSimilarity
			} else if tooMany || min(len(fromRunes), len(newRunes[j])) < minRenameLength {
				continue
			}
			// A pair that is worse than the best of both keys changes nothing.
			useful := max(minimum, min(bestNew[i].score, bestOld[j].score))
			// One more than needed, so that rounding cannot exclude a pair.
			limit := int((1-useful)*float64(max(len(fromRunes), len(newRunes[j])))) + 1
			if score := runeSimilarity(fromRunes, newRunes[j], limit); score >= useful && !w.dismissed[renamePair{from.key, to.key}] {
				bestNew[i].offer(j, score, replaced)
				bestOld[j].offer(i, score, replaced)
			}
		}
	}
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

// ConfirmRename moves the translations of a suggested rename to the new key and
// replaces the old key in every stored link. In the main language, text that is the
// old key becomes the new one. If the suggestion no longer holds, nothing changes
// and the error is ErrRenameOutdated. It is allowed while removal is locked, since
// no text is lost.
func (w *Workspace) ConfirmRename(old, new engine.Key) error {
	return w.change(func() (bool, error) {
		pair := renamePair{old, new}
		if !slices.Contains(w.renamePairs(), pair) {
			return false, pair.outdated()
		}
		next := &state{keys: maps.Clone(w.current.keys), links: w.current.links.renamed(pair)}
		next.keys[new] = w.renamedEntry(pair)
		delete(next.keys, old)
		w.commitRename(next, pair)
		return true, nil
	})
}

func (p renamePair) outdated() error {
	return fmt.Errorf("renaming key %q to %q: %w; nothing was changed", p.old, p.new, ErrRenameOutdated)
}

// checkRename tells why a rename cannot be repeated, if so. Whether the keys are
// still similar or dismissed does not matter: the user confirmed it.
func (w *Workspace) checkRename(pair renamePair) error {
	from, _, hasOld := w.row(pair.old)
	to, _, hasNew := w.row(pair.new)
	if !hasOld || !hasNew || from.Plural != to.Plural || !w.canRenameFrom(from) || !w.canRenameTo(to) {
		return pair.outdated()
	}
	return nil
}

// renamedEntry returns what the new key holds after a rename.
func (w *Workspace) renamedEntry(pair renamePair) *entry {
	next := entry{}
	if e := w.current.keys[pair.new]; e != nil {
		next = *e
	}
	// What the new key has is at most its own name, which stays where the old key
	// has no text.
	own := next.texts
	next.texts = maps.Clone(own)
	if next.texts == nil {
		next.texts = make(map[engine.Lang]engine.Translation)
	}
	for lang, t := range w.current.keys[pair.old].texts {
		if !hasText(t) {
			if _, ok := own[lang]; ok {
				continue
			}
		}
		if len(w.project.ManagedLanguages) > 0 && lang == w.project.ManagedLanguages[0] {
			t = withKeyText(t, pair)
		}
		t.Key = pair.new
		if mine := own[lang]; mine.IsPlural == t.IsPlural {
			t.OneValue = cmp.Or(t.OneValue, mine.OneValue)
			t.OtherValue = cmp.Or(t.OtherValue, mine.OtherValue)
		}
		next.texts[lang] = t
	}
	return &next
}

// withKeyText replaces the forms that are the old key by the new key.
func withKeyText(t engine.Translation, pair renamePair) engine.Translation {
	replace := func(text string) string {
		if text == string(pair.old) {
			return string(pair.new)
		}
		return text
	}
	t.OneValue, t.OtherValue, t.Extra = replace(t.OneValue), replace(t.OtherValue), maps.Clone(t.Extra)
	for form, text := range t.Extra {
		t.Extra[form] = replace(text)
	}
	return t
}

// renamed returns l with the new key in place of the old one in every list, also of
// ignored expressions and those that are gone. The decisions stay the same.
func (l *links) renamed(pair renamePair) *links {
	next := l
	for v, keys := range l.keys {
		i := slices.Index(keys, pair.old)
		if i < 0 {
			continue
		}
		if next == l {
			next = &links{keys: maps.Clone(l.keys), ignored: l.ignored, fingerprints: l.fingerprints}
		}
		keys = slices.Clone(keys)
		if slices.Contains(keys, pair.new) {
			keys = slices.Delete(keys, i, i+1)
		} else {
			keys[i] = pair.new
		}
		next.keys[v] = keys
	}
	return next
}

// DismissRename drops a suggestion until the project is closed. This is no edit and
// cannot be undone. Another rename of these keys can be suggested instead.
func (w *Workspace) DismissRename(old, new engine.Key) {
	_ = w.change(func() (bool, error) {
		pair := renamePair{old, new}
		if w.dismissed[pair] {
			return false, nil
		}
		if w.dismissed == nil {
			w.dismissed = make(map[renamePair]bool)
		}
		w.dismissed[pair] = true
		w.renames = nil
		return true, nil
	})
}
