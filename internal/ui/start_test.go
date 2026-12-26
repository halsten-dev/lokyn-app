package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/settings"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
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

// Arrows only move in the list. Enter opens, as a click does, also a second time.
func TestRecentByKeyboard(t *testing.T) {
	c := testConfig(t)
	gone := filepath.Join(t.TempDir(), "gone")
	c.Settings.Recent = []string{gone, newProject(t, "shop"), newProject(t, "blog")}
	_, x := start(t, c)
	x.key(fluidui.KeyTab, fluidui.Modifiers{})
	x.key(fluidui.KeyDown, fluidui.Modifiers{})
	x.key(fluidui.KeyDown, fluidui.Modifiers{})
	x.key(fluidui.KeyHome, fluidui.Modifiers{})
	if x.on("loading") || !x.on("open") || x.on("problem") {
		t.Fatal("moving opened a project")
	}
	x.key(fluidui.KeyEnter, fluidui.Modifiers{})
	x.waitText(gone + " does not exist")
	for range 2 {
		x.click("problem-dismiss")
		x.inRow("gone", "name")
		x.waitText(gone + " does not exist")
	}

	x.key(fluidui.KeyDown, fluidui.Modifiers{})
	x.key(fluidui.KeyEnter, fluidui.Modifiers{})
	x.waitOn("project-name")
	if text := x.find("project-name").Text; text != "shop" {
		t.Errorf("project %q", text)
	}
}

// reach goes to a control with Tab and checks that it is then in the window.
func (x *harness) reach(id string) {
	x.t.Helper()
	for range 60 {
		x.key(fluidui.KeyTab, fluidui.Modifiers{})
		if x.ui.Focused() == id {
			b, view := x.find(id).Bounds, x.ui.Viewport
			if b.X < 0 || b.Y < 0 || b.X+b.W > view.W || b.Y+b.H > view.H || b.W == 0 || b.H == 0 {
				x.t.Errorf("%s is at %+v", id, b)
			}
			return
		}
	}
	x.t.Errorf("Tab does not reach %s", id)
}

func TestSmallWindowWithNotices(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		c.Settings.Recent = append(c.Settings.Recent, "/"+name)
	}
	c.SettingsErr = errors.New(strings.Repeat("some reason that is long ", 5))
	c.StateDir = ""
	a := New(c)
	x := mount(t, 480, 400, a.Content())
	a.Attach(x.ui)
	x.settle()
	a.fail(errors.New(strings.Repeat("another reason ", 12)))
	for page, ids := range map[string][]string{
		pageStart:     {"open", "open-settings"},
		pageCreate:    {"export", "languages::input", "create", "create-back"},
		pageWorkspace: {"back"},
		pageSettings:  {"settings-back"},
	} {
		a.page.Set(page)
		x.settle()
		for _, id := range append(ids, "problem-dismiss") {
			x.reach(id)
		}
	}

	// The last recent project too.
	a.page.Set(pageStart)
	x.settle()
	x.reach("open")
	for !strings.HasPrefix(x.ui.Focused(), "recent:row:") {
		x.key(fluidui.KeyTab, fluidui.Modifiers{})
	}
	x.key(fluidui.KeyEnd, fluidui.Modifiers{})
	if b := x.findRow("recent", "name", "j").Bounds; b.Y < 0 || b.Y+b.H > 400 {
		t.Errorf("the last project is at %+v", b)
	}

	// The question before leaving is above everything, with all of its buttons.
	edits := workspace.Unexported{Dirty: true, Keys: []engine.Key{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}}
	a.askLeave(&leaveQuestion{name: "shop", stake: stake{edits: edits, lists: []string{"x (a.go:1)"}, err: errors.New(strings.Repeat("a third reason ", 12))}})
	a.leaveNote.Set(tooEarly())
	x.settle()
	for _, id := range []string{"leave-stay", "leave-anyway", "leave-export"} {
		if b := x.find(id).Bounds; !x.on(id) || b.X < 0 || b.Y < 0 || b.X+b.W > 480 || b.Y+b.H > 390 {
			t.Errorf("%s is at %+v", id, b)
		}
	}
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
	inside(strings.TrimSuffix(x.findRow("recent", "name", "b").ID, ":name"))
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
