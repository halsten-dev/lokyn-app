package workspace

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// Reload reads the project's files again and drops the edits that are not exported,
// with their draft, as well as undo and redo. If a file cannot be read, nothing
// changes. It is refused with ErrTranslating while a translation runs.
func (w *Workspace) Reload() error { return w.reload(func() error { return nil }) }

// reload is Reload if allowed agrees, which is called with mu.
func (w *Workspace) reload(allowed func() error) error {
	check := func() error {
		if w.translating {
			return ErrTranslating
		}
		return allowed()
	}
	return w.file(func() (bool, error) {
		w.mu.Lock()
		err := check()
		w.mu.Unlock()
		if err != nil {
			return false, err
		}
		files, err := w.read()
		if err != nil {
			return false, err
		}
		w.mu.Lock()
		if err := check(); err != nil { // An edit can arrive while the files are read.
			w.mu.Unlock()
			return false, err
		}
		w.readopt(files)
		w.draft.leftOut = nil
		w.mu.Unlock()
		_, _ = w.syncDraft(false) // DraftError tells if this fails.
		return true, nil
	})
}

// CheckDisk reports whether the project's files differ from what was loaded or
// exported last. If so, it reloads them as Reload does, but only if every edit is
// exported and no translation runs. Otherwise, and if a file cannot be read, nothing
// changes. Afterwards Dirty tells whether the user has to decide.
func (w *Workspace) CheckDisk() (changed bool, err error) {
	err = w.file(func() (bool, error) {
		w.mu.Lock()
		project, stamps, current := w.project, w.stamps, w.current
		w.mu.Unlock()

		now, err := engine.Stamp(&project)
		if err != nil {
			return false, err
		}
		if changed = !maps.Equal(stamps, now); !changed {
			return false, nil
		}
		// An edit can arrive at any time while the files are read.
		mayReload := func() bool { return w.current == current && w.current == w.saved && !w.translating }
		w.mu.Lock()
		ok := mayReload()
		w.mu.Unlock()
		if !ok {
			return false, nil
		}
		files, err := w.read()
		if err != nil {
			return false, err
		}
		w.mu.Lock()
		if ok = mayReload(); ok {
			w.readopt(files)
		}
		w.mu.Unlock()
		if ok {
			_, _ = w.syncDraft(false)
		}
		return ok, nil
	})
	return changed, err
}

// read reads the project's files again, and fails if one of them seems to be only
// half written.
func (w *Workspace) read() (engine.ProjectFiles, error) {
	files, err := w.loadFiles(w.root)
	if err != nil {
		return files, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, lang := range w.present {
		path := filepath.Join(w.root, files.Project.ExportDir, string(lang)+".json")
		// Many programs empty a file before they write it. A blank one counts as no
		// translations when the project is opened, but must not remove any here.
		if _, exists := files.Stamps[path]; exists && !slices.Contains(files.Present, lang) {
			return files, fmt.Errorf("%s is empty and may be half written; the texts loaded before are kept: "+
				"export to write them again, or write {} into the file if it is to have none", path)
		}
	}
	return files, nil
}

// readopt is adopt for a project that is open already.
func (w *Workspace) readopt(files engine.ProjectFiles) {
	before, wasOnDisk := w.saved, w.onDisk
	w.adopt(files)
	// Keys that the user made by hand stay so until the project is next opened. One
	// without a text is in no file.
	for key, e := range before.keys {
		if !e.manual {
			continue
		}
		if now := w.current.keys[key]; now != nil {
			now.manual = true
		} else if !wasOnDisk[key] {
			w.current.keys[key] = &entry{kind: e.kind, manual: true}
		}
	}
	if len(w.found.Broken) == 0 {
		w.dropStaleFingerprints(w.found.Vars)
	}
}
