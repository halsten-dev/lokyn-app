package ui

import (
	"math"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// contentWidth keeps lines short enough to read in a wide window.
const contentWidth = 640

// column is the body of a page: centred, and scrolling if the window is too small. The
// row around it is on purpose: centred in a column, wrapped text gets too little height.
func column(children ...fluidui.Element) fluidui.Element {
	return fluidui.ScrollArea(
		fluidui.FlexRow(
			fluidui.FlexColumn(children...).Gap(20).Grow(1).Basis(fluidui.Px(0)).MaxWidth(fluidui.Px(contentWidth)),
		).Fluid().Justify(fluidui.JustifyCenter).Align(fluidui.AlignStart).Padding(32, 24, 32, 24),
	).Fill()
}

func title(text string) fluidui.Element {
	return fluidui.NewTypography(text, fluidui.TypographyProps{Style: fluidui.Heading3})
}

// notice is a lasting message with some buttons. It is only there while text is not
// empty.
func notice(id string, tone fluidui.Tone, text fluidui.Ref[string], buttons ...fluidui.Element) fluidui.Element {
	words := fluidui.Text("").ID(id + "-text").BindText(text).Tone(tone).FontSize(14).
		Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0))
	return fluidui.FlexRow(append([]fluidui.Element{words}, buttons...)...).ID(id).
		Gap(12).Padding(10, 12, 10, 12).Align(fluidui.AlignCenter).NoShrink().
		Background(fluidui.Solid(fluidui.ColorMuted)).Radius(8).
		BindVisible(filled(text))
}

// fieldError is the message below a field. It is only there while text is not empty.
func fieldError(id string, text fluidui.Ref[string]) fluidui.Element {
	return fluidui.Text("").ID(id).BindText(text).Tone(fluidui.ToneDestructive).FontSize(13).
		BindVisible(filled(text))
}

func filled(text fluidui.Ref[string]) fluidui.Ref[bool] {
	return fluidui.Computed(text, func(text string) bool { return text != "" })
}

// openRows makes a list with Select open its selected row by Enter or a click, while the
// arrow keys only select. OnRow would not do: it also runs for the arrow keys, and not
// again for a row that is selected already.
func openRows(list fluidui.Element, open func()) fluidui.Element {
	rows := list.Widget.ID + ":row:"
	list.Widget.OnPointer = func(e fluidui.PointerEvent) bool {
		// The row was told before, and is selected. A control in it has a longer ID.
		slot, ok := strings.CutPrefix(e.Target, rows)
		if e.Phase == fluidui.PointerPress && ok && !strings.Contains(slot, ":") {
			open()
		}
		return false
	}
	return onRowEnter(list, open)
}

// onRowEnter calls do when Enter is pressed on a row of a list, which it selects.
func onRowEnter(list fluidui.Element, do func()) fluidui.Element {
	return onRowKey(list, fluidui.KeyEnter, func(*fluidui.UI, int) { do() })
}

// onRowKey calls do with the place of the row when a key is pressed on a row of a list, and
// not on a control in the row.
func onRowKey(list fluidui.Element, wanted fluidui.Key, do func(ui *fluidui.UI, row int)) fluidui.Element {
	rows := list.Widget.ID + ":row:"
	// A row does not pass Enter on. The list makes the rows as it needs them and then
	// uses them again for other values.
	ready := 0
	return list.WithBeforeLayout(func(ui *fluidui.UI, _ *fluidui.Widget) {
		for ; ; ready++ {
			row, ok := ui.Lookup(rows + strconv.Itoa(ready))
			if !ok {
				return
			}
			selects := row.OnKey
			row.OnKey = func(key fluidui.Key, mods fluidui.Modifiers) bool {
				handled := selects(key, mods)
				if key != wanted || mods != (fluidui.Modifiers{}) || ui.Focused() != row.ID {
					return handled
				}
				if row.Bounds.H > 0 {
					do(ui, int(math.Round(row.Bounds.Y/row.Bounds.H)))
				}
				return true
			}
		}
	})
}

// question is a dialog in which the user decides something. A press outside does not close it,
// since the second click of a double click lands there. An AlertDialog can hold only buttons.
func question(children ...fluidui.Element) fluidui.Element {
	return fluidui.NewDialog(fluidui.DialogProps{Options: fluidui.DialogOptions{StayOpen: true}}, children...)
}

// scrollingText is a text of any length in a dialog, so low that the buttons below it fit into
// the smallest window. A text has no size directly in a scroll area.
func scrollingText(id string, text fluidui.Ref[string]) fluidui.Element {
	const padding = 6
	return fluidui.ScrollArea(fluidui.FlexColumn(
		fluidui.Text("").ID(id).BindText(text).FontSize(13).Fluid(),
	).Fluid().Padding(padding, 14, padding, 8)).ID(id + "-scroll").Fluid().Background(fluidui.Solid(fluidui.ColorMuted)).Radius(6).
		WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
			height := max(90, ui.Viewport.H*0.24)
			if t, ok := ui.Lookup(id); ok && t.Bounds.H > 0 { // As the last frame had it.
				height = min(height, t.Bounds.H+2*padding)
			}
			w.Flex.Height = fluidui.Px(height)
		})
}
