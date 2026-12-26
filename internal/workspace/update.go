package workspace

import (
	"fmt"
	"maps"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// UpdateProject changes the export folder and the languages, the first of which is
// the main one, and saves them at once. Other edits stay unexported.
//
// The files that the project manages from now on are loaded; edits of their texts are
// kept. If the new folder has no file for a language, its texts stay as unexported
// edits. The file of a language that is removed stays, but if that language has
// unexported texts, nothing changes and the error is ErrUnexported. The error is
// ErrChangedOnDisk if the project file was changed outside, and ErrTranslating while a
// translation runs.
func (w *Workspace) UpdateProject(exportDir string, langs []string) error {
	return w.file(func() (bool, error) {
		w.mu.Lock()
		old, stamps, before := w.projectWith(w.saved.links), w.stamps, w.saved
		w.mu.Unlock()

		next, err := old.WithSettings(exportDir, langs)
		if err != nil {
			return false, err
		}
		if next.ExportDir == old.ExportDir && slices.Equal(next.ManagedLanguages, old.ManagedLanguages) {
			return false, nil
		}
		u := update{fresh: next, stamps: make(engine.Stamps), saved: before, moved: next.ExportDir != old.ExportDir}
		kept := old
		kept.ManagedLanguages = nil
		u.fresh.ManagedLanguages = nil
		for _, lang := range old.ManagedLanguages {
			if slices.Contains(next.ManagedLanguages, lang) {
				kept.ManagedLanguages = append(kept.ManagedLanguages, lang)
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
		saved, err := engine.SaveProjectFile(&next, stamps)

		w.mu.Lock()
		w.index = nil
		if err != nil {
			w.project.ManagedLanguages = old.ManagedLanguages
			w.mu.Unlock()
			return false, err
		}
		maps.Copy(u.stamps, saved)
		w.project.ExportDir, w.project.ManagedLanguages = next.ExportDir, next.ManagedLanguages
		w.applyUpdate(&u)
		w.mu.Unlock()
		_, _ = w.syncDraft(false) // DraftError tells if this fails.
		return true, nil
	})
}

// stopManaging leaves only the kept languages, unless one of the others has a text
// that would be lost.
func (w *Workspace) stopManaging(removed, kept []engine.Lang) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.translating {
		return ErrTranslating
	}
	for key, e := range w.current.keys {
		for _, lang := range removed {
			if t := e.textIn(lang); t != nil && !sameText(t, w.saved.keys[key].textIn(lang)) {
				return fmt.Errorf("language %q, key %q: %w; export or undo them before removing the language", lang, key, ErrUnexported)
			}
		}
	}
	w.project.ManagedLanguages, w.index = kept, nil
	return nil
}

// update is a change of the languages or the export folder.
type update struct {
	saved   *state // What the files held before.
	removed []engine.Lang
	moved   bool
	// fresh has the languages whose files were not managed before, and loaded what
	// those hold. Only the languages of present have a file.
	fresh   engine.Project
	loaded  engine.KeyLangMap
	present []engine.Lang
	stamps  engine.Stamps // Of all translation files that are managed now.
}

func (u *update) load() error {
	loaded, stamps, err := engine.LoadTranslations(&u.fresh)
	if err != nil {
		return err
	}
	paths, err := engine.FilePaths(&u.fresh)
	if err != nil {
		return err
	}
	for i, lang := range u.fresh.ManagedLanguages {
		if _, ok := stamps[paths[i+1]]; ok {
			u.present = append(u.present, lang)
		}
	}
	u.loaded = loaded
	maps.Copy(u.stamps, stamps)
	return nil
}

// applyUpdate changes every state of the history, since undoing an older edit must
// neither remove the texts that were loaded now nor bring back a removed language.
func (w *Workspace) applyUpdate(u *update) {
	onDisk := make(map[engine.Key]bool)
	for key := range u.loaded {
		onDisk[key] = true
	}
	saved := u.onDisk()
	for key, e := range saved.keys {
		// An entry of a file without any text can be in a language that stays.
		if e.hasText() || !u.moved && w.onDisk[key] && !u.saved.keys[key].hasText() {
			onDisk[key] = true
		}
	}

	states := make(map[*state]*state)
	entries := make(map[*entry]*entry) // Most states share theirs.
	convert := func(s *state) *state {
		next, ok := states[s]
		if !ok {
			next = u.edited(s, entries)
			if (s == u.saved || s == w.current) && len(diff(saved, next, w.project.ManagedLanguages).Keys) == 0 && s.links == saved.links {
				next = saved
			}
			states[s] = next
		}
		return next
	}
	w.current = convert(w.current)
	for _, steps := range [][]step{w.undo, w.redo} {
		for i := range steps {
			steps[i].state = convert(steps[i].state)
		}
	}
	w.saved, w.typing = saved, nil
	w.onDisk, w.stamps = onDisk, u.stamps
}

// onDisk returns the state that the files hold after the update.
func (u *update) onDisk() *state {
	next := &state{keys: make(map[engine.Key]*entry), links: u.saved.links}
	for key, e := range u.saved.keys {
		next.keys[key] = u.withTexts(e, func(lang engine.Lang) *engine.Translation { return u.inFile(key, lang) }, u.fresh.ManagedLanguages)
	}
	for key := range u.loaded {
		if next.keys[key] == nil {
			next.keys[key] = u.withTexts(&entry{}, func(lang engine.Lang) *engine.Translation { return u.inFile(key, lang) }, u.fresh.ManagedLanguages)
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
func (u *update) edited(s *state, entries map[*entry]*entry) *state {
	next := &state{keys: make(map[engine.Key]*entry, len(s.keys)), links: s.links}
	for key, e := range s.keys {
		if entries[e] == nil {
			entries[e] = u.withTexts(e, func(lang engine.Lang) *engine.Translation {
				return mergeText(u.saved.keys[key].textIn(lang), e.textIn(lang), u.inFile(key, lang))
			}, u.present)
		}
		next.keys[key] = entries[e]
	}
	for key := range u.loaded {
		if s.keys[key] != nil {
			continue
		}
		// Not one that was removed on purpose, unless the file has another text.
		for _, lang := range u.present {
			if t := u.inFile(key, lang); t != nil && !sameText(t, u.saved.keys[key].textIn(lang)) {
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
