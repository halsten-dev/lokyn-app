package ui

import (
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// textField is a field for a text.
//
// The user owns the field as long as it has the focus: a text that comes from elsewhere
// then does not replace what it shows. It is offered below the field instead. If the user
// types on, their text counts, and otherwise the field takes the new text once it is left.
// Only an empty field in which they have not typed yet takes the text at once.
type textField struct {
	id   string
	lang engine.Lang
	form workspace.Form
	text *fluidui.Property[string]
	// behind means that the field shows an older text than the workspace has.
	behind   bool
	touched  bool                      // The user has typed or composed since they came to the field.
	other    *fluidui.Property[string] // The text from elsewhere.
	hasOther *fluidui.Property[bool]
}

func newTextField(lang engine.Lang, form workspace.Form) *textField {
	name := "one"
	if form == workspace.FormOther {
		name = "other"
	}
	return &textField{id: fmt.Sprintf("text:%s:%s", lang, name), lang: lang, form: form, text: fluidui.NewProperty(""),
		other: fluidui.NewProperty(""), hasOther: fluidui.NewProperty(false)}
}

func textOf(t engine.Translation, f workspace.Form) string {
	if f == workspace.FormOther {
		return t.OtherValue
	}
	return t.OneValue
}

// show takes over the text of the workspace. held means that the user is in the field.
func (f *textField) show(text string, held bool) {
	switch {
	case text == f.text.Get():
		f.behind = false
		if text == f.other.Get() || !held {
			f.hasOther.Set(false)
		}
	case held:
		f.behind = true
		f.other.Set(text)
		f.hasOther.Set(true)
	default:
		f.behind = false
		f.hasOther.Set(false)
		f.text.Set(text)
	}
}

// fill sets the text of the field that has the focus. A field only takes one without the
// focus, which therefore comes back a moment later, unless it is elsewhere by then.
func (a *App) fill(ui *fluidui.UI, f *textField, text string) {
	d := &a.detail
	d.building = true
	ui.Blur()
	d.building = false
	f.text.Set(text)
	a.post(func(ui *fluidui.UI) {
		if ui.Focused() == "" && d.field(f.id) == f {
			ui.RestoreFocus(f.id)
			_ = ui.SetSelection(f.id, len(text), len(text))
		}
	})
}

// typed stores what the user types in a field.
func (a *App) typed(f *textField, text string) {
	d := &a.detail
	f.behind, f.touched = false, true
	if d.session == nil || !d.key.On {
		return
	}
	if err := d.session.ws.SetText(d.key.Key, f.lang, f.form, text); err != nil {
		a.fail(err)
	}
}

// useOther takes the text from elsewhere after all.
func (a *App) useOther(f *textField) {
	text := f.other.Get()
	a.typed(f, text)
	f.text.Set(text)
	f.hasOther.Set(false)
}

// onFieldEvent follows the focus.
func (a *App) onFieldEvent(e fluidui.Event) {
	d := &a.detail
	f := d.field(e.ID)
	if f == nil || d.building {
		return
	}
	switch e.Type {
	case fluidui.Focus:
		d.last, f.touched = f.lang, false
	case fluidui.CompositionChange:
		c, _ := e.Value.(fluidui.TextComposition)
		d.composing = c.Text != ""
		if d.composing {
			f.touched = true
		} else {
			a.post(a.showDetail) // It may have waited.
		}
	case fluidui.Blur:
		if f.behind {
			f.behind = false
			f.text.Set(f.other.Get())
			f.hasOther.Set(false)
		}
	}
}

// focusEmpty goes to the first field without a text, if possible in the language that the
// user was in last.
func (d *keyDetail) focusEmpty(ui *fluidui.UI) {
	var first *textField
	for _, f := range d.fields() {
		if f.text.Get() == "" && (first == nil || f.lang == d.last && first.lang != d.last) {
			first = f
		}
	}
	if first != nil {
		first.enter(ui)
	}
}

// enter moves the focus to the end of the text.
func (f *textField) enter(ui *fluidui.UI) {
	if ui.FocusWidget(f.id) {
		end := len(f.text.Get())
		_ = ui.SetSelection(f.id, end, end)
	}
}
