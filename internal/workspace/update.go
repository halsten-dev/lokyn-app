package workspace

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// ErrProjectChanged refuses settings that were chosen for others than there are now.
var ErrProjectChanged = errors.New("the project settings have changed since they were shown")

// UpdateProject changes the export folder and the languages, the first of which is
// the main one, and saves them at once. Other edits stay unexported.
//
// The files that the project manages from now on are loaded; edits of their texts are
// kept. If the new folder has no file for a language, or a blank one, its texts come
// along and have to be exported. Edits can still be undone, but not redone.
//
// The file of a language that is removed stays. If texts of that language are not exported,
// nothing changes and the error is ErrUnexported. The error is ErrChangedOnDisk if the
// project file was changed outside, and ErrTranslating while a translation runs.
func (w *Workspace) UpdateProject(exportDir string, langs []string) error {
	return w.updateProject(nil, exportDir, langs)
}

// ChangeProject is UpdateProject for a user who has seen the settings of was. If they are
// others by now, nothing changes and the error is ErrProjectChanged.
func (w *Workspace) ChangeProject(was engine.Project, exportDir string, langs []string) error {
	return w.updateProject(&was, exportDir, langs)
}

func (w *Workspace) updateProject(was *engine.Project, exportDir string, langs []string) error {
	return w.file(func() (bool, error) {
		w.mu.Lock()
		old, stamps, saved, base, present := w.projectWith(w.saved.links), w.stamps, w.saved, w.base, w.present
		w.mu.Unlock()
		if was != nil && (was.ExportDir != old.ExportDir || !slices.Equal(was.ManagedLanguages, old.ManagedLanguages)) {
			return false, ErrProjectChanged
		}

		next, err := old.WithSettings(exportDir, langs)
		if err != nil {
			return false, err
		}
		if next.ExportDir == old.ExportDir && slices.Equal(next.ManagedLanguages, old.ManagedLanguages) {
			return false, nil
		}
		u := update{fresh: next, stamps: make(engine.Stamps), saved: saved, base: base, moved: next.ExportDir != old.ExportDir}
		kept := old
		kept.ManagedLanguages = nil
		u.fresh.ManagedLanguages = nil
		for _, lang := range old.ManagedLanguages {
			if slices.Contains(next.ManagedLanguages, lang) {
				kept.ManagedLanguages = append(kept.ManagedLanguages, lang)
				if slices.Contains(present, lang) && next.ExportDir == old.ExportDir {
					u.present = append(u.present, lang)
				}
			} else {
				u.removed = append(u.removed, lang)
			}
		}
		for _, lang := range next.ManagedLanguages {
			if u.moved || !slices.Contains(old.ManagedLanguages, lang) {
				u.fresh.ManagedLanguages = append(u.fresh.ManagedLanguages, lang)
			}
		}
		if err := u.load(); err != nil {
			return false, err
		}
		if !u.moved {
			paths, err := engine.FilePaths(&kept)
			if err != nil {
				return false, err
			}
			for _, path := range paths[1:] {
				if stamp, ok := stamps[path]; ok {
					u.stamps[path] = stamp
				}
			}
		}

		// The languages to remove go first, so that none of their texts can be edited
		// any more while the file is written.
		if err := w.stopManaging(u.removed, kept.ManagedLanguages); err != nil {
			return false, err
		}
		written, err := engine.SaveProjectFile(&next, stamps)

		w.mu.Lock()
		w.index = nil
		if err != nil {
			w.project.ManagedLanguages = old.ManagedLanguages
			w.mu.Unlock()
			return true, err // The languages were others for a moment.
		}
		maps.Copy(u.stamps, written)
		w.project.ExportDir, w.project.ManagedLanguages = next.ExportDir, next.ManagedLanguages
		w.applyUpdate(&u)
		w.mu.Unlock()
		_, _ = w.syncDraft(false) // DraftError tells if this fails.
		return true, nil
	})
}

// stopManaging leaves only the kept languages, unless one of the others has an edit that
// would be lost.
func (w *Workspace) stopManaging(removed, kept []engine.Lang) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.translating {
		return ErrTranslating
	}
	keys := maps.Clone(w.base.keys)
	maps.Copy(keys, w.current.keys)
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		for _, lang := range removed {
			// Texts that were removed count as well: the file would keep them. So do those
			// that came along to a folder without a file, which nobody edited.
			text := w.current.keys[key].textIn(lang)
			if !sameText(text, w.base.keys[key].textIn(lang)) || !sameText(text, w.saved.keys[key].textIn(lang)) {
				return fmt.Errorf("language %q, key %q: %w; export or undo them before removing the language", lang, key, ErrUnexported)
			}
		}
	}
	w.project.ManagedLanguages, w.index = kept, nil
	return nil
}

// update is a change of the languages or the export folder.
type update struct {
	// saved and base are those of the history before the update.
	saved, base *state
	removed     []engine.Lang
	moved       bool
	// fresh has the languages whose files were not managed before, and loaded what
	// those hold. Only the languages of found have such a file.
	fresh   engine.Project
	loaded  engine.KeyLangMap
	found   []engine.Lang
	present []engine.Lang // All languages that have a file.
	stamps  engine.Stamps // Of all translation files that are managed now.
}

func (u *update) load() error {
	files, err := engine.LoadTranslations(&u.fresh)
	if err != nil {
		return err
	}
	u.loaded, u.found = files.Translations, files.Present
	u.present = append(u.present, u.found...)
	maps.Copy(u.stamps, files.Stamps)
	return nil
}

// applyUpdate changes every state of the history, since undoing an older edit must
// neither remove the texts that were loaded now nor bring back a removed language.
func (w *Workspace) applyUpdate(u *update) {
	onDisk := make(map[engine.Key]bool)
	for key := range u.loaded {
		onDisk[key] = true
	}
	langs := w.project.ManagedLanguages
	saved, base := u.withFiles(u.saved, u.fresh.ManagedLanguages), u.withFiles(u.base, u.found)
	if diff(saved, base, langs, nil).empty() {
		base = saved
	}
	for key, e := range saved.keys {
		// An entry of a file without any text can be in a language that stays.
		if e.hasText() || !u.moved && w.onDisk[key] && !u.saved.keys[key].hasText() {
			onDisk[key] = true
		}
	}

	used := w.usages().keys
	states := make(map[*state]*state)
	entries := make(map[*entry]*entry) // Most states share theirs.
	convert := func(s *state) *state {
		next, ok := states[s]
		if !ok {
			next = u.edited(s, entries, used)
			if base == saved && (s == u.saved || s == w.current) && diff(saved, next, langs, nil).empty() {
				next = saved
			}
			states[s] = next
		}
		return next
	}
	if w.draft.discarded == w.current {
		w.draft.discarded = convert(w.current) // This is no new edit.
	}
	w.current = convert(w.current)
	for i := range w.undo {
		w.undo[i].state = convert(w.undo[i].state)
	}
	// The rules for repeating a rename or removal may never allow it again now.
	w.redo = nil
	w.saved, w.base, w.typing = saved, base, nil
	w.onDisk, w.stamps, w.present = onDisk, u.stamps, u.present
}

// withFiles returns s with exactly the texts that the fresh files hold for langs.
func (u *update) withFiles(s *state, langs []engine.Lang) *state {
	next := &state{keys: make(map[engine.Key]*entry), links: s.links}
	add := func(key engine.Key, e *entry) {
		next.keys[key] = u.withTexts(e, func(lang engine.Lang) *engine.Translation { return u.inFile(key, lang) }, langs)
	}
	for key, e := range s.keys {
		add(key, e)
	}
	for key := range u.loaded {
		if next.keys[key] == nil {
			add(key, &entry{})
		}
	}
	return next
}

func (u *update) inFile(key engine.Key, lang engine.Lang) *engine.Translation {
	if t, ok := u.loaded[key][lang]; ok && hasText(t) {
		return &t
	}
	return nil
}

// edited returns s with the edits in it applied to what the files hold.
func (u *update) edited(s *state, entries map[*entry]*entry, used map[engine.Key]*usage) *state {
	next := &state{keys: make(map[engine.Key]*entry, len(s.keys)), links: s.links}
	merged := func(key engine.Key, e *entry) *entry {
		return u.withTexts(e, func(lang engine.Lang) *engine.Translation {
			return mergeText(u.base.keys[key].textIn(lang), e.textIn(lang), u.inFile(key, lang))
		}, u.found)
	}
	for key, e := range s.keys {
		if entries[e] == nil {
			entries[e] = merged(key, e)
		}
		next.keys[key] = entries[e]
	}
	for key := range u.loaded {
		if s.keys[key] != nil {
			continue
		}
		if used[key] != nil {
			next.keys[key] = merged(key, &entry{}) // Its texts were emptied, if it had any.
			continue
		}
		// Not one that was removed on purpose, unless the file has another text.
		for _, lang := range u.found {
			if t := u.inFile(key, lang); t != nil && !sameText(t, u.base.keys[key].textIn(lang)) {
				next.keys[key] = next.keys[key].withText(*t)
			}
		}
	}
	return next
}

// withTexts returns a copy of e without the removed languages and with the texts that
// text returns for langs.
func (u *update) withTexts(e *entry, text func(engine.Lang) *engine.Translation, langs []engine.Lang) *entry {
	next := *e
	next.texts = maps.Clone(e.texts)
	if next.texts == nil {
		next.texts = make(map[engine.Lang]engine.Translation)
	}
	for _, lang := range u.removed {
		delete(next.texts, lang)
	}
	for _, lang := range langs {
		delete(next.texts, lang)
		if t := text(lang); t != nil {
			next.texts[lang] = *t
		}
	}
	return &next
}
