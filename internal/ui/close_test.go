package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// edited opens twoKeys with an edit.
func edited(t *testing.T, content files) (*App, *harness) {
	t.Helper()
	a, x := project(t, content)
	must(t, a.current().ws.SetText("a", "fr", workspace.FormOne, "mine"))
	x.settle()
	return a, x
}

func (a *App) drafts(t *testing.T) int {
	t.Helper()
	all, err := os.ReadDir(a.config.StateDir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return len(all)
}

func TestCloseAsks(t *testing.T) {
	t.Parallel()
	a, x := edited(t, twoKeys)
	first := a.current()
	var closed atomic.Int32
	leave := func() { a.LeaveThen(func() { closed.Add(1) }); x.waitOn("leave-stay") }

	leave()
	text := x.find("leave-text").Text
	if !strings.Contains(text, "• a") || !strings.Contains(text, "not exported") {
		t.Errorf("the question is %q", text)
	}
	if x.ui.Focused() != "leave-stay" {
		t.Errorf("the focus is on %q", x.ui.Focused())
	}
	if a.drafts(t) != 1 {
		t.Error("the edits are not protected while the question is open")
	}
	x.click("leave-stay")
	if x.on("leave-stay") || a.current() != first || !first.ws.Dirty() || closed.Load() != 0 {
		t.Fatal("Cancel does not keep the project")
	}
	leave()
	x.key(fluidui.KeyEscape, plain)
	if x.on("leave-stay") || a.current() != first {
		t.Fatal("Escape does not keep the project")
	}
	leave()
	x.click("leave-anyway")
	x.wait(func() bool { return closed.Load() == 1 })
	if a.current() != nil || a.drafts(t) != 0 {
		t.Error("the edits are not discarded")
	}
}

func TestCloseExports(t *testing.T) {
	t.Parallel()
	t.Run("at once", func(t *testing.T) {
		a, x := edited(t, twoKeys)
		root := a.current().root
		x.click(backButton)
		x.waitOn("leave-export")
		x.click("leave-export")
		x.waitOn(openButton)
		if content, _ := os.ReadFile(filepath.Join(root, "tr/fr.json")); !strings.Contains(string(content), "mine") {
			t.Errorf("exported %q", content)
		}
		if a.current() != nil || a.drafts(t) != 0 {
			t.Error("still open, or a draft is left")
		}
	})
	t.Run("to another project", func(t *testing.T) {
		a, x := edited(t, twoKeys)
		a.OpenProject(newProject(t, "second"))
		x.waitOn("leave-export")
		x.click("leave-export")
		x.waitProject("second")
	})
	t.Run("with a question", func(t *testing.T) {
		a, x := edited(t, files{"a.go": calls(`lokyn.L("a")`, `lokyn.L(x)`), "tr/en.json": `{"a": "A"}`})
		var closed atomic.Int32
		leave := func() {
			a.LeaveThen(func() { closed.Add(1) })
			x.waitOn("leave-export")
			x.click("leave-export")
			x.waitOn("export-confirm")
		}
		leave()
		x.click("export-cancel")
		x.pass(700 * ms)
		if a.current() == nil || closed.Load() != 0 {
			t.Fatal("left without an export")
		}
		// An export for its own sake does not leave.
		x.click(exportButton)
		x.waitOn("export-confirm")
		x.click("export-confirm")
		x.wait(func() bool { return !a.current().ws.Dirty() && !x.on("export-confirm") })
		if closed.Load() != 0 {
			t.Fatal("the earlier wish to leave counts again")
		}
		must(t, a.current().ws.SetText("a", "fr", workspace.FormOne, "other"))
		leave()
		if x.on("leave-export") {
			t.Error("two questions at once")
		}
		x.click("export-confirm")
		x.wait(func() bool { return closed.Load() == 1 })
	})
	t.Run("fails", func(t *testing.T) {
		a, x := edited(t, twoKeys)
		file := filepath.Join(a.current().root, "tr/en.json")
		must(t, os.Remove(file))
		must(t, os.MkdirAll(filepath.Join(file, "x"), 0o755))
		var closed atomic.Int32
		a.LeaveThen(func() { closed.Add(1) })
		x.waitOn("leave-export")
		x.click("leave-export")
		x.wait(func() bool { return strings.Contains(a.problem.Get(), "en.json") })
		x.settle()
		if a.current() == nil || !a.current().ws.Dirty() || closed.Load() != 0 {
			t.Error("the edits are gone")
		}
	})
}

// The edits that are given up are those in the question.
func TestCloseDiscardsOnlyWhatWasShown(t *testing.T) {
	t.Parallel()
	a, x := edited(t, twoKeys)
	x.click(backButton)
	x.waitOn("leave-anyway")
	must(t, a.current().ws.SetText("b", "fr", workspace.FormOne, "later"))
	x.press1("leave-anyway")
	x.wait(func() bool { return strings.Contains(x.find("leave-text").Text, "• b") && x.on("leave-anyway") })
	if a.current() == nil || a.text("b", "fr") != "later" {
		t.Fatal("an edit is gone that was not in the question")
	}
	x.click("leave-anyway")
	x.waitOn(openButton)
}

// Lists and edits are one question.
func TestCloseWithListsAndEdits(t *testing.T) {
	t.Parallel()
	open := func(t *testing.T) (*App, *harness) {
		a, x := expressions(t, choice)
		must(t, a.current().ws.SetText("open", "fr", workspace.FormOne, "Ouvert"))
		x.choose("status")
		x.add("open")
		x.waitList("status: Unconfirmed changes")
		x.click(backButton)
		x.waitOn("leave-anyway")
		if text := x.find("leave-text").Text; !strings.Contains(text, "without confirming") || !strings.Contains(text, "• open") {
			t.Errorf("the question is %q", text)
		}
		return a, x
	}
	t.Run("discard", func(t *testing.T) {
		_, x := open(t)
		x.click("leave-anyway")
		x.waitOn(openButton)
	})
	t.Run("export", func(t *testing.T) {
		a, x := open(t)
		root := a.current().root
		x.click("leave-export")
		x.waitOn("export-confirm") // The expression is undecided.
		x.click("export-confirm")
		x.waitOn(openButton)
		if content, _ := os.ReadFile(filepath.Join(root, "tr/fr.json")); !strings.Contains(string(content), "Ouvert") {
			t.Errorf("exported %q", content)
		}
	})
	t.Run("lists only", func(t *testing.T) {
		_, x := expressions(t, choice)
		x.choose("status")
		x.add("open")
		x.click(backButton)
		x.waitOn("leave-anyway")
		if x.on("leave-export") {
			t.Error("there is nothing to export")
		}
	})
}

// The draft of edits that are exported can be left over. The question has to tell, also if it
// is asked for the lists.
func TestCloseWithListsAndAStuckDraft(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("cannot make a folder read-only")
	}
	a, x := expressions(t, choice)
	ws := a.current().ws
	must(t, ws.SetText("open", "fr", workspace.FormOne, "Ouvert"))
	must(t, ws.SaveDraft())
	must(t, os.Chmod(a.config.StateDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(a.config.StateDir, 0o700) })
	must(t, ws.Export(false))
	x.choose("status")
	x.add("open")
	x.waitList("status: Unconfirmed changes")
	x.click(backButton)
	x.waitOn("leave-anyway")
	if text := x.find("leave-text").Text; !strings.Contains(text, "without confirming") || !strings.Contains(text, "recovery copy is not up to date") {
		t.Errorf("the question is %q", text)
	}
	x.click("leave-anyway")
	x.waitOn(openButton)
}

// "Leave anyway" is no answer to a problem that came after the question.
func TestCloseWithADraftStuckAfterTheQuestion(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("cannot make a folder read-only")
	}
	a, x := expressions(t, choice)
	ws := a.current().ws
	x.choose("status")
	x.add("open")
	x.waitList("status: Unconfirmed changes")
	x.click(backButton)
	x.waitOn("leave-anyway")
	if text := x.find("leave-text").Text; strings.Contains(text, "recovery copy") {
		t.Fatalf("the question is %q", text)
	}
	must(t, ws.SetText("open", "fr", workspace.FormOne, "Ouvert"))
	must(t, ws.SaveDraft())
	must(t, os.Chmod(a.config.StateDir, 0o500))
	t.Cleanup(func() { _ = os.Chmod(a.config.StateDir, 0o700) })
	must(t, ws.Export(false))
	x.click("leave-anyway")
	x.wait(func() bool {
		return a.current() == nil || x.on("leave-text") && strings.Contains(x.find("leave-text").Text, "recovery copy is not up to date")
	})
	if a.current() == nil {
		t.Fatal("closed without telling that the draft is still there")
	}
	x.click("leave-anyway")
	x.waitOn(openButton)
}

// Without edits the draft can still be in the way: it stays, and nothing is lost.
func TestCloseWithoutADecision(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	leaveDraft(t, c, c.Path)
	a, x := start(t, c)
	x.waitOn("restore")
	x.click(backButton)
	x.waitOn(openButton)
	if x.on("leave-stay") || a.drafts(t) != 1 {
		t.Error("the draft is gone, or a question was asked for nothing")
	}
}

// At the end of the app nobody can answer.
func TestShutdownKeepsTheDraft(t *testing.T) {
	t.Parallel()
	a, _ := edited(t, twoKeys)
	must(t, a.Leave())
	if a.drafts(t) != 1 {
		t.Error("the edits are gone")
	}
}

// The newest wish to leave counts, also while the export of an earlier one is asked about.
func TestCloseAgainDuringTheExportQuestion(t *testing.T) {
	t.Parallel()
	a, x := edited(t, files{"a.go": calls(`lokyn.L("a")`, `lokyn.L(x)`), "tr/en.json": `{"a": "A"}`})
	x.click(backButton)
	x.waitOn("leave-export")
	x.click("leave-export")
	x.waitOn("export-confirm")
	var closed atomic.Int32
	a.LeaveThen(func() { closed.Add(1) })
	x.waitOn("leave-export")
	if x.on("export-confirm") {
		t.Error("two questions at once")
	}
	x.click("leave-export")
	x.waitOn("export-confirm")
	x.click("export-confirm")
	x.wait(func() bool { return closed.Load() == 1 })
}

// In German the three buttons are together wider than the dialog.
func TestLeaveButtonsStayInTheDialog(t *testing.T) {
	a, x := project(t, files{"a.go": calls(`lokyn.L("k")`), "tr/en.json": `{"k": "K"}`})
	must(t, a.current().ws.SetText("k", "en", workspace.FormOne, "new"))
	x.click("back")
	x.waitOn("leave-anyway")
	for id, text := range map[string]string{"leave-stay": "Abbrechen", "leave-export": "Exportieren und verlassen, ganz lang"} {
		w, _ := x.ui.Lookup(id)
		w.Text = text
	}
	x.settle()
	in := x.find("leave-ask").Bounds
	for _, id := range []string{"leave-stay", "leave-anyway", "leave-export"} {
		if b := x.find(id).Bounds; b.X < in.X || b.X+b.W > in.X+in.W || b.Y+b.H > in.Y+in.H {
			t.Errorf("%s is at %+v, outside of the dialog at %+v", id, b, in)
		}
	}
}
