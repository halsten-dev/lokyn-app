package workspace

import (
	"maps"

	"github.com/halsten-dev/lokyn-app/engine"
)

// sameText reports whether two translations, which may be nil, hold the same. The
// type of one without text means nothing.
func sameText(a, b *engine.Translation) bool {
	hasA, hasB := a != nil && hasText(*a), b != nil && hasText(*b)
	if !hasA || !hasB {
		return hasA == hasB
	}
	return a.IsPlural == b.IsPlural && a.OneValue == b.OneValue && a.OtherValue == b.OtherValue &&
		maps.Equal(a.Extra, b.Extra)
}

// mergeText applies the edit that made mine of base to theirs, which the file holds
// now. Fields that the edit did not touch stay as they are in theirs; for those that
// both changed, the edit counts. Any of them can be nil.
func mergeText(base, mine, theirs *engine.Translation) *engine.Translation {
	if sameText(base, mine) {
		return theirs
	}
	// One without text has no type of its own, so it gets that of the others.
	hasMine, hasBase := mine != nil && hasText(*mine), base != nil && hasText(*base)
	var b, m, t engine.Translation
	if hasMine {
		m = *mine
	}
	if hasBase {
		b = *base
	} else {
		b.IsPlural = m.IsPlural
	}
	if !hasMine {
		m = engine.Translation{Key: b.Key, Lang: b.Lang, IsPlural: b.IsPlural}
	}
	if theirs != nil && hasText(*theirs) {
		t = *theirs
	} else {
		t.IsPlural = b.IsPlural
	}
	t.Key, t.Lang = m.Key, m.Lang

	if m.IsPlural != b.IsPlural {
		return &m // The edit gave it another type, which touches every form.
	}
	sameOther := m.OtherValue == b.OtherValue && maps.Equal(m.Extra, b.Extra)
	if m.IsPlural && !t.IsPlural && !sameOther {
		// Only a plural can hold the edit.
		if m.OneValue == b.OneValue {
			m.OneValue = t.OneValue
		}
		return &m
	}
	if m.OneValue != b.OneValue {
		t.OneValue = m.OneValue
	}
	if m.OtherValue != b.OtherValue {
		t.OtherValue = m.OtherValue
	}
	if !maps.Equal(m.Extra, b.Extra) {
		t.Extra = m.Extra
	}
	return &t
}

// textIn returns the translation of an entry, which may be nil, or nil.
func (e *entry) textIn(lang engine.Lang) *engine.Translation {
	if e == nil {
		return nil
	}
	if t, ok := e.texts[lang]; ok {
		return &t
	}
	return nil
}
