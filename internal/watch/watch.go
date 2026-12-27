// Package watch tells when the code or the files of a project change.
package watch

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/halsten-dev/lokyn-app/engine"
)

// Kind is what changed.
type Kind int

const (
	Sources      Kind = iota // Code that a scan reads.
	ProjectFiles             // The JSON files in the extra folders.
	// Incomplete is told once, when a new folder cannot be watched, mostly for the
	// system's limit. From then on some changes are only noticed when the user rescans.
	Incomplete
)

// quiet is how long no file may change before it is told, since one save or one branch
// switch makes many changes.
const quiet = 400 * time.Millisecond

// Start calls on, one call at a time, some moments after files changed: once for each
// kind, however many files. extra holds the folder of the project file and the export
// folder, relative to root or absolute. They need not exist yet. An error means that
// nothing is watched, so the user has to rescan by hand.
//
// After stop returns, on is not called any more. It waits for a call that is running,
// so it must not be called from on, nor while something that on waits for is held, or
// it never returns. It can be called several times.
func Start(root string, extra []string, on func(Kind)) (stop func(), err error) {
	return startWith(root, extra, on, folders.Add)
}

// folders watches folders, and not what is in the folders below them. It may tell more
// than that. Where the system can, it does not keep them open.
type folders interface {
	Add(folder string) error
	Remove(folder string) error
	// Close closes the channel of events. It must not run while another call does.
	Close() error
}

// startWith lets tests refuse to watch a folder.
func startWith(root string, extra []string, on func(Kind), add func(folders, string) error) (stop func(), err error) {
	failed := func(err error) (func(), error) {
		return nil, fmt.Errorf("watching %s: %w; changes are only noticed when you rescan", root, err)
	}
	given, err := filepath.Abs(root)
	if err != nil {
		return failed(err)
	}
	// Scans follow a linked root too.
	real, err := filepath.EvalSymlinks(given)
	if err != nil {
		return failed(err)
	}
	files, events, problems, err := newFolders(real)
	if err != nil {
		return failed(err)
	}
	w := &watcher{
		files: files, told: events, problems: problems, root: real, on: on, addTo: add,
		watched: make(map[string]bool), due: make(map[Kind]bool),
		events: make(chan fsnotify.Event), done: make(chan struct{}),
	}
	for _, folder := range extra {
		if filepath.IsAbs(folder) {
			if name, err := filepath.Rel(given, folder); err == nil && filepath.IsLocal(name) {
				folder = filepath.Join(real, name)
			}
		} else {
			folder = filepath.Join(real, folder)
		}
		w.extra = append(w.extra, filepath.Clean(folder))
	}
	// Runs first: on some systems, adding a folder waits until events are taken.
	w.queueing.Go(w.queue)
	err = w.addAll()
	if err == nil && !w.watched[real] {
		err = errors.New("the folder cannot be read")
	}
	if err != nil {
		w.stop()
		if errors.Is(err, syscall.ENOSPC) {
			err = errors.New("the system's limit of watched folders is reached (fs.inotify.max_user_watches)")
		}
		return failed(err)
	}
	w.running.Go(w.run)
	return w.stop, nil
}

type watcher struct {
	files    folders
	told     <-chan fsnotify.Event // By files.
	problems <-chan error          // Of files.
	root     string
	extra    []string
	on       func(Kind)
	addTo    func(folders, string) error

	events   chan fsnotify.Event // Those told, through queue.
	done     chan struct{}
	once     sync.Once      // Closes done.
	closing  sync.Once      // Closes files.
	running  sync.WaitGroup // run
	queueing sync.WaitGroup // queue, which ends when files is closed.

	// These belong to run.
	watched map[string]bool // Folders. What is in them is watched, but not below.
	due     map[Kind]bool
	partial bool // Incomplete was told, or is due.
}

func (w *watcher) stop() {
	w.once.Do(func() { close(w.done) })
	// On Windows, adding or removing a folder never returns if files is closed meanwhile.
	// So run ends first, and queue takes events until then.
	w.running.Wait()
	w.closing.Do(func() { w.files.Close() })
	w.queueing.Wait()
}

// overflow stands for events that were lost.
var overflow = fsnotify.Event{}

// queue takes events and errors at any time. If files had to wait for that, a slow
// callback could make it lose events, and it can hold a lock that handle needs.
func (w *watcher) queue() {
	var waiting []fsnotify.Event
	for {
		var out chan fsnotify.Event
		var next fsnotify.Event
		if len(waiting) > 0 {
			out, next = w.events, waiting[0]
		}
		select {
		case event, ok := <-w.told:
			if !ok {
				return
			}
			waiting = append(waiting, event)
		case err := <-w.problems:
			// The others are about single folders that are gone by now.
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				waiting = append(waiting, overflow)
			}
		case out <- next:
			waiting = waiting[1:]
		}
	}
}

func (w *watcher) run() {
	timer := time.NewTimer(quiet)
	timer.Stop()
	defer timer.Stop()
	for {
		changed := false
		select {
		case <-w.done:
			return
		case event := <-w.events:
			changed = w.handle(event)
		case <-timer.C:
			for _, kind := range []Kind{Sources, ProjectFiles, Incomplete} {
				if !w.due[kind] {
					continue
				}
				select {
				case <-w.done:
					return
				default:
				}
				delete(w.due, kind)
				w.on(kind)
			}
		}
		if changed {
			timer.Reset(quiet)
		}
	}
}

// handle keeps the watched folders up to date and reports whether something changed
// that matters. Folders are watched rather than files, which many programs replace
// when they save.
func (w *watcher) handle(event fsnotify.Event) bool {
	if event == overflow {
		// Anything can have changed, folders as well.
		w.forget(w.root)
		w.check(w.addAll())
		w.due[Sources], w.due[ProjectFiles] = true, true
		return true
	}
	if event.Op&^fsnotify.Chmod == 0 {
		return false
	}
	path := filepath.Clean(event.Name)
	changed := false
	mark := func(kind Kind) { w.due[kind], changed = true, true }

	if event.Has(fsnotify.Remove) || event.Has(fsnotify.Rename) {
		// Also after a rename: the watches would go on under the old names.
		if w.forget(path) && w.inSources(path) {
			mark(Sources)
		}
	}
	leads := w.leadsToExtra(path)
	if event.Has(fsnotify.Create) {
		if info, err := os.Lstat(path); err == nil && info.IsDir() && w.inSources(path) {
			found, err := w.addSources(path)
			if found {
				mark(Sources)
			}
			changed = w.check(err) || changed
		}
		if leads {
			changed = w.check(w.addExtra()) || changed
		}
	}
	if leads && !event.Has(fsnotify.Write) {
		mark(ProjectFiles)
	}
	if engine.IsSource(filepath.Base(path)) && w.inSources(filepath.Dir(path)) {
		mark(Sources)
	}
	if filepath.Ext(path) == ".json" && slices.Contains(w.extra, filepath.Dir(path)) {
		mark(ProjectFiles)
	}
	return changed
}

// check has it told that a folder could not be watched. It reports whether that is new.
func (w *watcher) check(err error) bool {
	if err == nil || w.partial {
		return false
	}
	w.partial, w.due[Incomplete] = true, true
	return true
}

func (w *watcher) addAll() error {
	if _, err := w.addSources(w.root); err != nil {
		return err
	}
	return w.addExtra()
}

// add watches a folder. One that is gone or may not be read is left out.
func (w *watcher) add(folder string) error {
	if w.watched[folder] {
		return nil
	}
	select {
	case <-w.done: // stop waits, and there can be many folders.
		return fsnotify.ErrClosed
	default:
	}
	err := w.addTo(w.files, folder)
	if err != nil {
		// Some systems have other errors for a folder that goes meanwhile.
		if _, gone := os.Lstat(folder); errors.Is(gone, fs.ErrNotExist) {
			return nil
		}
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return nil
	}
	if err == nil {
		w.watched[folder] = true
	}
	return err
}

// addSources watches a folder and those below that scans read, and reports whether
// there is any code.
func (w *watcher) addSources(folder string) (found bool, err error) {
	// Before looking into it, so that nothing is created unnoticed in between.
	if err := w.add(folder); err != nil {
		return false, err
	}
	entries, _ := os.ReadDir(folder)
	for _, entry := range entries {
		switch {
		case !entry.IsDir():
			found = found || engine.IsSource(entry.Name())
		case !engine.SkipsFolder(entry.Name()):
			below, err := w.addSources(filepath.Join(folder, entry.Name()))
			if err != nil {
				return false, err
			}
			found = found || below
		}
	}
	return found, nil
}

// addExtra watches the extra folders and those that lead to them, to notice when they
// are created, removed or renamed.
func (w *watcher) addExtra() error {
	for _, folder := range w.extra {
		path := []string{folder}
		if name, err := filepath.Rel(w.root, folder); err != nil || !filepath.IsLocal(name) {
			path = append(path, filepath.Dir(folder))
		} else {
			for parent := folder; parent != w.root; {
				parent = filepath.Dir(parent)
				path = append(path, parent)
			}
		}
		for _, part := range slices.Backward(path) {
			if info, err := os.Stat(part); err != nil || !info.IsDir() {
				break
			}
			if err := w.add(part); err != nil {
				return err
			}
		}
	}
	return nil
}

// forget stops watching a folder and all below, and reports whether there were any.
func (w *watcher) forget(folder string) bool {
	any := false
	for path := range w.watched {
		if within(folder, path) {
			_ = w.files.Remove(path) // It may be gone already.
			delete(w.watched, path)
			any = true
		}
	}
	return any
}

func within(folder, path string) bool {
	name, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(name)
}

// inSources reports whether scans read what is in a folder.
func (w *watcher) inSources(folder string) bool {
	name, err := filepath.Rel(w.root, folder)
	if err != nil || !filepath.IsLocal(name) {
		return false
	}
	return name == "." || !slices.ContainsFunc(strings.Split(name, string(filepath.Separator)), engine.SkipsFolder)
}

func (w *watcher) leadsToExtra(path string) bool {
	return slices.ContainsFunc(w.extra, func(folder string) bool { return within(path, folder) })
}
