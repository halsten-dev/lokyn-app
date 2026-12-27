package workspace

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

type renamePair struct{ old, new engine.Key }

// ConfirmRename moves the translations of a suggested rename to the new key and
// replaces the old key in every stored link. In the main language, text that is the
// old key becomes the new one. If the suggestion no longer holds, nothing changes
// and the error is ErrRenameOutdated, also if it is uncertain and the user has not accepted
// that. It is allowed while removal is locked, since
// no text is lost.
func (w *Workspace) ConfirmRename(old, new engine.Key, acceptUncertain bool) error {
	return w.change(func() (bool, error) {
		pair := renamePair{old, new}
		if !slices.Contains(w.renamePairs(), pair) || !acceptUncertain && w.renameIsUncertain() {
			return false, pair.outdated()
		}
		w.commitRename(w.current.renamed(pair, w.project.ManagedLanguages), pair)
		return true, nil
	})
}

// renameIsUncertain reports whether an expression may still need the old key of a rename.
func (w *Workspace) renameIsUncertain() bool { return w.usages().undecided > 0 }

func (p renamePair) outdated() error {
	return fmt.Errorf("renaming key %q to %q: %w; nothing was changed", p.old, p.new, ErrRenameOutdated)
}

// checkRename tells why a rename cannot be repeated, if so. Whether the keys are
// still similar or dismissed does not matter: the user confirmed it. After an export
// the new key is not New any more.
func (w *Workspace) checkRename(pair renamePair) error {
	from, _, hasOld := w.row(pair.old)
	to, _, hasNew := w.row(pair.new)
	if !hasOld || !hasNew || from.Plural != to.Plural || !w.canRenameFrom(from) || !w.canTakeTexts(to) {
		return pair.outdated()
	}
	return nil
}

// canRestoreRename is checkRename for a rename of a draft. The type and the use of the new key
// can come with its other edits, which follow.
func (w *Workspace) canRestoreRename(pair renamePair) bool {
	row, _, ok := w.row(pair.old)
	return ok && w.canRenameFrom(row) && !w.current.keys[pair.new].hasTextOtherThan(string(pair.new))
}

// restoredRename is what repeating a rename of a draft depends on.
type restoredRename struct {
	// singular and plural are the types of the new key once every edit of the draft is there.
	singular, plural bool
	// fitted means that the code used the new key with that type when the draft was restored.
	// If it did not, the draft was restored all the same, and the code need not use the key
	// for repeating either.
	fitted bool
	// before is how the code used the new key then. Another type is refused if it came later:
	// one from before must not keep the user from the edits after the rename.
	before codeUse
}

// codeUse is how the code itself uses a key, without the links.
type codeUse struct{ found, plural, both bool }

func (w *Workspace) codeUse(key engine.Key) codeUse {
	i := w.found.Keys.KeyIndex(key)
	if i < 0 {
		return codeUse{}
	}
	return codeUse{found: true, plural: w.found.Keys[i].IsPlural, both: w.found.Keys[i].Err != nil}
}

// fits reports whether the code itself uses key, and only with the type of its texts.
func (r *restoredRename) fits(w *Workspace, key engine.Key) bool {
	used := w.usages().keys[key]
	return used != nil && used.literal && !used.both && !(r.singular && used.plural) && !(r.plural && !used.plural)
}

// conflicts reports whether the code has come to use key with another type than that of its
// texts, or as both.
func (r *restoredRename) conflicts(w *Workspace, key engine.Key) bool {
	now := w.codeUse(key)
	return now != r.before && now.found && (now.both || r.singular && now.plural || r.plural && !now.plural)
}

// check returns the checkRename for the repetition.
func (r *restoredRename) check(w *Workspace) func(renamePair) error {
	return func(pair renamePair) error {
		if !w.canRestoreRename(pair) || r.conflicts(w, pair.new) || r.fitted && !r.fits(w, pair.new) {
			return pair.outdated()
		}
		return nil
	}
}

// renamed returns s after a rename. The first one of langs is the main language.
func (s *state) renamed(pair renamePair, langs []engine.Lang) *state {
	next := &state{keys: maps.Clone(s.keys), links: s.links.renamed(pair)}
	next.keys[pair.new] = s.renamedEntry(pair, langs)
	delete(next.keys, pair.old)
	return next
}

// renamedEntry returns what the new key holds after a rename.
func (s *state) renamedEntry(pair renamePair, langs []engine.Lang) *entry {
	next, old := entry{}, s.keys[pair.old]
	if e := s.keys[pair.new]; e != nil {
		next = *e
	}
	next.from = append(slices.Clone(old.from), pair.old)
	// What the new key has is at most its own name, which stays where the old key
	// has no text.
	own := next.texts
	next.texts = maps.Clone(own)
	if next.texts == nil {
		next.texts = make(map[engine.Lang]engine.Translation)
	}
	for lang, t := range old.texts {
		if !hasText(t) {
			if _, ok := own[lang]; ok {
				continue
			}
		}
		if len(langs) > 0 && lang == langs[0] {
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
		w.forgetRenames()
		return true, nil
	})
}
