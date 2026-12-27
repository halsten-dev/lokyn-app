// Package workspace holds the open project and every rule about its keys, without
// any user interface. Everything exported is safe to use from any goroutine.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/halsten-dev/lokyn-app/engine"
)

// Translator translates a text with an online service.
type Translator interface {
	Translate(ctx context.Context, text string, source, target engine.Lang) (string, error)
}

// Options holds what a workspace needs from the application.
type Options struct {
	Translator Translator
	DraftDir   string
}

// Workspace is an open project: its files as they were loaded, what the last scan
// found in the code, and the user's edits.
type Workspace struct {
	options Options

	// scanning is held during a scan and taken before mu, so that scans neither
	// overlap nor apply out of order. It guards scan and source.
	scanning sync.Mutex
	scan     func(context.Context) (engine.ScanResult, error)
	source   func(file string) ([]byte, bool) // The code that the last scan used.

	// filing is held while the project's files are read again or written, and taken
	// before mu, so that these operations do not mix. Never held in listeners.
	filing sync.Mutex
	root   string
	// Replaced by tests, to do something while the files are used.
	loadFiles  func(dir string) (engine.ProjectFiles, error)
	writeFiles func(*engine.Project, engine.KeyLangMap, engine.Stamps) (engine.Stamps, error)

	mu sync.Mutex // Guards what follows. Never held in listeners or to use files.
	// project has no link decisions: they are in the state, to be undoable.
	project engine.Project
	onDisk  map[engine.Key]bool // The keys of the translation files.
	stamps  engine.Stamps       // Of the files as they were loaded or written.
	present []engine.Lang       // The languages that have a file, unless it is blank.
	found   *engine.ScanResult  // Replaced, never changed.
	// sources holds the code that found describes, for the files with expressions.
	sources map[string][]byte
	// seen holds every expression of the scans so far, as it was last found. For one
	// that is gone, the project file tells neither its type nor its blocks.
	seen   map[engine.Var]engine.DiscoveredVar
	places keyPlaces
	// dismissed holds the renames that the user does not want.
	dismissed map[renamePair]bool
	// translating is true while a translation job runs.
	translating bool
	history
	used        *usages  // Use usages().
	index       *index   // Use keyIndex(). To be cleared when onDisk or project changes.
	renames     *renames // Use renamePairs() or Renames(). See forgetRenames.
	renameRound int      // Counts the calls of forgetRenames.
	listeners   []*func()
	matching    func() // Called by tests, while the keys are compared for renames.
	draft       draftKeeper
}

// Open opens the project of a folder and scans its code. It writes nothing.
func Open(dir string, o Options) (*Workspace, error) {
	files, err := engine.LoadProject(dir)
	if err != nil {
		return nil, err
	}
	return load(files, o)
}

// Create creates a project in a folder that has none and opens it. exportDir is
// relative to the folder, and the first language is the main one.
func Create(dir, exportDir string, langs []string, o Options) (*Workspace, error) {
	if _, err := os.Stat(dir); err != nil {
		return nil, fmt.Errorf("%w; choose an existing folder", err)
	}
	project, err := engine.ProjectNew(dir, exportDir, langs)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(project.LocationPath, engine.PROJECT_DIR_NAME, engine.PROJECT_FILE_NAME)
	if _, err := os.Lstat(file); err == nil {
		return nil, fmt.Errorf("%s already exists; open the project instead", file)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w; check the folder and try again", err)
	}
	// Saved last, so that a folder that cannot be opened gets no project.
	files, err := engine.LoadTranslations(&project)
	if err != nil {
		return nil, err
	}
	w, err := load(files, o)
	if err != nil {
		return nil, err
	}
	saved, err := engine.SaveProjectFile(&project, files.Stamps)
	if err != nil {
		return nil, fmt.Errorf("creating %s: %w; check the folder and try again", file, err)
	}
	maps.Copy(w.stamps, saved)
	return w, nil
}

// ErrNoLanguage refuses what needs a main language, in a project without any.
var ErrNoLanguage = errors.New("the project has no language; add one in the project settings")

// ErrClosed refuses edits of a workspace that is closed. Nothing would keep them.
var ErrClosed = errors.New("the project is closed")

func load(files engine.ProjectFiles, o Options) (*Workspace, error) {
	scanner := engine.NewScanner(files.Project.LocationPath)
	w := &Workspace{
		options: o,
		root:    files.Project.LocationPath,
		scan:    scanner.ScanContext,
		source:  scanner.Source,
		seen:    make(map[engine.Var]engine.DiscoveredVar),

		loadFiles:  engine.LoadProject,
		writeFiles: engine.Export,
	}
	w.adopt(files)
	if err := w.rescan(context.Background()); err != nil {
		return nil, err
	}
	w.findDraft()
	return w, nil
}

// adopt makes what was read from the files the current state, without any history.
func (w *Workspace) adopt(files engine.ProjectFiles) {
	project := files.Project
	w.onDisk = make(map[engine.Key]bool, len(files.Translations))
	for key := range files.Translations {
		w.onDisk[key] = true
	}
	w.history = newHistory(&state{keys: newEntries(files.Translations), links: &links{
		keys: project.VarsKeysLink, ignored: project.VarsIgnored, fingerprints: project.VarsFingerprint,
	}})
	project.VarsKeysLink, project.VarsIgnored, project.VarsFingerprint = nil, nil, nil
	w.project, w.stamps, w.present, w.index = project, files.Stamps, files.Present, nil
}

// Close stops the notifications and the background work. Edits that are not exported
// are first written to the recovery draft, unless DiscardDraft was called since the
// last one. If they cannot be saved there, also because the draft file belongs to a
// newer version of the app or there is no DraftDir, the error tells why and nothing is
// closed: go on, or try again. Only Abandon gives these edits up. A translation job must
// have ended before.
func (w *Workspace) Close() error {
	for {
		if changed, err := w.syncDraft(false); err != nil {
			if changed {
				w.notify()
			}
			return err
		}
		if w.closeIfSafe() {
			return nil
		}
	}
}

// closeIfSafe closes unless there was another edit since the draft was written.
func (w *Workspace) closeIfSafe() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.draft.closed && !w.draftIsCurrent() {
		return false
	}
	w.close()
	return true
}

// Abandon closes without saving the edits that the recovery draft does not have yet.
// They are lost, so call it only if the user says so after Close failed. A draft that was
// written before stays.
func (w *Workspace) Abandon() {
	w.draft.working.Lock() // Not while a draft is being written.
	defer w.draft.working.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.close()
}

// close is called with mu.
func (w *Workspace) close() {
	w.listeners = nil
	w.draft.closed = true
	w.draft.stopTimer()
}

// OnChange calls f once after each operation that changed something, and after every
// Rescan, even one that failed or found nothing new. It runs on the goroutine of that
// operation, or on another one when the DraftError changes. f may use the workspace. A call that is
// already on its way can still arrive after cancel.
func (w *Workspace) OnChange(f func()) (cancel func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	listener := &f
	w.listeners = append(w.listeners, listener)
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.listeners = slices.DeleteFunc(slices.Clone(w.listeners), func(l *func()) bool { return l == listener })
	}
}

func (w *Workspace) notify() {
	w.mu.Lock()
	listeners := slices.Clone(w.listeners)
	w.mu.Unlock()
	for _, listener := range listeners {
		(*listener)()
	}
}

// change runs an operation that reports whether it changed something, and then
// tells the listeners. After Close it does nothing and returns ErrClosed.
func (w *Workspace) change(operation func() (bool, error)) error {
	changed, err := func() (bool, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.draft.closed {
			return false, ErrClosed
		}
		changed, err := operation()
		w.scheduleDraft()
		return changed, err
	}()
	if changed {
		w.notify()
	}
	return err
}

// Project returns a copy of the project with the current link decisions.
func (w *Workspace) Project() engine.Project {
	w.mu.Lock()
	defer w.mu.Unlock()
	project := w.projectWithLinks().CloneVariableLinks()
	project.ManagedLanguages = slices.Clone(project.ManagedLanguages)
	return project
}

// projectWithLinks shares its maps with the state: they must not be changed.
func (w *Workspace) projectWithLinks() engine.Project {
	return w.projectWith(w.current.links)
}

func (w *Workspace) projectWith(links *links) engine.Project {
	project := w.project
	project.VarsKeysLink, project.VarsIgnored, project.VarsFingerprint = links.keys, links.ignored, links.fingerprints
	return project
}

// Rescan reads the code again. Other calls do not wait for it, and edits made
// meanwhile are kept. If it fails, what the last scan found stays.
func (w *Workspace) Rescan() error { return w.RescanContext(context.Background()) }

// RescanContext is a Rescan that ends early when ctx does. Then it returns the error of
// ctx, and nothing has happened.
func (w *Workspace) RescanContext(ctx context.Context) error {
	err := w.rescan(ctx)
	if err == nil || ctx.Err() == nil {
		w.notify() // Without any lock, so that a listener can rescan.
	}
	return err
}

func (w *Workspace) rescan(ctx context.Context) error {
	w.scanning.Lock()
	defer w.scanning.Unlock()
	result, err := w.scan(ctx)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	sources := make(map[string][]byte)
	if err == nil {
		for _, v := range result.Vars {
			for _, use := range v.Uses {
				if content, ok := w.source(use.File); ok {
					sources[use.File] = content
				}
			}
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if err != nil {
		if w.found != nil {
			// What it holds may be out of date, so no key may be removed for it.
			stale := *w.found
			stale.Broken = []engine.BrokenFile{{File: ".", Err: err}}
			w.found = &stale
		}
		return fmt.Errorf("scanning %s: %w; check the folder and scan again", w.project.LocationPath, err)
	}
	if w.places.add(&result) {
		w.forgetRenames()
	}
	w.found, w.sources = &result, sources
	for _, v := range result.Vars {
		w.seen[v.Var] = v
	}
	if len(result.Broken) == 0 {
		w.dropStaleFingerprints(result.Vars)
	}
	w.scheduleDraft() // It holds fingerprints.
	return nil
}

// Broken returns the source files that could not be read. While there are any,
// the scan is incomplete. After a failed Rescan that is the project folder, ".".
func (w *Workspace) Broken() []engine.BrokenFile {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.found.Broken)
}
