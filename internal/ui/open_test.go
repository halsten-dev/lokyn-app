package ui

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/halsten-dev/lokyn-app/internal/watch"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

func TestOpenPath(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	_, x := start(t, c)
	x.waitOn("project-name")
	if text := x.find("project-name").Text; text != "shop" {
		t.Errorf("project %q", text)
	}
	for label, want := range map[string]string{"All keys": "2", "Missing": "2", "New": "1", "Unused": "0"} {
		if text := x.count(label); text != want {
			t.Errorf("%s shows %q, want %q", label, text, want)
		}
	}
	x.click("back")
	x.waitOn("open")
	x.findRow("recent", "name", "shop")
}

func TestOpenBadPath(t *testing.T) {
	c := testConfig(t)
	c.Path = filepath.Join(t.TempDir(), "missing")
	a, x := start(t, c)
	x.waitText(c.Path + " does not exist")
	if !x.on("open") {
		t.Error("the start page is not shown")
	}

	file := filepath.Join(t.TempDir(), "file.txt")
	write(t, filepath.Dir(file), files{"file.txt": ""})
	a.OpenProject(file)
	x.waitText(file + " is not a folder")

	broken := newProject(t, "broken")
	write(t, broken, files{"tr/fr.json": "{"})
	a.OpenProject(broken)
	x.waitText("fr.json")
	x.click("problem-dismiss")
	if x.on("problem") {
		t.Error("the message cannot be closed")
	}

	twice := newProject(t, "twice")
	write(t, twice, files{"tr/fr.json": keyTwice})
	a.OpenProject(twice)
	x.waitText(filepath.Join(twice, "tr", "fr.json") + ` has the key "a" twice with different texts, in lines 2 and 4.`)
	write(t, twice, files{"tr/fr.json": `{"a": {"One": "1",` + "\n" + `"one": "2"}}`})
	a.OpenProject(twice)
	x.waitText(filepath.Join(twice, "tr", "fr.json") + ` has the key "a" with the form "One" twice, with different texts, in lines 1 and 2.`)

	const projectFile = ".lokyn/lokynproj.json"
	write(t, twice, files{"tr/fr.json": `{}`, projectFile: `{"ExportDir": "tr", "ManagedLanguages": ["en"], "VarsKeysLink": {"x": ["a"],` + "\n" + `"x": ["b"]}}`})
	a.OpenProject(twice)
	x.waitText(filepath.Join(twice, projectFile) + ` has the expression x twice in "VarsKeysLink", with different values, in lines 1 and 2.`)
	if a.current() != nil {
		t.Error("the project is open")
	}
}

// slowOpen makes opening a folder wait until its channel is closed.
func slowOpen(gates map[string]chan struct{}, opened func(string, *workspace.Workspace)) func(*App) {
	return func(a *App) {
		a.openWorkspace = func(dir string, o workspace.Options) (*workspace.Workspace, error) {
			if gate := gates[filepath.Base(dir)]; gate != nil {
				<-gate
			}
			w, err := workspace.Open(dir, o)
			if err == nil {
				opened(filepath.Base(dir), w)
			}
			return w, err
		}
	}
}

func TestNewerOpenWins(t *testing.T) {
	gate := make(chan struct{})
	closed := make(chan struct{})
	a, x := start(t, testConfig(t), slowOpen(map[string]chan struct{}{"old": gate}, func(string, *workspace.Workspace) {}))
	a.closed = func(root string) {
		if filepath.Base(root) == "old" {
			close(closed)
		}
	}
	a.OpenProject(newProject(t, "old"))
	x.waitText("Opening old")
	if x.on("open") {
		t.Error("the page below can still be used")
	}
	a.OpenProject(newProject(t, "new"))
	x.waitOn("project-name")
	close(gate)
	select {
	case <-closed:
	case <-time.After(10 * time.Second):
		t.Fatal("the older project was not closed")
	}
	x.settle()
	if text := x.find("project-name").Text; text != "new" || !x.on("project-name") {
		t.Errorf("project %q", text)
	}
}

func TestCancelOpening(t *testing.T) {
	gate := make(chan struct{})
	a, x := start(t, testConfig(t), slowOpen(map[string]chan struct{}{"old": gate}, func(string, *workspace.Workspace) {}))
	closed := make(chan struct{})
	a.closed = func(string) { close(closed) }
	a.OpenProject(newProject(t, "old"))
	x.waitOn("cancel-opening")
	x.click("cancel-opening")
	if !x.on("open") {
		t.Error("the start page is not back")
	}
	close(gate)
	<-closed
	x.settle()
	if !x.on("open") {
		t.Error("the cancelled project was shown")
	}
}

func TestOpenAnotherWhileOpen(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "first")
	a, x := start(t, c)
	x.waitOn("project-name")
	first := a.current()

	// What cannot be opened leaves the open project alone.
	a.OpenProject(filepath.Join(c.Path, "missing"))
	x.waitText("does not exist")
	if !x.on("project-name") || a.current() != first {
		t.Error("the open project was closed")
	}
	a.OpenProject(t.TempDir())
	x.waitOn("create")
	x.click("create-back")
	x.waitOn("project-name")

	// The same folder is not opened twice.
	a.OpenProject(c.Path + "/.")
	x.waitOn("project-name")
	if a.current() != first {
		t.Error("the same project was opened again")
	}

	a.OpenProject(newProject(t, "second"))
	x.wait(func() bool { return x.find("project-name").Text == "second" && x.on("project-name") })
	if first.run(func(context.Context) {}) {
		t.Error("the first project still takes jobs")
	}
}

func TestLeaveWaitsForTheJobAndKeepsEdits(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	a, x := start(t, c)
	x.waitOn("project-name")
	s := a.current()
	must(t, s.ws.SetText("one", "fr", workspace.FormOne, "Un"))
	started := make(chan struct{})
	s.run(func(ctx context.Context) {
		close(started)
		<-ctx.Done()
		_ = s.ws.SetText("two", "fr", workspace.FormOne, "Deux") // The last results of the job.
	})
	<-started
	must(t, a.Leave())
	must(t, a.Leave()) // Nothing is open any more.

	w, err := workspace.Open(c.Path, workspace.Options{DraftDir: c.StateDir})
	must(t, err)
	must(t, w.RestoreDraft())
	if k, _ := w.Key("two"); len(k.Translations) != 2 || k.Translations[1].OneValue != "Deux" {
		t.Errorf("the draft has %+v", k)
	}
	must(t, w.Close())
}

// fakeWatch stands for watch.Start.
type fakeWatch struct {
	mu      sync.Mutex
	folders []string
	stops   int
	on      func(watch.Kind)
	err     error
}

func (f *fakeWatch) use(a *App) {
	a.startWatch = func(_ string, extra []string, on func(watch.Kind)) (func(), error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.folders, f.on = append(f.folders, extra[len(extra)-1]), on
		if f.err != nil {
			return nil, f.err
		}
		return func() { f.mu.Lock(); f.stops++; f.mu.Unlock() }, nil
	}
}

func (f *fakeWatch) state() (starts, stops int, folder string, on func(watch.Kind)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.folders) == 0 {
		return 0, f.stops, "", f.on
	}
	return len(f.folders), f.stops, f.folders[len(f.folders)-1], f.on
}

func TestWatchedFiles(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	_, x := start(t, c)
	x.waitOn("project-name")
	if x.on("watching") {
		t.Error("a notice without a reason")
	}
	write(t, c.Path, files{"b.go": "package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\nfunc g() { lokyn.L(\"three\") }\n"})
	x.wait(func() bool { return x.count("All keys") == "3" })
	write(t, c.Path, files{"tr/fr.json": `{"four": "Quatre"}`})
	x.wait(func() bool { return x.count("All keys") == "4" })
}

func TestNotWatched(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	f := &fakeWatch{err: os.ErrPermission}
	_, x := start(t, c, f.use)
	x.waitOn("project-name")
	x.waitOn("watching")
	write(t, c.Path, files{"b.go": "package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\nfunc g() { lokyn.L(\"three\") }\n"})
	x.click("rescan")
	x.wait(func() bool { return x.count("All keys") == "3" })
	if !x.on("watching") {
		t.Error("the notice did not last")
	}

	f = &fakeWatch{}
	_, x = start(t, c, f.use)
	x.waitOn("project-name")
	x.wait(func() bool { n, _, _, _ := f.state(); return n == 1 })
	_, _, _, on := f.state()
	x.settle()
	if x.on("watching") {
		t.Error("a notice without a reason")
	}
	on(watch.Incomplete)
	x.waitOn("watching")
}

func TestWatchFollowsTheExportFolder(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	f := &fakeWatch{}
	a, x := start(t, c, f.use)
	x.waitOn("project-name")
	is := func(starts, stops int, folder string) {
		t.Helper()
		x.wait(func() bool { n, m, dir, _ := f.state(); return n == starts && m == stops && dir == folder })
	}
	is(1, 0, "tr")
	must(t, a.current().ws.UpdateProject("other", []string{"en", "fr"}))
	is(2, 1, "other")

	// Also when it changes outside, which the watcher itself tells.
	must(t, a.current().ws.Export(false)) // Nothing to lose, so that the reload is allowed.
	write(t, c.Path, files{".lokyn/lokynproj.json": `{"LocationPath": ".", "ExportDir": "third", "ManagedLanguages": ["en"]}`})
	_, _, _, on := f.state()
	on(watch.ProjectFiles)
	is(3, 2, "third")
	must(t, a.Leave())
	is(3, 3, "third")
}
