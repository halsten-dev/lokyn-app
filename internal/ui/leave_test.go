package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// unsaved opens a project with an edit that cannot be saved for later. repair makes that
// possible again.
func unsaved(t *testing.T) (a *App, x *harness, repair func()) {
	t.Helper()
	c := testConfig(t)
	c.StateDir = filepath.Join(c.StateDir, "file")
	c.Path = newProject(t, "shop")
	a, x = start(t, c)
	x.waitOn("project-name")
	must(t, os.WriteFile(c.StateDir, nil, 0o600)) // No folder, so no draft can be written.
	must(t, a.current().ws.SetText("one", "fr", workspace.FormOne, "Un"))
	t.Cleanup(func() { // So that nothing is left running.
		if s := a.current(); s != nil {
			s.ws.Abandon()
		}
	})
	return a, x, func() { must(t, os.Remove(c.StateDir)) }
}

func (x *harness) waitProject(name string) {
	x.t.Helper()
	x.wait(func() bool { return x.on("project-name") && x.find("project-name").Text == name })
}

// hold starts a job that does not end before release is called.
func hold(t *testing.T, s *session) (release func()) {
	t.Helper()
	gate, started := make(chan struct{}), make(chan struct{})
	if !s.run(func(context.Context) { close(started); <-gate }) {
		t.Fatal("the project takes no jobs")
	}
	<-started
	release = sync.OnceFunc(func() { close(gate) })
	t.Cleanup(release) // Leaving waits for it, also after a failure.
	return release
}

func TestLeaveKeepsWhatCannotBeSaved(t *testing.T) {
	a, x, repair := unsaved(t)
	first := a.current()
	for range 2 { // Asking again is no answer.
		x.click("back")
		x.waitOn("leave-anyway")
		if !x.on("project-name") || a.current() != first || !first.ws.Dirty() {
			t.Fatal("the edits are gone")
		}
	}
	x.click("leave-stay")
	if x.on("leave-anyway") {
		t.Error("the question cannot be closed")
	}

	repair()
	must(t, first.ws.SetText("two", "fr", workspace.FormOne, "Deux"))
	x.click("back")
	x.waitOn("leave-anyway")
	if x.sees("could not be saved for later") {
		t.Error("the edits are protected now")
	}
	must(t, a.Leave()) // The window goes without an answer.
	w, err := workspace.Open(first.root, workspace.Options{DraftDir: a.config.StateDir})
	must(t, err)
	must(t, w.RestoreDraft())
	if k, _ := w.Key("two"); k.Translations[1].OneValue != "Deux" {
		t.Errorf("the draft has %+v", k)
	}
	must(t, w.Close())
}

func TestLeaveAnyway(t *testing.T) {
	t.Run("back", func(t *testing.T) {
		a, x, _ := unsaved(t)
		x.click("back")
		x.waitOn("leave-anyway")
		x.click("leave-anyway")
		x.waitOn("open")
		if a.current() != nil || x.on("leave-anyway") {
			t.Error("the project is still open")
		}
	})
	t.Run("close", func(t *testing.T) {
		a, x, _ := unsaved(t)
		var closed atomic.Int32
		a.LeaveThen(func() { closed.Add(1) })
		x.waitOn("leave-anyway")
		if closed.Load() != 0 {
			t.Fatal("the window is closed")
		}
		x.click("leave-anyway")
		x.wait(func() bool { return closed.Load() == 1 })
	})
	t.Run("switch", func(t *testing.T) {
		a, x, _ := unsaved(t)
		a.OpenProject(newProject(t, "second"))
		x.waitOn("leave-anyway")
		x.waitProject("shop")
		x.click("leave-anyway")
		x.waitProject("second")
		if x.on("leave-anyway") {
			t.Error("the question is still there")
		}
	})
}

// A double click, or closing the window right after Back.
func TestOneLeaveAtATime(t *testing.T) {
	a, x, _ := unsaved(t)
	release := hold(t, a.current())
	var closed atomic.Int32
	for range 3 {
		a.LeaveThen(func() { closed.Add(1) })
	}
	release()
	x.waitOn("leave-anyway")
	x.click("leave-anyway")
	x.waitOn("open")
	x.wait(func() bool { return closed.Load() > 0 })
	if closed.Load() != 1 {
		t.Errorf("left %d times", closed.Load())
	}
}

// Quitting while a project is being left happens once that is done.
func TestQuitWhileLeaving(t *testing.T) {
	t.Run("back", func(t *testing.T) {
		c := testConfig(t)
		c.Path = newProject(t, "shop")
		a, x := start(t, c)
		x.waitOn("project-name")
		release := hold(t, a.current())
		x.click("back")
		var quit atomic.Int32
		a.LeaveThen(func() { quit.Add(1) })
		a.back() // Does not replace it.
		release()
		x.wait(func() bool { return quit.Load() > 0 })
		if a.current() != nil || quit.Load() != 1 {
			t.Errorf("quit %d times", quit.Load())
		}
	})
	t.Run("switch", func(t *testing.T) {
		c := testConfig(t)
		c.Path = newProject(t, "first")
		a, x := start(t, c)
		x.waitOn("project-name")
		release := hold(t, a.current())
		a.OpenProject(newProject(t, "second"))
		x.wait(a.leaving)
		var quit atomic.Int32
		a.LeaveThen(func() { quit.Add(1) })
		release()
		x.wait(func() bool { return quit.Load() == 1 })
		if a.current() != nil {
			t.Error("a project is still open")
		}
	})
	t.Run("unsaved", func(t *testing.T) {
		a, x, _ := unsaved(t)
		release := hold(t, a.current())
		x.click("back")
		var quit atomic.Int32
		a.LeaveThen(func() { quit.Add(1) })
		release()
		x.waitOn("leave-anyway")
		x.click("leave-anyway")
		x.wait(func() bool { return quit.Load() == 1 })
	})
	t.Run("newer project", func(t *testing.T) {
		c := testConfig(t)
		c.Path = newProject(t, "shop")
		a, x := start(t, c)
		x.waitOn("project-name")
		release := hold(t, a.current())
		x.click("back")
		var quit atomic.Int32
		a.LeaveThen(func() { quit.Add(1) })
		a.OpenProject(newProject(t, "newest"))
		release()
		x.waitProject("newest")
		if quit.Load() != 0 {
			t.Error("the app quits")
		}
	})
}

func TestSaveDraftAtOnce(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	a, x := start(t, c)
	a.SaveDraft() // Nothing is open yet, or nothing is edited.
	x.waitOn("project-name")
	must(t, a.current().ws.SetText("one", "fr", workspace.FormOne, "Un"))
	a.SaveDraft()
	drafts, err := os.ReadDir(c.StateDir)
	must(t, err)
	if len(drafts) != 1 {
		t.Errorf("%d drafts", len(drafts))
	}
}

func TestLeavingIsShown(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	a, x := start(t, c)
	x.waitOn("project-name")
	release := hold(t, a.current())
	x.click("back")
	x.waitText("Closing shop")
	if x.on("project-name") || x.on("cancel-opening") {
		t.Error("the project can still be used")
	}
	release()
	x.waitOn("open")
	if x.on("loading") {
		t.Error("still loading")
	}
}

func TestNewerRequestDuringASwitch(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "first")
	second := newProject(t, "second")
	gate := make(chan struct{})
	a, x := start(t, c, slowOpen(map[string]chan struct{}{"slow": gate}, func(string, *workspace.Workspace) {}))
	switching := func() {
		t.Helper()
		a.OpenProject(second)
		x.wait(func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.leaves > 0 })
	}

	// Back to the one that is being left.
	x.waitProject("first")
	release := hold(t, a.current())
	switching()
	a.OpenProject(c.Path)
	release()
	x.waitProject("first")

	// Another one, which is then cancelled.
	release = hold(t, a.current())
	switching()
	a.OpenProject(newProject(t, "slow"))
	x.waitOn("cancel-opening")
	x.click("cancel-opening")
	if x.on("project-name") || x.on("open") || !x.on("loading") {
		t.Error("the project can be used while it is closed")
	}
	release()
	x.waitOn("open")
	if a.current() != nil {
		t.Error("a project is open behind the start page")
	}
	close(gate)
}

func TestCreateButCannotLeave(t *testing.T) {
	a, x, _ := unsaved(t)
	folder := t.TempDir()
	a.OpenProject(folder)
	x.waitOn("create")
	a.create.export.Set("tr")
	a.create.languages.Set([]string{"en"})
	x.click("create")
	x.waitOn("leave-anyway")
	x.waitProject("shop")
	x.waitText("new project in " + folder)
	if !slices.ContainsFunc(a.recent.Get(), func(p recentProject) bool { return p.Path == folder }) {
		t.Error("the new project is not in the list")
	}
	x.click("leave-anyway")
	x.waitProject(filepath.Base(folder))
}

func TestNoFolderForDrafts(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	_, x := start(t, c)
	x.waitOn("project-name")
	if x.on("no-drafts") {
		t.Error("a notice without a reason")
	}

	c.StateDir = ""
	c.SettingsErr = errors.New("$HOME is not defined")
	a, x := start(t, c)
	x.waitOn("project-name")
	x.waitText("not protected")
	must(t, a.current().ws.SetText("one", "fr", workspace.FormOne, "Un"))
	x.click("back")
	x.waitOn("leave-anyway")
	x.click("leave-anyway")
	x.waitOn("open")
}

// leaving reports whether a project is being left.
func (a *App) leaving() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.leaves > 0
}

func TestNewerRequestDuringLeaveAnyway(t *testing.T) {
	a, x, _ := unsaved(t)
	var older atomic.Int32
	open := a.openWorkspace
	a.openWorkspace = func(dir string, o workspace.Options) (*workspace.Workspace, error) {
		if filepath.Base(dir) == "older" {
			older.Add(1)
		}
		return open(dir, o)
	}
	a.OpenProject(newProject(t, "older"))
	x.waitOn("leave-anyway")
	release := hold(t, a.current())
	x.click("leave-anyway")
	a.OpenProject(newProject(t, "newest"))
	release()
	x.wait(func() bool { return x.on("project-name") && !a.leaving() })
	if name := x.find("project-name").Text; name != "newest" || older.Load() != 1 {
		t.Errorf("project %q, older was opened %d times", name, older.Load())
	}
}

func TestNewerRequestWhileClosing(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	a, x := start(t, c)
	x.waitOn("project-name")
	var closed atomic.Int32
	end := func() { closed.Add(1) }
	release := hold(t, a.current())
	a.LeaveThen(end)
	a.OpenProject(newProject(t, "newest"))
	release()
	x.waitProject("newest")
	if closed.Load() != 0 {
		t.Error("the window is closed")
	}
	a.LeaveThen(end)
	x.wait(func() bool { return closed.Load() == 1 })
}

func TestNoQuestionWhileOpening(t *testing.T) {
	a, x, _ := unsaved(t)
	gate := make(chan struct{})
	slowOpen(map[string]chan struct{}{"newest": gate}, func(string, *workspace.Workspace) {})(a)
	release := hold(t, a.current())
	x.click("back")
	a.OpenProject(newProject(t, "newest"))
	release()
	x.wait(func() bool { return !a.leaving() })
	if x.on("leave-anyway") || !x.sees("Opening newest") {
		t.Error("an outdated question is shown")
	}
	close(gate)
	x.waitOn("leave-anyway") // This one is about the newest request.
	x.click("leave-anyway")
	x.waitProject("newest")
}

// A Property compares what the pointers in its value lead to. With a session among them it
// would read the project while a scan changes it.
func TestPropertiesHoldNoSession(t *testing.T) {
	session := reflect.TypeFor[session]()
	var holds func(value reflect.Type, seen map[reflect.Type]bool) bool
	holds = func(value reflect.Type, seen map[reflect.Type]bool) bool {
		if value == session {
			return true
		}
		if seen[value] {
			return false
		}
		seen[value] = true
		switch value.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			return holds(value.Elem(), seen)
		case reflect.Struct:
			for i := range value.NumField() {
				if holds(value.Field(i).Type, seen) {
					return true
				}
			}
		}
		return false
	}
	found := 0
	var walk func(name string, part reflect.Type)
	walk = func(name string, part reflect.Type) {
		for i := range part.NumField() {
			field := part.Field(i)
			at := name + "." + field.Name
			switch {
			case field.Type.Kind() == reflect.Pointer && strings.HasPrefix(field.Type.Elem().Name(), "Property["):
				found++
				if value, _ := field.Type.Elem().FieldByName("value"); holds(value.Type, map[reflect.Type]bool{}) {
					t.Errorf("%s holds a session", at)
				}
			case field.Type.Kind() == reflect.Struct && field.Type.PkgPath() == part.PkgPath():
				walk(at, field.Type)
			}
		}
	}
	walk("App", reflect.TypeFor[App]())
	if found < 40 {
		t.Errorf("only %d properties were looked at", found)
	}
}
