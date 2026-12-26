package workspace

import (
	"path/filepath"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// ExportReport tells what the user should know before an export.
type ExportReport struct {
	Unresolved, Review []ExpressionRow
	// Problems holds the keys whose types disagree, and NoOne the plural ones that
	// have a text for other but none for one in some language.
	Problems, NoOne []engine.Key
	// EmptyManual holds the keys made by hand that nothing uses and that have no text.
	// The files cannot hold them, so they are gone when the project is next opened.
	EmptyManual []engine.Key
	Broken      []engine.BrokenFile
	Missing     int // How many keys lack a text.
	// ChangedOnDisk holds the files that are not what they were when they were
	// loaded, relative to the project and slash-separated.
	ChangedOnDisk []string
}

// NeedsConfirmation reports whether to ask the user before the export. Missing texts
// are no reason.
func (r ExportReport) NeedsConfirmation() bool {
	return len(r.Unresolved)+len(r.Review)+len(r.Problems)+len(r.NoOne)+len(r.EmptyManual)+len(r.Broken)+len(r.ChangedOnDisk) > 0
}

// CheckExport tells what an export would do now. It writes nothing. If the files
// cannot be read, the rest of the report is still complete.
func (w *Workspace) CheckExport() (ExportReport, error) {
	changed, err := w.changedOnDisk()

	w.mu.Lock()
	defer w.mu.Unlock()
	r := ExportReport{Broken: slices.Clone(w.found.Broken), Missing: w.keyIndex().counts.Missing, ChangedOnDisk: changed}
	for _, row := range w.expressions("") {
		switch row.Status {
		case engine.VariableUnresolved:
			r.Unresolved = append(r.Unresolved, row)
		case engine.VariableReview:
			r.Review = append(r.Review, row)
		}
	}
	for _, row := range w.keyIndex().rows {
		if row.Problem {
			r.Problems = append(r.Problems, row.Key)
		}
		if e := w.current.keys[row.Key]; e != nil && e.manual && !e.hasText() && w.usages().keys[row.Key] == nil {
			r.EmptyManual = append(r.EmptyManual, row.Key)
		}
		if slices.ContainsFunc(w.project.ManagedLanguages, func(lang engine.Lang) bool {
			t := w.current.keys[row.Key].textIn(lang)
			return t != nil && t.IsPlural && t.OneValue == "" && t.OtherValue != ""
		}) {
			r.NoOne = append(r.NoOne, row.Key)
		}
	}
	return r, err
}

// changedOnDisk compares the project's files with what was loaded or written.
func (w *Workspace) changedOnDisk() ([]string, error) {
	w.filing.Lock()
	defer w.filing.Unlock()
	w.mu.Lock()
	project, stamps := w.project, w.stamps
	w.mu.Unlock()
	paths, err := engine.FilePaths(&project)
	if err != nil {
		return nil, err
	}
	now, err := engine.Stamp(&project)
	if err != nil {
		return nil, err
	}
	changed := engine.ChangedFiles(stamps, now, paths)
	for i, path := range changed {
		changed[i] = w.relative(path)
	}
	return changed, nil
}

func (w *Workspace) relative(path string) string {
	if name, err := filepath.Rel(w.root, path); err == nil {
		path = name
	}
	return filepath.ToSlash(path)
}

// file runs an operation on the project's files, which reports whether it changed the
// workspace, and then tells the listeners.
func (w *Workspace) file(operation func() (bool, error)) error {
	changed, err := func() (bool, error) {
		w.filing.Lock()
		defer w.filing.Unlock()
		return operation()
	}()
	if changed {
		w.notify()
	}
	return err
}

// Export writes the translations and the link decisions into the project, all files
// or none. If files were added, removed or changed since they were loaded, nothing is
// written and the error is ErrChangedOnDisk, unless overwrite is true. It is refused
// with ErrTranslating while a translation runs. Edits made meanwhile are kept, but not
// exported. Undo and redo stay available.
func (w *Workspace) Export(overwrite bool) error {
	return w.file(func() (bool, error) {
		w.mu.Lock()
		if w.translating {
			w.mu.Unlock()
			return false, ErrTranslating
		}
		exported := w.current
		project := w.projectWithLinks()
		expected := w.stamps
		w.mu.Unlock()

		if overwrite {
			expected = nil
		}
		stamps, err := w.writeFiles(&project, exported.translations(project.ManagedLanguages), expected)
		if err != nil {
			return false, err
		}

		w.mu.Lock()
		w.saved, w.base, w.typing = exported, exported, nil
		w.stamps, w.present, w.index = stamps, project.ManagedLanguages, nil
		w.draft.leftover = nil
		w.onDisk = make(map[engine.Key]bool)
		for key, e := range exported.keys {
			if e.hasText() {
				w.onDisk[key] = true
			}
		}
		w.mu.Unlock()
		_, _ = w.syncDraft(false) // DraftError tells if this fails: the export did not.
		return true, nil
	})
}

func (s *state) translations(langs []engine.Lang) engine.KeyLangMap {
	all := make(engine.KeyLangMap, len(s.keys))
	for key, e := range s.keys {
		all[key] = make(map[engine.Lang]engine.Translation, len(langs))
		for _, lang := range langs {
			if t := e.textIn(lang); t != nil {
				all[key][lang] = *t
			}
		}
	}
	return all
}
