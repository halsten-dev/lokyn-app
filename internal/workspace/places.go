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

// placeChanges tells how the places that name each key changed from scan to scan,
// since the project was opened. Scans are numbered from 1.
type placeChanges struct {
	scans int
	// left holds the last scan that found a key at a place where it no longer is.
	left map[engine.Key]map[place]int
	// entered holds the scan that first found a key at a place where it still is,
	// unless that was the first scan.
	entered map[place]map[engine.Key]int
}

type placedKey struct {
	place place
	key   engine.Key
}

func placedKeys(found *engine.ScanResult) map[placedKey]bool {
	placed := make(map[placedKey]bool, len(found.Keys))
	for _, key := range found.Keys {
		for _, use := range key.Uses {
			placed[placedKey{placeOf(use), key.Key}] = true
		}
	}
	return placed
}

// add records a scan that follows another one, nil for the first, and reports
// whether a key entered or left a place.
func (c *placeChanges) add(before, after *engine.ScanResult) bool {
	c.scans++
	if before == nil {
		return false
	}
	changed := false
	old, now := placedKeys(before), placedKeys(after)
	for p := range old {
		if !now[p] {
			changed = true
			setIn(&c.left, p.key, p.place, c.scans-1)
			deleteIn(c.entered, p.place, p.key)
		}
	}
	for p := range now {
		if !old[p] {
			changed = true
			setIn(&c.entered, p.place, p.key, c.scans)
			deleteIn(c.left, p.key, p.place)
		}
	}
	return changed
}

func setIn[A, B comparable](m *map[A]map[B]int, a A, b B, value int) {
	if *m == nil {
		*m = make(map[A]map[B]int)
	}
	if (*m)[a] == nil {
		(*m)[a] = make(map[B]int)
	}
	(*m)[a][b] = value
}

func deleteIn[A, B comparable](m map[A]map[B]int, a A, b B) {
	delete(m[a], b)
	if len(m[a]) == 0 {
		delete(m, a)
	}
}

// replacements returns the keys that entered a place after key was last there. One
// that was there beside it is not among them.
func (c *placeChanges) replacements(key engine.Key) map[engine.Key]bool {
	found := make(map[engine.Key]bool)
	for p, last := range c.left[key] {
		for other, first := range c.entered[p] {
			if first > last {
				found[other] = true
			}
		}
	}
	return found
}
