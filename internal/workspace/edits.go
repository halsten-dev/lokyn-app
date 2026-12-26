package workspace

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn-app/engine"
)

var (
	ErrLocked     = errors.New("unused keys cannot be removed now")
	ErrKeyExists  = errors.New("the key already exists")
	ErrKeyEmpty   = errors.New("a key cannot be empty")
	ErrNotUnused  = errors.New("the key is not unused")
	ErrUnknownKey = errors.New("the key does not exist")

	ErrUnknownExpression = errors.New("the expression is not in the code")
	ErrExpressionChanged = errors.New("the expression has changed since it was shown")
	ErrKeyType           = errors.New("the key has the other type")
	ErrNotInactive       = errors.New("the link is not inactive")

	// ErrTextsLost means that a key would lose texts that the user has not agreed to lose.
	ErrTextsLost = errors.New("the key would lose texts that were not shown")

	ErrRenameOutdated = errors.New("the code or the texts have changed since the rename was suggested")

	// ErrChangedOnDisk names the files that were changed outside the app.
	ErrChangedOnDisk = engine.ErrChangedOnDisk
	ErrUnexported    = errors.New("there are edits that are not exported")

	ErrNothingToRedo = errors.New("there is nothing to redo")
)

// known returns the row of a key, or ErrUnknownKey.
func (w *Workspace) known(k engine.Key) (KeyRow, error) {
	row, _, ok := w.row(k)
	if !ok {
		return row, fmt.Errorf("key %q: %w; it may have disappeared from the code", k, ErrUnknownKey)
	}
	return row, nil
}

// SetText changes the text of a key in a managed language. Consecutive changes of
// the same text are one undo step.
func (w *Workspace) SetText(k engine.Key, l engine.Lang, f Form, text string) error {
	return w.change(func() (bool, error) {
		row, err := w.known(k)
		if err != nil {
			return false, err
		}
		if !slices.Contains(w.project.ManagedLanguages, l) {
			return false, fmt.Errorf("key %q: the project does not manage the language %q; add it in the project settings", k, l)
		}
		e := w.current.keys[k]
		t := translation(k, l, e, row.Plural)
		if f == FormOther && !t.IsPlural {
			return false, fmt.Errorf("key %q is singular in %q; make it plural to give it other forms", k, l)
		}
		if textOf(t, f) == text {
			return false, nil
		}
		if f == FormOther {
			t.OtherValue = text
		} else {
			t.OneValue = text
		}
		w.commitTyping(field{k, l, f}, w.current.with(k, e.withText(t)), text)
		return true, nil
	})
}

func (w *Workspace) mainLanguage() (engine.Lang, error) {
	if len(w.project.ManagedLanguages) == 0 {
		return "", errors.New("the project has no language; add one in the project settings")
	}
	return w.project.ManagedLanguages[0], nil
}

// UseKeyAsText copies the key into the main language. A plural's other form is
// kept if it has text.
func (w *Workspace) UseKeyAsText(k engine.Key) error {
	return w.change(func() (bool, error) {
		row, err := w.known(k)
		if err != nil {
			return false, err
		}
		main, err := w.mainLanguage()
		if err != nil {
			return false, err
		}
		e := w.current.keys[k]
		old := translation(k, main, e, row.Plural)
		t := old
		t.OneValue = string(k)
		if t.IsPlural && t.OtherValue == "" {
			t.OtherValue = string(k)
		}
		if t.OneValue == old.OneValue && t.OtherValue == old.OtherValue {
			return false, nil
		}
		w.commit(w.current.with(k, e.withText(t)))
		return true, nil
	})
}

// CreateKey adds a key by hand. It does not count as unused until the project is
// next opened.
func (w *Workspace) CreateKey(k engine.Key, isPlural bool) error {
	return w.change(func() (bool, error) {
		if strings.TrimSpace(string(k)) == "" {
			return false, ErrKeyEmpty
		}
		if _, _, ok := w.row(k); ok {
			return false, fmt.Errorf("key %q: %w", k, ErrKeyExists)
		}
		w.commit(w.current.with(k, &entry{kind: kindOf(isPlural), manual: true}))
		return true, nil
	})
}

// SetPlural picks the type of a key and converts its translations. A plural gets
// the text in both forms. A singular keeps one form; MakeSingular drops texts only if
// the user has agreed to it.
func (w *Workspace) SetPlural(k engine.Key, isPlural bool) error {
	return w.change(func() (bool, error) { return w.setPlural(k, isPlural) })
}

// MakeSingular makes a key singular if that drops exactly the texts that the user has
// accepted, as LostTexts returned them. Otherwise nothing changes and the error is
// ErrTextsLost.
func (w *Workspace) MakeSingular(k engine.Key, accepted []LostText) error {
	return w.change(func() (bool, error) {
		if !slices.Equal(w.lostTexts(k), accepted) {
			return false, fmt.Errorf("key %q: %w; nothing was changed", k, ErrTextsLost)
		}
		return w.setPlural(k, false)
	})
}

func (w *Workspace) setPlural(k engine.Key, isPlural bool) (changed bool, err error) {
	row, err := w.known(k)
	if err != nil {
		return false, err
	}
	next := entry{}
	if e := w.current.keys[k]; e != nil {
		next = *e
	}
	next.kind = kindOf(isPlural)
	next.texts = maps.Clone(next.texts)
	// If the code uses it as both, the type it seems to have is only a guess.
	changed = row.Plural != isPlural || w.typeIsOpen(k)
	for lang, t := range next.texts {
		if t.IsPlural == isPlural {
			continue
		}
		changed = true
		if isPlural {
			t.OtherValue = t.OneValue
		} else {
			t.OneValue, t.OtherValue, t.Extra = singularText(t), "", nil
		}
		t.IsPlural = isPlural
		next.texts[lang] = t
	}
	if changed {
		w.commit(w.current.with(k, &next))
	}
	return changed, nil
}

// singularText is what stays of a plural that becomes singular.
func singularText(t engine.Translation) string {
	if t.OneValue != "" {
		return t.OneValue
	}
	return t.OtherValue
}

// LostText is a text that a key loses if it becomes singular.
type LostText struct {
	Lang engine.Lang
	Form string // As in the translation file.
	Text string
}

// LostTexts returns every text that making the key singular would drop, with the languages
// in the order of the project.
func (w *Workspace) LostTexts(k engine.Key) []LostText {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lostTexts(k)
}

func (w *Workspace) lostTexts(k engine.Key) []LostText {
	e := w.current.keys[k]
	if e == nil {
		return nil
	}
	langs := slices.Clone(w.project.ManagedLanguages)
	for _, lang := range slices.Sorted(maps.Keys(e.texts)) {
		if !slices.Contains(langs, lang) {
			langs = append(langs, lang)
		}
	}
	var lost []LostText
	for _, lang := range langs {
		t := e.texts[lang]
		if !t.IsPlural {
			continue
		}
		kept := singularText(t)
		add := func(form, text string) {
			if text != "" && text != kept {
				lost = append(lost, LostText{lang, form, text})
			}
		}
		add("Other", t.OtherValue)
		for _, form := range slices.Sorted(maps.Keys(t.Extra)) {
			add(form, t.Extra[form])
		}
	}
	return lost
}

// Lock tells why unused keys cannot be removed.
type Lock int

const (
	Unlocked            Lock = iota
	LockedByExpressions      // Some are unresolved or to review, and may need the keys.
	LockedByBrokenFiles      // The scan is incomplete, so the keys may be in use.
)

// RemovalLock tells whether unused keys can be removed. Broken files come first,
// since more expressions can appear once they are read.
func (w *Workspace) RemovalLock() Lock {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.removalLock()
}

func (w *Workspace) removalLock() Lock {
	switch {
	case len(w.found.Broken) > 0:
		return LockedByBrokenFiles
	case w.usages().undecided > 0:
		return LockedByExpressions
	}
	return Unlocked
}

// checkRemoval tells why the keys cannot be removed as unused ones, if so.
func (w *Workspace) checkRemoval(keys []engine.Key) error {
	switch w.removalLock() {
	case LockedByExpressions:
		return fmt.Errorf("%w: first decide on the expressions that are unresolved or to review", ErrLocked)
	case LockedByBrokenFiles:
		file := w.found.Broken[0].File
		if file == "." {
			file = w.project.LocationPath
		}
		return fmt.Errorf("%w: first correct %s, which cannot be read, and scan again", ErrLocked, file)
	}
	for _, key := range keys {
		if row, _, ok := w.row(key); !ok || !row.Unused {
			return fmt.Errorf("key %q: %w; nothing was removed", key, ErrNotUnused)
		}
	}
	return nil
}

// RemoveUnused removes unused keys and their translations, all of them or none.
func (w *Workspace) RemoveUnused(keys []engine.Key) error {
	return w.change(func() (bool, error) {
		if err := w.checkRemoval(keys); err != nil || len(keys) == 0 {
			return false, err
		}
		next := &state{keys: maps.Clone(w.current.keys), links: w.current.links}
		for _, key := range keys {
			delete(next.keys, key)
		}
		w.commitRemoval(next, keys)
		return true, nil
	})
}

// IsLastRemoval reports whether the last step is the removal of these unused keys.
func (w *Workspace) IsLastRemoval(keys []engine.Key) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.isLastRemoval(keys)
}

func (w *Workspace) isLastRemoval(keys []engine.Key) bool {
	last := len(w.undo) - 1
	return len(keys) > 0 && last >= 0 && slices.Equal(w.undo[last].removed, keys)
}

// UndoRemoval is Undo for the removal of these keys. It does nothing if that is not the
// last step any more, and reports whether it was.
func (w *Workspace) UndoRemoval(keys []engine.Key) bool {
	undone := false
	_ = w.change(func() (bool, error) {
		if undone = w.isLastRemoval(keys); undone {
			w.move(&w.undo, &w.redo)
		}
		return undone, nil
	})
	return undone
}
