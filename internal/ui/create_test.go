package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/settings"
)

func TestCreateProject(t *testing.T) {
	root := filepath.Join(t.TempDir(), "shop")
	write(t, root, files{"a.go": source})
	c := testConfig(t)
	c.Path = root
	_, x := start(t, c)
	x.waitOn("create")
	if text := x.find("create-folder").Text; text != root {
		t.Errorf("folder %q", text)
	}
	x.wait(func() bool { return x.ui.Focused() == "export" })
	if h := x.find("languages-help").Bounds.H; h < 36 {
		t.Errorf("the help about languages has a height of %v, too little for its two lines", h)
	}
	nothing := func() {
		t.Helper()
		x.settle()
		if _, err := os.Stat(filepath.Join(root, engine.PROJECT_DIR_NAME)); !os.IsNotExist(err) {
			t.Fatalf("a project was created: %v", err)
		}
		if !x.on("create") {
			t.Fatal("the page is gone")
		}
	}

	x.click("create")
	nothing()
	if !x.on("export-error") || !x.on("languages-error") {
		t.Error("the empty fields have no message")
	}

	x.click("export")
	x.typeText("../out")
	if x.on("export-error") {
		t.Error("the message stays while the user corrects the field")
	}
	x.click("languages::input")
	x.typeText("en,EN")
	x.click("create") // Leaving the field takes what was typed.
	nothing()
	if !x.sees(`"EN" is in the list twice`) || !x.sees("inside the project") {
		t.Error("the messages do not tell what is wrong")
	}

	x.click("export")
	x.key(fluidui.KeyA, fluidui.Modifiers{Control: true})
	x.typeText("tr")
	x.click("languages::chip:1")
	x.click("languages::input")
	x.typeText("fr")
	if !x.sees("Main language: en") {
		t.Error("the main language is not shown")
	}
	x.click("create")
	x.waitOn("project-name")
	p, err := engine.OpenProject(root)
	must(t, err)
	if p.ExportDir != "tr" || !slices.Equal(p.ManagedLanguages, []engine.Lang{"en", "fr"}) {
		t.Errorf("created %+v", p)
	}
	saved, err := settings.Load(c.ConfigDir, "")
	must(t, err)
	if !slices.Equal(saved.Recent, []string{root}) {
		t.Errorf("recent %q", saved.Recent)
	}
}

func TestCreateBackAndAgain(t *testing.T) {
	c := testConfig(t)
	c.Path = t.TempDir()
	a, x := start(t, c)
	x.waitOn("create")
	x.click("export")
	x.typeText("mine")

	// Another folder arrives while the user types.
	other := t.TempDir()
	a.OpenProject(other)
	x.wait(func() bool { return x.on("create") && x.find("create-folder").Text == other })
	if text := x.find("export").Text; text != "mine" {
		t.Errorf("the typed text became %q", text)
	}

	x.click("create-back")
	x.waitOn("open")
	a.OpenProject(other)
	x.waitOn("create")
	x.wait(func() bool { return x.find("export").Text == "" })
}

func TestCreateFails(t *testing.T) {
	c := testConfig(t)
	c.Path = t.TempDir()
	_, x := start(t, c)
	x.waitOn("create")
	x.click("export")
	x.typeText("tr")
	x.click("languages::input")
	x.typeText("en,")
	write(t, c.Path, files{"tr/en.json": "{"})
	x.click("create")
	x.waitText("en.json")
	if !x.on("create") || x.find("export").Text != "tr" {
		t.Error("the form is gone")
	}
}

func TestCreateByKeyboard(t *testing.T) {
	c := testConfig(t)
	c.Path = t.TempDir()
	_, x := start(t, c)
	x.waitOn("create")
	x.wait(func() bool { return x.ui.Focused() == "export" })
	tab := func(mods fluidui.Modifiers, want string) {
		t.Helper()
		x.key(fluidui.KeyTab, mods)
		if at := x.ui.Focused(); at != want {
			t.Fatalf("focus on %q, want %q", at, want)
		}
	}
	x.typeText("tr")
	tab(fluidui.Modifiers{}, "languages::input")
	tab(fluidui.Modifiers{Shift: true}, "export")
	tab(fluidui.Modifiers{}, "languages::input")
	x.typeText("en fr")
	x.key(fluidui.KeyEnter, fluidui.Modifiers{})
	for x.ui.Focused() != "create" {
		x.key(fluidui.KeyTab, fluidui.Modifiers{})
	}
	x.key(fluidui.KeyEnter, fluidui.Modifiers{})
	x.waitOn("project-name")
}
