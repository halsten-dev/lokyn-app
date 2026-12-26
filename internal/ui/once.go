package ui

import (
	"math"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// lastInput is the last press of the pointer and of a key on a button made by once. It
// belongs to the UI thread.
type lastInput struct {
	pressed time.Time
	x, y    float64
	dropped bool // The press is not passed on, and so its release must not be either.

	key   fluidui.Key
	keyAt time.Time
}

// once makes a button take a double click as one click, and a held key as one press, also if
// they began on another such button. What a click does can bring another button under the
// pointer, and what a key does can move the focus: the second one would then do something
// that nobody asked for. The panel around the buttons cannot do this for them, since it
// would become a stop for the Tab key.
func (a *App) once(button fluidui.Element) fluidui.Element {
	const doubleClick, near = 500 * time.Millisecond, 8
	last := &a.lastInput
	button.Widget.OnPointer = func(event fluidui.PointerEvent) bool {
		ui := a.ui.Load()
		if ui == nil {
			return false
		}
		switch event.Phase {
		case fluidui.PointerPress:
			now := a.now()
			x, y := ui.PointerPosition()
			again := now.Sub(last.pressed) < doubleClick && math.Hypot(x-last.x, y-last.y) < near
			last.pressed, last.x, last.y = now, x, y
			last.dropped = again
			return last.dropped
		case fluidui.PointerRelease:
			dropped := last.dropped
			last.dropped = false
			return dropped
		case fluidui.PointerCancel:
			last.dropped = false
		}
		return false
	}
	button.Widget.OnKey = func(key fluidui.Key, _ fluidui.Modifiers) bool {
		return (key == fluidui.KeyEnter || key == fluidui.KeySpace) && a.held(key)
	}
	return button
}

// held notes a key and reports whether it only repeats because it is held down. The toolkit
// does not say so, but keys repeat faster than anyone types. The first repetition comes
// later. The window drops it for Enter and Space, but not for Delete.
func (a *App) held(key fluidui.Key) bool {
	limit := 100 * time.Millisecond
	if key == fluidui.KeyDelete {
		limit = 450 * time.Millisecond
	}
	now, last := a.now(), &a.lastInput
	is := key == last.key && now.Sub(last.keyAt) < limit
	last.key, last.keyAt = key, now
	return is
}
