package workspace

import (
	"strings"

	"github.com/halsten-dev/lokyn-app/engine"
)

// place is a file and the blocks around some code in it.
type place string

func placeOf(l engine.Location) place {
	return place(l.File + "\x00" + strings.Join(l.Context, "\x00"))
}

// placeKeys holds the keys that a scan found at a place. It is never changed.
type placeKeys struct{ keys map[engine.Key]bool }

// keyPlaces tells where the code names keys, and where it did before in the scans
// since the project was opened.
type keyPlaces struct {
	now map[place]*placeKeys
	// left holds, for each place where a key no longer is, all the keys that were
	// there when it last was.
	left map[engine.Key]map[place]*placeKeys
}

// add records a scan and reports whether something changed.
func (p *keyPlaces) add(found *engine.ScanResult) bool {
	next := make(map[place]*placeKeys)
	for _, key := range found.Keys {
		for _, use := range key.Uses {
			at := placeOf(use)
			if next[at] == nil {
				next[at] = &placeKeys{keys: make(map[engine.Key]bool)}
			}
			next[at].keys[key.Key] = true
		}
	}
	if p.left == nil {
		p.left = make(map[engine.Key]map[place]*placeKeys)
	}
	changed := false
	for at, before := range p.now {
		for key := range before.keys {
			if next[at] != nil && next[at].keys[key] {
				continue
			}
			changed = true
			if p.left[key] == nil {
				p.left[key] = make(map[place]*placeKeys)
			}
			p.left[key][at] = before
		}
	}
	for at, after := range next {
		for key := range after.keys {
			if p.now[at] != nil && p.now[at].keys[key] {
				continue
			}
			changed = true
			delete(p.left[key], at)
			if len(p.left[key]) == 0 {
				delete(p.left, key)
			}
		}
	}
	p.now = next
	return changed
}

// replacementFinder finds the keys that took the place of others.
type replacementFinder struct {
	places  *keyPlaces
	indexes map[engine.Key]int // Of the keys to look for.
	// known holds what replaced the keys of a place, which often are many.
	known map[replacedKeys][]int
}

type replacedKeys struct {
	at     place
	before *placeKeys
}

func (p *keyPlaces) replacementsAmong(keys []renameKey) *replacementFinder {
	f := &replacementFinder{places: p, indexes: make(map[engine.Key]int, len(keys)), known: make(map[replacedKeys][]int)}
	for i, key := range keys {
		f.indexes[key.key] = i
	}
	return f
}

// of returns the indexes of the keys that are now at a place where key was, one list
// for each place. One that was there beside it did not replace it, even if both were
// away in between, as when a file is missing for one scan.
func (f *replacementFinder) of(key engine.Key) [][]int {
	var lists [][]int
	for at, before := range f.places.left[key] {
		now := f.places.now[at]
		if now == nil {
			continue
		}
		id := replacedKeys{at, before}
		list, ok := f.known[id]
		if !ok {
			for other := range now.keys {
				if i, wanted := f.indexes[other]; wanted && !before.keys[other] {
					list = append(list, i)
				}
			}
			f.known[id] = list
		}
		if len(list) > 0 {
			lists = append(lists, list)
		}
	}
	return lists
}
