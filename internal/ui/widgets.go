package ui

import (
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
