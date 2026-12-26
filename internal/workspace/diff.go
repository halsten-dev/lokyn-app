package workspace

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// edits is the difference between two states, in a form that can be stored and applied
// to another state. Values from before are kept to tell what was touched.
type edits struct {
	Keys  []keyEdit  `json:",omitempty"`
	Links []linkEdit `json:",omitempty"`
}

type keyEdit struct {
	Key engine.Key
	// RenamedFrom is the key whose texts moved to this one. Loaded then tells what
	// the rename alone would have made of them, and Texts has all of them.
	RenamedFrom *engine.Key `json:",omitempty"`
	// Removed is a key that is not there any more. One that the code uses always is:
	// its texts were emptied, for example by undoing what an export wrote.
	Removed    bool       `json:",omitempty"`
	Created    bool       `json:",omitempty"` // By hand.
	LoadedKind keyKind    `json:",omitempty"`
	Kind       keyKind    `json:",omitempty"`
	Texts      []textEdit `json:",omitempty"`
}

// textEdit is the translation of a key before and after. Both can be nil.
type textEdit struct {
	Lang         engine.Lang
	Loaded, Text *engine.Translation
}

type linkEdit struct {
	Var          engine.Var
	Loaded, Link *decision // Nil if there is none.
	// Renamed means that the renames alone lead from Loaded to Link. The user may have decided
	// the same, for example to make the rename possible.
	Renamed bool `json:",omitempty"`
}

// decision is what the user decided about an expression.
type decision struct {
	Keys        engine.Keys `json:",omitempty"`
	Ignored     bool        `json:",omitempty"`
	Fingerprint string      `json:",omitempty"`
}

func (l *links) decision(v engine.Var) *decision {
	d := &decision{l.keys[v], l.ignored[v], l.fingerprints[v]}
	if len(d.Keys) == 0 && !d.Ignored && d.Fingerprint == "" {
		return nil
	}
	return d
}

// sameLink ignores the code that the decisions were made for.
func sameLink(a, b *decision) bool {
	if a == nil || b == nil {
		return a == b
	}
	return slices.Equal(a.Keys, b.Keys) && a.Ignored == b.Ignored
}

func sameDecision(a, b *decision) bool {
	return sameLink(a, b) && (a == nil || a.Fingerprint == b.Fingerprint)
}

// diff returns the edits that lead from base to next. used has the keys in use.
func diff(base, next *state, langs []engine.Lang, used map[engine.Key]*usage) edits {
	var e edits
	original := base.links
	origins := make(map[engine.Key]*engine.Key)
	for _, key := range slices.Sorted(maps.Keys(next.keys)) {
		if old, ok := next.renameSince(base, key); ok {
			origins[key] = &old
			base = base.renamed(renamePair{old, key}, langs)
		}
	}

	keys := maps.Clone(base.keys)
	maps.Copy(keys, next.keys)
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		before, after := base.keys[key], next.keys[key]
		if before == after {
			continue
		}
		edit := keyEdit{Key: key, RenamedFrom: origins[key], Removed: after == nil && used[key] == nil}
		if before != nil {
			edit.LoadedKind = before.kind
		}
		if after != nil {
			edit.Kind = after.kind
			edit.Created = after.manual && (before == nil || !before.manual)
		}
		for _, lang := range langs {
			loaded, text := before.textIn(lang), after.textIn(lang)
			if !sameText(loaded, text) || edit.Removed && loaded != nil || edit.RenamedFrom != nil && text != nil {
				edit.Texts = append(edit.Texts, textEdit{lang, loaded, text})
			}
		}
		if edit.Removed || edit.Created || edit.RenamedFrom != nil || edit.Kind != edit.LoadedKind || len(edit.Texts) > 0 {
			e.Keys = append(e.Keys, edit)
		}
	}

	// Compared with those before the renames: a decision that made a rename possible can look
	// like its result.
	if original == next.links {
		return e
	}
	variables := make(map[engine.Var]bool)
	for _, l := range []*links{original, next.links} {
		for v := range l.keys {
			variables[v] = true
		}
		for v := range l.ignored {
			variables[v] = true
		}
		for v := range l.fingerprints {
			variables[v] = true
		}
	}
	for _, v := range slices.Sorted(maps.Keys(variables)) {
		before, after := original.decision(v), next.links.decision(v)
		renamed := sameDecision(base.links.decision(v), after)
		if !renamed || !sameDecision(before, after) { // Also if it is the old one again after a rename.
			e.Links = append(e.Links, linkEdit{v, before, after, renamed})
		}
	}
	return e
}

// LeftOut is an edit of a draft that could not be restored: a rename if RenamedFrom is
// set, else the decision about Var if that is set, else texts of Key that no file has if there
// are Texts, else the removal of Key. It is only information and never applied again, since
// newer edits may follow.
type LeftOut struct {
	Key         engine.Key  `json:",omitempty"`
	RenamedFrom *engine.Key `json:",omitempty"`
	Var         engine.Var  `json:",omitempty"`
	// Keys and Ignored are the decision about Var. Without them, it was to have none.
	Keys    engine.Keys `json:",omitempty"`
	Ignored bool        `json:",omitempty"`
	// Texts holds those that had no place, as the file has others or none.
	Texts []engine.Translation `json:",omitempty"`
}

func (l LeftOut) String() string {
	switch {
	case l.RenamedFrom != nil || len(l.Texts) > 0:
		text := fmt.Sprintf("texts of key %q", l.Key)
		if l.RenamedFrom != nil {
			text = fmt.Sprintf("rename of %q to %q", *l.RenamedFrom, l.Key)
		}
		for _, t := range l.Texts {
			text += fmt.Sprintf(", %s text %q", t.Lang, t.OneValue)
			if t.IsPlural {
				text += fmt.Sprintf(" / %q", t.OtherValue)
			}
			for _, name := range slices.Sorted(maps.Keys(t.Extra)) {
				text += fmt.Sprintf(" / %s %q", name, t.Extra[name])
			}
		}
		return text
	case l.Ignored:
		return fmt.Sprintf("link of %s, to ignore it", l.Var)
	case len(l.Keys) > 0:
		return fmt.Sprintf("link of %s to %q", l.Var, l.Keys)
	case l.Var != "":
		return fmt.Sprintf("removal of the link of %s", l.Var)
	}
	return fmt.Sprintf("removal of key %q", l.Key)
}

// clone returns a copy that shares nothing with l.
func (l LeftOut) clone() LeftOut {
	if l.RenamedFrom != nil {
		from := *l.RenamedFrom
		l.RenamedFrom = &from
	}
	l.Keys = slices.Clone(l.Keys)
	l.Texts = slices.Clone(l.Texts)
	for i := range l.Texts {
		l.Texts[i].Extra = maps.Clone(l.Texts[i].Extra)
	}
	return l
}

func (e edits) empty() bool { return len(e.Keys) == 0 && len(e.Links) == 0 }

// renameSince returns the key of base that key was renamed from, if any. Keys that it
// had only in between do not count.
func (s *state) renameSince(base *state, key engine.Key) (engine.Key, bool) {
	if base.keys[key].hasTextOtherThan(string(key)) {
		return "", false
	}
	for _, old := range slices.Backward(s.keys[key].from) {
		if e := base.keys[old]; e != nil && e.hasText() && s.keys[old] == nil {
			return old, true
		}
	}
	return "", false
}

// apply makes the edits on top of the current state, in several undo steps if there
// are renames or removals, whose rules apply again when they are repeated. The decisions
// about expressions come first, since they can be what made a rename possible. A rename
// or removal that those rules forbid by now is left out, but no text is. The result
// has what was left out.
func (w *Workspace) apply(e edits) (left []LeftOut) {
	langs := w.project.ManagedLanguages
	first, later := beforeRenames(e)
	links, left := w.current.links.with(first)
	if !maps.EqualFunc(links.keys, w.current.links.keys, slices.Equal) || !maps.Equal(links.ignored, w.current.links.ignored) ||
		!maps.Equal(links.fingerprints, w.current.links.fingerprints) {
		w.commit(&state{keys: w.current.keys, links: w.withoutStale(links)})
	}

	alone := make(map[engine.Key]bool) // Keys whose rename was left out, and whether the old one is there.
	for _, edit := range e.Keys {
		if edit.RenamedFrom == nil {
			continue
		}
		pair := renamePair{*edit.RenamedFrom, edit.Key}
		if row, _, ok := w.row(pair.old); ok && w.canRenameFrom(row) && !w.current.keys[pair.new].hasTextOtherThan(string(pair.new)) {
			w.commitRename(w.current.renamed(pair, langs), pair)
		} else {
			alone[edit.Key] = ok
		}
	}

	next := &state{keys: maps.Clone(w.current.keys)}
	again, stayed := w.current.links.with(later)
	next.links, left = w.withoutStale(again), append(left, stayed...)
	for _, edit := range e.Keys {
		if edit.Removed {
			continue
		}
		oldIsThere, isAlone := alone[edit.Key]
		next.keys[edit.Key] = edit.applyTo(next.keys[edit.Key], isAlone)
		if !isAlone {
			continue
		}
		out := LeftOut{Key: edit.Key, RenamedFrom: edit.RenamedFrom}
		for _, t := range edit.Texts {
			if t.Text != nil && hasText(*t.Text) && !sameText(t.Text, next.keys[edit.Key].textIn(t.Lang)) {
				out.Texts = append(out.Texts, *t.Text)
			}
		}
		if oldIsThere || len(out.Texts) > 0 {
			left = append(left, out)
		}
	}
	if !diff(w.current, next, langs, nil).empty() {
		w.commit(next)
	}

	next = &state{keys: maps.Clone(w.current.keys), links: w.current.links}
	var removed []engine.Key
	for _, edit := range e.Keys {
		if _, _, ok := w.row(edit.Key); !edit.Removed || !ok || next.keys[edit.Key] == nil {
			continue
		}
		if edit.sameAsLoaded(next.keys[edit.Key], langs) && w.checkRemoval([]engine.Key{edit.Key}) == nil {
			delete(next.keys, edit.Key)
			removed = append(removed, edit.Key)
		} else {
			left = append(left, LeftOut{Key: edit.Key})
		}
	}
	if len(removed) > 0 {
		w.commitRemoval(next, removed)
	}
	return left
}

// withoutStale forgets the code of decisions about expressions that are gone. Else one that gets
// the ID of such an expression could be settled.
func (w *Workspace) withoutStale(l *links) *links {
	if len(w.found.Broken) > 0 {
		return l
	}
	return l.withoutStale(w.found.Vars)
}

// beforeRenames returns the decisions of e to apply before its renames, and those to apply
// again after them: a link to the old key of a rename, made after it, would prevent it. It
// has the new key until then.
func beforeRenames(e edits) (first, later []linkEdit) {
	for _, edit := range e.Links {
		if edit.Link != nil {
			before := &links{keys: map[engine.Var]engine.Keys{edit.Var: edit.Link.Keys}}
			for _, key := range e.Keys {
				if key.RenamedFrom != nil {
					before = before.renamed(renamePair{*key.RenamedFrom, key.Key})
				}
			}
			if keys := before.keys[edit.Var]; !slices.Equal(keys, edit.Link.Keys) {
				later = append(later, edit)
				link := *edit.Link
				link.Keys, edit.Link = keys, &link
			}
		}
		first = append(first, edit)
	}
	return first, later
}

// applyTo returns the entry of the key, which may be nil, with the edit. If alone is
// true, texts that a rename should have brought are filled in.
func (k keyEdit) applyTo(e *entry, alone bool) *entry {
	next := entry{}
	if e != nil {
		next = *e
	}
	next.manual = next.manual || k.Created
	if k.Kind != k.LoadedKind {
		next.kind = k.Kind
	}
	next.texts = maps.Clone(next.texts)
	if next.texts == nil {
		next.texts = make(map[engine.Lang]engine.Translation)
	}
	for _, t := range k.Texts {
		now := next.textIn(t.Lang)
		merged := mergeText(t.Loaded, t.Text, now)
		if alone && t.Text != nil {
			switch {
			case now == nil || !hasText(*now):
				merged = t.Text
			case merged.IsPlural == t.Text.IsPlural:
				filled := *merged
				filled.OneValue = cmp.Or(filled.OneValue, t.Text.OneValue)
				filled.OtherValue = cmp.Or(filled.OtherValue, t.Text.OtherValue)
				merged = &filled
			}
		}
		if t.Text != nil && !hasText(*t.Text) && (merged == nil || !hasText(*merged)) {
			merged = t.Text // Emptied, but with the type that the user gave it.
		}
		if merged != nil {
			next.texts[t.Lang] = *merged
		}
	}
	return &next
}

// sameAsLoaded reports whether a key still has the texts that were removed.
func (k keyEdit) sameAsLoaded(e *entry, langs []engine.Lang) bool {
	loaded := make(map[engine.Lang]*engine.Translation)
	for _, t := range k.Texts {
		loaded[t.Lang] = t.Loaded
	}
	return !slices.ContainsFunc(langs, func(lang engine.Lang) bool { return !sameText(e.textIn(lang), loaded[lang]) })
}

// with returns l with the edits. If the decision by now is neither the one from before nor
// the one of the edit, it stays if the edit removed it or may come from a rename only. Such an
// edit is returned as well.
func (l *links) with(all []linkEdit) (next *links, left []LeftOut) {
	if len(all) == 0 {
		return l, nil
	}
	next = &links{keys: maps.Clone(l.keys), ignored: maps.Clone(l.ignored), fingerprints: maps.Clone(l.fingerprints)}
	for _, edit := range all {
		if now := l.decision(edit.Var); (edit.Link == nil || edit.Renamed) && !sameLink(edit.Loaded, now) {
			switch {
			case sameLink(edit.Link, now):
			case edit.Link != nil:
				left = append(left, LeftOut{Var: edit.Var, Keys: edit.Link.Keys, Ignored: edit.Link.Ignored})
			case l.has(edit.Var):
				left = append(left, LeftOut{Var: edit.Var})
			}
			continue
		}
		delete(next.keys, edit.Var)
		delete(next.ignored, edit.Var)
		delete(next.fingerprints, edit.Var)
		if edit.Link == nil {
			continue
		}
		if len(edit.Link.Keys) > 0 {
			next.keys[edit.Var] = edit.Link.Keys
		}
		if edit.Link.Ignored {
			next.ignored[edit.Var] = true
		}
		if edit.Link.Fingerprint != "" {
			next.fingerprints[edit.Var] = edit.Link.Fingerprint
		}
	}
	return next, left
}
