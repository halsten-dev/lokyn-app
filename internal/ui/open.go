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
	a.mu.Lock()
	defer a.mu.Unlock()
	a.openLocked(dir)
}

// openLocked is OpenProject with mu held.
func (a *App) openLocked(dir string) {
	n := a.begin(fmt.Sprintf(lokyn.L("Opening %s…"), filepath.Base(dir)), true)
	go func() {
		root, err := projectFolder(dir)
		if err == nil && a.showIfOpen(n, root) {
			return
		}
		var w *workspace.Workspace
		if err == nil {
			w, err = a.openWorkspace(root, a.options())
		}
		switch {
		case errors.Is(err, engine.ErrNoProject):
			a.finish(n, pageCreate, func() { a.showCreate(root) })
		case err != nil:
			if a.finish(n, "", func() { a.fail(err) }) {
				a.checkRecent()
			}
		default:
			if a.adopt(n, w, "") {
				a.updateSettings(func(s *settings.Settings) { s.AddRecent(root) })
			}
		}
	}()
}

// showIfOpen ends the request n if root is the open project. It first waits for a switch
// that is on its way, since that may be about to close it.
func (a *App) showIfOpen(n int, root string) bool {
	a.switching.Lock()
	defer a.switching.Unlock()
	if !a.isOpen(root) {
		return false
	}
	a.finish(n, pageWorkspace)
	return true
}

func (a *App) options() workspace.Options {
	return workspace.Options{DraftDir: a.config.StateDir, Translator: a.translator()}
}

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
// identifies it. Called with mu.
func (a *App) begin(what string, cancellable bool) int {
	a.opening++
	a.waiting, a.next, a.afterLeave = true, "", nil
	a.problem.Set("")
	a.askLeave(nil)
	a.exporting.open.Set(false) // Its answer could only come too late.
	a.cancellable.Set(cancellable)
	a.loading.Set(what)
	return a.opening
}

// finish ends a request, with a page to show, or the one from before if page is empty.
// It does nothing and returns false if there is a newer request. Otherwise it calls
// prepare first, which must not lock mu.
func (a *App) finish(n int, page string, prepare ...func()) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.opening != n {
		return false
	}
	for _, f := range prepare {
		f()
	}
	a.waiting, a.next = false, page
	a.settle()
	return true
}

// settle shows a page again once no project is being opened or left. Whether that is the
// start page or the project depends only on whether there is one. Called with mu.
func (a *App) settle() {
	if a.waiting || a.leaves > 0 {
		return
	}
	page := a.next
	a.next = ""
	if page == "" {
		page = a.page.Get()
	}
	if page == pageStart || page == pageWorkspace || page == pageProject && a.session == nil {
		page = a.home()
	}
	a.loading.Set("")
	a.show(page)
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
	if page != pageSettings {
		a.keyForm.forget()
	}
	first := map[string]string{
		pageStart: openButton, pageCreate: exportField, pageWorkspace: searchField, pageSettings: keyField,
		pageProject: "project-export",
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

// cancelOpening ends the newest request. If a project is being left already, that goes on
// and stays visible.
func (a *App) cancelOpening() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opening++
	a.waiting, a.next = false, ""
	a.showClosing()
	a.settle()
}

// adopt shows a project that was just opened, after leaving the one before. It closes it
// and returns false if that fails, or if nobody waits for it any more. It takes over w.
// created is its folder if it is a new project, or empty.
func (a *App) adopt(n int, w *workspace.Workspace, created string) bool {
	a.switching.Lock()
	defer a.switching.Unlock()
	root := w.Project().LocationPath
	drop := func() bool {
		_ = w.Close() // It has no edits.
		a.closed(root)
		return false
	}
	a.mu.Lock()
	if a.opening != n {
		a.mu.Unlock()
		return drop()
	}
	a.leaves++
	a.cancellable.Set(false) // From here on the project before is gone.
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.endLeave()
	}()

	before := a.current()
	if err := a.leave(consent{}); err != nil {
		a.finish(n, pageWorkspace, func() {
			q := newLeaveQuestion(before, err, purpose{open: root})
			q.created = created
			a.askLeave(q)
		})
		return drop()
	}

	s := newSession(w)
	a.mu.Lock()
	if a.opening != n { // Leaving can take some time.
		a.mu.Unlock()
		return drop()
	}
	a.session = s
	a.mu.Unlock()
	w.SetTranslator(a.translator()) // The key can have changed while the project was opened.
	a.watching.Set("")
	a.scanning.Set("")
	a.outside.Set(false)
	a.resetPage()
	a.version.Add(1)
	s.ws.OnChange(func() {
		a.version.Add(1)
		s.touch()
		a.post(a.showExpression) // Not only with the rest: a check of its keys is outdated.
		signal(s.changed)
	})
	a.begins(s)
	a.finish(n, pageWorkspace)
	return true
}
