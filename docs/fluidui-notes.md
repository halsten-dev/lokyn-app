# Fluid UI notes (Wails v3.2.0)

Findings from a throwaway spike on Manjaro, KDE Wayland, GTK 4.24.2, Go 1.27.5.

**How to read the labels.** *Run* means exercised by a `go test` without a window.
*Live* means exercised in a real window under `wails3 dev`, with input injected over
the automation server. *Read* means taken from the Wails source or docs, not exercised.
No physical keyboard or mouse input was tested (see [Not verified](#not-verified)).

## Setup

```sh
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
wails3 version   # v3.2.0
wails3 doctor    # reported no issues here
wails3 init -t fluid-list-detail -n spike -no-git
```

`-no-git` does not exist in v3.1.0, so check the version first. The generated
`AGENTS.md` is a good widget guide. `go doc github.com/wailsapp/wails/v3/pkg/fluidui`
works, and `pkg/fluidui/testdata/api.txt` lists the whole API.

Imports: `pkg/application`, `pkg/events`, `pkg/fluidui`, `pkg/fluidui/window`,
`pkg/fluidui/syntax`.

## Live automation

```sh
WAILS_FLUIDUI_MCP=127.0.0.1:8765 wails3 dev
```

MCP over Streamable HTTP at `http://127.0.0.1:8765/mcp` (`initialize`, then
`tools/call`). The tools used: `inspect`, `input`, `screenshot`, `close_window`.
`input` takes events such as `{"type":"click","x":1,"y":2}`,
`{"type":"text","text":"é"}` and `{"type":"key","key":"z","control":true}`.
`log.Printf` output appears in the `wails3 dev` output. Each save rebuilds and
restarts the app, keeping bound values. The clipboard is private to the session (read).

## List of 5,000 rows, checkboxes, search (run, live)

```go
filtered := fluidui.Computed2(rows, query, filterItems) // rows, query are *fluidui.Property

list := fluidui.List(filtered, func(it Item) fluidui.Element {
	return fluidui.FlexRow(
		fluidui.Checkbox().ID("tick").AccessibleName("Tick "+it.Name).Checked(it.Ticked).
			OnChange(func(on bool) { setTicked(it.ID, on) }),
		fluidui.Text(it.Name).ID("name").Grow(1),
	).Gap(8)
}).ID("keys").Key(func(it Item) string { return it.ID }).Select(current) // current *Property[Item]

fluidui.Input().ID("search").Placeholder("Search").BindValue(query).Fluid()
```

- Call `ID`, `Key` and `Select` before any other modifier.
- **Selection** is single. A click or Up/Down sets `current`. Setting `current` from
  code chooses that row and scrolls it into view.
- **Ticking several rows** is your own state, keyed by record ID. Keep it in the row
  value (as above) or in a set the row function can see through the row value, and
  replace the slice with `rows.Update(...)` on a clone. Ticks follow records through
  scrolling and filtering. Clicking a checkbox does **not** change the selection.
- **Keyboard:** Space and Enter on a focused row are consumed by the list and do not
  tick. Tab moves into the row's checkbox, then Space ticks it. Ctrl+Space reaches
  `UI.OnKey` with `ui.Focused() == "keys:row:N"`, so you can toggle `current` there
  (the key arriving was run; the toggle itself was not written).
- Only about 24-30 row widgets exist. Their IDs are `keys:row:<slot>:<id>`; a slot is
  not a record. `Inspect` also reports overscan rows above and below the viewport as
  not hidden, so check bounds against the list's before clicking one.
- **After filtering, the list keeps its scroll anchor** instead of returning to the
  top. Call `ui.ScrollTo("keys", 0, 0)` on the UI thread if you want the top.
- Filtering 5,000 rows plus three layouts took about 4 ms, one tick about 3 ms (run).
- A shift-click range tick has no obvious API: `OnChange` gives only the bool (read).

## Textarea (run, live)

```go
fluidui.Textarea().ID("area").BindValue(area).Fluid().Height(fluidui.Px(120))
```

Accents (`Ça été très naïf ñ œ —`) and Enter line breaks reached the property intact.
Ctrl+A, Ctrl+Z and Ctrl+Shift+Z work. One injected text event is one undo step.

## Keeping a focused field safe from outside updates (run, live)

A focused field keeps showing what the user typed when the property is set from
outside, but **the next keystroke replaces their text with the outside value** plus
that keystroke ("seedtyped" became "OUTSIDE!"). On blur the field takes the outside
value. The property itself changes at once, so `Get` no longer returns what is on
screen. An outside set also leaves nothing to undo.

So never set a bound property of a field that may be focused:

```go
ui.Post(func() { // UI thread, so the focus check cannot race
	if ui.Focused() != fieldID {
		field.Set(value)
	} // else keep it aside, and apply or warn when the user leaves
})
```

## Code view with line numbers (live, `wails3 shot`)

```go
fluidui.NewTextView(fluidui.TextViewOptions{
	Text: src, Language: syntax.Go, LineNumbers: true,
}).ID("code").Height(fluidui.Px(200))
```

**`TextViewOptions.ID` is replaced** by `New...` constructors. Use `.ID()`. To change
the text later, keep the controller with `.Into(&view)` and call `SetText` (read).

## Shortcuts and Ctrl+Z (live, run)

```go
application.Options{
	KeyBindings: map[string]func(application.Window){
		"CmdOrCtrl+E": func(application.Window) { status.Set("...") },
	},
}

window.Content(content, window.WithView(func(v *window.View) {
	ui = v.UI
	ui.OnKey = func(k fluidui.Key, m fluidui.Modifiers) bool {
		if m.Control && k == fluidui.Key("k") {
			return true // consumed
		}
		return false
	}
}))
```

Order for a key: the focused widget's own handler, then `UI.OnKey`, then
`KeyBindings`, then default text editing.

- `UI.OnKey` runs on the UI thread and **comes before text editing**: returning true
  for Ctrl+Z, Ctrl+C or Ctrl+V takes it from the field.
- `KeyBindings` are skipped for plain typing and for edit commands the focused field
  can do now. With a textarea focused, Ctrl+E (binding) and Ctrl+K (`OnKey`) both fired.
- `KeyBindings` run on a new goroutine: set properties directly, `ui.Post` for UI calls.
- **Ctrl+Z stays in a focused field only while it has something to undo.** With no
  history it falls through to a `CmdOrCtrl+Z` binding. If the app has its own undo,
  guard it in `OnKey`:

```go
if m.Control && k == fluidui.KeyZ {
	w, ok := ui.Lookup(ui.Focused())
	inText := ok && (w.Kind == fluidui.InputKind || w.Kind == fluidui.TextareaKind)
	if inText && !ui.CurrentEditTarget().Supports(fluidui.EditUndo) {
		return true // nothing to undo: keep it from the app's binding
	}
}
```

The guard was run without a window (where `KeyBindings` are not connected).

## Dialogs and long work (live, run)

```go
fluidui.Button("Pick folder").OnClick(func() {
	go func() { // not on the UI thread, and not in Do
		path, err := app.Dialog.OpenFile().SetTitle("Pick a folder").
			CanChooseDirectories(true).CanChooseFiles(false).
			AttachToWindow(win).PromptForSingleSelection()
		folder.Set(path) // properties are safe from any goroutine
		ui.Post(func() { /* UI calls */ })
	}()
})
```

- **All `Do` / `DoWith` actions of a window share one serial queue** (run). A dialog or
  slow job inside `Do` holds back every later action. It did: with a folder dialog open
  from `Do`, the close-confirm button's `Do` never ran. Use `Do` only for short work
  in order; use `go` for dialogs and independent long work.
- `OnClick` runs on the UI thread and must return quickly.
- A `Property` set from another goroutine redraws the window (a one-second ticker was
  seen updating). `ui.Post(fn)` runs `fn` on the UI thread and returns false once closed.
- `fluidui.NewJob()` gives cancel and progress: `Do(job.Run(fn))`, with
  `OnClick(job.Cancel)`. It uses the same queue, and after 10 s the user is told it is
  still working (read).

**Folder dialog:** verified that it opens. D-Bus showed
`org.freedesktop.portal.FileChooser.OpenFile` with the title and `directory=true`, and
the window kept responding while it was open. A call that returned `("", nil)` was
logged once, consistent with a cancel done by hand on the desktop, not by the
automation. **Choosing a folder and getting its path back was not verified.**

## Blocking close, then closing (live)

```go
var allow atomic.Bool
win = app.Window.NewFluidUIWindow(opts) // *application.WebviewWindow
win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
	if allow.Load() {
		return
	}
	e.Cancel()
	asking.Set(true) // opens the dialog
})

fluidui.AlertDialog(fluidui.FlexRow(
	fluidui.Button("Stay").ID("stay").Variant(fluidui.Outline).CloseTarget("ask"),
	fluidui.Button("Close").ID("close").Variant(fluidui.Destructive).CloseTarget("ask").
		OnClick(func() { allow.Store(true); win.Close() }),
)).ID("ask").Title("Close the window?").CancelID("stay").BindOpen(asking)
```

`win.Close()` works from `OnClick`. The app then exited with status 0. Use `OnClick`,
not `Do`, so a busy queue cannot delay it. The close request was the automation's
`close_window`; the title-bar button was not clicked. Quitting by another route
(`app.Quit`, session logout) may bypass the window hook; see `Options.ShouldQuit`
(read).

## Testing without a window (run)

`fluidui.NewRenderer` draws in software, so no display is needed (checked with
`DISPLAY` and `WAYLAND_DISPLAY` unset). Keep the UI in a function that returns a
`fluidui.Element` and takes its services (such as the folder picker) as fields, so a
test can fake them.

```go
package ui_test // any package name works

import (
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// harness is a UI laid out as a window would lay it out, with no window.
type harness struct {
	t  *testing.T
	ui *fluidui.UI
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
	x := &harness{t, ui}
	x.settle()
	return x
}

// settle applies posted work and property changes, lays out and finishes animations.
func (x *harness) settle() {
	x.t.Helper()
	for range 3 {
		x.ui.Flush()
		if err := x.ui.Layout(x.ui.Viewport); err != nil {
			x.t.Fatal(err)
		}
		x.ui.Update(time.Second)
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

// wait settles until ok, for Button.Do actions and goroutines.
func (x *harness) wait(ok func() bool) {
	x.t.Helper()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		x.settle()
		if ok() {
			return
		}
	}
	x.t.Fatal("condition not reached")
}
```

Use:

```go
x := mount(t, 960, 640, m.content())
x.click("lock")
x.click("pick")
x.wait(func() bool { return folder.Get() == "/x" }) // Do and goroutines are asynchronous
x.click("search")
x.typeText("KEY_4999")
row := x.findRow("keys", "name", "KEY_4999")
x.click(strings.TrimSuffix(row.ID, "name") + "tick")
x.key(fluidui.KeyA, fluidui.Modifiers{Control: true})
```

Limits: `ui.Clipboard` is nil (no copy or paste), `application.Options.KeyBindings`
are not connected, and there are no dialogs or window hooks. Read text with
`x.find(id).Text`. An input's `Text` is its value, so searching all widgets by text
can match the search box before the row.

## Light and dark shots (run)

```sh
wails3 shot --out light.png
wails3 shot --dark --out dark.png     # also --width, --height
```

Draws the first window off screen. Without `--dark` it is light even on a dark desktop;
the live window follows the system. It shows the first frame only: to picture a state,
set properties before `app.Run`. For later states use the automation `screenshot` tool.

**A locked or switched-off screen stops `wails3 shot`** and the `screenshot` tool: the
compositor sends no frames, and the message is "the application opened no window in
1m0s". A headless compositor works meanwhile (run). It has its own session bus, so a
running app is not mistaken for the first instance:

```sh
env -u DISPLAY -u WAYLAND_DISPLAY WAILS_SHOT=/abs/light.png \
	dbus-run-session -- kwin_wayland --virtual --no-lockscreen --width 1280 --height 800 \
	--socket lokyn-test --exit-with-session "/abs/lokyn /abs/project"
```

Set `XDG_RUNTIME_DIR`, `XDG_CONFIG_HOME` and `XDG_STATE_HOME` to temporary folders.
`WAILS_SHOT_DARK=1`, `WAILS_SHOT_WIDTH` and `WAILS_SHOT_HEIGHT` are the options of
`wails3 shot`, which cannot pass arguments to the app. The shot is taken after 30
frames, so what a short goroutine sets is in it.

## Layout and focus pitfalls (run, live)

- Text that wraps gets too little height, and is then painted on one line past the
  edge, inside a column that is centred with `Align(AlignCenter)` in a `ScrollArea`.
  Centre it with a row instead: `FlexRow(FlexColumn(...).Grow(1).Basis(Px(0)).MaxWidth(...))`
  `.Fluid().Justify(JustifyCenter).Align(AlignStart)`.
- `NewTagInput`: Tab stops at its frame, `<id>::field`, where typed text is lost. Turn
  that stop off with `WithTabStop` on `Children[0]`. Its own messages and the names of
  its remove buttons are English only: `AllowDuplicates` avoids the first.
- **`List.OnRow` runs for the arrow keys too** (and Home, End, Page Up/Down and typed
  search), because moving the focus chooses the row. It does not run again for a row that
  is chosen already, so Enter does nothing after the arrows, nor does a second click.
  Fine for showing details beside the list, wrong for opening something. `openRows` in
  `internal/ui/widgets.go` solves it: `Select` for the arrows, then `OnPointer` of the
  list's own widget (press on a row) and a wrapper around the `OnKey` of each row's
  widget (`ui.Lookup("<list>:row:<slot>")`) open the selected row.
- **`OnKeyUp` never runs in a window**: no host in v3.2.0 passes key releases on (live,
  read). `ui.KeyUpWithModifiers` works in a test, which hides this.
- A list in a `ScrollArea` gets the height of its rows, at most that of the window.
- Notices above a page can push it out of a small window. `App.Content` gives the page a
  minimum height inside a `ScrollArea` whose content has `MinHeight(Percent(100))`: the
  page fills the window as long as there is room, and otherwise everything scrolls.

## Not verified

- Physical keyboard and mouse input. Injected events skip GTK's key handling, so dead
  keys, compose, input methods and real shortcut delivery need one manual check.
- Choosing a folder in the dialog.
- The title-bar close button.
- `wails3 build` / `wails3 package`.

## Workspace screen findings (run, live)

- `Icon` and `NewIcon` ignore `Tone`: give `IconOptions{Color: fluidui.ColorDestructive}`.
  There is no theme colour for a warning.
- `Heading3` typography ignores `Truncate` and breaks inside words. `Text` with a size
  and `Truncate` cuts.
- `FocusWidget` opens the control's tooltip. `RestoreFocus` does so only if the last
  input was the keyboard.
- A focused text field ignores a new property value, and takes it with the next key or
  blur. To change it: `ui.Blur()`, set the property, and give the focus back in a later
  `ui.Post`, since bindings reach the control only then.
- A `List` in a column of a scroll area gets no height from that column's `Flex.Height`:
  set the height on the list itself. It clears its `Select` value when the row is gone.
- `List` rows are slots (`<list>:row:<n>`) that are used again. The place of a slot, not
  its number, tells its row.
- With `WAILS_FLUIDUI_MCP` the headless recipe above can also click, type and take
  pictures of any state.

## Expressions screen findings (run in tests, read)

- `NewTextView` numbers its lines from 1 only. To show a part of a file, write the numbers
  into the text. It scrolls sideways with the keyboard too, and `SetText` scrolls to the top.
  A sign such as "▶" can be wider than the other characters of the monospace font.
- `NewCombobox` drops the typed text when its choices close or it loses the focus, without
  `OnQueryChange`. `SetComboboxQuery` in `OnOpenChange(false)` brings it back. Escape in a
  field with closed choices empties it, also without telling.
- A combobox lays out every option in each frame: give it the best 40, not all.
- A one-line field drops line breaks on paste, so several lines become one text. Take
  Ctrl+V in `UI.OnKey` and use `ReadClipboardText`. `UI.Clipboard` is nil in a test.
- Scrolling by key is animated. A test without a window has to call `StepScroll`.
- `Draw` does not paint the background: `Renderer.Fill` it first for a picture in a test.
- A widget with `OnPointer` or `OnKey` becomes a stop for the Tab key and takes the focus on
  a click, also a plain `FlexColumn`. `WithTabStop` takes the stop away. A press goes up
  from the control to the root, so `OnPointer` there sees all of them, except in an open
  popup and in an open dialog.
- `OnPointer` returning true for a press and its release drops the click. There is no click
  count: a double click is two clicks, and the second one goes to whatever is there by then.
- A held key is not marked as such. The window drops repetitions of Enter and Space, but not
  those of Delete: the first after 400 ms, then 30 per second.
- "Paste" in a native menu arrives in `UI.OnKey` as V with Meta, on Linux too. The paste of
  an assistive tool does not arrive there, only as a changed text (`OnQueryChange`).
- `WithBeforeLayout` also runs for what is inside a hidden element, and a closed dialog is
  not `Hidden`.
- A `ScrollArea` never takes the height of its content. Without a height it is 200 high.
- An `AlertDialog` takes only buttons. A text that changes belongs in `BindDescription`.
- There is no event for a paste. `UI.Selection` of the frame before tells what it replaced.
- A list and a bound text can show a change one frame after `WithBeforeLayout` sees it in the
  app's data. So "it is on screen" is true only from the next frame on.
- A key that closes the choices of a combobox does not arrive in `UI.OnKey`, so the app
  cannot tell whether a click or a key closed them. A click on a choice does call
  `OnCommit`, with the pointer inside the choices. By then these are smaller, so note
  `UI.Bounds("<id>::popover")` in each frame before.
- A handler that calls `Post` runs later than the click, and a selected `Property` changes at
  once. So note in the handler what is on screen, and compare before acting on it.
- `Widget.Bounds` is relative to the parent. `UI.Bounds(id)` and `Inspect` give the place in
  the window.

## Findings of the screens for unused keys, renames and problems (run in tests, read)

- `Property.Set` compares deeply, through pointers. A value that leads to the open project
  would be read while a scan changes it: hold an ID instead. An equal value keeps the old
  one, also the old pointer.
- The description of a dialog shows line breaks as spaces.
- A picture that a test draws (`NewRenderer`, `UI.Draw`, `Renderer.Image`) has the theme given
  to `NewRenderer` and no skin: with `NeutralLight` it is black and grey, in another font and
  with other sizes. A window has the Borealis theme and skin by default. So it does not show
  what users see: take pictures of the app with `WAILS_SHOT` or the `screenshot` tool, and
  check there whether something fits.
- To picture a state, build a scratch copy with a goroutine in `Attach` that waits for the
  project and sets it. The 30 frames of a shot are enough. Open dialogs in `ui.Post`.
- `AlertDialog` holds only buttons. For anything else use `Dialog`.
- A `Text` directly in a `ScrollArea` gets no size and is not drawn: put it in a `FlexColumn`.
  `ContentHeight` of such an area stays 0, so measure the text.
- A `ScrollArea` in a dialog that has more than fits takes the focus and the keys. They scroll
  smoothly, which a test has to drive with `UI.StepScroll`.
- `Widget.Password` masks a field, keeps its text out of `Inspect` and the accessibility tree
  and takes Copy and Cut out of the menu. **Ctrl+C and Ctrl+X still copy it.** Take them in
  `Widget.OnKey`. `Property.MarkSecret` keeps the bound value out of recordings.
- `Widget.ReadOnly` makes a `Textarea` a text to select and copy.
- A closed dialog is not `Hidden`: ask the property that opens it.
- Speed tests must not call `t.Parallel`. Tests with a window of their own can.
