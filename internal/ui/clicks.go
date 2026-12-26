package ui

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

const (
	// doubleClick is the longest time between the two clicks of a double click.
	doubleClick = 500 * time.Millisecond
	// timeToSee is how long the user must have had something on screen to decide on it.
	timeToSee = 500 * time.Millisecond
	// fastestPress is less than the time between two presses of a key by hand, and more than
	// that between the repetitions of a held key.
	fastestPress = 55 * time.Millisecond
)

// clicks is what the window knows about the pointer. It belongs to the UI thread.
type clicks struct {
	at      time.Time // Of the last press that counted, or of a click that closed a popup.
	x, y    float64
	on      string
	dropped bool // The press is not passed on, and so its release must not be either.

	pressed time.Time
	isClick bool // A release is just being handled.
	dialog  bool // One was open in the last frame.

	deleted time.Time // When the last Delete arrived.
}

// onceButtons are the kinds of buttons that take the user to something new in the same
// place. The second click of a double click is not for that.
var onceButtons = []string{linkListID + ":row:use", nextExpressionButton}

// guardClicks is for the root of the window. If a click closes a popup or a dialog, or
// brings something else under the pointer, the second click of a double click is not for
// what is there now. Clicks on the same kind of button all count, such as those that take
// one key after another out of a list, except for onceButtons.
func (a *App) guardClicks(root fluidui.Element) fluidui.Element {
	c := &a.clicks
	root.Widget.OnPointer = func(event fluidui.PointerEvent) bool {
		switch event.Phase {
		case fluidui.PointerPress:
			now, x, y, on := a.now(), 0., 0., kindOf(event.Target)
			if ui := a.ui.Load(); ui != nil {
				x, y = ui.PointerPosition()
			}
			c.dropped = (on != c.on || slices.Contains(onceButtons, on)) && now.Sub(c.at) < doubleClick && math.Hypot(x-c.x, y-c.y) < 8
			if !c.dropped {
				c.at, c.x, c.y, c.on = now, x, y, on
			} else {
				a.tellDropped(event.Target)
				return true
			}
		case fluidui.PointerRelease:
			dropped := c.dropped
			c.dropped = false
			if dropped {
				return true
			}
		case fluidui.PointerCancel:
			c.dropped = false
		}
		return a.notePress(event)
	}
	return root.WithTabStop(func() bool { return false }).
		WithBeforeLayout(func(*fluidui.UI, *fluidui.Widget) {
			a.frame++
			open := slices.ContainsFunc(a.dialogs(), func(is *fluidui.Property[bool]) bool { return is.Get() })
			if c.dialog && !open {
				a.popupClosed()
			}
			c.dialog = open
		})
}

// tellDropped says that a click on a control did not count.
func (a *App) tellDropped(target string) {
	ui := a.ui.Load()
	if ui == nil {
		return
	}
	w, ok := ui.Lookup(target)
	if !ok || !strings.Contains(target, ":row:") && !slices.Contains(clickable, w.Kind) {
		return // There was nothing to click.
	}
	if note := a.noteOf(target); note != nil {
		a.tellTooEarly(note)
		return
	}
	note, text := a.info, lokyn.L("This click did not count, because it came right after another one. Click again.")
	if a.filter.Get() == filterExpressions && isWithin(ui, w, expressionPart) {
		note = a.links.hint
	}
	note.Set(text)
	ui.Announce(text)
}

var clickable = []fluidui.Kind{fluidui.ButtonKind, fluidui.CheckboxKind, fluidui.InputKind, fluidui.TextareaKind, fluidui.SelectKind}

func isWithin(ui *fluidui.UI, w *fluidui.Widget, id string) bool {
	for ok := true; ok; w, ok = ui.Lookup(w.Parent) {
		if w.ID == id {
			return true
		}
	}
	return false
}

// isHeld reports whether a Delete that just arrived is most likely the repetition of a held
// key, which the toolkit does not tell. The first repetition, after 400 ms, looks like a
// press of its own.
func (a *App) isHeld() bool {
	now, before := a.now(), a.clicks.deleted
	a.clicks.deleted = now
	return now.Sub(before) < fastestPress
}

// notePress notes when a press began. The root does that for everything but the buttons of
// an open dialog, whose events do not reach it.
func (a *App) notePress(event fluidui.PointerEvent) bool {
	c := &a.clicks
	switch event.Phase {
	case fluidui.PointerPress:
		c.pressed = a.now()
	case fluidui.PointerRelease: // The click follows at once, if there is one.
		c.isClick = true
		a.post(func(*fluidui.UI) { c.isClick = false })
	}
	return false
}

var rowNumber = regexp.MustCompile(`:row:\d+`)

// kindOf returns the ID of a control without the number of its row, since the next row
// takes the place of one that goes.
func kindOf(id string) string { return rowNumber.ReplaceAllString(id, ":row") }

// popupClosed is for popups and dialogs, which take the clicks before the root sees them.
func (a *App) popupClosed() {
	if ui := a.ui.Load(); ui != nil {
		x, y := ui.PointerPosition()
		a.clicks.at, a.clicks.x, a.clicks.y, a.clicks.on = a.now(), x, y, ""
	}
}

// pressBegan returns when the press began that a handler of a click is called for.
func (a *App) pressBegan() time.Time {
	if a.clicks.isClick {
		a.clicks.isClick = false
		return a.clicks.pressed
	}
	return a.now() // It was a key or an assistive tool.
}

// onScreen tells since when something has been on screen without a change. The widgets show
// a change of the app's data only in the frame after it, so the time starts there.
type onScreen struct {
	since time.Time // Zero until then.
	frame int64
}

// drawn is to be called before the layout of w, which shows it. The toolkit does that for
// what is in a hidden part of the page too.
func (o *onScreen) drawn(a *App, ui *fluidui.UI, w *fluidui.Widget, same bool) {
	for ok := true; ok; w, ok = ui.Lookup(w.Parent) {
		if w.Hidden {
			return
		}
	}
	switch isNext := o.frame == a.frame-1; {
	case !same || !isNext && o.frame != a.frame:
		o.since = time.Time{}
	case isNext && o.since.IsZero():
		o.since = a.now()
	}
	o.frame = a.frame
}

// wasSeen tells whether the user could see it before the press began.
func (o *onScreen) wasSeen(a *App) bool {
	return !o.since.IsZero() && a.pressBegan().Sub(o.since) >= timeToSee
}

// gate lets a decision count only if everything that it is based on was on screen for a
// while before the press began.
type gate[B comparable] struct {
	onScreen
	base B // What the last frame showed.
}

func (g *gate[B]) draw(a *App, ui *fluidui.UI, w *fluidui.Widget, base B) {
	g.drawn(a, ui, w, g.base == base)
	g.base = base
}

func (g *gate[B]) allows(a *App, base B) bool { return g.wasSeen(a) && g.base == base }

// noteOf returns where the page tells why a button that decides something did nothing. It is
// nil for any other control.
func (a *App) noteOf(id string) *fluidui.Property[string] {
	switch {
	case isDecision(id):
		return a.links.hint
	case id == removeButton:
		return a.unused.note
	case id == renameButton, id == dismissButton:
		return a.renames.note
	case id == singularButton, id == pluralButton:
		return a.detail.choice.note
	case id == restoreButton:
		return a.recovery.note
	case id == saveSettingsID:
		return a.keyForm.note
	case id == saveProjectButton:
		return a.projectForm.note
	}
	return nil
}

func (a *App) tellTooEarly(note *fluidui.Property[string]) {
	note.Set(tooEarly())
	if ui := a.ui.Load(); ui != nil {
		ui.Announce(tooEarly())
	}
}

func tooEarly() string {
	return lokyn.L("This has just changed. Check it, then press the button again.")
}
