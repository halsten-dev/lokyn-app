package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

var threeUnused = files{
	"a.go":       calls(`lokyn.L("used")`),
	"tr/en.json": `{"used": "Used", "old a": "A", "old b": "B", "old c": "C"}`,
	"tr/fr.json": `{"old b": "Bé"}`,
}

// unused opens a project on its unused keys.
func unused(t *testing.T, content files) (*App, *harness) {
	t.Helper()
	a, x := project(t, content)
	x.filter("Unused")
	x.wait(func() bool { return x.on(unusedPart) && len(x.names()) > 0 && len(a.unused.ticked.Get().keys) == 0 })
	return a, x
}

func (x *harness) tickBox(key string) string {
	x.t.Helper()
	return strings.TrimSuffix(x.findRow(keyList, "name", key).ID, "name") + "tick"
}

func (x *harness) tick(keys ...string) {
	x.t.Helper()
	for _, key := range keys {
		x.click(x.tickBox(key))
	}
}

// there returns the keys of the project.
func (a *App) there() []string {
	var keys []string
	for _, r := range a.current().ws.Keys(workspace.FilterAll, "") {
		keys = append(keys, string(r.Key))
	}
	return keys
}

func (a *App) requireKeys(t *testing.T, want ...string) {
	t.Helper()
	if got := a.there(); !slices.Equal(got, want) {
		t.Errorf("the project has %q, want %q", got, want)
	}
}

func TestUnusedRemoveTogether(t *testing.T) {
	a, x := unused(t, threeUnused)
	if !x.find(removeButton).Disabled || x.on("removed") || x.on("remove-locked") {
		t.Error("something can be done without a tick")
	}
	x.tick("old a", "old b", "old c", "old c")
	if got := x.find(removeButton).Text; !strings.Contains(got, "2") {
		t.Errorf("the button says %q", got)
	}
	x.click(removeButton)
	a.requireKeys(t, "old c", "used")
	x.waitNames("old c")
	if got := x.find("removed-text").Text; !strings.Contains(got, "2") || !x.find(removeButton).Disabled {
		t.Errorf("after the removal: %q", got)
	}
	x.click(undoRemoval)
	x.waitNames("old a", "old b", "old c")
	if a.text("old b", "fr") != "Bé" || a.current().ws.CanUndo() || x.on("removed") {
		t.Error("undo does not restore everything in one step")
	}
	if got := a.unused.ticked.Get().keys; len(got) != 0 {
		t.Errorf("ticked again: %q", got)
	}
}

func TestUnusedTickAllAndByKeyboard(t *testing.T) {
	a, x := unused(t, threeUnused)
	x.click("tick-all")
	x.tick("old b")
	if got := a.unused.ticked.Get().keys; !slices.Equal(got, []engine.Key{"old a", "old c"}) || x.find("tick-all").Checked {
		t.Errorf("ticked %q", got)
	}
	x.click(x.findRow(keyList, "name", "old b").ID)
	x.key(fluidui.KeyTab, plain)
	x.key(fluidui.KeySpace, plain)
	if !x.find("tick-all").Checked || !x.find(x.tickBox("old b")).Checked {
		t.Error("Tab and Space do not tick the row")
	}
	x.click("tick-all")
	if len(a.unused.ticked.Get().keys) != 0 {
		t.Error("the ticks stay")
	}
}

func TestUnusedLockedByExpressions(t *testing.T) {
	a, x := unused(t, files{"a.go": calls(`lokyn.L("k")`, `lokyn.L(x)`), "tr/en.json": threeUnused["tr/en.json"]})
	x.tick("old a")
	if !x.find(removeButton).Disabled || !strings.Contains(x.find("remove-locked-text").Text, "undecided") || x.on("locked-files") {
		t.Fatalf("not locked: %q", x.find("remove-locked-text").Text)
	}
	a.removeTicked() // Whatever calls it.
	x.click("locked-expressions")
	x.wait(func() bool { return x.on("expression-title") && x.find("expression-title").Text == "x" })
	x.press("links-ignore")
	x.filter("Unused")
	x.wait(func() bool { return !x.find(removeButton).Disabled && !x.on("remove-locked") })
	x.click(removeButton)
	x.waitOn("remove-confirm")
	x.click("remove-confirm")
	a.requireKeys(t, "k", "old b", "old c", "used")
}

// withIgnored has unused keys, and expressions that are ignored.
func withIgnored(t *testing.T, names ...string) (*App, *harness) {
	t.Helper()
	statements := []string{`lokyn.L("used")`}
	for _, name := range names {
		statements = append(statements, "lokyn.L("+name+")")
	}
	a, x := unused(t, files{"a.go": calls(statements...), "tr/en.json": threeUnused["tr/en.json"]})
	ws := a.current().ws
	for _, r := range ws.Expressions("") {
		d, _ := ws.Expression(r.Var)
		must(t, ws.Ignore(r.Var, d.Token))
	}
	x.waitOn("ignored-keys")
	return a, x
}

func TestUnusedNamesIgnoredExpressions(t *testing.T) {
	t.Parallel()
	a, x := withIgnored(t, "x")
	if text := x.find("ignored-keys-text").Text; !x.on("ignored-keys") || !strings.HasPrefix(text, "1 expression") || !strings.Contains(text, "ignored") {
		t.Errorf("the line is %q", text)
	}
	a.rewrite(t, files{"a.go": calls(`lokyn.L("used")`, `lokyn.L(x)`, `lokyn.L(y)`)})
	x.waitOn("remove-locked")
	if x.on("ignored-keys") {
		t.Error("two reasons at once")
	}
	for _, r := range a.current().ws.Expressions("y") {
		d, _ := a.current().ws.Expression(r.Var)
		must(t, a.current().ws.Ignore(r.Var, d.Token))
	}
	x.wait(func() bool {
		return strings.HasPrefix(x.find("ignored-keys-text").Text, "2 expressions are ignored. They may use keys listed here")
	})
	x.click("ignored-expressions")
	x.wait(func() bool { return x.on("expression-title") && x.find("expression-title").Text == "x" })
	if a.filter.Get() != filterExpressions || x.on("ignored-keys") || x.on("info") {
		t.Errorf("the filter is %q, and the page says %q", a.filter.Get(), a.info.Get())
	}

	x.filter("Unused") // Without any unused key there is nothing to say.
	x.waitOn("ignored-keys")
	a.rewrite(t, files{"a.go": calls(`lokyn.L(x)`, `lokyn.L("used")`, `lokyn.L("old a")`, `lokyn.L("old b")`, `lokyn.L("old c")`)})
	x.wait(func() bool { return !x.on("ignored-keys") })
}

// Only with ignored expressions there is something that the user may not know.
func TestUnusedAsksBeforeRemoval(t *testing.T) {
	t.Parallel()
	a, x := withIgnored(t, "x", "y")
	all := []string{"old a", "old b", "old c", "used"}
	x.tick("old a", "old b")
	x.click(removeButton)
	x.waitOn("remove-confirm")
	a.requireKeys(t, all...)
	if x.ui.Focused() != "remove-cancel" {
		t.Errorf("the focus is on %q", x.ui.Focused())
	}
	if text := x.find("remove-about").Text; !strings.HasPrefix(text, "2 expressions are ignored. They may use these keys") || !x.sees("Remove 2 keys?") {
		t.Errorf("the question is %q", text)
	}
	x.click("remove-cancel")
	x.pass(700 * ms)
	if a.requireKeys(t, all...); x.on("remove-confirm") {
		t.Error("the question stays")
	}

	x.press1(removeButton)
	for !x.on("remove-confirm") {
		x.frame()
	}
	x.pass(200 * ms)
	x.press1("remove-confirm")
	x.pass(100 * ms)
	if a.requireKeys(t, all...); !strings.Contains(x.find("remove-asked-note").Text, justChanged) {
		t.Error("nothing tells that it was too early")
	}
	x.pass(700 * ms)
	x.click("remove-confirm")
	a.requireKeys(t, "old c", "used")
	x.wait(func() bool { return x.on("removed") && !x.on("remove-confirm") })
	x.click(undoRemoval)
	x.waitNames("old a", "old b", "old c")
}

// What the answer is about can change while the question is open.
func TestUnusedChangedDuringTheQuestion(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		code string
		left []string
	}{
		"a key is used again": {calls(`lokyn.L("used")`, `lokyn.L(x)`, `lokyn.L("old a")`), []string{"old a", "old c", "used"}},
		"locked again":        {calls(`lokyn.L("used")`, `lokyn.L(x)`, `lokyn.L(z)`), []string{"old a", "old b", "old c", "used"}},
	} {
		t.Run(name, func(t *testing.T) {
			a, x := withIgnored(t, "x")
			x.tick("old a", "old b")
			x.click(removeButton)
			x.waitOn("remove-confirm")
			a.refreshing.Lock() // The window does not show the change yet.
			a.rewrite(t, files{"a.go": test.code})
			x.press1("remove-confirm")
			a.refreshing.Unlock()
			a.requireKeys(t, "old a", "old b", "old c", "used")
			x.wait(func() bool { return !x.on("remove-confirm") && x.on("problem") })
			x.click("problem-dismiss")
			x.wait(func() bool {
				return a.view.Get().Lock == workspace.LockedByExpressions || len(a.unused.ticked.Get().keys) == 1
			})
			x.pass(700 * ms)
			x.press1(removeButton)
			x.pass(700 * ms)
			if x.on("remove-confirm") {
				x.press1("remove-confirm")
				x.pass(100 * ms)
			}
			a.requireKeys(t, test.left...)
		})
	}
}

// The question then has no reason any more, but the user has asked for the removal.
func TestUnusedLastIgnoredLeavesDuringTheQuestion(t *testing.T) {
	t.Parallel()
	a, x := withIgnored(t, "x")
	x.tick("old a", "old b")
	x.click(removeButton)
	x.waitOn("remove-confirm")
	if !x.on("remove-about") {
		t.Error("the reason is not told")
	}
	a.rewrite(t, files{"a.go": calls(`lokyn.L("used")`, `lokyn.L("old b")`)})
	for end := time.Now().Add(patience); a.view.Get().Counts.Ignored != 0 || len(a.unused.ticked.Get().keys) != 1; {
		if time.Now().After(end) {
			t.Fatal("the change is not shown")
		}
		x.frame() // Not wait, in which seconds pass for the app.
		x.pause()
	}
	x.frame()
	x.frame()
	if x.on("remove-about") || x.sees("0 expression") {
		t.Errorf("the reason is %q", x.find("remove-about").Text)
	}
	x.press1("remove-confirm") // Nobody could read that the question is about one key now.
	a.requireKeys(t, "old a", "old b", "old c", "used")
	x.pass(700 * ms)
	x.press1("remove-confirm")
	x.wait(func() bool { return !a.unused.askRemove.Get() })
	a.requireKeys(t, "old b", "old c", "used")
}

func TestUnusedLockedByBrokenFiles(t *testing.T) {
	content := files{"tr/en.json": threeUnused["tr/en.json"], "a.go": threeUnused["a.go"]}
	for i := range 7 {
		content[fmt.Sprintf("broken%d.go", i)] = "package a\nfunc {"
	}
	a, x := unused(t, content)
	x.tick("old a")
	if !x.find(removeButton).Disabled || !strings.Contains(x.find("remove-locked-text").Text, "cannot be read") || x.on("locked-expressions") {
		t.Fatalf("not locked: %q", x.find("remove-locked-text").Text)
	}
	x.press1("locked-files")
	x.waitOn("broken-close")
	if b := x.find("broken-files").Bounds; b.W < 100 || b.H < 100 {
		t.Errorf("the files take %+v", b)
	}
	for i := range 7 { // The notice on the page has only some.
		if !strings.Contains(x.find("broken-files").Text, fmt.Sprintf("broken%d.go", i)) {
			t.Errorf("file %d is not named", i)
		}
	}
	for i := range 7 {
		write(t, a.current().root, files{fmt.Sprintf("broken%d.go", i): "package a\n"})
	}
	x.click("broken-rescan")
	x.wait(func() bool { return !x.on("remove-locked") && !x.find(removeButton).Disabled })
}

// Only what the list shows is removed, and a key that is in use again loses its tick.
func TestUnusedTicksBelongToKeys(t *testing.T) {
	a, x := unused(t, threeUnused)
	x.tick("old a", "old c")
	x.click(searchField)
	x.typeText("old a")
	x.waitNames("old a")
	if !x.on("remove-hidden") || !strings.Contains(x.find("remove-hidden").Text, "1") || !strings.Contains(x.find(removeButton).Text, "1") {
		t.Errorf("the hidden key is not told: %q, %q", x.find("remove-hidden").Text, x.find(removeButton).Text)
	}
	x.click(removeButton)
	a.requireKeys(t, "old b", "old c", "used")
	a.search.Set("")
	x.waitNames("old b", "old c")
	if !x.find(x.tickBox("old c")).Checked || x.find(x.tickBox("old b")).Checked {
		t.Error("the ticks are on other rows")
	}
	a.rewrite(t, files{"a.go": calls(`lokyn.L("used")`, `lokyn.L("old c")`)})
	x.waitNames("old b")
	a.rewrite(t, files{"a.go": calls(`lokyn.L("used")`)})
	x.waitNames("old b", "old c")
	if got := a.unused.ticked.Get().keys; len(got) != 0 {
		t.Errorf("ticked %q", got)
	}
}

// The code uses a key again, and the window does not show it yet.
func TestUnusedChangedBeforeRemoval(t *testing.T) {
	a, x := unused(t, threeUnused)
	x.tick("old a", "old b")
	a.listing.Lock() // The list stays as it is.
	a.rewrite(t, files{"a.go": calls(`lokyn.L("used")`, `lokyn.L("old a")`)})
	a.listing.Unlock()
	x.press1(removeButton)
	a.requireKeys(t, "old a", "old b", "old c", "used")
	x.settle()
	x.waitNames("old b", "old c")
	x.pass(100 * ms)
	a.requireKeys(t, "old a", "old b", "old c", "used")
}

func TestUnusedRemovalTooEarly(t *testing.T) {
	a, x := unused(t, threeUnused)
	x.tick("old a")
	x.tap(x.at(x.tickBox("old b")))
	x.pass(200 * ms)
	x.press1(removeButton)
	x.pass(100 * ms)
	a.requireKeys(t, "old a", "old b", "old c", "used")
	if !strings.Contains(x.find("remove-note").Text, justChanged) {
		t.Error("nothing tells why")
	}
	x.pass(500 * ms)
	x.clickTwice(removeButton, 200*ms)
	a.requireKeys(t, "old c", "used")
	if x.sees(justChanged) || !x.on("removed") {
		t.Error("the message does not fit")
	}
}

// The message is about its removal only.
func TestUnusedUndoOnlyTheRemoval(t *testing.T) {
	a, x := unused(t, threeUnused)
	x.tick("old a")
	x.click(removeButton)
	x.waitOn("removed")
	must(t, a.current().ws.SetText("old b", "fr", workspace.FormOne, "new"))
	a.undoRemoved()
	if a.text("old b", "fr") != "new" {
		t.Error("another edit was undone")
	}
	x.wait(func() bool { return !x.on("removed") })
	a.requireKeys(t, "old b", "old c", "used")
}

// The view of unused keys comes back before the list is up to date.
func TestUnusedStaleTicks(t *testing.T) {
	back := func(a *App, x *harness) {
		a.refreshing.Lock()
		defer a.refreshing.Unlock()
		a.filter.Set(filterUnused)
		x.pass(700 * ms)
		if got := x.find(removeButton); !got.Disabled || strings.Contains(got.Text, "2") {
			t.Errorf("the button offers %q", got.Text)
		}
		x.press1(removeButton)
		a.removeTicked() // Whatever calls it.
	}
	t.Run("same project", func(t *testing.T) {
		a, x := unused(t, threeUnused)
		x.tick("old a", "old b")
		x.filter("All keys")
		x.click(searchField)
		x.typeText("old a")
		x.waitNames("old a")
		back(a, x)
		a.requireKeys(t, "old a", "old b", "old c", "used")
		x.wait(func() bool { return x.on("remove-hidden") }) // The ticks are kept.
		if got := a.unused.ticked.Get().keys; !slices.Equal(got, []engine.Key{"old a"}) {
			t.Errorf("ticked %q", got)
		}
	})
	t.Run("another project", func(t *testing.T) {
		a, x := unused(t, threeUnused)
		x.tick("old a", "old b")
		second := newProject(t, "second")
		write(t, second, threeUnused)
		a.OpenProject(second)
		x.waitProject("second")
		back(a, x)
		a.requireKeys(t, "old a", "old b", "old c", "used")
	})
}

func TestUnusedUndoRefused(t *testing.T) {
	a, x := unused(t, threeUnused)
	x.tick("old a")
	x.click(removeButton)
	x.waitOn("removed")
	a.refreshing.Lock() // The message is still there.
	must(t, a.current().ws.SetText("old b", "fr", workspace.FormOne, "new"))
	x.press1(undoRemoval)
	a.refreshing.Unlock()
	x.settle()
	if a.text("old b", "fr") != "new" || !strings.Contains(x.find("remove-note").Text, "not brought back") {
		t.Errorf("nothing tells that the keys stay removed: %q", x.find("remove-note").Text)
	}
	second := newProject(t, "second") // There it would be false.
	write(t, second, threeUnused)
	a.OpenProject(second)
	x.waitOn("leave-anyway")
	x.click("leave-anyway")
	x.waitProject("second")
	x.filter("Unused")
	x.waitOn(unusedPart)
	if text := x.find("remove-note").Text; text != "" {
		t.Errorf("the next project says %q", text)
	}
}

func TestUnusedSpeed(t *testing.T) {
	const count = 10_000
	texts := make([]string, count)
	for i := range count {
		texts[i] = fmt.Sprintf(`"Key number %d": "Text"`, i)
	}
	a, x := unused(t, files{"a.go": calls(`lokyn.L("used")`), "tr/en.json": "{" + strings.Join(texts, ",") + "}"})
	x.wait(func() bool { return len(a.rows.Get()) == count })
	measureSpeed(t, x, "ticking a key, with its frame", 20, func(i int) {
		x.tap(x.at(x.tickBox(fmt.Sprintf("Key number %d", []int{0, 1, 10, 100}[i%4]))))
		x.frame()
	})
	measureSpeed(t, x, "ticking all, with its frame", 6, func(int) { x.tap(x.at("tick-all")); x.frame() })
	x.click("tick-all")
	if len(a.unused.ticked.Get().keys) != count {
		x.click("tick-all")
	}
	measureSpeed(t, x, "a frame with 10,000 ticks", 20, func(int) { x.frame() })
	x.click(searchField)
	search := "number 77"
	measureSpeed(t, x, "a letter in the search, until shown", len(search), func(i int) {
		x.ui.TextInput(search[i : i+1])
		want := len(a.current().ws.Keys(workspace.FilterUnused, search[:i+1]))
		for len(a.rows.Get()) != want {
			time.Sleep(50 * time.Microsecond)
		}
		x.frame()
	})
	measureSpeed(t, x, "removing keys, with its frame", 1, func(int) { x.press1(removeButton); x.frame() })
	if n := len(a.there()); n >= count {
		t.Errorf("%d keys are left", n)
	}
}

// Everything of the three views fits into the smallest window, or scrolls into it.
func TestDecisionsInASmallWindow(t *testing.T) {
	t.Parallel()
	content := files{"a.go": calls(`lokyn.L("Save all the files")`, `lokyn.L(x)`, `lokyn.L("k")`, `lokyn.P("k", 2)`),
		"tr/en.json": `{"Save all the filse": "Save", "k": {"One": "a", "Other": "b"}}`}
	a, x := unused(t, content)
	x.ui.Viewport.W, x.ui.Viewport.H = 480, 400
	x.tick("Save all the filse")
	check := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			x.ui.FocusWidget(id)
			x.ui.Reveal(id)
			x.settle()
			w := x.find(id)
			if b := w.Bounds; w.Hidden || b.X < 0 || b.Y < 0 || b.X+b.W > 480 || b.Y+b.H > 400 {
				t.Errorf("%s is at %+v", id, b)
			}
		}
		for _, w := range x.ui.Inspect() {
			if !w.Hidden && w.Text != "" && w.Bounds.X+w.Bounds.W > 480 {
				t.Errorf("%q ends at %v", w.Text, w.Bounds.X+w.Bounds.W)
			}
		}
	}
	check("tick-all", removeButton, "locked-expressions", searchField)
	a.filter.Set(filterRenames)
	x.wait(func() bool { return len(a.renames.rows.Get()) == 1 })
	a.renames.selected.Set(a.renames.rows.Get()[0])
	x.waitOn("rename-warning")
	check(renameButton, dismissButton)
	a.filter.Set(filterProblems)
	a.selected.Set(selection{"k", true})
	x.waitOn("problem-key")
	check(singularButton, pluralButton)
}

func TestUnusedIgnoredInASmallWindow(t *testing.T) {
	t.Parallel()
	_, x := withIgnored(t, "x", "y")
	x.ui.Viewport.W, x.ui.Viewport.H = 480, 400
	x.settle()
	inside := func(ids ...string) {
		t.Helper()
		for _, id := range ids {
			if w := x.find(id); w.Hidden || w.Bounds.H == 0 || w.Bounds.X < 0 || w.Bounds.Y < 0 || w.Bounds.X+w.Bounds.W > 480 || w.Bounds.Y+w.Bounds.H > 390 {
				t.Errorf("%s is at %+v", id, w.Bounds)
			}
		}
	}
	inside("ignored-keys", "ignored-keys-text", "ignored-expressions", "tick-all", removeButton) // Without scrolling.
	x.click("tick-all")
	x.click(removeButton)
	x.waitOn("remove-confirm")
	inside("remove-cancel", "remove-confirm", "remove-about")
	x.press1("remove-confirm")
	x.waitOn(undoRemoval)
	inside(undoRemoval)
}
