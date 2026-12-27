package ui

import (
	"context"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/halsten-dev/lokyn"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/watch"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// session is the open project with the work that goes on for it.
type session struct {
	// id stands for the session in a Property, which compares the values that pointers lead
	// to. It would read the whole project while others change it.
	id   int64
	ws   *workspace.Workspace
	root string
	// changed holds a value if the workspace has changed since watch looked.
	changed chan struct{}
	// stale holds a value if the page does not show the latest state. As it holds only
	// one, many changes in a row are shown at once.
	stale chan struct{}

	mu      sync.Mutex
	ctx     context.Context // Nil while no work is taken.
	cancel  context.CancelFunc
	running sync.WaitGroup
	// launch starts a job. Tests replace it to have the job get ahead of who started it.
	launch func(job func())
}

var sessions atomic.Int64

func newSession(w *workspace.Workspace) *session {
	s := &session{id: sessions.Add(1), ws: w, root: w.Project().LocationPath, changed: make(chan struct{}, 1), stale: make(chan struct{}, 1)}
	s.launch = s.running.Go
	return s
}

// touch has the page show the state of the project again, soon. It never waits.
func (s *session) touch() { signal(s.stale) }

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// run starts a job on its own goroutine, unless the project is being closed. The job must
// end soon after its context does: leaving the project waits for it. It can be ahead of the
// caller, also at its end, so what it writes to must be set up before.
func (s *session) run(job func(context.Context)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ctx == nil {
		return false
	}
	ctx := s.ctx
	s.launch(func() { job(ctx) })
	return true
}

// stop cancels all jobs, waits for them and takes no more.
func (s *session) stop() {
	s.mu.Lock()
	if s.ctx != nil {
		s.cancel()
		s.ctx = nil
	}
	s.mu.Unlock()
	s.running.Wait()
}

// begins lets a session work, also again after it was stopped.
func (a *App) begins(s *session) {
	s.mu.Lock()
	s.ctx, s.cancel = context.WithCancel(context.Background())
	s.mu.Unlock()
	a.refresh(s)
	s.run(func(ctx context.Context) { a.keepShown(ctx, s) })
	s.run(func(ctx context.Context) { a.watch(ctx, s) })
}

// keepShown shows each change of the project.
func (a *App) keepShown(ctx context.Context, s *session) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stale:
			a.refresh(s)
			a.recheckExport(s)
			if a.outside.Get() && !s.ws.Dirty() { // Nothing is in the way of the files any more.
				a.checkDisk(s)
			}
		}
	}
}

// watch keeps the project's files watched. It starts again when the export folder is
// another one, on a goroutine of its own: the change can come from a callback of the
// watcher, which must not stop it.
func (a *App) watch(ctx context.Context, s *session) {
	stop := func() {}
	defer func() { stop() }()
	for first, watched := true, ""; ; first = false {
		if folder := s.ws.Project().ExportDir; first || folder != watched {
			stop()
			watched = folder
			a.watching.Set("")
			var err error
			stop, err = a.startWatch(s.root, []string{engine.PROJECT_DIR_NAME, filepath.FromSlash(folder)},
				func(kind watch.Kind) { a.filesChanged(ctx, s, kind) })
			if err != nil {
				stop = func() {}
				a.watching.Set(watchMessage(err))
			}
			// What changed before the watching began was not told.
			a.checkDisk(s)
			a.rescan(ctx, s)
		}
		select {
		case <-ctx.Done():
			return
		case <-s.changed:
		}
	}
}

func (a *App) filesChanged(ctx context.Context, s *session, kind watch.Kind) {
	switch kind {
	case watch.Sources:
		a.rescan(ctx, s)
	case watch.ProjectFiles:
		a.checkDisk(s)
		a.recheckExport(s)
	case watch.Incomplete:
		a.watching.Set(watchMessage(nil))
	}
}

// rescan ends early with ctx, so that nobody waits for a result that is not needed.
func (a *App) rescan(ctx context.Context, s *session) {
	err := s.ws.RescanContext(ctx)
	switch {
	case err == nil:
		a.scanning.Set("")
	case ctx.Err() == nil:
		a.scanning.Set(message(err))
	}
}

func (a *App) checkDisk(s *session) {
	changed, err := s.ws.CheckDisk()
	if err != nil {
		if s.ws.Dirty() { // This can take the place of what a failed export told.
			a.exportFailed(err)
		} else {
			a.fail(err)
		}
		return
	}
	a.outside.Set(changed && s.ws.Dirty())
}

// rescanNow is for the user, who also expects changed project files to be noticed.
func (a *App) rescanNow() {
	if s := a.current(); s != nil {
		s.run(func(ctx context.Context) {
			a.checkDisk(s)
			a.rescan(ctx, s)
		})
	}
}

func watchMessage(err error) string {
	text := lokyn.L("Not all changes to the files are noticed automatically. Choose Rescan after you change them.")
	if err != nil {
		text += "\n" + detail(err)
	}
	return text
}
