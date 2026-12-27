package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const exportButton = "export-project"

func (a *App) disk(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(a.current().root, filepath.FromSlash(name)))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(content)
}

func (a *App) requireDisk(t *testing.T, name, part string) {
	t.Helper()
	if got := a.disk(t, name); !strings.Contains(got, part) {
		t.Errorf("%s holds %q, want %q in it", name, got, part)
	}
}

var twoKeys = files{"a.go": calls(`lokyn.L("a")`, `lokyn.L("b")`), "tr/en.json": `{"a": "A", "b": "B"}`, "tr/fr.json": `{"a": "Ah"}`}

func TestExportWithoutAQuestion(t *testing.T) {
	t.Parallel()
	a, x := project(t, twoKeys)
	must(t, a.current().ws.SetText("a", "fr", workspace.FormOne, "new"))
	x.click(exportButton)
	x.waitText("1 key")
	x.waitText("lack")
	a.requireDisk(t, "tr/fr.json", `"a": "new"`)
	if a.current().ws.Dirty() || x.on("export-confirm") {
		t.Error("not exported at once")
	}
	must(t, a.current().ws.SetText("b", "fr", workspace.FormOne, "Beh"))
	x.settle()
	x.key("e", ctrl)
	x.wait(func() bool { return !a.current().ws.Dirty() })
	x.waitText("No text is missing")
}

var toConfirm = files{
	"a.go":       calls(`lokyn.L("used")`, `lokyn.L("both")`, `lokyn.P("both", 2)`, `lokyn.L(x)`),
	"broken.go":  "package a\nfunc {",
	"tr/en.json": `{"used": "U", "both": "B", "noone": {"Other": "o"}}`,
}

func TestExportQuestion(t *testing.T) {
	t.Parallel()
	a, x := project(t, toConfirm)
	must(t, a.current().ws.SetText("used", "fr", workspace.FormOne, "Oui"))
	must(t, a.current().ws.CreateKey("made by hand", false))
	x.click(exportButton)
	x.waitOn("export-confirm")
	if x.ui.Focused() != "export-cancel" {
		t.Errorf("the focus is on %q", x.ui.Focused())
	}
	text := x.find("export-text").Text
	for _, part := range []string{"x (a.go:9)", "• both", "• noone", "• broken.go", "• made by hand"} {
		if !strings.Contains(text, part) {
			t.Errorf("%q is not named in %q", part, text)
		}
	}
	if x.on("export-reload") {
		t.Error("there is nothing to reload")
	}
	x.key(fluidui.KeyEscape, plain)
	if x.on("export-confirm") || a.disk(t, "tr/fr.json") != "" {
		t.Fatal("Escape does not cancel")
	}
	x.pass(700 * ms)
	x.click(exportButton)
	x.waitOn("export-confirm")
	x.click("export-confirm")
	x.wait(func() bool { return !a.current().ws.Dirty() && !x.on("export-confirm") })
	a.requireDisk(t, "tr/fr.json", `"used": "Oui"`)
}

// What is exported is what was on screen for long enough, also if it changes meanwhile.
func TestExportQuestionChanges(t *testing.T) {
	t.Parallel()
	a, x := project(t, files{"a.go": calls(`lokyn.L("used")`, `lokyn.L(x)`), "tr/en.json": `{"used": "U"}`})
	must(t, a.current().ws.SetText("used", "fr", workspace.FormOne, "Oui"))
	x.settle()
	x.press1(exportButton)
	for !x.on("export-confirm") {
		x.pause()
		x.frame()
	}
	x.pass(200 * ms)
	x.press1("export-confirm")
	x.pass(100 * ms)
	if a.disk(t, "tr/fr.json") != "" || !strings.Contains(x.find("export-note").Text, justChanged) {
		t.Fatal("exported before the question could be read")
	}
	x.pass(700 * ms)
	write(t, a.current().root, files{"b.go": calls(`lokyn.L(y)`)})
	a.rescanNow()
	for !strings.Contains(x.find("export-text").Text, "y (b.go") {
		x.pause()
		x.frame()
	}
	x.press1("export-confirm")
	x.pass(100 * ms)
	if a.disk(t, "tr/fr.json") != "" || !x.on("export-confirm") {
		t.Fatal("exported although the question changed")
	}

	// The window does not know yet.
	x.pass(700 * ms)
	a.refreshing.Lock()
	must(t, a.current().ws.CreateKey("made", false))
	x.pass(700 * ms)
	x.press1("export-confirm")
	x.wait(func() bool { return strings.Contains(x.find("export-text").Text, "• made") })
	a.refreshing.Unlock()
	if a.disk(t, "tr/fr.json") != "" {
		t.Fatal("exported something that was not shown")
	}
	x.click("export-confirm")
	x.wait(func() bool { return !a.current().ws.Dirty() })
}

// The question about leaving counts more, and there is only one at a time.
func TestExportQuestionDuringLeaving(t *testing.T) {
	t.Parallel()
	a, x := edited(t, twoKeys)
	x.click(backButton)
	x.waitOn("leave-stay")
	a.askExport(&exportQuestion{session: a.current()}, "") // From an export that began before.
	x.settle()
	if a.exporting.open.Get() {
		t.Error("two questions at once")
	}
}

func outsideChange(t *testing.T) (*App, *harness) {
	t.Helper()
	a, x := project(t, twoKeys)
	must(t, a.current().ws.SetText("a", "en", workspace.FormOne, "mine"))
	write(t, a.current().root, files{"tr/fr.json": `{"a": "outside"}`})
	x.waitOn("outside")
	x.click("outside-decide")
	x.waitOn("export-reload")
	return a, x
}

func TestExportOverChangedFiles(t *testing.T) {
	t.Parallel()
	t.Run("overwrite", func(t *testing.T) {
		a, x := outsideChange(t)
		if text := x.find("export-text").Text; !strings.Contains(text, "• tr/fr.json") || strings.Contains(text, "• tr/en.json") || !strings.Contains(text, "• a") {
			t.Errorf("the question is %q", text)
		}
		x.pass(700 * ms)
		write(t, a.current().root, files{"tr/fr.json": `{"a": "newer"}`}) // The question looks the same.
		x.press1("export-confirm")
		x.wait(func() bool { return strings.Contains(x.find("export-note").Text, justChanged) })
		a.requireDisk(t, "tr/fr.json", "newer")
		x.wait(func() bool { return !a.exporting.busy.Get() })
		x.click("export-confirm")
		x.wait(func() bool { return !a.current().ws.Dirty() && !x.on("outside") })
		a.requireDisk(t, "tr/fr.json", `"a": "Ah"`)
		a.requireDisk(t, "tr/en.json", `"a": "mine"`)
	})
	t.Run("reload", func(t *testing.T) {
		a, x := outsideChange(t)
		x.click("export-reload")
		x.wait(func() bool { return a.text("a", "fr") == "outside" && !x.on("export-reload") && !x.on("outside") })
		if a.current().ws.Dirty() || a.text("a", "en") != "A" {
			t.Error("not reloaded")
		}
	})
	t.Run("cancel", func(t *testing.T) {
		a, x := outsideChange(t)
		x.click("export-cancel")
		if a.text("a", "en") != "mine" || !x.on("outside") {
			t.Error("something was done")
		}
		a.requireDisk(t, "tr/fr.json", "outside")
		// Without a difference there is nothing to decide, and nothing is exported either.
		write(t, a.current().root, files{"tr/fr.json": twoKeys["tr/fr.json"]})
		x.wait(func() bool { return !x.on("outside") })
		a.decideFiles() // A click that came just before.
		x.wait(func() bool { return !a.exporting.busy.Get() })
		if x.on("export-confirm") || !a.current().ws.Dirty() {
			t.Error("exported without being asked")
		}
	})
}

// After undoing every edit nothing stands in the way of the new files.
func TestOutsideChangesAfterUndo(t *testing.T) {
	t.Parallel()
	a, x := project(t, twoKeys)
	must(t, a.current().ws.SetText("a", "en", workspace.FormOne, "mine"))
	write(t, a.current().root, files{"tr/fr.json": `{"a": "outside"}`})
	x.waitOn("outside")
	x.click("undo")
	x.wait(func() bool { return a.text("a", "fr") == "outside" && !x.on("outside") })
}

func TestExportFails(t *testing.T) {
	t.Parallel()
	a, x := project(t, twoKeys)
	must(t, a.current().ws.SetText("a", "fr", workspace.FormOne, "new"))
	must(t, os.RemoveAll(filepath.Join(a.current().root, "tr/en.json")))
	must(t, os.MkdirAll(filepath.Join(a.current().root, "tr/en.json/x"), 0o755))
	x.click(exportButton)
	x.wait(func() bool { return strings.Contains(a.problem.Get(), "en.json") && !a.exporting.busy.Get() })
	if !a.current().ws.Dirty() || !x.sees("Your edits are kept") {
		t.Errorf("edits left: %v, the message is %q", a.current().ws.Dirty(), a.problem.Get())
	}
	must(t, os.RemoveAll(filepath.Join(a.current().root, "tr/en.json")))
	write(t, a.current().root, files{"tr/en.json": twoKeys["tr/en.json"]})
	x.click(exportButton)
	x.wait(func() bool { return !a.current().ws.Dirty() })
	if x.on("problem") {
		t.Error("the message stays")
	}
}

// waitingTranslator translates the first text and then waits until it is cancelled.
func waitingTranslator() (*fakeTranslator, chan struct{}) {
	started := make(chan struct{})
	var n atomic.Int32
	return &fakeTranslator{on: func(ctx context.Context, text string) (string, error) {
		if n.Add(1) == 1 {
			return "fr(" + text + ")", nil
		}
		if n.Load() == 2 {
			close(started)
		}
		<-ctx.Done()
		return "", ctx.Err()
	}}, started
}

// What a translation has brought so far is exported as well.
func TestExportDuringATranslation(t *testing.T) {
	t.Parallel()
	f, started := waitingTranslator()
	a, x := project(t, files{"a.go": twoKeys["a.go"], "tr/en.json": twoKeys["tr/en.json"]}, f.use)
	x.click(translateLarge)
	x.waitOn("translate-keep")
	x.click("translate-keep")
	<-started
	x.waitOn("translate-stop")
	x.click(exportButton)
	x.wait(func() bool { return !a.exporting.busy.Get() && !a.current().ws.Dirty() })
	a.requireDisk(t, "tr/fr.json", `"a": "fr(A)"`)
	x.waitText("was cancelled")
}

// Every group is there in full, and the buttons stay in reach.
func TestExportLongQuestion(t *testing.T) {
	t.Parallel()
	content := files{"a.go": calls(`lokyn.L("k")`), "tr/en.json": `{"k": "K"}`}
	var statements []string
	for i := range 40 {
		statements = append(statements, fmt.Sprintf(`lokyn.L(x.name%d)`, i))
	}
	content["b.go"] = calls(statements...)
	a, x := project(t, content)
	must(t, a.current().ws.SetText("k", "fr", workspace.FormOne, "new"))
	write(t, a.current().root, files{"tr/en.json": `{"k": "outside"}`})
	x.waitOn("outside")
	x.click(exportButton)
	x.waitOn("export-confirm")
	x.ui.Viewport.W, x.ui.Viewport.H = 480, 400
	x.settle()
	for i := range 40 {
		if !strings.Contains(x.find("export-text").Text, fmt.Sprintf("x.name%d (b.go:%d)", i, 6+i)) {
			t.Errorf("expression %d is not named", i)
		}
	}
	for _, id := range []string{"export-cancel", "export-reload", "export-confirm"} {
		if b := x.find(id).Bounds; b.X < 0 || b.Y < 0 || b.X+b.W > 480 || b.Y+b.H > 390 {
			t.Errorf("%s is at %+v", id, b)
		}
	}
	if view := x.find("export-text-scroll").Bounds; view.H < 60 {
		t.Errorf("the text has %+v", view)
	}
}

// The draft is the only place that has them.
func TestExportWarnsAboutLeftOutEdits(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	write(t, c.Path, files{"tr/en.json": `{"one": "One", "old": "Old"}`})
	w, err := workspace.Open(c.Path, workspace.Options{DraftDir: c.StateDir})
	must(t, err)
	must(t, w.RemoveUnused([]engine.Key{"old"}))
	must(t, w.Close())
	write(t, c.Path, files{"tr/en.json": `{"one": "One", "old": "Changed"}`})
	a, x := start(t, c)
	x.waitOn("restore")
	x.click("restore")
	x.waitOn("left-out")
	x.click(exportButton)
	x.waitOn("export-confirm")
	if !strings.Contains(x.find("export-text").Text, `The removal of the key "old"`) {
		t.Errorf("the question is %q", x.find("export-text").Text)
	}
	x.click("export-confirm")
	x.wait(func() bool { return len(a.current().ws.LeftOut()) == 0 && !x.on("left-out") })
}

const keyTwice = "{\n\t\"a\": \"first\",\n\t\"b\": \"B\",\n\t\"a\": \"second\"\n}\n"

// The same goes for two lists of keys for one expression.
func TestExportOverTwoLists(t *testing.T) {
	t.Parallel()
	const file = ".lokyn/lokynproj.json"
	const two = `{"LocationPath": ".", "ExportDir": "tr", "ManagedLanguages": ["en", "fr"], "VarsKeysLink": {"x": ["a"],` + "\n" + `"x": ["b"]}}`
	a, x := edited(t, twoKeys)
	write(t, a.current().root, files{file: two})
	x.waitOn("outside")
	x.click(exportButton)
	x.wait(func() bool { return strings.Contains(a.problem.Get(), "lines 1 and 2") && !a.exporting.busy.Get() })
	if text := x.find("problem-text").Text; !x.on("problem") || !strings.Contains(text, "lokynproj.json") || x.on("export-confirm") {
		t.Errorf("the message is %q", text)
	}
	if got := a.disk(t, file); got != two {
		t.Errorf("the project file holds %q", got)
	}
	if a.text("a", "fr") != "mine" || !a.current().ws.Dirty() {
		t.Error("the edit is gone")
	}
}

// Such a file comes from a merge while the project is open. The app names it, and no way
// leads to replacing it, whatever is on screen.
func TestExportOverAKeyTwice(t *testing.T) {
	t.Parallel()
	told := func(a *App, x *harness) {
		t.Helper()
		x.wait(func() bool { return strings.Contains(a.problem.Get(), "lines 2 and 4") && !a.exporting.busy.Get() })
		if text := x.find("problem-text").Text; !x.on("problem") || !strings.Contains(text, "fr.json") || !strings.Contains(text, `"a"`) {
			t.Errorf("the message is %q", text)
		}
		if x.on("export-confirm") {
			t.Error("the message is behind a question")
		}
		if got := a.disk(t, "tr/fr.json"); got != keyTwice {
			t.Errorf("fr.json holds %q", got)
		}
	}
	corrected := func(a *App, x *harness, want string) {
		t.Helper()
		write(t, a.current().root, files{"tr/fr.json": `{"a": "first", "b": "B"}`})
		x.click(exportButton)
		x.waitOn("export-confirm")
		x.click("export-confirm")
		x.wait(func() bool { return !a.current().ws.Dirty() && !x.on("export-confirm") })
		a.requireDisk(t, "tr/fr.json", want)
	}
	t.Run("without edits", func(t *testing.T) {
		a, x := project(t, twoKeys)
		write(t, a.current().root, files{"tr/fr.json": keyTwice})
		told(a, x) // By itself.
		x.click("problem-dismiss")
		x.click(exportButton)
		told(a, x)
		if a.text("a", "fr") != "Ah" {
			t.Error("the texts loaded before are gone")
		}
		write(t, a.current().root, files{"tr/fr.json": `{"a": "first", "b": "B"}`})
		x.wait(func() bool { return a.text("a", "fr") == "first" })
	})
	t.Run("with edits", func(t *testing.T) {
		a, x := edited(t, twoKeys)
		write(t, a.current().root, files{"tr/fr.json": keyTwice})
		x.waitOn("outside")
		for _, button := range []string{"outside-decide", exportButton} {
			x.click(button)
			told(a, x)
			x.click("problem-dismiss")
		}
		if a.text("a", "fr") != "mine" || !a.current().ws.Dirty() {
			t.Error("the edit is gone")
		}
		corrected(a, x, `"a": "mine"`)
	})
	for _, button := range []string{"export-confirm", "export-reload"} {
		t.Run("during the question, "+button, func(t *testing.T) {
			a, x := outsideChange(t)
			x.pass(700 * ms)
			write(t, a.current().root, files{"tr/fr.json": keyTwice})
			x.press1(button)
			told(a, x)
			if a.text("a", "en") != "mine" {
				t.Error("the edit is gone")
			}
			corrected(a, x, `"a": "Ah"`)
		})
	}
}
