package workspace

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// ErrReportOutdated refuses an export that would not be the one that the user confirmed.
var ErrReportOutdated = errors.New("what the export does has changed since it was shown")

// ExportReport tells what the user should know before an export.
type ExportReport struct {
	Unresolved, Review []ExpressionRow
	// Problems holds the keys whose types disagree, and NoOne the plural ones that
	// have a text for other but none for one in some language.
	Problems, NoOne []engine.Key
	// EmptyManual holds the keys made by hand that nothing uses and that have no text.
	// The files cannot hold them, so they are gone when the project is next opened.
	EmptyManual []engine.Key
	// LeftOut holds the earlier edits that could not be restored. The export ends the
	// draft, which is the only place that has them.
	LeftOut []LeftOut
	Broken  []engine.BrokenFile
	Missing int // How many keys lack a text.
	// ChangedOnDisk holds the files that are not what they were when they were
	// loaded, relative to the project and slash-separated.
	ChangedOnDisk []string

	disk engine.Stamps // What the files held. Nil if they could not be read.
}

// NeedsConfirmation reports whether to ask the user before the export. Missing texts
// are no reason.
func (r ExportReport) NeedsConfirmation() bool {
	return len(r.Unresolved)+len(r.Review)+len(r.Problems)+len(r.NoOne)+len(r.EmptyManual)+len(r.LeftOut)+len(r.Broken)+len(r.ChangedOnDisk) > 0
}

// Same reports whether a user who has confirmed r has confirmed other too.
func (r ExportReport) Same(other ExportReport) bool {
	return r.sameAs(other) && maps.Equal(r.disk, other.disk)
}

// sameAs is Same but for the files, which an export compares when it replaces them.
func (r ExportReport) sameAs(other ExportReport) bool {
	return reflect.DeepEqual(r.Unresolved, other.Unresolved) && reflect.DeepEqual(r.Review, other.Review) &&
		slices.Equal(r.Problems, other.Problems) && slices.Equal(r.NoOne, other.NoOne) &&
		slices.Equal(r.EmptyManual, other.EmptyManual) && reflect.DeepEqual(r.LeftOut, other.LeftOut) &&
		slices.EqualFunc(r.Broken, other.Broken, func(a, b engine.BrokenFile) bool {
			return a.File == b.File && fmt.Sprint(a.Err) == fmt.Sprint(b.Err)
		})
}

// CheckExport tells what an export would do now. It writes nothing. If the files
// cannot be read, or if one that changed outside is not a valid translation file or has two
// decisions about an expression, the rest of the report is still complete, but cannot be exported.
func (w *Workspace) CheckExport() (ExportReport, error) {
	changed, disk, err := w.changedOnDisk()

	w.mu.Lock()
	defer w.mu.Unlock()
	r := w.report()
	r.ChangedOnDisk, r.disk = changed, disk
	return r, err
}

// report is everything of a report but the files. Called with mu.
func (w *Workspace) report() ExportReport {
	r := ExportReport{Broken: slices.Clone(w.found.Broken), LeftOut: w.leftOut(), Missing: w.keyIndex().counts.Missing}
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
	return r
}

// changedOnDisk compares the project's files with what was loaded or written. It also
// returns what they hold now. If one has changed, it fails if they are not readable, so that
// no export replaces them.
func (w *Workspace) changedOnDisk() ([]string, engine.Stamps, error) {
	w.filing.Lock()
	defer w.filing.Unlock()
	w.mu.Lock()
	project, stamps := w.project, w.stamps
	w.mu.Unlock()
	paths, err := engine.FilePaths(&project)
	if err != nil {
		return nil, nil, err
	}
	now, err := engine.Stamp(&project)
	if err != nil {
		return nil, nil, err
	}
	changed := engine.ChangedFiles(stamps, now, paths)
	if len(changed) > 0 {
		// Nobody can agree to replace a file without knowing which texts go with it.
		files, err := readable(&project)
		if err != nil {
			return nil, nil, err
		}
		now = files // They can have changed again. What counts is what was read.
		changed = engine.ChangedFiles(stamps, now, paths)
	}
	for i, path := range changed {
		changed[i] = w.relative(path)
	}
	return changed, now, nil
}

// readable stamps the project's files, but fails if one has something that an export would
// drop without anybody knowing: a translation file that cannot be read, or two decisions
// about one expression in the project file.
func readable(project *engine.Project) (engine.Stamps, error) {
	stamps, err := engine.CheckProjectFile(project)
	if err != nil {
		return nil, err
	}
	files, err := engine.LoadTranslations(project)
	if err != nil {
		return nil, err
	}
	maps.Copy(stamps, files.Stamps)
	return stamps, nil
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
// written and the error is ErrChangedOnDisk, unless overwrite is true. Even then no
// translation file is replaced that cannot be read, nor a project file with two decisions
// about an expression. It is refused
// with ErrTranslating while a translation runs. Edits made meanwhile are kept, but not
// exported. Undo and redo stay available.
func (w *Workspace) Export(overwrite bool) error {
	return w.export(func() (engine.Stamps, error) {
		if overwrite {
			return nil, nil
		}
		return w.stamps, nil
	})
}

// ExportReported is Export for a user who has seen a report of CheckExport. It replaces
// the files that the report names as changed, but only while they hold what they held
// then: otherwise the error is ErrChangedOnDisk. If anything else to confirm is different
// by now, it is ErrReportOutdated. In both cases nothing is written.
func (w *Workspace) ExportReported(seen ExportReport) error {
	return w.export(func() (engine.Stamps, error) {
		if seen.disk == nil || !seen.sameAs(w.report()) {
			return nil, fmt.Errorf("%w; nothing was written", ErrReportOutdated)
		}
		return seen.disk, nil
	})
}

// export writes the current state if allowed agrees, which is called with mu and returns
// what the files must hold, or nil if that does not matter.
func (w *Workspace) export(allowed func() (engine.Stamps, error)) error {
	return w.file(func() (bool, error) {
		w.mu.Lock()
		if w.translating {
			w.mu.Unlock()
			return false, ErrTranslating
		}
		expected, err := allowed()
		exported := w.current
		project := w.projectWithLinks()
		w.mu.Unlock()
		if err == nil && expected == nil {
			_, err = readable(&project)
		}
		if err != nil {
			return false, err
		}
		stamps, err := w.writeFiles(&project, exported.translations(project.ManagedLanguages), expected)
		if err != nil {
			return false, err
		}

		w.mu.Lock()
		w.saved, w.base, w.typing = exported, exported, nil
		w.stamps, w.present, w.index = stamps, project.ManagedLanguages, nil
		w.draft.leftOut = nil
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
