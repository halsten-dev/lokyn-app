package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/settings"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// patience is how long a test waits for something before it fails. It is long, since a busy
// machine under the race detector can need more than 10 s for what takes one otherwise.
const patience = time.Minute

// harness is a UI laid out as a window would lay it out, with no window.
type harness struct {
	t   *testing.T
	ui  *fluidui.UI
	now time.Time
}

func mount(t *testing.T, w, h int, content fluidui.Element) *harness {
	t.Helper()
	ui := fluidui.NewUI()
	r, err := fluidui.NewRenderer(w, h, 1, fluidui.NeutralLight())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Close)
	t.Cleanup(ui.Close) // runs before r.Close
	ui.MeasureWidget = r.MeasureWidget
	ui.Viewport = fluidui.Rect{W: float64(w), H: float64(h)}
	if err := ui.AddTree(content); err != nil {
		t.Fatal(err)
	}
	x := &harness{t, ui, time.Unix(0, 0)}
	x.settle()
	return x
}

// clock gives the app the time of the window, in which settle takes seconds.
func (x *harness) clock(a *App) { a.now = func() time.Time { return x.now } }

// settle applies posted work and property changes, lays out and finishes animations.
func (x *harness) settle() {
	x.t.Helper()
	for range 3 {
		x.ui.Flush()
		if err := x.ui.Layout(x.ui.Viewport); err != nil {
			x.t.Fatal(err)
		}
		x.ui.Update(time.Second)
		x.now = x.now.Add(time.Second)
	}
}

func (x *harness) find(id string) fluidui.WidgetInfo {
	x.t.Helper()
	for _, w := range x.ui.Inspect() {
		if w.ID == id {
			return w
		}
	}
	x.t.Fatalf("no widget %q", id)
	return fluidui.WidgetInfo{}
}

// findRow finds a list row's widget by ID suffix and text. Row IDs are
// "<list>:row:<slot>:<id>", and a slot says nothing about which record it shows.
func (x *harness) findRow(list, id, text string) fluidui.WidgetInfo {
	x.t.Helper()
	for _, w := range x.ui.Inspect() {
		if strings.HasPrefix(w.ID, list+":row:") && strings.HasSuffix(w.ID, ":"+id) && w.Text == text && !w.Hidden {
			return w
		}
	}
	x.t.Fatalf("no row in %q with %s=%q", list, id, text)
	return fluidui.WidgetInfo{}
}

// click presses the middle of a widget, as a pointer would.
func (x *harness) click(id string) {
	x.t.Helper()
	w := x.find(id)
	if w.Hidden || w.Disabled || w.Bounds.W == 0 || w.Bounds.H == 0 {
		x.t.Fatalf("cannot click %q: %+v", id, w)
	}
	cx, cy := w.Bounds.X+w.Bounds.W/2, w.Bounds.Y+w.Bounds.H/2
	x.ui.PointerMove(cx, cy)
	x.ui.PointerDown(cx, cy)
	x.ui.PointerUp(cx, cy)
	x.settle()
}

// typeText types into the focused control. "\n" in s makes a line in a Textarea.
func (x *harness) typeText(s string) { x.t.Helper(); x.ui.TextInput(s); x.settle() }

// key presses a key. Wails v3.2.0 never tells a UI about the release.
func (x *harness) key(k fluidui.Key, mods fluidui.Modifiers) {
	x.t.Helper()
	if err := x.ui.KeyDownWithModifiers(k, mods); err != nil {
		x.t.Fatal(err)
	}
	x.settle()
}

// wait settles until ok, for Button.Do actions and goroutines. What it waited for may have
// come with the last frame, so it settles once more: a decision about it counts then.
func (x *harness) wait(ok func() bool) {
	x.t.Helper()
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(time.Millisecond) {
		x.settle()
		if ok() {
			x.settle()
			return
		}
	}
	x.t.Fatal("condition not reached")
}

// sees reports whether a widget on screen has a text that contains text.
func (x *harness) sees(text string) bool {
	x.t.Helper()
	for _, w := range x.ui.Inspect() {
		if !w.Hidden && strings.Contains(w.Text, text) {
			return true
		}
	}
	return false
}

func (x *harness) waitText(text string) {
	x.t.Helper()
	for end := time.Now().Add(patience); time.Now().Before(end); time.Sleep(time.Millisecond) {
		x.settle()
		if x.sees(text) {
			x.settle() // As in wait.
			return
		}
	}
	var all []string
	for _, w := range x.ui.Inspect() {
		if !w.Hidden && w.Text != "" {
			all = append(all, w.Text)
		}
	}
	x.t.Fatalf("%q is not shown, only %q", text, all)
}

// on reports whether a widget is on screen.
func (x *harness) on(id string) bool { x.t.Helper(); return !x.find(id).Hidden }

func (x *harness) waitOn(id string) { x.t.Helper(); x.wait(func() bool { return x.on(id) }) }

type files map[string]string

func write(t *testing.T, root string, all files) {
	t.Helper()
	for name, content := range all {
		path := filepath.Join(root, name)
		must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		must(t, os.WriteFile(path, []byte(content), 0o644))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const source = "package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\nfunc f() { lokyn.L(\"one\"); lokyn.L(\"two\") }\n"

// newProject makes a project with two keys, in a folder called name.
func newProject(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	write(t, root, files{"a.go": source, "tr/en.json": `{"one": "One"}`})
	p, err := engine.ProjectNew(root, "tr", []string{"en", "fr"})
	must(t, err)
	must(t, engine.ProjectSave(&p))
	return root
}

func testConfig(t *testing.T) Config {
	return Config{Settings: settings.Settings{Language: "en"}, ConfigDir: t.TempDir(), StateDir: t.TempDir(),
		PickFolder: func(string) (string, error) { return "", nil }}
}

// start shows the app as main does. prepare can replace parts of it before.
func start(t *testing.T, c Config, prepare ...func(*App)) (*App, *harness) {
	t.Helper()
	a := New(c)
	for _, f := range prepare {
		f(a)
	}
	x := mount(t, 960, 640, a.Content())
	x.clock(a)
	t.Cleanup(func() { _ = a.Leave() })
	a.Attach(x.ui)
	x.settle()
	return a, x
}

// leaveDraft makes an edit in a project and closes it, as an earlier session.
func leaveDraft(t *testing.T, c Config, root string) {
	t.Helper()
	w, err := workspace.Open(root, workspace.Options{DraftDir: c.StateDir})
	must(t, err)
	must(t, w.SetText("one", "fr", workspace.FormOne, "Un"))
	must(t, w.Close())
}

// pause gives other goroutines a moment.
func (x *harness) pause() { time.Sleep(time.Millisecond) }

// A decision about what a test has waited for counts at once, whichever frame of settle
// brought it.
func TestWaitTextLeavesTimeToSee(t *testing.T) {
	for late := range 3 {
		text, frames, seen := fluidui.NewProperty(""), 0, time.Time{}
		var x *harness
		content := fluidui.Text("").BindText(text).WithBeforeLayout(func(_ *fluidui.UI, w *fluidui.Widget) {
			if frames++; frames == 6+late {
				text.Set("here")
			}
			if w.Text != "" && seen.IsZero() {
				seen = x.now
			}
		})
		x = mount(t, 480, 400, content)
		x.waitText("here")
		if got := x.now.Sub(seen) - time.Second; got < timeToSee { // The last frame is on screen until now.
			t.Errorf("frame %d: seen for %v", late, got)
		}
	}
}
