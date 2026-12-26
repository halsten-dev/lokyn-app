package workspace

import (
	"maps"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// maxUndo is how many steps can be undone.
const maxUndo = 200

// state is everything that undo restores. It is never changed: an edit makes a new
// one that shares what stays the same. What scans find is not part of it. The only
// exception is dropStaleFingerprints.
type state struct {
	keys  map[engine.Key]*entry
	links *links
}

// entry holds what is known about a key beyond its uses in the code.
type entry struct {
	// texts has no entry for a language without any text in its file. One that the
	// user emptied stays, since it still has a type.
	texts map[engine.Lang]engine.Translation
	// kind is the type that the user picked, for languages without an entry.
	kind keyKind
	// manual is a key that the user created since the project was opened.
	manual bool
}

type keyKind int

const (
	kindOfCode keyKind = iota // As the code uses the key.
	singular
	plural
)

func kindOf(isPlural bool) keyKind {
	if isPlural {
		return plural
	}
	return singular
}

// links holds the link decisions, as engine.Project does.
type links struct {
	keys         map[engine.Var]engine.Keys
	ignored      map[engine.Var]bool
	fingerprints map[engine.Var]string
}

func newEntries(translations engine.KeyLangMap) map[engine.Key]*entry {
	entries := make(map[engine.Key]*entry, len(translations))
	for key, texts := range translations {
		// Entries without text are not exported, so their type means nothing.
		maps.DeleteFunc(texts, func(_ engine.Lang, t engine.Translation) bool { return !hasText(t) })
		entries[key] = &entry{texts: texts}
	}
	return entries
}

func hasText(t engine.Translation) bool {
	return t.OneValue != "" || t.OtherValue != "" || hasExtraText(t)
}

func hasExtraText(t engine.Translation) bool {
	for _, text := range t.Extra {
		if text != "" {
			return true
		}
	}
	return false
}

func (e *entry) hasText() bool {
	for _, t := range e.texts {
		if hasText(t) {
			return true
		}
	}
	return false
}

// withText returns a copy of e, which may be nil, with another translation.
func (e *entry) withText(t engine.Translation) *entry {
	next := entry{}
	if e != nil {
		next = *e
	}
	next.texts = maps.Clone(next.texts)
	if next.texts == nil {
		next.texts = make(map[engine.Lang]engine.Translation)
	}
	next.texts[t.Lang] = t
	return &next
}

// with returns a copy of s with another entry for key.
func (s *state) with(key engine.Key, e *entry) *state {
	next := &state{keys: maps.Clone(s.keys), links: s.links}
	next.keys[key] = e
	return next
}

// field is a text field of the user interface.
type field struct {
	key  engine.Key
	lang engine.Lang
	form Form
}

// history holds the current state and those that undo and redo go to.
type history struct {
	current    *state
	undo, redo []*state
	saved      *state // The state that the project's files hold.
	// typing is the field that the last step is about, if more text typed there
	// belongs to the same step. To be cleared when the current state is saved.
	typing *field
}

func newHistory(s *state) history {
	return history{current: s, saved: s}
}

// commit makes next the current state, as a new step.
func (h *history) commit(next *state) {
	h.undo = append(h.undo, h.current)
	if len(h.undo) > maxUndo {
		h.undo = slices.Delete(h.undo, 0, len(h.undo)-maxUndo)
	}
	h.current, h.redo, h.typing = next, nil, nil
}

// commitTyping is commit for text typed in f. Typing on in a field is one step,
// and none if that restores the text from before.
func (h *history) commitTyping(f field, next *state, text string) {
	if h.typing == nil || *h.typing != f {
		h.commit(next)
		h.typing = &f
		return
	}
	last := len(h.undo) - 1
	if before := h.undo[last]; before.text(f) == text {
		h.current, h.typing = before, nil
		h.undo = slices.Delete(h.undo, last, last+1)
		return
	}
	h.current = next
}

func (s *state) text(f field) string {
	e := s.keys[f.key]
	if e == nil {
		return ""
	}
	return textOf(e.texts[f.lang], f.form)
}

func textOf(t engine.Translation, f Form) string {
	if f == FormOther {
		return t.OtherValue
	}
	return t.OneValue
}

// step moves the current state to the end of to and takes the last one of from.
func (h *history) step(from, to *[]*state) bool {
	last := len(*from) - 1
	if last < 0 {
		return false
	}
	*to = append(*to, h.current)
	h.current, h.typing = (*from)[last], nil
	*from = slices.Delete(*from, last, last+1)
	return true
}

// dropStaleFingerprints forgets the code of the decisions about expressions that
// are gone, in every state: undo must not settle a decision again for another
// expression that gets the same ID. It replaces the links inside the states, which
// stay the same states, so this is no edit.
func (h *history) dropStaleFingerprints(vars engine.DiscoveredVars) {
	known := make(map[*links]*links) // Most states share theirs.
	for _, states := range [][]*state{h.undo, {h.current}, h.redo} {
		for _, s := range states {
			dropped, ok := known[s.links]
			if !ok {
				dropped = s.links.withoutStale(vars)
				known[s.links] = dropped
			}
			s.links = dropped
		}
	}
}

func (l *links) withoutStale(vars engine.DiscoveredVars) *links {
	project := engine.Project{VarsFingerprint: maps.Clone(l.fingerprints)}
	project.DropStaleFingerprints(vars)
	if len(project.VarsFingerprint) == len(l.fingerprints) {
		return l
	}
	return &links{keys: l.keys, ignored: l.ignored, fingerprints: project.VarsFingerprint}
}

// Undo takes back the last step and reports whether there was one.
func (w *Workspace) Undo() bool { return w.move(&w.undo, &w.redo) }

// Redo repeats the last step taken back and reports whether there was one.
func (w *Workspace) Redo() bool { return w.move(&w.redo, &w.undo) }

func (w *Workspace) move(from, to *[]*state) bool {
	moved := false
	_ = w.change(func() (bool, error) {
		moved = w.step(from, to)
		return moved, nil
	})
	return moved
}

func (w *Workspace) CanUndo() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.undo) > 0
}

func (w *Workspace) CanRedo() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.redo) > 0
}

// Dirty reports whether there are edits that the project's files do not hold.
func (w *Workspace) Dirty() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.current != w.saved
}
