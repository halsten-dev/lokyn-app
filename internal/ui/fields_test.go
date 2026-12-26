package ui

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// typeAndClear leaves a field as it was, with a history.
func (x *harness) typeAndClear(id, text string) {
	x.t.Helper()
	x.click(id)
	x.typeText(text)
	x.key("a", ctrl)
	x.key(fluidui.KeyBackspace, plain)
}

// The undo of a field never brings the text of another key.
func TestFieldUndoStaysWithItsKey(t *testing.T) {
	t.Parallel()
	const field = "text:fr:one"
	stays := func(t *testing.T, a *App, x *harness, key engine.Key, want string) {
		t.Helper()
		x.click(field)
		for _, mods := range []fluidui.Modifiers{ctrl, ctrlShift} {
			x.key("z", mods)
			if got := a.text(key, "fr"); got != want || a.current().ws.Dirty() && want == "" && got != "" {
				t.Errorf("%q has %q, want %q", key, got, want)
			}
		}
	}
	t.Run("undo after a click", func(t *testing.T) {
		a, x := project(t, small)
		x.pick("Berry")
		x.typeAndClear(field, "Baie")
		x.pick("cherry")
		stays(t, a, x, "cherry", "")
	})
	t.Run("undo after the next missing key", func(t *testing.T) {
		a, x := project(t, small)
		x.pick("Berry")
		x.typeAndClear(field, "Baie")
		x.key(fluidui.KeyEnter, ctrl)
		x.wait(func() bool { return a.selected.Get().Key == "cherry" && x.ui.Focused() == field })
		x.key("z", ctrl)
		if got := a.text("cherry", "fr"); got != "" {
			t.Errorf("cherry has %q", got)
		}
	})
	t.Run("redo", func(t *testing.T) {
		a, x := project(t, small)
		x.pick("Berry")
		x.click(field)
		x.typeText("Baie")
		x.key("z", ctrl)
		if got := a.text("Berry", "fr"); got != "" {
			t.Fatalf("Berry has %q", got)
		}
		x.pick("cherry")
		x.click(field)
		x.key("z", ctrlShift)
		if got := a.text("cherry", "fr"); got != "" {
			t.Errorf("cherry has %q", got)
		}
	})
	t.Run("plural", func(t *testing.T) {
		a, x := project(t, files{"a.go": calls(`lokyn.P("cats", 2)`, `lokyn.P("dogs", 2)`)})
		x.pick("cats")
		x.typeAndClear("text:fr:other", "Chats")
		x.pick("dogs")
		x.click("text:fr:other")
		x.key("z", ctrl)
		if got := a.text("dogs", "fr"); got != "|" {
			t.Errorf("dogs has %q", got)
		}
	})
	t.Run("a renamed key", func(t *testing.T) {
		a, x := project(t, files{
			"a.go":       calls(`lokyn.L("Save all the files")`),
			"tr/en.json": `{"Save all the filse": "Save"}`,
			"tr/fr.json": `{"Save all the filse": "Alt"}`,
		})
		x.pick("Save all the filse")
		x.click(field)
		x.typeText("x")
		x.key("z", ctrl)
		must(t, a.current().ws.ConfirmRename("Save all the filse", "Save all the files", true))
		x.waitNames("Save all the files")
		x.pick("Save all the files")
		stays(t, a, x, "Save all the files", "Alt")
	})
	t.Run("a reloaded key", func(t *testing.T) {
		a, x := project(t, small)
		x.pick("apple")
		x.click(field)
		x.typeText("s")
		x.key("z", ctrl)
		x.pick("apple") // Out of the field.
		write(t, a.current().root, files{"tr/fr.json": `{"apple": "Outside", "old": "Vieux"}`})
		x.wait(func() bool { return x.find(field).Text == "Outside" })
		stays(t, a, x, "apple", "Outside")
	})
	t.Run("another project", func(t *testing.T) {
		a, x := project(t, files{"a.go": calls(`lokyn.L("one")`)})
		x.pick("one")
		x.typeAndClear(field, "Un")
		must(t, a.current().ws.SaveDraft())
		a.OpenProject(newProject(t, "second"))
		x.waitProject("second")
		x.pick("one")
		stays(t, a, x, "one", a.text("one", "fr"))
	})
}

// What an input method is composing is not in the field yet, but the user is typing.
func TestComposition(t *testing.T) {
	const field = "text:fr:one"
	compose := func(t *testing.T) (*App, *harness, *fluidui.TextInputSession) {
		a, x := project(t, small)
		x.pick("Berry")
		x.click(field)
		s := x.ui.BeginTextInput()
		if s == nil || !s.Update(fluidui.TextComposition{Text: "にほん", SelectionStart: 3, SelectionEnd: 3}) {
			t.Fatal("no composition")
		}
		x.settle()
		return a, x, s
	}
	t.Run("a text arrives", func(t *testing.T) {
		a, x, s := compose(t)
		must(t, a.current().ws.SetText("Berry", "fr", workspace.FormOne, "Outside"))
		x.waitOn(field + ":other")
		if !s.Commit(fluidui.TextInputCommit{Text: "日本"}) {
			t.Fatal("the composition was lost")
		}
		x.settle()
		if a.text("Berry", "fr") != "日本" || x.find(field).Text != "日本" || !x.on(field+":other") {
			t.Errorf("text %q, field %q", a.text("Berry", "fr"), x.find(field).Text)
		}
	})
	t.Run("cancelled", func(t *testing.T) {
		a, x, s := compose(t)
		must(t, a.current().ws.SetText("Berry", "fr", workspace.FormOne, "Outside"))
		x.waitOn(field + ":other")
		s.Cancel()
		x.settle()
		x.click("text:en:one")
		if x.find(field).Text != "Outside" {
			t.Errorf("field %q", x.find(field).Text)
		}
	})
	t.Run("another type", func(t *testing.T) {
		a, x, s := compose(t)
		must(t, a.current().ws.SetPlural("Berry", true))
		x.wait(func() bool { r := a.rows.Get(); return r[indexOf(r, "Berry")].Plural })
		x.settle()
		if !s.Commit(fluidui.TextInputCommit{Text: "日本"}) {
			t.Fatal("the composition was lost")
		}
		x.wait(func() bool { return x.exists("text:fr:other") })
		if a.text("Berry", "fr") != "日本|" || x.find(field).Text != "日本" || x.ui.Focused() != field {
			t.Errorf("text %q, field %q, focus %q", a.text("Berry", "fr"), x.find(field).Text, x.ui.Focused())
		}
	})
}

// The shortcuts for undo are those of a field while the user is in it, and tell where the
// other undo is if they do nothing.
func TestNothingToUndoInField(t *testing.T) {
	a, x := project(t, small)
	x.pick("Berry")
	x.click("text:fr:one")
	x.key("z", ctrl)
	x.waitText("There is nothing to undo.")
	x.key("t", ctrl)
	x.wait(func() bool { return x.find("text:fr:one").Text == "fr(Berry)" })
	x.key("z", ctrl)
	x.waitText("Use the Undo button")
	if a.text("Berry", "fr") != "fr(Berry)" || x.ui.Focused() != "text:fr:one" {
		t.Errorf("text %q, focus %q", a.text("Berry", "fr"), x.ui.Focused())
	}
	x.click("undo")
	x.wait(func() bool { return a.text("Berry", "fr") == "" })
	if x.on("info") {
		t.Error("the note stays")
	}
	for _, press := range []func(){func() { x.key("Z", ctrlShift) }, func() { x.key("y", ctrl) }} {
		x.click("text:fr:one")
		a.info.Set("")
		press()
		x.waitText("Use the Redo button")
	}
	a.info.Set("")
	x.typeText("a")
	x.key("z", ctrl)
	x.key("z", ctrlShift)
	if a.text("Berry", "fr") != "a" || x.on("info") {
		t.Errorf("the field's own undo: %q, note %v", a.text("Berry", "fr"), x.on("info"))
	}
}
