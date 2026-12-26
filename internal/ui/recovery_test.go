package ui

import (
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

func TestRestoreDraft(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	leaveDraft(t, c, c.Path)
	a, x := start(t, c)
	x.waitOn("restore")
	if x.ui.Focused() != "restore" {
		t.Errorf("focus on %q", x.ui.Focused())
	}
	if x.on("count-all") {
		t.Error("the project can be used before the decision")
	}
	if x.sees("files have changed") {
		t.Error("files are said to have changed")
	}
	write(t, c.Path, files{"tr/en.json": `{"one": "1"}`})
	x.waitText("files have changed")

	x.click("restore")
	x.waitOn("count-all")
	if x.on("restore") || !a.current().ws.Dirty() {
		t.Error("the edits are not restored")
	}
}

func TestDiscardDraft(t *testing.T) {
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
	x.waitOn("count-all")
	if _, pending := a.current().ws.Draft(); pending || a.current().ws.Dirty() {
		t.Error("the draft is still there")
	}
}

func TestRestoreTellsWhatIsLeftOut(t *testing.T) {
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
	x.waitOn("count-all")
	x.waitText(`The removal of the key "old"`)
}

func TestRestoreRefused(t *testing.T) {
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
	x.waitText(`"fr"`)
	if !x.on("restore") || x.on("count-all") {
		t.Error("the question is gone without an answer")
	}
}
