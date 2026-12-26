package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

func TestRestoreDraft(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	leaveDraft(t, c, c.Path)
	a, x := start(t, c)
	x.waitOn("restore")
	if x.ui.Focused() != "restore" {
		t.Errorf("focus on %q", x.ui.Focused())
	}
	if x.on(searchField) {
		t.Error("the project can be used before the decision")
	}
	if x.sees("files have changed") {
		t.Error("files are said to have changed")
	}
	write(t, c.Path, files{"tr/en.json": `{"one": "1"}`})
	x.waitText("files have changed")

	x.click("restore")
	x.waitOn(searchField)
	if x.on("restore") || !a.current().ws.Dirty() {
		t.Error("the edits are not restored")
	}
}

func TestDiscardDraft(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	leaveDraft(t, c, c.Path)
	a, x := start(t, c)
	x.waitOn("discard")

	// Leaving is no decision.
	x.click("back")
	x.waitOn("open")
	a.OpenProject(c.Path)
	x.waitOn("discard")

	x.click("discard")
	x.waitOn("discard-confirm")
	x.click("discard-cancel")
	x.settle()
	if _, pending := a.current().ws.Draft(); !pending {
		t.Fatal("discarded without being confirmed")
	}
	x.click("discard")
	x.waitOn("discard-confirm")
	x.click("discard-confirm")
	x.waitOn(searchField)
	if _, pending := a.current().ws.Draft(); pending || a.current().ws.Dirty() {
		t.Error("the draft is still there")
	}
}

func TestRestoreTellsWhatIsLeftOut(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	write(t, c.Path, files{"tr/en.json": `{"one": "One", "old": "Old"}`})
	w, err := workspace.Open(c.Path, workspace.Options{DraftDir: c.StateDir})
	must(t, err)
	must(t, w.RemoveUnused([]engine.Key{"old"}))
	must(t, w.Close())
	write(t, c.Path, files{"tr/en.json": `{"one": "One", "old": "Changed"}`})

	_, x := start(t, c)
	x.waitOn("restore")
	x.click("restore")
	x.waitOn(searchField)
	x.waitText(`The removal of the key "old"`)

	// It can be selected and copied, but not edited.
	copied := &clipboard{}
	x.ui.Clipboard = copied
	x.click("left-out-text")
	x.key("a", ctrl)
	x.key("c", ctrl)
	if !strings.Contains(copied.text, `The removal of the key "old"`) {
		t.Errorf("copied %q", copied.text)
	}
	before := x.find("left-out-text").Text
	x.typeText("typed")
	if got := x.find("left-out-text").Text; got != before {
		t.Errorf("the text is now %q", got)
	}
	copied.text = ""
	x.click("left-out-copy")
	if copied.text != before {
		t.Errorf("the button copies %q", copied.text)
	}
}

func TestRestoreRefused(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	leaveDraft(t, c, c.Path)
	w, err := workspace.Open(c.Path, workspace.Options{})
	must(t, err)
	must(t, w.UpdateProject("tr", []string{"en"}))
	must(t, w.Close())

	_, x := start(t, c)
	x.waitOn("restore")
	x.click("restore")
	x.waitText("The earlier edits need languages that the project does not have now: fr")
	if !x.on("restore") || x.on(searchField) {
		t.Error("the question is gone without an answer")
	}
}

// Neither answer counts before it could be read, nor twice.
func TestRecoveryTooEarly(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	leaveDraft(t, c, c.Path)
	gate := make(chan struct{})
	a, x := start(t, c, slowOpen(map[string]chan struct{}{"shop": gate}, func(string, *workspace.Workspace) {}))
	close(gate)
	pending := func() bool { _, is := a.current().ws.Draft(); return is }
	for a.current() == nil || !x.on("restore") {
		x.pause()
		x.frame()
	}
	x.press1("restore")
	x.pass(100 * ms)
	if !pending() || !strings.Contains(x.find("recovery-note").Text, justChanged) {
		t.Fatal("restored before the question could be read")
	}
	x.pass(700 * ms)
	x.clickTwice("discard", 100*ms)
	x.waitOn("discard-confirm")
	if !pending() {
		t.Fatal("a double click discards the edits")
	}
	x.key(fluidui.KeyEscape, plain)
	x.pass(700 * ms)
	x.press1("discard")
	x.pass(100 * ms)
	x.press1("discard-confirm")
	x.pass(100 * ms)
	if !pending() || !x.on("discard-confirm") {
		t.Fatal("discarded before the question could be read")
	}
	x.pass(700 * ms)
	x.press1("discard-confirm")
	x.wait(func() bool { return !pending() })
}

// blockedDraft opens a project whose draft cannot be read, and returns its path. The real
// one is beside it.
func blockedDraft(t *testing.T) (a *App, x *harness, path string) {
	t.Helper()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	leaveDraft(t, c, c.Path)
	all, err := os.ReadDir(c.StateDir)
	must(t, err)
	path = filepath.Join(c.StateDir, all[0].Name())
	must(t, os.Rename(path, path+".real"))
	must(t, os.Mkdir(path, 0o700))
	a, x = start(t, c)
	x.waitOn("draft-retry")
	if !x.sees("not protected") {
		t.Error("nothing tells that edits are not protected")
	}
	return a, x, path
}

func TestRecoveryOfABlockedDraft(t *testing.T) {
	t.Parallel()
	t.Run("again", func(t *testing.T) {
		a, x, path := blockedDraft(t)
		x.click("draft-retry")
		x.wait(func() bool { return !a.deciding.Get() })
		if !x.on("draft-retry") {
			t.Fatal("the notice is gone, but not the problem")
		}
		must(t, os.Remove(path))
		must(t, os.Rename(path+".real", path))
		must(t, a.current().ws.SetText("two", "fr", workspace.FormOne, "Deux"))
		x.settle()
		x.click("draft-retry")
		x.waitText("Export or undo them first")
		a.current().ws.Undo()
		x.click("draft-retry")
		x.waitOn("restore")
		x.click("restore")
		x.waitOn(searchField)
		if a.text("one", "fr") != "Un" || x.on("draft-problem") {
			t.Error("not restored")
		}
	})
	t.Run("discard", func(t *testing.T) {
		a, x, _ := blockedDraft(t)
		must(t, a.current().ws.SetText("two", "fr", workspace.FormOne, "Deux"))
		x.click("draft-aside")
		x.waitOn("discard-confirm")
		if !x.sees("moved aside") {
			t.Error("the question does not tell what happens to the file")
		}
		x.click("discard-confirm")
		x.wait(func() bool { return !x.on("draft-problem") })
		x.waitText(".corrupt") // Where it is now.
		must(t, a.current().ws.SaveDraft())
	})
}

func TestDraftProblemWhileWorking(t *testing.T) {
	t.Parallel()
	a, x, repair := unsaved(t)
	a.SaveDraft()
	x.waitOn("draft-problem")
	if x.on("draft-retry") {
		t.Error("there is no earlier draft to look for")
	}
	repair()
	a.SaveDraft()
	x.wait(func() bool { return !x.on("draft-problem") })
}

// A branch without a language of the draft is no dead end.
func TestRecoveryNeedsALanguage(t *testing.T) {
	t.Parallel()
	for name, folder := range map[string]string{"same folder": "tr", "other folder": "new"} {
		t.Run(name, func(t *testing.T) {
			c := testConfig(t)
			c.Path = newProject(t, "shop")
			leaveDraft(t, c, c.Path)
			files, err := engine.LoadProject(c.Path)
			must(t, err)
			files.Project.ManagedLanguages = []engine.Lang{"en"}
			must(t, engine.ProjectSave(&files.Project))
			draft := func() string {
				all, err := os.ReadDir(c.StateDir)
				must(t, err)
				content, err := os.ReadFile(filepath.Join(c.StateDir, all[0].Name()))
				must(t, err)
				return string(content)
			}
			before := draft()

			a, x := start(t, c)
			x.waitOn("recovery-settings")
			if text := x.find("draft-languages").Text; !strings.Contains(text, "fr") || !strings.Contains(text, "version of the project") {
				t.Errorf("the page says %q", text)
			}
			x.click("restore")
			x.wait(func() bool { return a.problem.Get() != "" && !a.deciding.Get() })
			if !strings.Contains(a.problem.Get(), "fr") || strings.Contains(a.problem.Get(), "did not work") || !x.on("restore") {
				t.Errorf("the message is %q", a.problem.Get())
			}
			x.click("recovery-settings")
			x.waitOn("project-save")
			x.wait(func() bool { return len(a.projectForm.languages.Get()) == 1 })
			a.projectForm.export.Set(folder)
			a.setLanguages(x, "en", "fr")
			x.click("project-save")
			x.waitOn("restore")
			x.wait(func() bool { return !x.on("draft-languages") && !x.on("recovery-settings") })
			if draft() != before {
				t.Error("the draft has changed")
			}
			x.click("restore")
			x.waitOn(searchField)
			if a.text("one", "fr") != "Un" || a.text("one", "en") != "One" || a.current().ws.Project().ExportDir != folder {
				t.Errorf("restored %q, %q", a.text("one", "fr"), a.text("one", "en"))
			}
		})
	}
}

// The files can change without the window knowing yet.
func TestRecoveryOverFilesOfTheLastMoment(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	leaveDraft(t, c, c.Path)
	a, x := start(t, c, (&fakeWatch{}).use)
	x.waitOn("restore")
	write(t, c.Path, files{"tr/en.json": `{"one": "1"}`})
	x.click("restore")
	x.wait(func() bool { return !a.deciding.Get() })
	x.settle()
	if _, pending := a.current().ws.Draft(); !pending {
		t.Fatal("restored over files that were not shown")
	}
	x.waitText("files have changed")
	x.waitText(justChanged)
	x.click("restore")
	x.waitOn(searchField)
	if a.text("one", "en") != "1" || a.text("one", "fr") != "Un" {
		t.Error("not restored")
	}
}
