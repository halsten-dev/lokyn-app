package ui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
)

const ms = time.Millisecond

// pass lets time go by with frames, as in a window.
func (x *harness) pass(d time.Duration) {
	x.t.Helper()
	for end := x.now.Add(d); x.now.Before(end); {
		x.frame()
	}
}

func (x *harness) press1(id string) { x.t.Helper(); x.tap(x.at(id)) }

// many has the expression status and keys enough for a long list of choices.
func many() files {
	var code, texts []string
	for _, letter := range []string{"a", "o"} {
		for i := range 8 {
			key := fmt.Sprintf("%s%d", letter, i+1)
			code = append(code, fmt.Sprintf("lokyn.L(%q)", key))
			texts = append(texts, fmt.Sprintf("%q: %q", key, key))
		}
	}
	return files{"a.go": calls(append(code, "lokyn.L(status)")...), "tr/en.json": "{" + strings.Join(texts, ", ") + "}"}
}

var sixKeys = []engine.Key{"a1", "a2", "a3", "a4", "a5", "a6"}

// The second click on a choice goes to what was below the choices, and must do nothing.
func TestExpressionDoubleClickOnChoice(t *testing.T) {
	t.Parallel()
	for _, size := range [][2]float64{{480, 400}, {960, 640}, {1280, 800}} {
		for _, gap := range []time.Duration{50 * ms, 80 * ms, 250 * ms, 400 * ms} {
			t.Run(fmt.Sprint(size, gap), func(t *testing.T) {
				t.Parallel()
				a, x := expressions(t, many())
				x.ui.Viewport.W, x.ui.Viewport.H = size[0], size[1]
				a.link(t, "status", sixKeys...)
				x.choose("status")
				stored := a.decisions()
				for y := 20.; y < 260; y += 24 {
					x.scrollTo(addKeyInput)
					x.click(addKeyInput)
					x.typeText("o")
					popup := x.find(addKey + "::popover")
					if popup.Hidden || popup.Bounds.H < 60 {
						t.Fatalf("no choices: %+v", popup)
					}
					if y > popup.Bounds.H-8 {
						break
					}
					px, py := popup.Bounds.X+popup.Bounds.W/3, popup.Bounds.Y+y
					before := slices.Clone(a.links.keys())
					x.tap(px, py)
					x.pass(gap)
					x.tap(px, py)
					x.settle()
					// The first click adds a key, and the second one takes none out.
					if got := a.links.keys(); len(got) > len(before)+1 || !slices.Equal(got[:min(len(got), len(before))], before) {
						t.Fatalf("at %v: %q, before %q", y, got, before)
					}
					if got := a.decisions(); !slices.Equal(got, stored) || a.links.edits == nil {
						t.Fatalf("at %v: stored %q", y, got)
					}
					if got := x.find("expression-title").Text; got != "status" {
						t.Fatalf("%s is shown", got)
					}
					x.key(fluidui.KeyEscape, plain)
				}
				if len(a.links.keys()) == len(sixKeys) {
					t.Error("no choice was hit")
				}
			})
		}
	}
}

// The choices can also cover a suggestion, whose keys nobody asked for then.
func TestExpressionDoubleClickOverSuggestion(t *testing.T) {
	content := many()
	a, x := expressions(t, content)
	x.ui.Viewport.W, x.ui.Viewport.H = 1280, 800
	a.link(t, "status", sixKeys...)
	content["a.go"] = strings.Replace(content["a.go"], "func f", "func g", 1)
	a.rewrite(t, content)
	x.waitList("status: No list yet", "status: Not in the code")
	x.choose("status")
	x.wait(func() bool { return x.exists("suggestion-0-use") })
	button, hits := x.find("suggestion-0-use").Bounds, 0
	for y := button.Y + 2; y < button.Y+button.H; y += 6 {
		x.ui.FocusWidget(addKeyInput)
		x.typeText("o")
		px, popup := button.X+button.W/2, x.find(addKey+"::popover").Bounds
		if y > popup.Y+8 && y < popup.Y+popup.H-8 {
			hits++
			before := len(a.links.keys())
			x.tap(px, y)
			x.pass(200 * ms)
			x.tap(px, y)
			x.settle()
			if got := a.links.keys(); len(got) > before+1 {
				t.Fatalf("the list has %q", got)
			}
		}
		x.key(fluidui.KeyEscape, plain)
		x.key(fluidui.KeyEscape, plain)
	}
	if hits == 0 {
		t.Error("the choices do not cover the button")
	}
}

// Taking keys out decides nothing, so it is never too fast.
func TestExpressionQuickRemovals(t *testing.T) {
	t.Parallel()
	for _, gap := range []time.Duration{60 * ms, 250 * ms, 450 * ms} {
		t.Run(fmt.Sprint(gap), func(t *testing.T) {
			t.Parallel()
			a, x := expressions(t, many())
			x.ui.Viewport.H = 900
			a.link(t, "status", append(slices.Clone(sixKeys), "o1", "o2")...)
			x.choose("status")
			px, py := x.at(x.linkRowPart("a1", "remove"))
			for range 6 {
				x.tap(px, py)
				x.pass(gap)
			}
			if got := a.links.keys(); len(got) != 2 {
				t.Errorf("clicks left %q", got)
			}
			x.settle()
			x.press("links-cancel")
			x.click(x.findRow(linkListID, "name", "a1").ID)
			for range 5 {
				must(t, x.ui.KeyDownWithModifiers(fluidui.KeyDelete, plain))
				x.pass(gap)
			}
			if got := a.links.keys(); len(got) != 3 {
				t.Errorf("Delete left %q", got)
			}
		})
	}
}

const justChanged = "This has just changed"

// Whatever changes what is decided on, the user gets time to see it.
func TestExpressionDecisionTooEarly(t *testing.T) {
	t.Parallel()
	moved := files{"a.go": strings.Replace(calls(`lokyn.L(x)`, two, `lokyn.L(y)`), "func f", "func g", 1)}
	addOpen := func(x *harness) {
		x.ui.FocusWidget(addKeyInput)
		x.ui.TextInput("open")
		must(x.t, x.ui.KeyDownWithModifiers(fluidui.KeyEnter, plain))
	}
	for name, c := range map[string]struct {
		prepare func(a *App, x *harness)
		change  func(a *App, x *harness)
		button  string
	}{
		"adding":               {change: func(_ *App, x *harness) { addOpen(x) }, button: confirmButton},
		"adding, then discard": {change: func(_ *App, x *harness) { addOpen(x) }, button: "links-cancel"},
		"pasting": {change: func(_ *App, x *harness) {
			x.ui.Clipboard = &clipboard{text: "open\nclosed"}
			x.ui.FocusWidget(addKeyInput)
			must(x.t, x.ui.KeyDownWithModifiers("v", ctrl))
		}, button: confirmButton},
		"a suggestion": {prepare: func(a *App, x *harness) {
			a.link(x.t, "x", "open")
			a.rewrite(x.t, moved)
			x.waitList("x: No list yet", "y: No list yet", "x: Not in the code")
			x.choose("x")
			x.wait(func() bool { return x.exists("suggestion-0-use") })
			x.scrollTo("suggestion-0-use")
		}, change: func(_ *App, x *harness) { x.press1("suggestion-0-use") }, button: confirmButton},
		"undo": {prepare: func(a *App, x *harness) {
			a.link(x.t, "x", "open")
			a.link(x.t, "x", "closed")
			x.settle()
		}, change: func(a *App, _ *harness) { a.current().ws.Undo() }, button: "links-reset"},
		"new code": {change: func(a *App, x *harness) {
			a.rewrite(x.t, files{"a.go": strings.Replace(twoExpressions()["a.go"], "lokyn.L(x)", "lokyn.L(x)\n\tnew()", 1)})
		}, button: "links-ignore"},
		"selecting": {prepare: func(a *App, x *harness) { x.choose("y") },
			change: func(a *App, x *harness) { a.expression.Set(a.expressionRowsShown.Get()[0].Var) }, button: "links-ignore"},
		"coming back": {prepare: func(a *App, x *harness) { a.filter.Set(filterAll); x.settle() },
			change: func(a *App, x *harness) { a.filter.Set(filterExpressions) }, button: "links-ignore"},
	} {
		for _, by := range []string{"pointer", "key"} {
			t.Run(name+"/"+by, func(t *testing.T) {
				t.Parallel()
				a, x := expressions(t, twoExpressions())
				x.ui.Viewport.H = 900
				x.choose("x")
				if c.prepare != nil {
					c.prepare(a, x)
				}
				state := func() string { return fmt.Sprint(a.decisions(), len(a.links.edits)) }
				c.change(a, x)
				for !x.on(c.button) || x.find(c.button).Disabled {
					x.pause()
					x.frame()
				}
				x.frame()
				began, before := x.now, state()
				act := func() {
					if by == "key" {
						x.ui.FocusWidget(c.button)
						must(t, x.ui.KeyDownWithModifiers(fluidui.KeyEnter, plain))
					} else {
						x.press1(c.button)
					}
				}
				for x.now.Sub(began) < 380*ms { // The presses themselves do not count.
					act()
					x.pass(60 * ms)
					if got := state(); got != before {
						t.Fatalf("after %v: %s, before %s", x.now.Sub(began), got, before)
					}
				}
				if !x.sees(justChanged) {
					t.Error("nothing tells why")
				}
				x.pass(200 * ms)
				act()
				x.settle()
				if state() == before {
					t.Error("it does not count later")
				}
				if x.sees(justChanged) {
					t.Error("the note stays")
				}
			})
		}
	}
}

// The widgets show a change one frame after the app has it. If the window stands still just
// then, the time in which the old expression was still on screen does not count.
func TestExpressionDecisionAfterLateFrame(t *testing.T) {
	for _, late := range []int{1, 2} {
		t.Run(fmt.Sprint(late), func(t *testing.T) {
			a, x := expressions(t, twoExpressions())
			x.ui.Viewport.H = 900
			x.choose("y")
			before := a.decisions()
			rows := a.expressionRowsShown.Get()
			a.expression.Set(rows[slices.IndexFunc(rows, func(r expressionRow) bool { return r.Expression == "x" })].Var)
			for range late {
				x.frame()
			}
			old := x.find("expression-title").Text == "y"
			if late == 1 && !old {
				t.Fatal("the new expression is on screen at once: this tests nothing")
			}
			x.now = x.now.Add(600 * ms)
			x.frame()
			x.press1("links-ignore")
			x.frame()
			if got := a.decisions(); old && !slices.Equal(got, before) {
				t.Errorf("stored %q after one frame with the new expression", got)
			}
			x.pass(600 * ms)
			x.press1("links-ignore")
			x.settle()
			if slices.Equal(a.decisions(), before) {
				t.Error("it does not count later")
			}
		})
	}
}

// What counts is when the press began: the button may be held until it is right.
func TestExpressionPressBeganTooEarly(t *testing.T) {
	a, x := expressions(t, twoExpressions())
	x.ui.Viewport.H = 900
	x.choose("x")
	x.ui.FocusWidget(addKeyInput)
	x.ui.TextInput("open")
	must(t, x.ui.KeyDownWithModifiers(fluidui.KeyEnter, plain))
	x.pass(100 * ms)
	px, py := x.at(confirmButton)
	x.ui.PointerMove(px, py)
	x.ui.PointerDown(px, py)
	x.pass(900 * ms)
	x.ui.PointerUp(px, py)
	x.settle()
	a.requireStored(t, "x", `unresolved []`)
}

type countingClipboard struct {
	clipboard
	times int
}

func (c *countingClipboard) ReadText() (string, error) { c.times++; return c.clipboard.ReadText() }

// The text that is selected goes away with the paste.
func TestExpressionPasteOverSelection(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text     string
		from, to int
	}{{"some longer text", 0, 16}, {"some longer text", 5, 11}, {"openclose", 0, 9}, {"ab", 1, 1}} {
		t.Run(c.text, func(t *testing.T) {
			a, x := expressions(t, choice)
			x.choose("status")
			x.ui.FocusWidget(addKeyInput)
			x.typeText(c.text)
			must(t, x.ui.SetSelection(addKeyInput, c.from, c.to))
			x.settle()
			x.ui.Clipboard = &clipboard{text: "open\nclosed"}
			must(t, x.ui.Paste(addKeyInput))
			x.waitLinked(a, "open: exists", "closed: exists")
			if got := x.find(addKeyInput).Text; got != c.text {
				t.Errorf("the field has %q", got)
			}
		})
	}
	a, x := expressions(t, choice) // What only looks like the clipboard is typed.
	x.choose("status")
	x.ui.FocusWidget(addKeyInput)
	read := &countingClipboard{clipboard: clipboard{text: "open\nclosed"}}
	x.ui.Clipboard = read
	for _, letter := range "openclosed" {
		x.typeText(string(letter))
	}
	if read.times != 0 {
		t.Errorf("typing reads the clipboard %d times", read.times)
	}
	if got := x.find(addKeyInput).Text; got != "openclosed" || len(a.links.keys()) != 0 {
		t.Errorf("the field has %q, the list %q", got, a.links.keys())
	}
}

// Code and list matter more than the buttons if there is no room for all.
func TestExpressionButtonsInALowWindow(t *testing.T) {
	a, x := expressions(t, many())
	a.link(t, "status", sixKeys...)
	x.choose("status")
	bar := func() bool {
		x.settle()
		w := x.find("links-decide").Bounds
		return w.Y+w.H <= x.ui.Viewport.H
	}
	if !bar() {
		t.Error("the buttons are not in view in a normal window")
	}
	x.ui.Viewport.W, x.ui.Viewport.H = 480, 400
	if bar() {
		t.Error("the buttons take the room of the code")
	}
	list, decide := x.find(linkListID).Bounds, x.find("links-decide").Bounds
	if decide.Y < list.Y+list.H {
		t.Errorf("the buttons at %v are not below the list at %v", decide, list)
	}
	x.reach("links-reset")
	x.add("o1")
	x.reach(confirmButton)
	for _, id := range []string{confirmButton, "links-cancel", "links-ignore", "links-reset", nextExpressionButton} {
		if x.find(id).Hidden {
			t.Errorf("%s is hidden", id)
		}
	}
	before := x.find(confirmButton).Bounds
	a.links.hint.Set(strings.Repeat("a long note ", 20))
	x.settle()
	if got := x.find(confirmButton).Bounds; got != before {
		t.Errorf("a note moves the button from %v to %v", before, got)
	}
}

// Questions get the same time as decisions.
func TestQuestionsTooEarly(t *testing.T) {
	t.Parallel()
	t.Run("singular", func(t *testing.T) {
		a, x := project(t, files{"a.go": calls(`lokyn.L("k")`, `lokyn.P("k", 2)`), "tr/en.json": `{"k": {"One": "a", "Other": "b"}}`})
		x.click(x.findRow(keyList, "name", "k").ID)
		x.waitOn("make-singular")
		x.press1("make-singular")
		x.pass(200 * ms)
		x.press1("singular-confirm")
		x.pass(100 * ms)
		if k, _ := a.current().ws.Key("k"); !k.Plural || !x.on("singular-confirm") {
			t.Fatal("the question was answered before it could be read")
		}
		if got := a.detail.choice.askedNow.Get(); !strings.Contains(got, justChanged) {
			t.Errorf("nothing tells why: %q", got)
		}
		x.pass(400 * ms)
		x.press1("singular-confirm")
		x.settle()
		if k, _ := a.current().ws.Key("k"); k.Plural || x.on("singular-confirm") {
			t.Error("the answer does not count later")
		}
	})
	t.Run("singular, held", func(t *testing.T) {
		a, x := project(t, files{"a.go": calls(`lokyn.L("k")`, `lokyn.P("k", 2)`), "tr/en.json": `{"k": {"One": "a", "Other": "b"}}`})
		x.click(x.findRow(keyList, "name", "k").ID)
		x.waitOn("make-singular")
		x.press1("make-singular")
		x.pass(100 * ms)
		px, py := x.at("singular-confirm")
		x.ui.PointerMove(px, py)
		x.ui.PointerDown(px, py)
		x.pass(900 * ms)
		x.ui.PointerUp(px, py)
		x.settle()
		if k, _ := a.current().ws.Key("k"); !k.Plural {
			t.Error("a press counts that began before the question could be read")
		}
	})
	t.Run("leave", func(t *testing.T) {
		a, x := expressions(t, choice)
		x.choose("status")
		x.add("open")
		x.press1(backButton)
		for !x.on("leave-anyway") {
			x.pause()
			x.frame()
		}
		x.pass(200 * ms)
		x.press1("leave-anyway")
		x.pass(50 * ms)
		if !x.sees(justChanged) || !x.on("leave-anyway") {
			t.Fatal("the question was answered before it could be read")
		}
		x.pass(500 * ms)
		x.press1("leave-anyway")
		x.wait(func() bool { return a.current() == nil })
	})
}

// The second click of a double click on "Cancel" is not for what the dialog covered.
func TestDoubleClickClosesOnlyTheDialog(t *testing.T) {
	t.Parallel()
	a, x := expressions(t, files{"a.go": calls(`lokyn.L(s)`)})
	a.link(t, "s", "open")
	a.rewrite(t, files{"a.go": strings.Replace(calls(`lokyn.L(s)`), "func f", "func g", 1)})
	x.waitList("s: No list yet", "s: Not in the code")
	x.choose("s")
	x.wait(func() bool { return x.exists("suggestion-0-use") })
	below := func(px, py float64) bool {
		b := x.find("suggestion-0-use").Bounds
		return px > b.X && px < b.X+b.W && py > b.Y && py < b.Y+b.H
	}
	x.ui.Viewport.W = 1280
	for h := 560.; ; h += 10 {
		if h > 1200 {
			t.Fatal("the dialog covers no button")
		}
		x.ui.Viewport.H = h
		a.newKey.open.Set(true)
		x.settle()
		px, py := x.at("new-key-cancel")
		if below(px, py) {
			x.tap(px, py)
			x.pass(200 * ms)
			x.tap(px, py)
			x.settle()
			if x.on("new-key-cancel") || len(a.links.keys()) != 0 {
				t.Errorf("the list has %q", a.links.keys())
			}
			if !x.sees(didNotCount) {
				t.Error("nothing tells why")
			}
			x.tap(px, py) // A click of its own.
			x.settle()
			if len(a.links.keys()) != 1 {
				t.Error("the button does nothing")
			}
			return
		}
		a.newKey.open.Set(false)
		x.settle()
	}
}

// clickTwice clicks twice at one point.
func (x *harness) clickTwice(id string, gap time.Duration) {
	x.t.Helper()
	px, py := x.at(id)
	x.tap(px, py)
	x.pass(gap)
	x.tap(px, py)
	x.settle()
}

const didNotCount = "This click did not count"

// The row below comes up by one, so the button of another key is under the pointer.
func TestExpressionDoubleClickOnUseInstead(t *testing.T) {
	t.Parallel()
	a, x := expressions(t, files{"a.go": calls(`lokyn.L(status)`),
		"tr/en.json": `{"Save all files": "a", "Save all filed": "b", "Open the door now": "c"}`})
	x.ui.Viewport.H = 900
	x.choose("status")
	x.add("Save all file", "Open the door no")
	rows := a.links.rows
	x.wait(func() bool { return len(rows.Get()) == 5 })
	last := string(rows.Get()[2].Similar)
	x.clickTwice(x.linkRowPart(last, "use"), 100*ms)
	if got := a.links.keys(); !slices.Equal(got, engine.Keys{engine.Key(last), "Open the door no"}) {
		t.Errorf("the list has %q", got)
	}
	if !x.sees(didNotCount) {
		t.Error("nothing tells why")
	}
	x.press(x.linkRowPart("Open the door now", "use"))
	if got := a.links.keys(); !slices.Equal(got, engine.Keys{engine.Key(last), "Open the door now"}) {
		t.Errorf("a click of its own: %q", got)
	}
}

func TestExpressionDoubleClickOnNext(t *testing.T) {
	t.Parallel()
	_, x := expressions(t, files{"a.go": calls(`b, c := x, x`, `lokyn.L(x)`, `lokyn.L(b)`, `lokyn.L(c)`)})
	x.choose("x")
	x.clickTwice(nextExpressionButton, 200*ms)
	if got := x.find("expression-title").Text; got != "b" {
		t.Errorf("%s is shown", got)
	}
	if !x.sees(didNotCount) {
		t.Error("nothing tells why")
	}
	x.press(nextExpressionButton)
	if got := x.find("expression-title").Text; got != "c" {
		t.Errorf("a click of its own shows %s", got)
	}
}

// A click right after Escape is no double click, wherever the pointer rested.
func TestExpressionClickAfterEscape(t *testing.T) {
	t.Parallel()
	a, x := expressions(t, many())
	x.ui.Viewport.H = 900
	a.link(t, "status", sixKeys...)
	x.choose("status")
	for _, id := range []string{x.linkRowPart("a6", "remove"), nextExpressionButton} {
		px, py := x.at(id)
		x.ui.FocusWidget(addKeyInput)
		x.typeText("o")
		if popup := x.find(addKey + "::popover"); popup.Hidden || popup.Bounds.Contains(px, py) {
			t.Fatalf("the choices are %+v", popup)
		}
		x.ui.PointerMove(px, py)
		must(t, x.ui.KeyDownWithModifiers(fluidui.KeyEscape, plain))
		x.pass(100 * ms)
		before := a.clicks.at
		x.tap(px, py)
		if a.clicks.dropped || a.clicks.at.Equal(before) {
			t.Errorf("the click on %s does not count", id)
		}
		x.settle()
		x.key(fluidui.KeyEscape, plain)
	}
	if got := a.links.keys(); len(got) != 5 {
		t.Errorf("the list has %q", got)
	}
}

// Only the first repetition of a held key looks like a press.
func TestExpressionHeldDelete(t *testing.T) {
	t.Parallel()
	a, x := expressions(t, many())
	a.link(t, "status", append(slices.Clone(sixKeys), "o1", "o2")...)
	x.choose("status")
	x.click(x.findRow(linkListID, "name", "a1").ID)
	must(t, x.ui.KeyDownWithModifiers(fluidui.KeyDelete, plain))
	x.pass(400 * ms)
	for range 40 {
		must(t, x.ui.KeyDownWithModifiers(fluidui.KeyDelete, plain))
		x.pass(32 * ms)
	}
	if got := a.links.keys(); len(got) != 6 {
		t.Errorf("a held key left %q", got)
	}
	x.pass(100 * ms)
	must(t, x.ui.KeyDownWithModifiers(fluidui.KeyDelete, plain))
	x.settle()
	if got := a.links.keys(); len(got) != 5 {
		t.Errorf("a press of its own left %q", got)
	}
}
