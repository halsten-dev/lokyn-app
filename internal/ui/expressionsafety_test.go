package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// at returns the middle of a widget.
func (x *harness) at(id string) (float64, float64) {
	x.t.Helper()
	w := x.find(id)
	if w.Hidden || w.Bounds.W == 0 || w.Bounds.H == 0 {
		x.t.Fatalf("cannot click %q: %+v", id, w)
	}
	return w.Bounds.X + w.Bounds.W/2, w.Bounds.Y + w.Bounds.H/2
}

// tap clicks a point and lets nothing else happen, as if the next frame were late.
func (x *harness) tap(px, py float64) {
	x.ui.PointerMove(px, py)
	x.ui.PointerDown(px, py)
	x.ui.PointerUp(px, py)
}

// doubleClick clicks twice at one point, with frames between as in a window.
func (x *harness) doubleClick(id string) {
	x.t.Helper()
	if w := x.find(id); w.Disabled {
		x.t.Fatalf("%q is disabled", id)
	}
	px, py := x.at(id)
	x.tap(px, py)
	for range 5 {
		x.frame()
	}
	x.tap(px, py)
	x.settle()
}

// scrollTo brings a part of the detail into view.
func (x *harness) scrollTo(id string) {
	x.t.Helper()
	x.ui.FocusWidget(id)
	x.settle()
	view := x.find("expression-scroll").Bounds
	for y := 0.; ; y += 40 {
		_, at := x.at(id)
		if at > view.Y+16 && at < view.Y+view.H-16 || strings.HasPrefix(id, "links-") || y > 2000 {
			return
		}
		must(x.t, x.ui.ScrollTo("expression-scroll", 0, y))
		x.settle()
	}
}

// linkRowPart returns the ID of a part in the row of a key in the editor.
func (x *harness) linkRowPart(key, part string) string {
	x.t.Helper()
	return strings.TrimSuffix(x.findRow(linkListID, "name", key).ID, "name") + part
}

// decisions lists what is stored for each expression, in the order of the code.
func (a *App) decisions() []string {
	rows := a.current().ws.Expressions("")
	slices.SortFunc(rows, func(a, b workspace.ExpressionRow) int { return a.Line - b.Line })
	var all []string
	for _, r := range rows {
		d, _ := a.current().ws.Expression(r.Var)
		all = append(all, fmt.Sprintf("%s: %s %q", r.Expression, d.Status, []engine.Key(d.Keys)))
	}
	return all
}

func (a *App) requireDecisions(t *testing.T, want ...string) {
	t.Helper()
	if got := a.decisions(); !slices.Equal(got, want) {
		t.Errorf("stored %q, want %q", got, want)
	}
}

func twinLoop(call string) string {
	return "for _, s := range a {\n\t\t" + call + "()\n\t\tlokyn.L(s)\n\t}"
}

func twins(first, second string) files {
	return files{"a.go": calls(`lokyn.L("open")`, twinLoop(first), "x()", "x()", "x()", twinLoop(second))}
}

const none = "s: unresolved []"

func TestExpressionTwinsChangePlaces(t *testing.T) {
	a, x := expressions(t, twins("alpha", "beta"))
	x.choose("s")
	x.add("open")
	if !strings.Contains(a.links.code.Text(), "alpha()") {
		t.Fatal("the first one is not shown")
	}
	a.rewrite(t, twins("beta", "alpha"))
	x.wait(func() bool { return strings.Contains(a.links.code.Text(), "beta()") })
	if !x.on("expression-notice") || !strings.Contains(a.links.notice.Get(), "different") {
		t.Errorf("the notice is %q", a.links.notice.Get())
	}
	if len(a.linked()) != 1 || !x.canConfirm() {
		t.Error("the edited list is gone")
	}
	a.requireDecisions(t, none, none)
	x.press(confirmButton) // The user has seen it now.
	a.requireDecisions(t, `s: linked ["open"]`, none)
}

func TestExpressionLinesOnlyMoved(t *testing.T) {
	a, x := expressions(t, twins("alpha", "beta"))
	x.choose("s")
	x.add("open")
	before := a.links.code.Text()
	a.rewrite(t, files{"a.go": "// More.\n\n" + twins("alpha", "beta")["a.go"]})
	x.wait(func() bool { return a.links.code.Text() != before })
	if x.on("expression-notice") {
		t.Errorf("the notice is %q", a.links.notice.Get())
	}
	x.press(confirmButton)
	a.requireDecisions(t, `s: linked ["open"]`, none)
}

// The window has not shown the new code when the button is pressed.
func TestExpressionDecidesOnlyWhatWasShown(t *testing.T) {
	field := func(more string) files {
		return files{"a.go": calls(`lokyn.L("open")`, "if x != \"\" {\n\t\tvar m T\n\t\tm.text = \"first\""+more+"\n\t\tlokyn.L(m.text)\n\t}")}
	}
	for name, c := range map[string]struct{ before, after files }{
		"twins":       {twins("alpha", "beta"), twins("beta", "alpha")},
		"third value": {field(""), field("\n\t\tif y { m.text = \"third\" }")},
	} {
		for action, do := range map[string]func(*App){
			"confirm": (*App).confirmLinks, "ignore": (*App).ignoreExpression, "reset": (*App).resetExpression,
		} {
			t.Run(name+"/"+action, func(t *testing.T) {
				a, x := expressions(t, c.before)
				first := a.current().ws.Expressions("")[0]
				if action == "reset" {
					a.linkVar(t, first.Var, "open")
				}
				a.expression.Set(first.Var)
				x.wait(func() bool { return a.links.shown == first.Var })
				if action == "confirm" {
					x.add("open")
				}
				before := a.decisions()
				a.rewrite(t, c.after)
				do(a)
				a.requireDecisions(t, before...)
				x.waitOn("expression-notice")
				if action == "confirm" && len(a.linked()) != 1 {
					t.Error("the edited list is gone")
				}
				do(a)
				x.settle()
				if slices.Equal(a.decisions(), before) {
					t.Error("it cannot be decided any more")
				}
			})
		}
	}
}

// A refused decision loads the new code. It counts once a frame has shown it.
func TestExpressionDecidesOnlyWhatWasDrawn(t *testing.T) {
	for name, do := range map[string]func(*App){"confirm": (*App).confirmLinks, "ignore": (*App).ignoreExpression} {
		t.Run(name, func(t *testing.T) {
			a, x := expressions(t, twins("alpha", "beta"))
			x.choose("s")
			if name == "confirm" {
				x.add("open")
			}
			a.rewrite(t, twins("beta", "alpha"))
			do(a)
			do(a)
			a.requireDecisions(t, none, none)
			x.settle()
			do(a)
			if got := a.decisions(); got[0] == none {
				t.Errorf("stored %q", got)
			}
		})
	}
}

func (a *App) linkVar(t *testing.T, v engine.Var, keys ...engine.Key) {
	t.Helper()
	d, _ := a.current().ws.Expression(v)
	must(t, a.current().ws.Link(v, d.Token, keys))
}

// The stored list changes just before a decision about it.
func TestExpressionListChangedBeforeDecision(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	a.link(t, "status", "open")
	a.ignoreExpression()
	a.requireStored(t, "status", `linked ["open"]`)
	x.settle()
	if !x.sees("changed in the meantime") {
		t.Error("nothing says why nothing happened")
	}
}

// What a click asks for is about the expression that is on screen, not about one that was
// selected just before and is shown next.
func TestExpressionActionsAfterSelection(t *testing.T) {
	content := files{"a.go": calls(`lokyn.L("open")`, two, `lokyn.L(y)`, `z := x`, `lokyn.L(z)`),
		"tr/en.json": `{"open": "Open", "closed": "Closed", "Save all": "Save all"}`}
	for name, c := range map[string]struct {
		keys []string
		id   func(x *harness) string // What is clicked.
		do   func(x *harness)
	}{
		"discard":     {keys: []string{"open"}, id: func(*harness) string { return "links-cancel" }},
		"remove":      {keys: []string{"open"}, id: func(x *harness) string { return x.linkRowPart("open", "remove") }},
		"use instead": {keys: []string{"Save al"}, id: func(x *harness) string { return x.linkRowPart("Save all", "use") }},
		"add":         {keys: []string{"open"}, id: func(*harness) string { return "add-key-typed" }},
		"enter with choices": {keys: []string{"open"}, do: func(x *harness) {
			must(x.t, x.ui.KeyDownWithModifiers(fluidui.KeyEnter, plain))
		}},
		"enter": {keys: []string{"open"}, do: func(x *harness) {
			x.ui.FocusWidget(addKeyInput)
			must(x.t, x.ui.KeyDownWithModifiers(fluidui.KeyEnter, plain))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			a, x := expressions(t, content)
			types := name == "add" || strings.HasPrefix(name, "enter")
			for _, expression := range []string{"z", "y"} {
				x.choose(expression)
				x.add(c.keys...)
				if types {
					x.typeText("typed for " + expression)
				}
				if types && (name != "enter with choices" || expression == "z") {
					x.key(fluidui.KeyEscape, plain)
				}
			}
			before := map[engine.Var]linkEdit{}
			for v, e := range a.links.edits {
				before[v] = *e
			}
			var bx, by float64
			if c.id != nil {
				x.scrollTo(c.id(x))
				bx, by = x.at(c.id(x))
			}
			if name == "enter with choices" {
				a.expression.Set(a.expressionRowsShown.Get()[1].Var) // A click would close them.
			} else {
				x.tap(x.at(x.findRow(expressionList, "name", "z").ID))
			}
			if c.do != nil {
				c.do(x)
			} else {
				x.tap(bx, by)
			}
			x.settle()
			if got := x.find("expression-title").Text; got != "z" {
				t.Fatalf("%s is shown", got)
			}
			for v, e := range before {
				if now := a.links.edits[v]; now == nil || !slices.Equal(now.keys, e.keys) || now.typed != e.typed {
					t.Errorf("the edits of %s are %+v, want %+v", v, now, e)
				}
			}
		})
	}
}

func TestExpressionSuggestionAfterSelection(t *testing.T) {
	a, x := expressions(t, files{"a.go": calls(`lokyn.L(s)`)})
	a.link(t, "s", "open")
	twice := calls(twinLoop("alpha"), "x()", "x()", "x()", twinLoop("beta"))
	a.rewrite(t, files{"a.go": strings.Replace(twice, "func f", "func g", 1)})
	x.wait(func() bool { return len(a.expressionRowsShown.Get()) > 1 })
	first, second := a.expressionRowsShown.Get()[0], a.expressionRowsShown.Get()[1]
	a.expression.Set(first.Var)
	x.wait(func() bool { return a.links.shown == first.Var && x.exists("suggestion-0-use") })
	x.scrollTo("suggestion-0-use")
	bx, by := x.at("suggestion-0-use")
	a.expression.Set(second.Var)
	x.tap(bx, by)
	x.settle()
	if a.links.shown != second.Var || !x.exists("suggestion-0-use") {
		t.Fatal("the suggestion is not for both")
	}
	if len(a.links.edits) != 0 {
		t.Errorf("edited: %v", a.links.edits)
	}
	x.scrollTo("suggestion-0-use")
	x.click("suggestion-0-use")
	x.settle()
	if len(a.links.edits) != 1 {
		t.Errorf("a click on what is shown: %v", a.links.edits)
	}
}

// The second click of a double click never does something else than the first.
func TestExpressionDoubleClick(t *testing.T) {
	unresolved := `unresolved []`
	for name, c := range map[string]struct {
		linked bool // It begins with a confirmed list.
		add    []string
		id     func(x *harness) string
		stored string
		list   []string
	}{
		"discard":       {add: []string{"open", "closed", "new"}, id: func(*harness) string { return "links-cancel" }, stored: unresolved},
		"discard typed": {add: []string{""}, id: func(*harness) string { return "links-cancel" }, stored: unresolved},
		"discard added": {linked: true, add: []string{"new"}, id: func(*harness) string { return "links-cancel" }, stored: `linked ["open" "closed"]`, list: []string{"open: exists", "closed: exists"}},
		"confirm":       {add: []string{"open"}, id: func(*harness) string { return confirmButton }, stored: `linked ["open"]`, list: []string{"open: exists"}},
		"ignore":        {id: func(*harness) string { return "links-ignore" }, stored: `ignored []`},
		"reset":         {linked: true, id: func(*harness) string { return "links-reset" }, stored: unresolved},
		"remove": {linked: true, id: func(x *harness) string { return x.linkRowPart("open", "remove") },
			stored: `linked ["open" "closed"]`, list: []string{"closed: exists"}},
		"use instead": {add: []string{"Save al", "opn"}, id: func(x *harness) string { return x.linkRowPart("Save all", "use") },
			stored: unresolved, list: []string{"Save all: exists", "opn: ", "similar open"}},
	} {
		t.Run(name, func(t *testing.T) {
			a, x := expressions(t, choice)
			if c.linked {
				a.link(t, "status", "open", "closed")
			}
			x.choose("status")
			x.add(c.add...)
			if name == "discard typed" {
				x.typeText("typed")
				x.key(fluidui.KeyEscape, plain)
			}
			x.scrollTo(c.id(x))
			x.doubleClick(c.id(x))
			a.requireStored(t, "status", c.stored)
			got := a.linked()
			if !slices.EqualFunc(got, c.list, strings.HasPrefix) {
				t.Errorf("the editor shows %q, want %q", got, c.list)
			}
			if title := x.find("expression-title").Text; title != "status" {
				t.Errorf("%s is shown", title)
			}
		})
	}
}

func TestExpressionDoubleClickOnSuggestion(t *testing.T) {
	for _, height := range []float64{400, 640, 900} {
		for _, ignored := range []bool{false, true} {
			t.Run(fmt.Sprint(height, ignored), func(t *testing.T) {
				a, x := expressions(t, files{"a.go": calls(`lokyn.L(x)`, two, `lokyn.L(y)`)})
				x.ui.Viewport.H = height
				button, want := "suggestion-0-use", `unresolved []`
				if ignored {
					x.choose("x")
					x.press("links-ignore")
					button, want = "suggestion-0-ignore", `ignored []`
				} else {
					a.link(t, "x", "open", "closed")
				}
				a.rewrite(t, files{"a.go": strings.Replace(calls(`lokyn.L(x)`, two, `lokyn.L(y)`), "func f", "func g", 1)})
				x.choose("x")
				x.wait(func() bool { return x.exists(button) })
				x.scrollTo(button)
				x.doubleClick(button)
				a.requireStored(t, "x", want)
				a.requireStored(t, "y", `unresolved []`)
				if n := len(a.links.keys()); !ignored && n != 2 {
					t.Errorf("%d keys in the list", n)
				}
			})
		}
	}
}

// The buttons for the decision stay where they are, whatever is done.
func TestExpressionButtonsStayInPlace(t *testing.T) {
	ids := []string{confirmButton, "links-cancel", "links-ignore", "links-reset", nextExpressionButton}
	a, x := expressions(t, choice)
	x.choose("status")
	places := func() (all []fluidui.Rect) {
		x.settle()
		for _, id := range ids {
			w := x.find(id)
			if w.Hidden {
				t.Errorf("%s is hidden", id)
			}
			all = append(all, w.Bounds)
		}
		return all
	}
	want := places()
	check := func(what string) {
		t.Helper()
		if got := places(); !slices.Equal(got, want) {
			t.Errorf("after %s the buttons are at %v, want %v", what, got, want)
		}
	}
	x.add("open", "closed", "one", "items")
	check("adding keys")
	x.press("links-cancel")
	check("discarding")
	x.press("links-ignore")
	check("ignoring")
	x.press("links-reset")
	check("resetting")
	x.add("open")
	x.press(confirmButton)
	check("confirming")
	a.rewrite(t, files{"a.go": strings.Replace(choice["a.go"], "lokyn.L(status)", "lokyn.L(status)\n\t"+loop, 1)})
	x.waitOn("expression-notice")
	check("a change of the code")
	a.rewrite(t, files{"a.go": calls(`lokyn.L("open")`)})
	x.waitText("You see what it was before")
	check("the removal of the code")
}

// A held key acts once.
func TestExpressionHeldKeys(t *testing.T) {
	hold := func(x *harness, key fluidui.Key) {
		for range 10 {
			must(x.t, x.ui.KeyDownWithModifiers(key, plain))
			x.frame()
			x.frame() // 32 ms, as fast as keys repeat.
		}
		x.settle()
	}
	a, x := expressions(t, twoExpressions())
	x.choose("y")
	x.ui.FocusWidget(addKeyInput)
	x.typeText("left there")
	x.key(fluidui.KeyEscape, plain)
	x.choose("x")
	x.add("open", "closed", "one", "two", "three")
	a.links.chosen.Set(a.links.rows.Get()[0])
	x.settle()
	x.scrollTo(x.findRow(linkListID, "name", "open").ID)
	x.click(x.findRow(linkListID, "name", "open").ID)
	x.wait(func() bool { return strings.HasPrefix(x.ui.Focused(), linkListID+":row:") })
	hold(x, fluidui.KeyDelete)
	if n := len(a.links.keys()); n != 4 {
		t.Errorf("%d keys are left, want 4", n)
	}
	x.scrollTo(confirmButton)
	hold(x, fluidui.KeyEnter)
	if got := x.ui.Focused(); got != nextExpressionButton || x.find("expression-title").Text != "x" {
		t.Errorf("focus on %s, %s is shown", got, x.find("expression-title").Text)
	}
	x.key(fluidui.KeyEnter, plain) // A new press.
	x.wait(func() bool { return x.find("expression-title").Text == "y" && x.ui.Focused() == addKeyInput })
	if n := len(a.links.keys()); n != 0 {
		t.Errorf("%d keys were added", n)
	}
}

func TestExpressionGoneShowsTypedText(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.add("open")
	x.typeText("not added")
	a.rewrite(t, files{"a.go": calls(`lokyn.L("open")`)})
	x.waitText("not in the code any more")
	if !x.sees(`"not added"`) {
		t.Error("the typed text is not shown")
	}
}

func TestExpressionOnlySpacesTyped(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.ui.FocusWidget(addKeyInput)
	x.typeText("  ")
	x.waitList("status: No list yet")
	if len(a.links.edits) != 0 {
		t.Error("spaces count as a change")
	}
	x.typeText("open")
	x.key(fluidui.KeyEnter, plain)
	x.waitLinked(a, "open: exists")
	x.typeText(" ")
	if !x.canConfirm() {
		t.Error("spaces prevent confirming")
	}
}

func TestExpressionUndoMakesEditStored(t *testing.T) {
	a, x := expressions(t, twoExpressions())
	x.choose("x")
	x.add("open", "closed")
	x.press(confirmButton)
	x.waitList("y: No list yet", "x: Linked")
	x.click("undo")
	x.waitList("x: No list yet", "y: No list yet")
	x.add("closed", "open")
	x.waitList("x: Unconfirmed changes", "y: No list yet")
	x.choose("y") // Also if it is not on screen.
	x.click("redo")
	x.waitList("y: No list yet", "x: Linked")
	x.click(backButton)
	x.wait(func() bool { return a.current() == nil }) // Without a question.
}

// An assistive tool can paste without Ctrl+V.
func TestExpressionPasteByOtherMeans(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.ui.FocusWidget(addKeyInput)
	x.ui.Clipboard = &clipboard{text: "open\nclosed\r\nsome other key\n"}
	must(t, x.ui.Paste(addKeyInput))
	x.waitLinked(a, "open: exists", "closed: exists", "some other key: will be created at the next export")
	if got := x.find(addKeyInput).Text; got != "" {
		t.Errorf("the field has %q", got)
	}
	x.ui.Clipboard = &clipboard{text: "one line"}
	must(t, x.ui.Paste(addKeyInput))
	x.settle()
	if got := x.find(addKeyInput).Text; got != "one line" || len(a.linked()) != 3 {
		t.Errorf("the field has %q, the list %q", got, a.linked())
	}
}

func TestExpressionWording(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.add("fresh")
	x.waitLinked(a, "fresh: will be created at the next export")
	if !x.sees("Reset drops the confirmed list") {
		t.Error("nothing says what Reset does")
	}
	x.press(confirmButton)
	x.waitLinked(a, "fresh: will be created at the next export")
	x.click(nextExpressionButton)
	x.waitText("No other expression is undecided")
}

// The answer to one question is none to the next, which takes its place.
func TestLeaveQuestionDoubleClick(t *testing.T) {
	a, x := expressions(t, choice, func(a *App) { a.config.StateDir = filepath.Join(a.config.StateDir, "file") })
	must(t, os.WriteFile(a.config.StateDir, nil, 0o600))
	must(t, a.current().ws.SetText("open", "fr", workspace.FormOne, "Ouvert"))
	x.choose("status")
	x.add("open")
	x.ui.Viewport.W = 2400 // Both questions have the same height.
	x.click(backButton)
	x.waitText("without confirming")
	px, py := x.at("leave-anyway")
	x.tap(px, py)
	for !strings.Contains(a.leaveProblem.Get(), "could not be saved") {
		x.pause()
	}
	for range 3 {
		x.frame()
	}
	if nx, ny := x.at("leave-anyway"); nx != px || ny != py {
		t.Fatalf("the button has moved from %v, %v to %v, %v", px, py, nx, ny)
	}
	x.tap(px, py)
	for range 50 {
		x.pause()
		x.frame()
	}
	if a.current() == nil || !a.current().ws.Dirty() {
		t.Fatal("the texts are gone")
	}
}

// Two clicks before the question appears do not answer it.
func TestMakeSingularTwice(t *testing.T) {
	a, x := project(t, files{"a.go": calls(`lokyn.L("k")`, `lokyn.P("k", 2)`), "tr/en.json": `{"k": {"One": "a", "Other": "b"}}`})
	x.click(x.findRow(keyList, "name", "k").ID)
	x.waitOn("make-singular")
	px, py := x.at("make-singular")
	x.tap(px, py)
	x.tap(px, py)
	x.settle()
	k, _ := a.current().ws.Key("k")
	if !k.Plural || !x.on("singular-confirm") {
		t.Error("the texts are gone without an answer")
	}
}

// The button belongs to the key on screen.
func TestTranslateAfterSelection(t *testing.T) {
	f := &fakeTranslator{}
	a, x := project(t, files{"a.go": calls(`lokyn.L("one")`, `lokyn.L("two")`), "tr/en.json": `{"one": "One", "two": "Two"}`}, f.use)
	x.click(x.findRow(keyList, "name", "one").ID)
	x.waitOn("translate-key")
	px, py := x.at("translate-key")
	x.tap(x.at(x.findRow(keyList, "name", "two").ID))
	x.tap(px, py)
	x.settle()
	for range 20 {
		x.pause()
		x.settle()
	}
	if f.mu.Lock(); len(f.sent) != 0 {
		t.Errorf("translated %q", f.sent)
	}
	f.mu.Unlock()
	_ = a
}

// The guard against double clicks adds nothing that the keyboard stops at.
func TestExpressionTabStops(t *testing.T) {
	_, x := expressions(t, twoExpressions())
	x.choose("x")
	x.add("open")
	x.ui.FocusWidget(addKeyInput)
	for range 40 {
		x.key(fluidui.KeyTab, plain)
		if id := x.ui.Focused(); id != "" && x.find(id).Kind == "flex" && !strings.Contains(id, ":row:") {
			t.Fatalf("Tab stops at %s", id)
		}
	}
	x.ui.FocusWidget(addKeyInput)
	x.click("links-why")
	if id := x.ui.Focused(); id != "" && x.find(id).Kind == "flex" && !strings.Contains(id, ":row:") {
		t.Errorf("a click on a text focuses %s", id)
	}
}
