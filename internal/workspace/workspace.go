// Package workspace holds the open project and every rule about its keys, without
// any user interface. Everything exported is safe to use from any goroutine.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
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
	scan     func() (engine.ScanResult, error)
	source   func(file string) ([]byte, bool) // The code that the last scan used.

	mu sync.Mutex // Guards what follows. Never held while calling listeners.
	// project has no link decisions: they are in the state, to be undoable.
	project engine.Project
	onDisk  map[engine.Key]bool // The keys of the translation files.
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
	used      *usages  // Use usages().
	index     *index   // Use keyIndex(). To be cleared when onDisk or project changes.
	renames   *renames // Use renamePairs(). To be cleared when places or dismissed changes.
	listeners []*func()
}

// Open opens the project of a folder and scans its code. It writes nothing.
func Open(dir string, o Options) (*Workspace, error) {
	project, err := engine.OpenProject(dir)
	if err != nil {
		return nil, err
	}
	return load(project, o)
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
	w, err := load(project, o)
	if err != nil {
		return nil, err
	}
	if err := engine.ProjectSave(&project); err != nil {
		return nil, fmt.Errorf("creating %s: %w; check the folder and try again", file, err)
	}
	return w, nil
}

func load(project engine.Project, o Options) (*Workspace, error) {
	translations, err := engine.ImportTranslations(&project)
	if err != nil {
		return nil, err
	}
	scanner := engine.NewScanner(project.LocationPath)
	w := &Workspace{
		options: o,
		scan:    scanner.Scan,
		source:  scanner.Source,
		seen:    make(map[engine.Var]engine.DiscoveredVar),
		onDisk:  make(map[engine.Key]bool, len(translations)),
	}
	for key := range translations {
		w.onDisk[key] = true
	}
	w.history = newHistory(&state{keys: newEntries(translations), links: &links{
		keys: project.VarsKeysLink, ignored: project.VarsIgnored, fingerprints: project.VarsFingerprint,
	}})
	project.VarsKeysLink, project.VarsIgnored, project.VarsFingerprint = nil, nil, nil
	w.project = project
	if err := w.rescan(); err != nil {
		return nil, err
	}
	return w, nil
}

// Close stops the notifications.
func (w *Workspace) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.listeners = nil
	return nil
}

// OnChange calls f once after each edit, undo, redo or dismissal that changed
// something, and after every Rescan, even one that failed or found nothing new. It
// runs on the goroutine of that operation. f may use the workspace. A call that is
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
// tells the listeners.
func (w *Workspace) change(operation func() (bool, error)) error {
	changed, err := func() (bool, error) {
		w.mu.Lock()
		defer w.mu.Unlock()
		return operation()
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
func (w *Workspace) Rescan() error {
	err := w.rescan()
	w.notify() // Without any lock, so that a listener can rescan.
	return err
}

func (w *Workspace) rescan() error {
	w.scanning.Lock()
	defer w.scanning.Unlock()
	result, err := w.scan()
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
		w.renames = nil
	}
	w.found, w.sources = &result, sources
	for _, v := range result.Vars {
		w.seen[v.Var] = v
	}
	if len(result.Broken) == 0 {
		w.dropStaleFingerprints(result.Vars)
	}
	return nil
}

// Broken returns the source files that could not be read. While there are any,
// the scan is incomplete. After a failed Rescan that is the project folder, ".".
func (w *Workspace) Broken() []engine.BrokenFile {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.found.Broken)
}
