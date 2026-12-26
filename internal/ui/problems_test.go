package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

func problem(t *testing.T, texts string) (*App, *harness) {
	t.Helper()
	a, x := project(t, files{"a.go": calls(`lokyn.L("k")`, `lokyn.P("k", 2)`, `lokyn.L("other")`), "tr/en.json": texts})
	x.wait(func() bool { return x.count("Problems") != "" })
	x.filter("Problems")
	x.pick("k")
	x.waitOn("problem-key")
	return a, x
}

// The question names the texts that go, and keeps up with them.
func TestProblemSingularLosesTexts(t *testing.T) {
	a, x := problem(t, `{"k": {"One": "a thing", "Other": "many things", "few": "some things"}}`)
	if got := x.find("problem-uses").Text; !strings.Contains(got, "singular:\na.go:6") || !strings.Contains(got, "plural:\na.go:7") {
		t.Errorf("the uses are %q", got)
	}
	x.pass(700 * ms)
	x.doubleClick(singularButton)
	x.waitOn("singular-confirm")
	x.pass(700 * ms)
	x.tap(5, 5) // Outside. Only Escape and the buttons close it.
	x.settle()
	x.key(fluidui.KeyTab, plain)
	if !x.on("singular-confirm") || !a.askSingular.Get() {
		t.Fatal("a double click closes the question")
	}
	x.key(fluidui.KeyEscape, plain)
	if a.askSingular.Get() {
		t.Error("Escape does not close the question")
	}
	x.pass(700 * ms)
	x.click(singularButton)
	x.waitOn("singular-confirm")
	if !x.sees("many things") || !x.sees("some things") || a.text("k", "en") != "a thing|many things" {
		t.Error("the question does not tell what goes")
	}
	must(t, a.current().ws.SetText("k", "en", workspace.FormOther, "quite another text"))
	x.click("singular-confirm")
	if a.text("k", "en") != "a thing|quite another text" || !x.on("singular-confirm") || !x.sees("quite another text") {
		t.Fatalf("a text is lost that was not shown: %q", a.text("k", "en"))
	}
	if !strings.Contains(a.detail.choice.askedNow.Get(), justChanged) {
		t.Error("nothing tells why")
	}
	x.click("singular-confirm")
	if got := a.text("k", "en"); got != "a thing" {
		t.Errorf("the text is %q", got)
	}
	x.wait(func() bool { return !x.find("undo").Disabled })
	x.click("undo")
	if got := a.text("k", "en"); got != "a thing|quite another text" {
		t.Errorf("undo brings back %q", got)
	}
}

func TestProblemTooEarly(t *testing.T) {
	a, x := problem(t, `{"k": "text"}`)
	if a.text("k", "en") != "text" {
		t.Fatal(a.text("k", "en"))
	}
	must(t, a.current().ws.SetText("k", "en", workspace.FormOne, "new"))
	for x.find("text:en:one").Text != "new" {
		x.pause()
		x.frame()
	}
	x.pass(100 * ms)
	x.press1(pluralButton)
	x.pass(100 * ms)
	if a.text("k", "en") != "new" || !strings.Contains(x.find("problem-note").Text, justChanged) {
		t.Fatalf("%q, %q", a.text("k", "en"), x.find("problem-note").Text)
	}
	x.pass(500 * ms)
	x.press1(pluralButton)
	x.wait(func() bool { return a.text("k", "en") == "new|new" })
	x.waitText("plural")
	x.click(pluralButton)
	x.waitText("have this type already")
}

// Every text that goes is named in full, and the buttons stay in reach.
func TestProblemManyLostTexts(t *testing.T) {
	forms := []string{"zero", "two", "few", "many"}
	var texts []string
	var all []string
	for _, form := range append([]string{"Other"}, forms...) {
		text := form + ": " + strings.Repeat("a rather long text ", 6) + "END-" + form
		all = append(all, text)
		texts = append(texts, fmt.Sprintf("%q: %q", form, text))
	}
	plural := `{"k": {"One": "kept", ` + strings.Join(texts, ", ") + `}}`
	a, x := project(t, files{"a.go": calls(`lokyn.L("k")`, `lokyn.P("k", 2)`), "tr/en.json": plural, "tr/fr.json": plural})
	x.wait(func() bool { return x.count("Problems") != "" })
	x.filter("Problems")
	x.pick("k")
	x.waitOn("problem-key")
	x.click(singularButton)
	x.waitOn("singular-confirm")
	x.ui.Viewport.W, x.ui.Viewport.H = 480, 400
	x.settle()
	shown := x.find("singular-lost").Text
	for _, text := range all {
		if n := strings.Count(shown, text); n != 2 {
			t.Errorf("%d of 2 texts like %q are named", n, text[:12])
		}
	}
	inReach := func() {
		t.Helper()
		for _, id := range []string{"singular-cancel", "singular-confirm"} {
			if b := x.find(id).Bounds; b.X < 0 || b.Y < 0 || b.X+b.W > 480 || b.Y+b.H > 390 {
				t.Errorf("%s is at %+v", id, b)
			}
		}
	}
	inReach()
	if x.ui.Focused() != "singular-lost-scroll" { // It scrolls without a mouse too.
		t.Errorf("the focus is on %q", x.ui.Focused())
	}
	x.key(fluidui.KeyEnd, plain)
	for range 100 {
		x.ui.StepScroll(0.05) // A window does this.
	}
	x.settle()
	view, list := x.find("singular-lost-scroll").Bounds, x.find("singular-lost").Bounds
	if view.Y < 0 || view.Y+view.H > 400 || view.H < 60 || list.Y >= view.Y || list.Y+list.H > view.Y+view.H+1 {
		t.Errorf("the list %+v does not scroll to its end in %+v", list, view)
	}
	must(t, a.current().ws.SetText("k", "en", workspace.FormOther, "new"))
	x.click("singular-confirm")
	if !x.on("singular-note") || !strings.Contains(x.find("singular-lost").Text, `"new"`) {
		t.Error("the question is not up to date")
	}
	inReach() // Also with the note.
	x.click("singular-confirm")
	if got := a.text("k", "en"); got != "kept" {
		t.Errorf("the text is %q", got)
	}
}
