package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/halsten-dev/lokyn"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/settings"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// OpenProject opens the project of a folder in place of the one that is open, or offers
// to create one there. It returns at once. If it is called again meanwhile, only the
// last call counts. A project that is open stays so until the other one can be shown.
func (a *App) OpenProject(dir string) {
	n := a.begin(fmt.Sprintf(lokyn.L("Opening %s…"), filepath.Base(dir)), true)
	go func() {
		root, err := projectFolder(dir)
		if err == nil && a.isOpen(root) {
			a.finish(n, pageWorkspace)
			return
		}
		var w *workspace.Workspace
		if err == nil {
			w, err = a.openWorkspace(root, a.options())
		}
		switch {
		case errors.Is(err, engine.ErrNoProject):
			if a.isNewest(n) {
				a.showCreate(root)
				a.finish(n, pageCreate)
			}
		case err != nil:
			if a.finish(n, "") {
				a.fail(err)
				a.checkRecent()
			}
		default:
			a.adopt(n, w)
		}
	}()
}

func (a *App) options() workspace.Options { return workspace.Options{DraftDir: a.config.StateDir} }

// projectFolder returns the absolute path of an existing folder.
func projectFolder(dir string) (string, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", &notFolderError{root}
	}
	return root, nil
}

func (a *App) isOpen(root string) bool {
	s := a.current()
	if s == nil {
		return false
	}
	is, err := os.Stat(s.root)
	if err != nil {
		return false
	}
	asked, err := os.Stat(root)
	return err == nil && os.SameFile(is, asked)
}

func (a *App) current() *session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.session
}

// begin starts a request to open a project and makes older ones obsolete. The result
// identifies it.
func (a *App) begin(what string, cancellable bool) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opening++
	a.problem.Set("")
	a.cancellable.Set(cancellable)
	a.loading.Set(what)
	return a.opening
}

func (a *App) isNewest(n int) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opening == n
}

// finish ends a request and shows a page, or the one from before if page is empty. It
// does nothing and returns false if there is a newer request.
func (a *App) finish(n int, page string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.opening != n {
		return false
	}
	if page == "" {
		page = a.page.Get()
		if page == pageStart {
			page = a.home() // A project may have been opened since.
		}
	}
	a.loading.Set("")
	a.show(page)
	return true
}

// home returns the page below the others. Called with mu.
func (a *App) home() string {
	if a.session != nil {
		return pageWorkspace
	}
	return pageStart
}

func (a *App) show(page string) {
	a.page.Set(page)
	first := map[string]string{
		pageStart: openButton, pageCreate: exportField, pageWorkspace: backButton, pageSettings: "settings-back",
	}[page]
	if page == pageWorkspace && a.view.Get().Pending {
		first = restoreButton
	}
	a.focus(first)
}

func (a *App) goHome() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.problem.Set("")
	a.show(a.home())
}

func (a *App) cancelOpening() {
	a.mu.Lock()
	a.opening++
	n := a.opening
	a.mu.Unlock()
	a.finish(n, "")
}

// adopt shows a project that was just opened, after leaving the one before, or closes it
// if nobody waits for it any more. It takes over w.
func (a *App) adopt(n int, w *workspace.Workspace) {
	a.switching.Lock()
	defer a.switching.Unlock()
	root := w.Project().LocationPath
	drop := func() {
		_ = w.Close() // It has no edits.
		a.closed(root)
	}
	if !a.isNewest(n) {
		drop()
		return
	}
	a.cancellable.Set(false) // From here on the project before is gone.
	if err := a.leave(); err != nil {
		drop()
		if a.finish(n, pageWorkspace) {
			a.problem.Set(leaveMessage(err))
		}
		return
	}

	s := newSession(w)
	a.watching.Set("")
	a.scanning.Set("")
	a.outside.Set(false)
	a.askDiscard.Set(false)
	a.mu.Lock()
	a.session = s
	a.mu.Unlock()
	a.begins(s)
	a.finish(n, pageWorkspace)
	a.updateSettings(func(s *settings.Settings) { s.AddRecent(root) })
}

// Leave closes the open project, if any, after its running work is cancelled and has
// ended. Edits that are not exported stay in the recovery draft. If they cannot be
// saved there, the project stays open and the user is told; calling Leave again closes
// it all the same. A project that is just being opened is dropped. Not to be called on
// the UI thread.
func (a *App) Leave() error {
	a.cancelOpening()
	a.switching.Lock()
	defer a.switching.Unlock()
	err := a.leave()
	if err != nil {
		a.problem.Set(leaveMessage(err))
	}
	return err
}

// leave is called with switching.
func (a *App) leave() error {
	s := a.current()
	if s == nil {
		return nil
	}
	s.stop()
	if err := s.ws.Close(); err != nil {
		a.begins(s) // The edits are still there. The next Close gives no error.
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.session = nil
	if a.page.Get() == pageWorkspace {
		a.show(pageStart)
	}
	return nil
}

func (a *App) back() {
	a.problem.Set("")
	go func() {
		if a.Leave() == nil {
			a.checkRecent()
		}
	}()
}
