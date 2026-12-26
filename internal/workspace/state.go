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
	// from holds the keys that this one was renamed from, the last one at the end.
	from []engine.Key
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

// step is an edit that can be undone or repeated.
type step struct {
	state *state // The one that undoing or repeating the edit goes to.
	// removed holds the keys of a RemoveUnused, whose rules apply again when it is
	// repeated. Other edits that drop a key leave it empty.
	removed []engine.Key
	// renamed holds the keys of a ConfirmRename, which is checked again as well.
	renamed *renamePair
	// restored is set if a restored draft made the rename, which has its own rules.
	restored *restoredRename
	// dropped holds the expressions whose decisions went with a decision about
	// another one. Repeating the edit keeps those that are needed again.
	dropped []engine.Var
}

// history holds the current state and the steps from it.
type history struct {
	current    *state
	undo, redo []step
	saved      *state // The state that the project's files hold.
	// base is what edits are compared with: saved, and the texts that came along to an
	// export folder without a file for their language. Those are in no file, but nobody
	// edited them, so a file that is found later counts more.
	base *state
	// typing is the field that the last step is about, if more text typed there
	// belongs to the same step. To be cleared when the current state is saved.
	typing *field
}

func newHistory(s *state) history {
	return history{current: s, saved: s, base: s}
}

// commit makes next the current state, as a new step.
func (h *history) commit(next *state) {
	h.undo = append(h.undo, step{state: h.current})
	if len(h.undo) > maxUndo {
		h.undo = slices.Delete(h.undo, 0, len(h.undo)-maxUndo)
	}
	h.current, h.redo, h.typing = next, nil, nil
}

// commitRemoval is commit for a RemoveUnused of keys.
func (h *history) commitRemoval(next *state, keys []engine.Key) {
	h.commit(next)
	h.undo[len(h.undo)-1].removed = slices.Clone(keys)
}

// commitRename is commit for a ConfirmRename.
func (h *history) commitRename(next *state, pair renamePair) {
	h.commit(next)
	h.undo[len(h.undo)-1].renamed = &pair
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
	if before := h.undo[last].state; before.text(f) == text {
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

// move takes the last step of from, which must have one, and adds the way back
// to the end of to.
func (h *history) move(from, to *[]step) {
	last := len(*from) - 1
	taken := (*from)[last]
	back := taken // With the same marks.
	back.state = h.current
	*to = append(*to, back)
	h.current, h.typing = taken.state, nil
	*from = slices.Delete(*from, last, last+1)
}

// dropStaleFingerprints forgets the code of the decisions about expressions that
// are gone, in every state: undo must not settle a decision again for another
// expression that gets the same ID. It replaces the links inside the states, which
// stay the same states, so this is no edit.
func (h *history) dropStaleFingerprints(vars engine.DiscoveredVars) {
	known := make(map[*links]*links) // Most states share theirs.
	for _, steps := range [][]step{h.undo, {{state: h.current}, {state: h.saved}, {state: h.base}}, h.redo} {
		for _, step := range steps {
			s := step.state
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

func (l *links) has(v engine.Var) bool { return len(l.keys[v]) > 0 || l.ignored[v] }

// keepOnRedo adds the current decision about v to the steps to repeat, up to one
// that has its own. Those from a rename on get the new key in it.
func (h *history) keepOnRedo(v engine.Var) {
	from := h.current.links
	known := make(map[*links]*links) // Most states share theirs.
	for i := len(h.redo) - 1; i >= 0 && !h.redo[i].state.links.has(v); i-- {
		s := h.redo[i].state
		if pair := h.redo[i].renamed; pair != nil {
			from = from.renamed(*pair)
			clear(known) // The states before the rename may share their links.
		}
		kept, ok := known[s.links]
		if !ok {
			kept = s.links.withDecision(v, from)
			known[s.links] = kept
		}
		// Not changed inside the state, which may be the saved one: they now differ.
		h.redo[i].state = &state{keys: s.keys, links: kept}
	}
}

// withDecision returns a copy of l with the decision about v from other.
func (l *links) withDecision(v engine.Var, other *links) *links {
	next := &links{keys: maps.Clone(l.keys), ignored: maps.Clone(l.ignored), fingerprints: maps.Clone(l.fingerprints)}
	copyEntry(next.keys, other.keys, v)
	copyEntry(next.ignored, other.ignored, v)
	copyEntry(next.fingerprints, other.fingerprints, v)
	return next
}

func copyEntry[T any](to, from map[engine.Var]T, v engine.Var) {
	if value, ok := from[v]; ok {
		to[v] = value
	}
}

// Undo takes back the last step and reports whether there was one.
func (w *Workspace) Undo() bool {
	undone := false
	_ = w.change(func() (bool, error) {
		if undone = len(w.undo) > 0; undone {
			w.move(&w.undo, &w.redo)
		}
		return undone, nil
	})
	return undone
}

// Redo repeats the last step taken back. A removal of unused keys is checked again,
// since the code can have changed, and so is a rename: if it is refused, with
// ErrLocked, ErrNotUnused or ErrRenameOutdated, nothing changes and the step stays
// for later. A link made from an earlier decision keeps that one if another
// expression can need it by now.
func (w *Workspace) Redo() error {
	return w.change(func() (bool, error) {
		if len(w.redo) == 0 {
			return false, ErrNothingToRedo
		}
		if removed := w.redo[len(w.redo)-1].removed; len(removed) > 0 {
			// Undoing past an export brings back the keys without text, but as those are
			// not in the files any more, there is nothing left to remove.
			there := slices.DeleteFunc(slices.Clone(removed), func(k engine.Key) bool {
				_, _, ok := w.row(k)
				return !ok
			})
			if err := w.checkRemoval(there); err != nil {
				return false, err
			}
		}
		next := w.redo[len(w.redo)-1]
		if next.renamed != nil {
			check := w.checkRename
			if next.restored != nil {
				check = next.restored.check(w)
			}
			if err := check(*next.renamed); err != nil {
				return false, err
			}
		}
		for _, v := range next.dropped {
			if !w.canDrop(w.projectWith(next.state.links), v) {
				w.keepOnRedo(v)
			}
		}
		w.move(&w.redo, &w.undo)
		return true, nil
	})
}

func (w *Workspace) CanUndo() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.undo) > 0
}

// CanRedo reports whether there is a step to repeat, even if Redo may refuse it.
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
