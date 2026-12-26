package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// Two keys were changed a little in the code.
var renamed = files{
	"a.go":       calls(`lokyn.L("Open all the files")`, `lokyn.L("Save all the files")`),
	"tr/en.json": `{"Open all the filse": "Open all the filse", "Save all the filse": "Save"}`,
	"tr/fr.json": `{"Open all the filse": "Ouvrir", "Save all the filse": "Enregistrer"}`,
}

// renames opens a project on its possible renames.
func renames(t *testing.T, content files) (*App, *harness) {
	t.Helper()
	a, x := project(t, content)
	x.wait(func() bool { return x.count("Possible renames") != "" })
	x.filter("Possible renames")
	x.waitOn("no-rename")
	return a, x
}

func (x *harness) pickRename(old string) {
	x.t.Helper()
	x.click(x.findRow(renameList, "old", old).ID)
	x.wait(func() bool { return x.on("rename-old") && x.find("rename-old").Text == old })
}

func TestRenameMovesTexts(t *testing.T) {
	a, x := renames(t, renamed)
	x.pickRename("Open all the filse")
	if x.find("rename-new").Text != "Open all the files" || x.on("rename-warning") || !x.sees("fr: Ouvrir") {
		t.Error("the suggestion is not complete")
	}
	x.click(renameButton)
	x.wait(func() bool { return x.find("rename-old").Text == "Save all the filse" }) // The next one.
	if !x.sees(`was renamed to "Open all the files"`) {
		t.Error("nothing tells what was done")
	}
	a.requireKeys(t, "Open all the files", "Save all the files", "Save all the filse")
	if a.text("Open all the files", "fr") != "Ouvrir" || a.text("Open all the files", "en") != "Open all the files" {
		t.Error("the texts are not there")
	}
	x.click(renameButton)
	x.wait(func() bool { return a.filter.Get() == filterAll && x.on("info") }) // Nothing is left.
	a.requireKeys(t, "Open all the files", "Save all the files")
	x.click("undo")
	a.requireKeys(t, "Open all the files", "Save all the files", "Save all the filse")
	x.click("undo")
	if a.text("Open all the filse", "fr") != "Ouvrir" || a.current().ws.CanUndo() {
		t.Error("undo does not restore everything in one step each")
	}
}

func TestRenameUncertain(t *testing.T) {
	a, x := renames(t, files{"a.go": calls(`lokyn.L("Save all the files")`, `lokyn.L(x)`), "tr/en.json": `{"Save all the filse": "Save"}`})
	x.pickRename("Save all the filse")
	if !x.on("rename-warning") {
		t.Fatal("no warning")
	}
	x.click(renameButton)
	x.wait(func() bool { return a.text("Save all the files", "en") == "Save" })
}

// Without the warning on screen, nothing that needs it is renamed.
func TestRenameUncertainBeforeItIsShown(t *testing.T) {
	a, x := renames(t, renamed)
	x.pickRename("Save all the filse")
	a.refreshing.Lock()
	a.rewrite(t, files{"b.go": strings.Replace(calls(`lokyn.L(x)`), "func f", "func g", 1)})
	x.press1(renameButton)
	x.pass(50 * ms)
	a.refreshing.Unlock()
	x.wait(func() bool { return !a.renames.busy.Get() && x.on("rename-warning") })
	if a.text("Save all the filse", "en") != "Save" || !strings.Contains(a.problem.Get(), "nothing was renamed") {
		t.Errorf("renamed, or not told why not: %q", a.problem.Get())
	}
}

func TestRenameDismiss(t *testing.T) {
	a, x := renames(t, renamed)
	x.pickRename("Open all the filse")
	x.click(dismissButton)
	x.wait(func() bool { return x.find("rename-old").Text == "Save all the filse" })
	if x.count("Possible renames") != "1" || a.current().ws.CanUndo() {
		t.Error("the suggestion is still there")
	}
	a.requireKeys(t, "Open all the files", "Open all the filse", "Save all the files", "Save all the filse")
}

// The next suggestion comes to the same place.
func TestRenameTwice(t *testing.T) {
	t.Parallel()
	for _, button := range []string{renameButton, dismissButton} {
		t.Run(button, func(t *testing.T) {
			a, x := renames(t, renamed)
			x.pickRename("Open all the filse")
			px, py := x.at(button)
			x.tap(px, py)
			x.tap(px, py) // Before anything else can happen.
			for x.find("rename-old").Text != "Save all the filse" {
				x.pause()
				x.frame()
			}
			x.pass(100 * ms)
			x.press1(button)
			x.pass(100 * ms)
			if !strings.Contains(x.find("rename-note").Text, justChanged) {
				t.Errorf("nothing tells why: %q", x.find("rename-note").Text)
			}
			if got := a.current().ws.Renames(); len(got) != 1 || a.text("Save all the filse", "en") != "Save" {
				t.Errorf("suggested: %+v", got)
			}
			x.pass(500 * ms)
			x.press1(button)
			x.wait(func() bool { return len(a.current().ws.Renames()) == 0 })
		})
	}
}

// A click is about the suggestion on screen, not about one that was selected just before.
func TestRenameAfterSelection(t *testing.T) {
	for _, button := range []string{renameButton, dismissButton} {
		a, x := renames(t, renamed)
		x.pickRename("Open all the filse")
		px, py := x.at(button)
		x.tap(x.at(x.findRow(renameList, "old", "Save all the filse").ID))
		x.tap(px, py)
		x.settle()
		if got := a.current().ws.Renames(); len(got) != 2 {
			t.Errorf("%s: suggested %+v", button, got)
		}
	}
}

func TestRenameOutdated(t *testing.T) {
	a, x := renames(t, renamed)
	x.pickRename("Open all the filse")
	a.refreshing.Lock() // The window does not show it yet.
	a.rewrite(t, files{"a.go": calls(`lokyn.L("Save all the files")`)})
	x.press1(renameButton)
	a.refreshing.Unlock()
	x.wait(func() bool { return strings.Contains(a.problem.Get(), "nothing was renamed") })
	x.wait(func() bool { return !x.on("rename-old") }) // No other one takes its place.
	if a.text("Open all the filse", "fr") != "Ouvrir" {
		t.Error("the texts are gone")
	}
}

// Leaving waits for a rename that has begun, and nothing of it shows up in the next project.
func TestRenameWhileLeaving(t *testing.T) {
	a, x := renames(t, renamed)
	first := a.current().root
	x.pickRename("Open all the filse")
	a.refreshing.Lock()
	x.press1(renameButton)
	s := a.current()
	x.wait(func() bool { _, ok := s.ws.Key("Open all the filse"); return !ok })
	a.OpenProject(newProject(t, "second"))
	x.waitText("Opening second")
	a.refreshing.Unlock()
	x.waitOn("leave-export")
	x.click("leave-export")
	x.waitProject("second")
	x.waitNames("one", "two")
	if a.renames.busy.Get() || a.info.Get() != "" || a.problem.Get() != "" || a.renames.selected.Get().Is {
		t.Errorf("busy %v, info %q, problem %q", a.renames.busy.Get(), a.info.Get(), a.problem.Get())
	}
	w, err := workspace.Open(first, workspace.Options{DraftDir: a.config.StateDir})
	must(t, err)
	defer w.Abandon()
	if k, ok := w.Key("Open all the files"); !ok || k.Translations[1].OneValue != "Ouvrir" {
		t.Error("the rename is lost")
	}
}

// The project stays open since its edits cannot be saved, so the user has to know what became
// of the rename.
func TestRenameWhenLeavingFails(t *testing.T) {
	for name, outdated := range map[string]bool{"renamed": false, "refused": true} {
		t.Run(name, func(t *testing.T) {
			a, x := renames(t, renamed)
			x.pickRename("Open all the filse")
			must(t, os.RemoveAll(a.config.StateDir))
			must(t, os.WriteFile(a.config.StateDir, nil, 0o600))
			must(t, a.current().ws.SetText("Save all the filse", "fr", workspace.FormOne, "new"))
			x.settle()
			a.refreshing.Lock()
			if outdated {
				a.rewrite(t, files{"a.go": calls(`lokyn.L("Save all the files")`)})
			}
			x.press1(renameButton)
			x.wait(func() bool { return a.renames.busy.Get() })
			if !outdated {
				x.wait(func() bool { return a.text("Open all the files", "fr") == "Ouvrir" })
			}
			x.click(backButton)
			x.waitText("Closing")
			a.refreshing.Unlock()
			x.waitText("could not be saved for later")
			x.click("leave-stay")
			if outdated {
				x.wait(func() bool { return strings.Contains(a.problem.Get(), "nothing was renamed") })
			} else {
				x.waitText(`was renamed to "Open all the files"`)
			}
			if a.renames.busy.Get() {
				t.Error("still busy")
			}
		})
	}
}

// Neither view acts on another project or a hidden key while the window lags behind.
func TestDecisionsOnALaggingView(t *testing.T) {
	content := files{"a.go": calls(`lokyn.L("Save all the files")`, `lokyn.L("k")`, `lokyn.P("k", 2)`),
		"tr/en.json": `{"Save all the filse": "Save", "k": "K"}`}
	open := func(t *testing.T, a *App, x *harness) {
		second := newProject(t, "second")
		write(t, second, content)
		a.OpenProject(second)
		x.waitProject("second")
		a.refreshing.Lock()
	}
	untouched := func(t *testing.T, a *App) {
		t.Helper()
		if a.current().ws.CanUndo() || len(a.current().ws.Renames()) != 1 {
			t.Error("something was decided")
		}
	}
	for _, button := range []string{renameButton, dismissButton} {
		t.Run(button, func(t *testing.T) {
			a, x := renames(t, content)
			x.pickRename("Save all the filse")
			open(t, a, x)
			defer a.refreshing.Unlock()
			a.filter.Set(filterRenames)
			x.pass(700 * ms)
			if x.on("rename-old") {
				t.Error("the suggestion of the first project is shown")
			}
			a.confirmRename()
			a.dismissRename()
			x.pass(100 * ms)
			untouched(t, a)
		})
	}
	t.Run("type", func(t *testing.T) {
		a, x := project(t, content)
		x.pick("k")
		x.waitOn("problem-key")
		open(t, a, x)
		defer a.refreshing.Unlock()
		a.selected.Set(selection{"k", true})
		a.setPlural(true) // Before the first frame.
		a.setPlural(false)
		x.frame()
		untouched(t, a)
	})
}

func TestRenameByKeyboardAndSearch(t *testing.T) {
	a, x := renames(t, renamed)
	x.key("f", ctrl)
	x.typeText("save")
	x.wait(func() bool { return len(a.renames.rows.Get()) == 1 })
	x.key(fluidui.KeyDown, plain)
	x.wait(func() bool { return strings.HasPrefix(x.ui.Focused(), renameList+":row:") })
	x.key(fluidui.KeyEnter, plain)
	x.wait(func() bool { return x.ui.Focused() == renameButton })
	x.key(fluidui.KeyEnter, plain)
	x.wait(func() bool { return a.text("Save all the files", "fr") == "Enregistrer" })
	x.waitOn("no-renames")
}

func TestRenameSpeed(t *testing.T) {
	const count = 1000
	var code, texts []string
	for i := range count {
		code = append(code, fmt.Sprintf(`lokyn.L("Number %d in the new code")`, i*7919))
		texts = append(texts, fmt.Sprintf(`"Number %d in the new cood": "x"`, i*7919))
	}
	for i := range 8000 {
		texts = append(texts, fmt.Sprintf(`"old %d": ""`, i))
	}
	a, x := renames(t, files{"a.go": calls(code...), "tr/en.json": "{" + strings.Join(texts, ",") + "}"})
	x.wait(func() bool { return len(a.renames.rows.Get()) == count })
	measureSpeed(t, x, "another suggestion, with its frame", 20, func(i int) {
		a.renames.selected.Set(a.renames.rows.Get()[i])
		x.frame()
	})
	x.click(searchField)
	search := "number 77"
	measureSpeed(t, x, "a letter in the search, until shown", len(search), func(i int) {
		x.ui.TextInput(search[i : i+1])
		want := 0
		for _, r := range a.current().ws.Renames() {
			if strings.Contains(strings.ToLower(string(r.Old)), search[:i+1]) {
				want++
			}
		}
		for len(a.renames.rows.Get()) != want {
			time.Sleep(50 * time.Microsecond)
		}
		x.frame()
	})
}
