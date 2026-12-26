package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/halsten-dev/lokyn-app/internal/settings"
)

// inRow clicks a widget in the row of a recent project.
func (x *harness) inRow(project, id string) {
	x.t.Helper()
	x.click(strings.TrimSuffix(x.findRow("recent", "name", project).ID, "name") + id)
}

func TestRecentProjects(t *testing.T) {
	shop := newProject(t, "shop")
	gone := filepath.Join(t.TempDir(), "gone")
	c := testConfig(t)
	c.Settings.Recent = []string{gone, shop}
	c.Settings.DeepLKey = settings.NewKey("secret")
	_, x := start(t, c)
	x.findRow("recent", "name", "shop")
	x.waitText("Folder not found")

	x.inRow("gone", "name")
	x.waitText(gone + " does not exist")
	if !x.on("open") {
		t.Error("the start page is gone")
	}

	x.inRow("gone", "remove")
	x.wait(func() bool { return !x.sees("gone") || !x.sees("Folder not found") })
	x.wait(func() bool {
		saved, err := settings.Load(c.ConfigDir, "")
		return err == nil && slices.Equal(saved.Recent, []string{shop}) && saved.DeepLKey.Text() == "secret"
	})

	x.inRow("shop", "name")
	x.waitOn("project-name")
	if text := x.find("project-name").Text; text != "shop" {
		t.Errorf("project %q", text)
	}
	if x.sees("does not exist") {
		t.Error("the old error is still shown")
	}
}

func TestNoRecentProjects(t *testing.T) {
	_, x := start(t, testConfig(t))
	if !x.on("open") || x.on("recent") || !x.sees("Choose the folder of a program") {
		t.Error("the first start does not tell what to do")
	}
	if x.ui.Focused() != "open" {
		t.Errorf("focus on %q", x.ui.Focused())
	}
}

func TestOpenFolderWithDialog(t *testing.T) {
	c := testConfig(t)
	answers := make(chan string)
	c.PickFolder = func(string) (string, error) { return <-answers, nil }
	_, x := start(t, c)
	x.click("open")
	answers <- "" // Cancelled.
	x.settle()
	if !x.on("open") {
		t.Error("a cancelled dialog left the start page")
	}
	root := newProject(t, "shop")
	// The next dialog opens once the first is done with.
	x.wait(func() bool {
		x.click("open")
		select {
		case answers <- root:
			return true
		default:
			return false
		}
	})
	x.waitOn("project-name")
}

func TestUnreadableSettings(t *testing.T) {
	c := testConfig(t)
	broken := "deepl_key = \"secret\nrecent"
	write(t, c.ConfigDir, files{"settings.toml": broken})
	c.Settings, c.SettingsErr = settings.Load(c.ConfigDir, "")
	c.Path = newProject(t, "shop")
	_, x := start(t, c)
	x.waitOn("project-name")
	x.click("back")
	x.waitOn("open")
	if !x.sees("settings could not be read") || !x.sees("settings.toml") {
		t.Error("the error is not shown")
	}
	if x.sees("secret") {
		t.Error("the key is shown")
	}
	x.findRow("recent", "name", "shop")
	content, err := os.ReadFile(filepath.Join(c.ConfigDir, "settings.toml"))
	must(t, err)
	if string(content) != broken {
		t.Errorf("the settings were overwritten with %q", content)
	}
}

func TestSettingsPage(t *testing.T) {
	_, x := start(t, testConfig(t))
	x.click("open-settings")
	x.waitOn("settings-back")
	x.click("settings-back")
	x.waitOn("open")
}

func TestSmallWindow(t *testing.T) {
	c := testConfig(t)
	c.Settings.Recent = []string{"/a", "/b", "/c", "/d", "/e", "/f", "/g"}
	a := New(c)
	x := mount(t, 480, 400, a.Content())
	a.Attach(x.ui)
	inside := func(id string) {
		t.Helper()
		if b := x.find(id).Bounds; b.X < 0 || b.Y < 0 || b.X+b.W > 480 || b.Y+b.H > 400 || b.W == 0 {
			t.Errorf("%s is at %+v", id, b)
		}
	}
	x.settle()
	inside("open")
	inside("open-settings")
	inside("recent")
	a.showCreate(t.TempDir())
	a.page.Set(pageCreate)
	x.settle()
	inside("export")
	for _, page := range []string{pageStart, pageCreate, pageWorkspace, pageSettings} {
		a.page.Set(page)
		x.settle()
		for _, w := range x.ui.Inspect() {
			if !w.Hidden && w.Text != "" && w.Bounds.X+w.Bounds.W > 480 {
				t.Errorf("%s: %q ends at %v", page, w.Text, w.Bounds.X+w.Bounds.W)
			}
		}
	}
}
