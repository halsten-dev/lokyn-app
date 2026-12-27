package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// clipboard is one that only the test uses.
type clipboard struct{ text string }

func (c *clipboard) ReadText() (string, error)   { return c.text, nil }
func (c *clipboard) WriteText(text string) error { c.text = text; return nil }

// choice has the expression status, and keys of both types.
var choice = files{
	"a.go":       calls(`lokyn.L("open")`, `lokyn.L("closed")`, `lokyn.P("items", 2)`, `status := x`, `lokyn.L(status)`),
	"tr/en.json": `{"open": "Open", "closed": "Closed", "Save all": "Save all", "items": {"One": "item", "Other": "items"}}`,
}

// expressions opens a project on the view of its expressions.
func expressions(t *testing.T, content files, prepare ...func(*App)) (*App, *harness) {
	t.Helper()
	a, x := project(t, content, prepare...)
	x.filter("Expressions")
	x.wait(func() bool { return len(a.expressionRowsShown.Get()) > 0 })
	return a, x
}

// list returns the expressions in the list with their states, from the top.
func (x *harness) list() []string {
	x.t.Helper()
	var shown []fluidui.WidgetInfo
	for _, w := range x.ui.Inspect() {
		if strings.HasPrefix(w.ID, expressionList+":row:") && strings.HasSuffix(w.ID, ":name") && !w.Hidden {
			shown = append(shown, w)
		}
	}
	slices.SortFunc(shown, func(a, b fluidui.WidgetInfo) int { return int(a.Bounds.Y - b.Bounds.Y) })
	var rows []string
	for _, w := range shown {
		about := x.find(strings.TrimSuffix(w.ID, "name") + "about").Text
		rows = append(rows, w.Text+": "+strings.Split(about, " · ")[0])
	}
	return rows
}

func (x *harness) waitList(want ...string) {
	x.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		x.settle()
		if slices.Equal(x.list(), want) {
			return
		}
		x.pause()
	}
	x.t.Fatalf("the list shows %q, want %q", x.list(), want)
}

// choose clicks an expression in the list.
func (x *harness) choose(text string) {
	x.t.Helper()
	x.wait(func() bool {
		return slices.ContainsFunc(x.list(), func(r string) bool { return strings.HasPrefix(r, text+": ") })
	})
	var top fluidui.WidgetInfo // There can be a stored list with the same name further down.
	for _, w := range x.ui.Inspect() {
		if strings.HasPrefix(w.ID, expressionList+":row:") && strings.HasSuffix(w.ID, ":name") && w.Text == text && !w.Hidden &&
			(top.ID == "" || w.Bounds.Y < top.Bounds.Y) {
			top = w
		}
	}
	x.click(top.ID)
	x.wait(func() bool { return x.on("expression-title") && x.find("expression-title").Text == text })
}

// linked returns the keys in the editor, with what is said about each.
func (a *App) linked() []string {
	var rows []string
	for _, r := range a.links.rows.Get() {
		text := string(r.Key) + ": " + r.State
		if r.IsSimilar {
			text = "similar " + string(r.Similar)
		}
		rows = append(rows, text)
	}
	return rows
}

func (x *harness) waitLinked(a *App, want ...string) {
	x.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		x.settle()
		if slices.Equal(a.linked(), want) {
			return
		}
		x.pause()
	}
	x.t.Fatalf("the editor shows %q, want %q", a.linked(), want)
}

// add enters keys in the field.
func (x *harness) add(keys ...string) {
	x.t.Helper()
	for _, key := range keys {
		x.ui.FocusWidget(addKeyInput)
		x.typeText(key)
		x.key(fluidui.KeyEnter, plain)
	}
}

// press clicks a control, after scrolling to it.
func (x *harness) press(id string) {
	x.t.Helper()
	x.scrollTo(id)
	x.click(id)
}

func (x *harness) canConfirm() bool { x.t.Helper(); x.settle(); return !x.find(confirmButton).Disabled }

// stored returns the state of an expression in the workspace, with its keys.
func (a *App) stored(text string) string {
	for _, r := range a.current().ws.Expressions("") {
		if r.Expression == text {
			d, _ := a.current().ws.Expression(r.Var)
			return fmt.Sprintf("%s %q", d.Status, []engine.Key(d.Keys))
		}
	}
	return "gone"
}

func (a *App) requireStored(t *testing.T, text, want string) {
	t.Helper()
	if got := a.stored(text); got != want {
		t.Errorf("%s is %s, want %s", text, got, want)
	}
}

// link confirms a list outside the window, before a test begins.
func (a *App) link(t *testing.T, text string, keys ...engine.Key) {
	t.Helper()
	for _, r := range a.current().ws.Expressions("") {
		if r.Expression == text {
			d, _ := a.current().ws.Expression(r.Var)
			must(t, a.current().ws.Link(r.Var, d.Token, keys))
			return
		}
	}
	t.Fatalf("no expression %q", text)
}

func (a *App) rewrite(t *testing.T, content files) {
	t.Helper()
	write(t, a.current().root, content)
	must(t, a.current().ws.Rescan())
}

func TestExpressionDetail(t *testing.T) {
	a, x := expressions(t, files{"src/a.go": calls(`lokyn.L("k")`, `status := x`, `lokyn.L(status)`, `// 1`, `// 2`, `// 3`, `// 4`, `// 5`, `// 6`, `// 7`, `// 8`,
		`lokyn.L(status)`)})
	if !x.on("no-expression") || x.on("expression-title") {
		t.Error("the first view does not explain expressions")
	}
	a.link(t, "status", "k", "new one")
	x.choose("status")
	x.waitLinked(a, "k: new, has no texts in the files yet", "new one: will be created at the next export")
	if got := x.find("expression-places").Text; !strings.Contains(got, "src/a.go") || !strings.Contains(got, "2 times") ||
		!strings.Contains(got, "in ") || !strings.Contains(got, "singular") {
		t.Errorf("places %q", got)
	}
	code := a.links.code.Text()
	for _, want := range []string{"src/a.go:8", ">>  8  \tlokyn.L(status)\n", "    7  \tstatus := x\n", "src/a.go:17", ">> 17  \tlokyn.L(status)\n"} {
		if !strings.Contains(code, want) {
			t.Errorf("the code lacks %q:\n%s", want, code)
		}
	}
}

func TestExpressionCodeText(t *testing.T) {
	snippet := func(line, first int, text string) workspace.Snippet {
		return workspace.Snippet{Location: engine.Location{File: "a.go", Line: line}, FirstLine: first, Text: text}
	}
	for name, c := range map[string]struct {
		snippets   []workspace.Snippet
		expression string
		want       string
	}{
		"one":           {[]workspace.Snippet{snippet(9, 8, "\t\ta\n\n\t\tb\n\t}")}, "x", "    8  \ta\n>>  9\n   10  \tb\n   11  }"},
		"several lines": {[]workspace.Snippet{snippet(1, 1, "f(\n\tx)\ny")}, "f(\n\tx)", ">> 1  f(\n>> 2  \tx)\n   3  y"},
		"overlapping":   {[]workspace.Snippet{snippet(2, 1, "a\nb\nc"), snippet(4, 3, "c\nd\ne")}, "x", "   1  a\n>> 2  b\n   3  c\n>> 4  d\n   5  e"},
		"apart":         {[]workspace.Snippet{snippet(9, 9, "z"), snippet(1, 1, "a")}, "x", "// 1/2  a.go:1\n>> 1  a\n\n// 2/2  a.go:9\n>> 9  z"},
		"none":          {nil, "x", ""},
	} {
		if got := codeText(c.snippets, c.expression); got != c.want {
			t.Errorf("%s:\n%s\nwant:\n%s", name, got, c.want)
		}
	}
}

func TestExpressionEditNeedsConfirm(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	if x.canConfirm() || !x.sees("Add at least one key") {
		t.Error("an empty list can be confirmed")
	}
	x.add("open", "closed")
	x.waitLinked(a, "open: exists", "closed: exists")
	x.waitList("status: Unconfirmed changes")
	a.requireStored(t, "status", `unresolved []`)
	if !x.canConfirm() {
		t.Fatal("the list cannot be confirmed")
	}
	x.press("links-cancel")
	x.waitLinked(a)
	x.waitList("status: No list yet")

	x.add("open", "closed")
	x.press(confirmButton)
	x.waitList("status: Linked")
	a.requireStored(t, "status", `linked ["open" "closed"]`)
	x.wait(func() bool { return x.ui.Focused() == nextExpressionButton })
	if x.canConfirm() || !x.find("links-cancel").Disabled || x.on("locked") {
		t.Error("there is still something to confirm")
	}

	// Taking a key out.
	row := x.findRow(linkListID, "name", "open")
	x.press(strings.TrimSuffix(row.ID, "name") + "remove")
	x.waitLinked(a, "closed: exists")
	a.requireStored(t, "status", `linked ["open" "closed"]`)
	x.press("links-cancel")
	x.waitLinked(a, "open: exists", "closed: exists")
	x.click("undo")
	x.waitList("status: No list yet")
	x.waitLinked(a)
}

// Putting a key back is no change.
func TestExpressionEditTakenBack(t *testing.T) {
	a, x := expressions(t, choice)
	a.link(t, "status", "open", "closed")
	x.choose("status")
	x.press(strings.TrimSuffix(x.findRow(linkListID, "name", "open").ID, "name") + "remove")
	x.waitList("status: Unconfirmed changes")
	x.add("open")
	x.waitList("status: Linked")
	if x.canConfirm() {
		t.Error("there is something to confirm")
	}
}

func TestExpressionNewKey(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.add("Save al")
	x.waitLinked(a, "Save al: will be created at the next export", "similar Save all")
	if !x.canConfirm() {
		t.Error("a new key cannot be linked")
	}
	x.press(strings.TrimSuffix(x.findRow(linkListID, "name", "Save all").ID, "name") + "use")
	x.waitLinked(a, "Save all: exists")
	a.requireStored(t, "status", `unresolved []`)
}

func TestExpressionConflict(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.add("fresh", "items")
	x.waitLinked(a, "fresh: will be created at the next export", "items: does not fit: plural")
	if x.canConfirm() || !x.sees(`"items": This key is plural`) {
		t.Error("a key of the other type can be confirmed, or nothing says why not")
	}
	a.confirmLinks() // As if the button had been pressed just before.
	a.requireStored(t, "status", `unresolved []`)

	// One that the code uses as both.
	a.rewrite(t, files{"b.go": strings.Replace(calls(`lokyn.P("fresh", 2)`, `lokyn.L("fresh")`), "func f", "func g", 1)})
	x.waitLinked(a, "fresh: does not fit: singular and plural", "items: does not fit: plural")
	x.waitText("both as singular and as plural")
}

// Text that is still in the field belongs to the list in the eyes of the user.
func TestExpressionTypedButNotAdded(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.add("open")
	x.typeText("closed")
	x.key(fluidui.KeyTab, plain)
	if got := x.find(addKeyInput).Text; got != "closed" {
		t.Errorf("the field lost its text: %q", got)
	}
	if x.canConfirm() || !x.sees("not in the list yet") {
		t.Error("the list can be confirmed without the typed key")
	}
	x.press("add-key-typed")
	x.waitLinked(a, "open: exists", "closed: exists")
	if !x.canConfirm() || x.find(addKeyInput).Text != "" {
		t.Error("the field is not empty")
	}

	// Escape closes the choices, and then empties the field.
	x.typeText("zz")
	x.key(fluidui.KeyEscape, plain)
	if got := x.find(addKeyInput).Text; got != "zz" || x.canConfirm() {
		t.Errorf("the field has %q", got)
	}
	x.key(fluidui.KeyEscape, plain)
	if got := x.find(addKeyInput).Text; got != "" || !x.canConfirm() {
		t.Errorf("the field has %q, confirm %v", got, x.canConfirm())
	}
}

// Enter only adds what the user typed or chose.
func TestExpressionSearch(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	options := func() []string {
		s, err := x.ui.ComboboxState(addKey)
		must(t, err)
		return append([]string{s.Highlighted}, s.VisibleValues...)
	}
	x.ui.FocusWidget(addKeyInput)
	x.typeText("SAVE")
	if got := options(); !slices.Equal(got, []string{"+SAVE", "+SAVE", "=Save all"}) {
		t.Errorf("choices %q", got)
	}
	x.key(fluidui.KeyDown, plain)
	x.key(fluidui.KeyEnter, plain)
	x.waitLinked(a, "Save all: exists")

	// The typed key is in the list: Enter must not take the next choice.
	must(t, a.current().ws.CreateKey("Save all files", false))
	x.typeText("Save all")
	if got := options(); got[0] != "" || !slices.Contains(got, "=Save all files") {
		t.Errorf("choices %q", got)
	}
	x.key(fluidui.KeyEnter, plain)
	x.waitLinked(a, "Save all: exists")
	x.key("a", ctrl)
	x.key(fluidui.KeyBackspace, plain)
	x.key(fluidui.KeyEnter, plain)
	x.key(fluidui.KeyDown, plain)
	x.key(fluidui.KeyEnter, plain)
	x.waitLinked(a, "Save all: exists")
	a.requireStored(t, "status", `unresolved []`)
}

func TestExpressionPaste(t *testing.T) {
	a, x := expressions(t, choice)
	c := &clipboard{text: " open \r\n\n Hello, world; how are you?\nopen\n\tclosed\n"}
	x.ui.Clipboard = c
	x.choose("status")
	x.add("closed")
	x.key("v", ctrl)
	x.waitLinked(a, "closed: exists", "open: exists", "Hello, world; how are you?: will be created at the next export")
	if !x.sees("2 keys were added") {
		t.Error("the result is not told")
	}
	a.requireStored(t, "status", `unresolved []`)

	c.text = "Save all\n" // One line is a text like any other.
	x.key("v", ctrl)
	if got := x.find(addKeyInput).Text; got != "Save all" || len(a.linked()) != 3 {
		t.Errorf("the field has %q, the list %q", got, a.linked())
	}
	x.key(fluidui.KeyEnter, plain)
	x.wait(func() bool { return len(a.linked()) == 4 })
}

func TestExpressionIgnoreAndReset(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	if !x.on("ignore-help") {
		t.Error("nothing explains what ignoring means")
	}
	x.add("open")
	if !x.find("links-ignore").Disabled {
		t.Error("ignoring would drop the changes silently")
	}
	x.press("links-cancel")
	x.press("links-ignore")
	x.waitList("status: Ignored")
	a.requireStored(t, "status", `ignored []`)
	x.press("links-reset")
	x.waitList("status: No list yet")
	x.click("undo")
	x.waitList("status: Ignored")
}

func TestExpressionSuggestions(t *testing.T) {
	a, x := expressions(t, files{"a.go": calls(`lokyn.L(x)`)})
	a.link(t, "x", "open", "closed")
	a.rewrite(t, files{"a.go": strings.Replace(calls(`lokyn.L(x)`), "func f", "func g", 1)})
	x.waitList("x: No list yet", "x: Not in the code")
	x.choose("x")
	x.wait(func() bool { return x.exists("suggestion-0") })
	if text := x.find("suggestion-0-source").Text; !strings.Contains(text, "a.go") || !strings.Contains(text, "f") {
		t.Errorf("source %q", text)
	}
	if text := x.find("suggestion-0-keys").Text; text != "• open\n• closed" {
		t.Errorf("keys %q", text)
	}
	if len(a.linked()) != 0 || x.canConfirm() {
		t.Error("a suggestion was applied by itself")
	}
	x.press("suggestion-0-use")
	x.waitLinked(a, "open: will be created at the next export", "closed: will be created at the next export")
	a.requireStored(t, "x", `unresolved []`)
	x.press(confirmButton)
	x.waitList("x: Linked")
	a.requireStored(t, "x", `linked ["open" "closed"]`)
	if x.exists("suggestion-0") {
		t.Error("the suggestion is still there")
	}
}

// The list of an expression with another text can be the wrong one, so the user is told.
func TestExpressionSuggestionWithAnotherText(t *testing.T) {
	t.Parallel()
	a, x := expressions(t, files{"a.go": calls(`lokyn.L(x)`)})
	a.link(t, "x", "open", "closed")
	a.rewrite(t, files{"a.go": calls(`lokyn.L(v.state)`)})
	x.choose("v.state")
	x.wait(func() bool { return x.exists("suggestion-0-other") })
	if text := x.find("suggestion-0-source").Text; !strings.HasPrefix(text, "From x in f, a.go") {
		t.Errorf("source %q", text)
	}
	if text := x.find("suggestion-0-other").Text; !strings.Contains(text, "another text") {
		t.Errorf("the note is %q", text)
	}
	a.requireStored(t, "v.state", `unresolved []`)

	// The same suggestion for an expression that has the text.
	a.rewrite(t, files{"a.go": calls(`lokyn.L(v.state)`) + "\nfunc g(x string) { lokyn.L(x) }\n"})
	x.choose("x")
	x.wait(func() bool { return x.exists("suggestion-0") && !x.exists("suggestion-0-other") })
	x.choose("v.state")
	x.wait(func() bool { return x.exists("suggestion-0-other") })

	x.press("suggestion-0-use")
	a.requireStored(t, "v.state", `unresolved []`)
	x.press(confirmButton)
	x.wait(func() bool { return a.stored("v.state") == `linked ["open" "closed"]` })
	a.requireStored(t, "x", `unresolved []`)
	if n := len(a.current().ws.InactiveLinks()); n != 0 {
		t.Errorf("%d old lists are left", n)
	}
}

func TestExpressionSuggestedIgnore(t *testing.T) {
	a, x := expressions(t, files{"a.go": calls(`lokyn.L(x)`)})
	x.choose("x")
	x.press("links-ignore")
	x.waitList("x: Ignored")
	a.rewrite(t, files{"a.go": strings.Replace(calls(`lokyn.L(x)`), "func f", "func g", 1)})
	x.waitList("x: No list yet", "x: Not in the code")
	x.choose("x")
	x.wait(func() bool { return x.exists("suggestion-0-ignore") })
	if x.exists("suggestion-0-use") {
		t.Error("there are no keys to use")
	}
	a.requireStored(t, "x", `unresolved []`)
	x.press("suggestion-0-ignore")
	x.waitList("x: Ignored")
}

const loop = `for range 3 { lokyn.L(status) }`

func TestExpressionToReview(t *testing.T) {
	a, x := expressions(t, choice)
	a.link(t, "status", "open", "closed")
	a.rewrite(t, files{"a.go": strings.Replace(choice["a.go"], "lokyn.L(status)", "lokyn.L(status)\n\t"+loop, 1)})
	x.waitList("status: To review")
	x.choose("status")
	x.waitLinked(a, "open: exists", "closed: exists")
	if !x.sees("the code has changed since you confirmed") || !strings.Contains(a.links.code.Text(), "for range 3") || !x.on("locked") {
		t.Error("the change is not told")
	}
	// Enter in the field confirms nothing.
	x.ui.FocusWidget(addKeyInput)
	x.key(fluidui.KeyEnter, plain)
	x.key(fluidui.KeyEnter, ctrl)
	a.requireStored(t, "status", `review ["open" "closed"]`)
	if !x.canConfirm() {
		t.Fatal("the list cannot be confirmed as it is")
	}
	x.press(confirmButton)
	x.waitList("status: Linked")
	if x.on("locked") {
		t.Error("removing unused keys is still said to be locked")
	}
}

func TestExpressionFromOldTool(t *testing.T) {
	content := files{"a.go": calls(`lokyn.L(x)`)}
	a, x := expressions(t, content)
	a.link(t, "x", "open")
	p := a.current().ws.Project()
	p.VarsFingerprint = nil
	p.VarsKeysLink["gone"] = engine.Keys{"closed"}
	must(t, a.Leave())
	must(t, engine.ProjectSave(&p))
	a.OpenProject(p.LocationPath)
	x.waitOn("project-name")
	x.click("discard")
	x.waitOn("discard-confirm")
	x.click("discard-confirm")
	x.wait(func() bool { return !a.view.Get().Pending })
	x.filter("Expressions")
	x.waitList("x: To review", "gone: From the older tool")
	x.choose("x")
	if x.sees("the code has changed since") || !x.sees("does not know for which code") {
		t.Error("the reason for the review is wrong")
	}
	x.choose("gone")
	if !x.sees("older command-line tool") {
		t.Error("the source is not told")
	}
}

func TestExpressionInactiveLink(t *testing.T) {
	a, x := expressions(t, choice)
	a.link(t, "status", "open")
	a.rewrite(t, files{"a.go": calls(`lokyn.L(x)`)})
	x.waitList("x: No list yet", "status: Not in the code")
	x.choose("status")
	x.waitLinked(a, "open: ")
	if x.on(confirmButton) || x.on(addKey) || x.on("links-ignore") {
		t.Error("a list without an expression can be edited")
	}
	x.press("links-delete")
	x.waitList("x: No list yet")
	x.waitOn("no-expression")
	x.click("undo")
	x.waitList("x: No list yet", "status: Not in the code")
}

// The code changes while the user edits.
func TestExpressionChangesDuringEdit(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.add("open", "neu")
	x.typeText("clo")
	changed := files{"a.go": strings.Replace(choice["a.go"], "lokyn.L(status)", "lokyn.L(status)\n\t"+loop, 1)}
	a.rewrite(t, changed)
	x.waitOn("expression-notice")
	if !strings.Contains(a.links.code.Text(), "for range 3") || x.find(addKeyInput).Text != "clo" || x.ui.Focused() != addKeyInput {
		t.Error("the new code is not shown, or what was typed is gone")
	}
	x.typeText("sed")
	x.key(fluidui.KeyEnter, plain)
	x.waitLinked(a, "open: exists", "neu: will be created at the next export", "closed: exists")
	x.press(confirmButton)
	x.waitList("status: Linked")
	if x.on("expression-notice") {
		t.Error("the notice stays")
	}

	// Other changes tell nothing.
	x.add("Save all")
	a.rewrite(t, files{"a.go": strings.Replace(changed["a.go"], "func f", "// More.\nfunc f", 1)})
	x.wait(func() bool {
		return strings.Contains(a.links.code.Text(), "// More.") || strings.Contains(a.links.code.Text(), "10")
	})
	if x.on("expression-notice") || len(a.linked()) != 4 {
		t.Errorf("notice %q, list %q", a.links.notice.Get(), a.linked())
	}
}

// The code changes just before Confirm, and the window has not noticed.
func TestExpressionConfirmOutdated(t *testing.T) {
	for name, c := range map[string]struct {
		code, notice string
		want         string
		rows         []string
	}{
		"changed": {strings.Replace(choice["a.go"], "lokyn.L(status)", "lokyn.L(status)\n\t"+loop, 1), "The code shown here is different now",
			`unresolved []`, []string{"open: exists"}},
		"gone": {calls(`lokyn.L("open")`), "not in the code any more", "gone", []string{"open: "}},
	} {
		t.Run(name, func(t *testing.T) {
			a, x := expressions(t, choice)
			x.choose("status")
			x.add("open")
			if !x.canConfirm() {
				t.Fatal("the list cannot be confirmed")
			}
			a.rewrite(t, files{"a.go": c.code}) // Nothing of this has reached the window yet.
			a.confirmLinks()
			a.requireStored(t, "status", c.want)
			x.waitText(c.notice)
			x.waitLinked(a, c.rows...)
			if name == "gone" {
				if x.canConfirm() {
					t.Error("there is nothing to confirm")
				}
				x.waitList("status: Unconfirmed changes")
				x.press("links-cancel")
				x.waitOn("no-expression")
				x.wait(func() bool { return len(a.expressionRowsShown.Get()) == 0 })
				return
			}
			x.press(confirmButton)
			x.waitList("status: Linked")
		})
	}
	// The same for the other decisions, which the workspace refuses.
	a, x := expressions(t, choice)
	x.choose("status")
	a.rewrite(t, files{"a.go": strings.Replace(choice["a.go"], "lokyn.L(status)", "lokyn.L(status)\n\t"+loop, 1)})
	a.ignoreExpression()
	a.requireStored(t, "status", `unresolved []`)
	x.waitOn("expression-notice")
}

// An expression without changes goes away while it is shown.
func TestExpressionGoneStaysReadable(t *testing.T) {
	a, x := expressions(t, files{"a.go": calls(`lokyn.L(x)`, `lokyn.L("k")`), "b.go": strings.Replace(calls(`y := x`, `lokyn.L(y)`), "func f", "func g", 1)})
	a.link(t, "x", "k")
	x.choose("x")
	a.rewrite(t, files{"a.go": calls(`lokyn.L("k")`)})
	x.waitText("You see what it was before")
	if x.find("expression-title").Text != "x" || !slices.Equal(a.linked(), []string{"k: "}) || !strings.Contains(a.links.code.Text(), "lokyn.L(x)") {
		t.Errorf("the detail is gone, list %q", a.linked())
	}
	// It comes back as it was.
	a.rewrite(t, files{"a.go": calls(`lokyn.L(x)`, `lokyn.L("k")`)})
	x.wait(func() bool { return x.on(confirmButton) && !x.on("expression-notice") })
}

const two = `y := x`

func twoExpressions() files {
	return files{"a.go": calls(`lokyn.L("open")`, `lokyn.L("closed")`, two, `lokyn.L(x)`, `// 1`, `// 2`, `// 3`, `lokyn.L(y)`)}
}

func TestExpressionEditsAreKept(t *testing.T) {
	a, x := expressions(t, twoExpressions())
	x.choose("x")
	x.add("open")
	x.typeText("half")
	x.key(fluidui.KeyEscape, plain) // Closes the choices.
	x.choose("y")
	x.waitLinked(a)
	if got := x.find(addKeyInput).Text; got != "" {
		t.Errorf("the field shows %q of the other expression", got)
	}
	x.add("closed")
	x.waitList("x: Unconfirmed changes", "y: Unconfirmed changes")
	x.filter("Missing")
	x.filter("Expressions")
	x.waitLinked(a, "closed: new, has no texts in the files yet")
	x.choose("x")
	x.waitLinked(a, "open: new, has no texts in the files yet")
	if got := x.find(addKeyInput).Text; got != "half" {
		t.Errorf("the field shows %q", got)
	}
	// The code changes while another expression is shown.
	x.choose("y")
	before := a.links.code.Text()
	a.rewrite(t, files{"a.go": strings.Replace(twoExpressions()["a.go"], "lokyn.L(x)", "lokyn.L(x)\n\tfor range 3 { lokyn.L(x) }", 1)})
	x.wait(func() bool { return a.links.code.Text() != before })
	if x.on("expression-notice") {
		t.Error("the notice is for the other expression")
	}
	x.choose("x")
	x.waitOn("expression-notice")
}

func TestExpressionLeave(t *testing.T) {
	t.Parallel()
	open := func(t *testing.T) (*App, *harness) {
		a, x := expressions(t, choice)
		x.choose("status")
		x.add("open")
		x.waitList("status: Unconfirmed changes")
		return a, x
	}
	for name, leave := range map[string]func(*App, *harness){
		"back":  func(_ *App, x *harness) { x.click(backButton) },
		"quit":  func(a *App, _ *harness) { a.LeaveThen(func() {}) },
		"other": func(a *App, x *harness) { a.OpenProject(newProject(x.t, "second")) },
	} {
		t.Run(name, func(t *testing.T) {
			a, x := open(t)
			leave(a, x)
			x.waitOn("leave-anyway")
			if !x.sees("without confirming") || !x.sees("status (a.go") {
				t.Errorf("the question is %q", a.leaveProblem.Get())
			}
			x.click("leave-stay")
			x.waitLinked(a, "open: exists")
			leave(a, x)
			x.waitOn("leave-anyway")
			x.click("leave-anyway")
			x.wait(func() bool { return a.current() == nil || filepath.Base(a.current().root) == "second" })
			if name == "other" {
				x.waitProject("second")
				x.click(backButton) // Without a question.
				x.waitOn(openButton)
			}
		})
	}
	// Both are in one question.
	t.Run("texts cannot be saved", func(t *testing.T) {
		c := testConfig(t)
		c.StateDir = filepath.Join(c.StateDir, "file")
		a, x := expressions(t, choice, func(a *App) { a.config.StateDir = c.StateDir })
		must(t, os.WriteFile(c.StateDir, nil, 0o600))
		must(t, a.current().ws.SetText("open", "fr", workspace.FormOne, "Ouvert"))
		x.choose("status")
		x.add("open")
		x.click(backButton)
		x.waitText("without confirming")
		if !x.sees("could not be saved for later") || !x.sees("• open") {
			t.Errorf("the question is %q", a.leaveProblem.Get())
		}
		x.click("leave-anyway")
		x.waitOn(openButton)
	})
	// At the end of the app nobody can answer, and the draft matters more.
	t.Run("shutdown", func(t *testing.T) {
		a, _ := open(t)
		must(t, a.current().ws.SetText("open", "fr", workspace.FormOne, "Ouvert"))
		must(t, a.Leave())
		if a.current() != nil {
			t.Error("the project is still open")
		}
	})
}

func TestExpressionByKeyboard(t *testing.T) {
	a, x := expressions(t, twoExpressions())
	x.key("f", ctrl)
	x.key(fluidui.KeyDown, plain)
	x.wait(func() bool {
		return strings.HasPrefix(x.ui.Focused(), expressionList+":row:") && x.on("expression-title")
	})
	x.key(fluidui.KeyEnter, plain)
	x.wait(func() bool { return x.ui.Focused() == addKeyInput })
	x.typeText("open")
	x.key(fluidui.KeyEnter, plain)
	x.typeText("extra")
	x.key(fluidui.KeyEnter, plain)
	x.waitLinked(a, "open: new, has no texts in the files yet", "extra: will be created at the next export")
	tab := func(to string) {
		t.Helper()
		for range 30 {
			if strings.HasPrefix(x.ui.Focused(), to) {
				return
			}
			x.key(fluidui.KeyTab, plain)
		}
		t.Fatalf("Tab does not reach %s", to)
	}
	tab(linkListID + ":row:")
	x.key(fluidui.KeyEnd, plain)
	x.key(fluidui.KeyDelete, plain)
	x.waitLinked(a, "open: new, has no texts in the files yet")
	x.wait(func() bool { return strings.HasPrefix(x.ui.Focused(), linkListID+":row:") })
	tab(confirmButton)
	x.key(fluidui.KeyEnter, plain)
	x.wait(func() bool { return a.stored("x") == `linked ["open"]` && x.ui.Focused() == nextExpressionButton })
	x.key(fluidui.KeyEnter, ctrl)
	x.wait(func() bool { return x.find("expression-title").Text == "y" && x.ui.Focused() == addKeyInput })
	x.key(fluidui.KeyEnter, ctrl)
	x.waitText("No other expression is undecided")
	x.key("t", ctrl) // The key view is not shown, so there is nothing to translate.
	x.waitText("First select a key")
}

// The code is a scroll area that the keyboard reaches.
func TestExpressionLongLines(t *testing.T) {
	long := `lokyn.L(x) // ` + strings.Repeat("long ", 100)
	_, x := expressions(t, files{"a.go": calls(long)})
	x.choose("x")
	x.ui.FocusWidget(codeView)
	x.key(fluidui.KeyEnd, plain)
	for range 20 {
		x.ui.StepScroll(1) // As a window does.
	}
	if w, _ := x.ui.Lookup(codeView); x.ui.Focused() != codeView || w.ScrollX < 1000 {
		t.Errorf("focus %q, scrolled to %v", x.ui.Focused(), w.ScrollX)
	}
}

func TestExpressionNextInOrder(t *testing.T) {
	a, x := expressions(t, files{"a.go": calls(`b, c := x, x`, `lokyn.L(x)`, `lokyn.L(b)`, `lokyn.L(c)`, `lokyn.L("k")`)})
	x.choose("b")
	x.add("k")
	x.press(confirmButton)
	x.waitList("x: No list yet", "c: No list yet", "b: Linked")
	x.press(nextExpressionButton)
	x.wait(func() bool { return x.find("expression-title").Text == "c" })
	x.key(fluidui.KeyEnter, ctrl)
	x.wait(func() bool { return x.find("expression-title").Text == "x" })
	a.requireStored(t, "x", `unresolved []`)
}

func TestExpressionOpensKey(t *testing.T) {
	a, x := expressions(t, choice)
	x.choose("status")
	x.add("open")
	x.press(strings.TrimSuffix(x.findRow(linkListID, "name", "open").ID, "name") + "open")
	x.wait(func() bool { return x.on("key-title") && x.find("key-title").Text == "open" })
	x.filter("Expressions")
	x.waitLinked(a, "open: exists")
}

// Checks that run in the background never make an outdated list look right.
func TestExpressionChecksInBackground(t *testing.T) {
	// The first check of the key "fresh" waits for one gate, and all later ones for another.
	var checks atomic.Int32
	gates := []chan struct{}{make(chan struct{}), make(chan struct{})}
	release := []func(){sync.OnceFunc(func() { close(gates[0]) }), sync.OnceFunc(func() { close(gates[1]) })}
	a, x := expressions(t, choice, func(a *App) {
		a.checkTime = 0
		a.checkLink = func(w *workspace.Workspace, v engine.Var, key engine.Key) (keyCheck, bool) {
			check, ok := checkLink(w, v, key) // What it finds may be outdated once it is released.
			if key == "fresh" {
				<-gates[min(int(checks.Add(1)), len(gates))-1]
			}
			return check, ok
		}
	})
	defer release[0]()
	defer release[1]()
	x.choose("status")
	x.add("open", "fresh")
	x.wait(func() bool { return checks.Load() == 1 && slices.Contains(a.linked(), "fresh: checking…") })
	if x.canConfirm() || !x.sees("being checked") {
		t.Error("the list can be confirmed before it is checked")
	}
	a.confirmLinks()
	a.requireStored(t, "status", `unresolved []`)

	// While the check is on its way, the key becomes one that does not fit.
	a.rewrite(t, files{"b.go": strings.Replace(calls(`lokyn.P("fresh", 2)`, `lokyn.L("fresh")`), "func f", "func g", 1)})
	x.wait(func() bool { return checks.Load() >= 2 })
	release[0]()
	for range 30 {
		x.pause()
		if x.canConfirm() || !slices.Contains(a.linked(), "fresh: checking…") {
			t.Fatalf("the outdated check counts: %q", a.linked())
		}
	}
	release[1]()
	x.waitLinked(a, "open: exists", "fresh: does not fit: singular and plural")
	if x.canConfirm() {
		t.Error("a key that does not fit can be confirmed")
	}
}

// Confirm keeps the focus while the keys are checked again.
func TestExpressionConfirmKeepsFocus(t *testing.T) {
	a, x := expressions(t, choice, func(a *App) { a.checkTime = 0 })
	x.choose("status")
	x.add("open")
	x.wait(x.canConfirm)
	x.ui.FocusWidget(confirmButton)
	a.rewrite(t, files{"c.go": "package a\n"})
	x.settle()
	x.wait(x.canConfirm)
	x.settle()
	if x.ui.Focused() != confirmButton {
		t.Errorf("focus on %q", x.ui.Focused())
	}
}

func TestExpressionInASmallWindow(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	write(t, c.Path, files{"a.go": calls(`lokyn.L("open")`, `lokyn.L(x)`)})
	a := New(c)
	x := mount(t, 480, 400, a.Content())
	x.clock(a)
	t.Cleanup(func() { _ = a.Leave() })
	a.Attach(x.ui)
	x.waitOn("project-name")
	a.filter.Set(filterExpressions)
	x.choose("x")
	x.add("open", "a new key that is rather long, so that it has to be cut")
	x.wait(x.canConfirm)
	for _, id := range []string{searchField, filterSelect, codeView, addKeyInput, confirmButton, "links-cancel", nextExpressionButton} {
		x.reach(id)
	}
	// The choices are as wide as the field, and keys have to be told apart in them.
	if b := x.find(addKeyInput).Bounds; b.W < 180 {
		t.Errorf("the field for a key is only %v wide", b.W)
	}
	for _, w := range x.ui.Inspect() {
		if !w.Hidden && w.Text != "" && w.ID != codeView && !strings.HasPrefix(w.ID, codeView) && w.Bounds.X+w.Bounds.W > 480 {
			t.Errorf("%q ends at %v", w.Text, w.Bounds.X+w.Bounds.W)
		}
	}
	a.fail(errors.New("some reason"))
	x.settle()
	x.reach(confirmButton)
}

// Other languages need more room for the explanation than English, so the window is narrower
// here. A text that has too little height ends in an ellipsis.
func TestExpressionHelpIsNotCut(t *testing.T) {
	_, x := expressions(t, files{"a.go": calls(`lokyn.L(x)`)})
	height := func(h float64) float64 {
		x.ui.Viewport.W, x.ui.Viewport.H = 400, h
		x.settle()
		for _, w := range x.ui.Inspect() {
			if !w.Hidden && strings.HasPrefix(w.Text, "Most texts have a fixed key") {
				return w.Bounds.H
			}
		}
		t.Fatal("no explanation")
		return 0
	}
	if low, high := height(400), height(2000); low < high {
		t.Errorf("the explanation has a height of %v in a low window, want %v", low, high)
	}
}

// The number of expressions and keys does not matter.
func TestExpressionSpeed(t *testing.T) {
	const keys, vars = 10_000, 500
	var code strings.Builder
	code.WriteString("package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\n")
	for i := range vars {
		fmt.Fprintf(&code, "func f%d(x%d string) { lokyn.L(x%d) }\n", i, i, i)
	}
	texts := make([]string, keys)
	for i := range keys {
		texts[i] = fmt.Sprintf(`"The text of the program with number %d": "Text"`, i*7919)
	}
	a, x := expressions(t, files{"a.go": code.String(), "tr/en.json": "{" + strings.Join(texts, ",") + "}"})
	x.wait(func() bool { return len(a.expressionRowsShown.Get()) == vars })
	x.choose("x0")
	measureSpeed(t, x, "another expression, with its frame", 20, func(i int) {
		a.expression.Set(a.expressionRowsShown.Get()[i+1].Var)
		x.frame()
	})
	x.ui.FocusWidget(addKeyInput)
	measureSpeed(t, x, "a letter in the key field", 20, func(i int) { x.ui.TextInput("the text of the pro"[i%19 : i%19+1]); x.frame() })
	x.key("a", ctrl)
	x.key(fluidui.KeyBackspace, plain)
	x.settle()

	// 200 unknown keys take about two seconds, but the window goes on.
	var lines []string
	for i := range 200 {
		lines = append(lines, fmt.Sprintf("The text of the progrem with number %d", i))
	}
	var checks atomic.Int32
	check := a.checkLink
	a.checkLink = func(w *workspace.Workspace, v engine.Var, key engine.Key) (keyCheck, bool) {
		checks.Add(1)
		return check(w, v, key)
	}
	x.ui.Clipboard = &clipboard{text: strings.Join(lines, "\n")}
	measureSpeed(t, x, "pasting 200 unknown keys", 1, func(int) {
		must(t, x.ui.KeyDownWithModifiers("v", ctrl))
		x.frame()
	})
	measureSpeed(t, x, "a frame while they are checked", 20, func(int) { x.frame() })
	x.wait(x.canConfirm)
	if n := checks.Load(); n > 250 {
		t.Errorf("%d checks of 200 keys", n)
	}
}

// After Delete the user goes on in the list, whichever row it was.
func TestExpressionDeleteKeepsFocus(t *testing.T) {
	t.Parallel()
	for _, height := range []float64{400, 640, 800} {
		for at := range 4 {
			t.Run(fmt.Sprintf("%v/%d", height, at), func(t *testing.T) {
				t.Parallel()
				a, x := expressions(t, choice)
				x.ui.Viewport.H = height
				x.choose("status")
				x.add("open", "closed", "aaa", "bbb")
				x.waitLinked(a, "open: exists", "closed: exists", "aaa: will be created at the next export", "bbb: will be created at the next export")
				a.links.chosen.Set(a.links.rows.Get()[at]) // As the arrow keys do.
				x.settle()
				a.focusRow(linkListID, at)
				x.wait(func() bool { return strings.HasPrefix(x.ui.Focused(), linkListID+":row:") })
				want := a.links.rows.Get()[min(at+1, 3)].Key
				if at == 3 {
					want = "aaa"
				}
				x.key(fluidui.KeyDelete, plain)
				for range 10 {
					x.pause()
					x.settle()
				}
				if len(a.linked()) != 3 {
					t.Fatalf("the list has %q", a.linked())
				}
				if id := x.ui.Focused(); !strings.HasPrefix(id, linkListID+":row:") || x.find(id+":name").Text != string(want) {
					t.Errorf("focus on %q, want the row of %q", id, want)
				}
			})
		}
	}
}
