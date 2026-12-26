package ui

import (
	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
)

const (
	newKeyName = "new-key-name"
	singular   = "singular"
	plural     = "plural"
)

// newKeyForm holds what the user enters for a key made by hand.
type newKeyForm struct {
	open       *fluidui.Property[bool]
	name, kind *fluidui.Property[string]
	problem    *fluidui.Property[string]
}

func newNewKeyForm() newKeyForm {
	return newKeyForm{open: fluidui.NewProperty(false), name: fluidui.NewProperty(""), kind: fluidui.NewProperty(singular),
		problem: fluidui.NewProperty("")}
}

func (a *App) askNewKey() {
	f := &a.newKey
	f.name.Set("")
	f.kind.Set(singular)
	f.problem.Set("")
	f.open.Set(true)
	a.post(func(ui *fluidui.UI) { ui.FocusWidget(newKeyName) })
}

func (a *App) newKeyDialog() fluidui.Element {
	f := &a.newKey
	return fluidui.Dialog(
		fluidui.FlexColumn(
			fluidui.Input().ID(newKeyName).AccessibleName(lokyn.L("Key")).Placeholder(lokyn.L("Key")).
				BindValue(f.name).Fluid().OnChange(func(string) { f.problem.Set("") }),
			fieldError("new-key-problem", f.problem),
		).Gap(6).Fluid(),
		fluidui.NewRadioGroup(fluidui.RadioGroupProps{Value: singular, Options: []fluidui.Choice{
			{Value: singular, Text: lokyn.L("Singular: one text")},
			{Value: plural, Text: lokyn.L("Plural: one text for one, another for more")},
		}}).ID("new-key-kind").AccessibleName(lokyn.L("Type")).BindValue(f.kind),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Cancel")).ID("new-key-cancel").Variant(fluidui.Outline).CloseTarget("new-key-ask"),
			fluidui.Button(lokyn.L("Add key")).ID("new-key-create").OnClick(a.createKey),
		).Gap(8),
	).ID("new-key-ask").Title(lokyn.L("New key")).
		Description(lokyn.L("Keys that the code uses are found by themselves. Add one by hand if the code will use it later.")).
		BindOpen(f.open)
}

func (a *App) createKey() {
	f := &a.newKey
	s := a.current()
	if s == nil || !f.open.Get() {
		return
	}
	key := engine.Key(f.name.Get())
	if err := s.ws.CreateKey(key, f.kind.Get() == plural); err != nil {
		f.problem.Set(reason(err))
		a.post(func(ui *fluidui.UI) { ui.FocusWidget(newKeyName) })
		return
	}
	f.open.Set(false)
	a.reveal(key)
	// The dialog gives the focus back when it closes, so this comes after that.
	a.post(func(ui *fluidui.UI) { a.editFirst() })
}
