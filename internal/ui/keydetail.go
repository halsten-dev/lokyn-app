package ui

import (
	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// keyDetail is the selected key with its text fields. Each key gets new ones: with the
// widget, the undo history of a field would go on to the next key.
type keyDetail struct {
	session   *session
	key       selection // The key that is shown.
	shape     string    // Which fields there are.
	languages []*languageView
	building  bool        // The focus leaves a field for a moment, not by the user.
	last      engine.Lang // The language of the field that had the focus last.
	// makeSingular is what the question is about, also if another key is shown by then.
	makeSingular func() error
	question     onScreen
	questionNote *fluidui.Property[string]
	composing    bool // An input method shows text in a field that is not in it yet.

	shown, isProblem, keyIsText *fluidui.Property[bool]
	title, state, problem, uses *fluidui.Property[string]
}

func newKeyDetail() keyDetail {
	on, text := fluidui.NewProperty[bool], fluidui.NewProperty[string]
	return keyDetail{shown: on(false), isProblem: on(false), keyIsText: on(false), questionNote: text(""),
		title: text(""), state: text(""), problem: text(""), uses: text("")}
}

func (d *keyDetail) fields() (all []*textField) {
	for _, l := range d.languages {
		all = append(all, l.fields...)
	}
	return all
}

func (d *keyDetail) field(id string) *textField {
	for _, f := range d.fields() {
		if f.id == id {
			return f
		}
	}
	return nil
}

// showDetail shows the current state of the selected key. It runs on the UI thread, as
// typing does, so no text can change between reading it and showing it here.
func (a *App) showDetail(ui *fluidui.UI) {
	d, s, chosen := &a.detail, a.current(), a.selected.Get()
	var k workspace.KeyDetail
	ok := false
	if s != nil && chosen.On {
		if k, ok = s.ws.Key(chosen.Key); !ok {
			// It had no texts, or they would have kept it.
			a.selected.Set(selection{})
		}
	}
	switched := s != d.session || chosen != d.key || !ok
	if switched && d.field(ui.Focused()) != nil {
		ui.Blur() // Its text would stay otherwise.
	}
	if !switched && d.composing && shapeOf(k.Translations) != d.shape {
		return // Other fields would end the composition. Its end shows them.
	}
	d.session, d.key = s, chosen
	d.shown.Set(ok)
	if !ok {
		d.key = selection{}
		return
	}
	a.arrange(ui, k.Translations, switched)

	d.title.Set(titleOf(k.Key))
	d.state.Set(stateText(k))
	d.isProblem.Set(k.Problem)
	d.problem.Set(k.ProblemText)
	d.uses.Set(usesText(k))
	for i, t := range k.Translations {
		l := d.languages[i]
		l.missing.Set(t.OneValue == "" || k.Plural && t.OtherValue == "")
		l.extra.Set(extraText(t))
		for _, f := range l.fields {
			text, held := textOf(t, f.form), !switched && ui.Focused() == f.id
			if held && !f.touched && f.text.Get() == "" && text != "" {
				a.fill(ui, f, text)
			}
			f.show(text, held)
			if w, found := ui.Lookup(f.id); found && i == 0 {
				w.Placeholder = string(k.Key) // What the program shows.
			}
		}
	}
	d.keyIsText.Set(len(k.Translations) > 0 && k.Translations[0].OneValue == string(k.Key))
}

func (a *App) detailPanel() fluidui.Element {
	d := &a.detail
	none := fluidui.Computed(d.shown, func(on bool) bool { return !on })
	return fluidui.FlexColumn(
		fluidui.Text(lokyn.L("Select a key in the list to see its texts.")).ID("no-key").Muted().BindVisible(none),
		fluidui.ScrollArea(fluidui.FlexColumn(
			fluidui.Text("").ID("key-title").BindText(d.title).Weight(600).FontSize(16).Fluid(),
			fluidui.Text("").ID("key-state").BindText(d.state).Muted().Fluid(),
			fluidui.FlexRow(
				fluidui.Button(lokyn.L("Translate")).ID("translate-key").Variant(fluidui.Outline).
					WithTooltip(withShortcut(lokyn.L("Fill the other languages with DeepL"), shortcut("T"))).
					BindEnabled(a.translation.idle()).OnClick(a.translateSelected),
				fluidui.Button(lokyn.L("Next missing")).ID("next-missing").Variant(fluidui.Outline).
					WithTooltip(withShortcut(lokyn.L("Go to the next key that lacks a text"), shortcut("Enter"))).
					OnClick(a.nextMissing),
			).Gap(8).Wrap(),
			fluidui.FlexColumn(
				fluidui.Text("").BindText(d.problem).Tone(fluidui.ToneDestructive),
				fluidui.Text("").ID("problem-uses").BindText(d.uses).FontSize(13),
				fluidui.FlexRow(
					fluidui.Button(lokyn.L("Make singular")).ID("make-singular").Variant(fluidui.Outline).OnClick(func() { a.setPlural(false) }),
					fluidui.Button(lokyn.L("Make plural")).ID("make-plural").Variant(fluidui.Outline).OnClick(func() { a.setPlural(true) }),
				).Gap(8).Wrap(),
			).ID("problem-key").Gap(10).Padding(10, 12, 10, 12).Fluid().NoShrink().
				Background(fluidui.Solid(fluidui.ColorMuted)).Radius(8).BindVisible(d.isProblem),
			fluidui.FlexColumn().ID(fieldsBox).Fluid(),
			fluidui.Text("").ID("key-uses").BindText(d.uses).Muted().FontSize(13).Fluid().
				BindVisible(fluidui.Computed(d.isProblem, func(is bool) bool { return !is })),
		).Gap(12).Fluid().Padding(0, 12, 8, 4)).Fill().BindVisible(d.shown),
	).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)).Height(fluidui.Percent(100))
}

// editFirst goes from the list to the first field.
func (a *App) editFirst() {
	a.post(func(ui *fluidui.UI) {
		a.showDetail(ui) // Enter may also have selected the key just now.

		// Later, since a field that has the focus would not take the new text.
		a.post(func(ui *fluidui.UI) {
			if fields := a.detail.fields(); a.detail.shown.Get() && len(fields) > 0 {
				fields[0].enter(ui)
			}
		})
	})
}

func (a *App) useKey() {
	if d := &a.detail; d.session != nil && d.key.On {
		if err := d.session.ws.UseKeyAsText(d.key.Key); err != nil {
			a.fail(err)
		}
	}
}

// setPlural picks the type of the key, after a question if that loses texts.
func (a *App) setPlural(plural bool) {
	d := &a.detail
	if d.session == nil || !d.key.On {
		return
	}
	if !plural && d.session.ws.PluralTextLost(d.key.Key) {
		s, key := d.session, d.key.Key
		d.makeSingular = func() error { return s.ws.SetPlural(key, false) }
		d.questionNote.Set("")
		a.askSingular.Set(true)
		return
	}
	if err := d.session.ws.SetPlural(d.key.Key, plural); err != nil {
		a.fail(err)
	}
}

func (a *App) singularDialog() fluidui.Element {
	d := &a.detail
	confirm := fluidui.Button(lokyn.L("Make singular")).ID("singular-confirm").Variant(fluidui.Destructive).
		OnClick(func() {
			if !d.question.wasSeen(a) {
				d.questionNote.Set(tooEarly())
				return
			}
			a.askSingular.Set(false)
			if do := d.makeSingular; do != nil {
				d.makeSingular = nil
				if err := do(); err != nil {
					a.fail(err)
				}
			}
		})
	confirm.Widget.OnPointer = a.notePress
	return fluidui.AlertDialog(fluidui.FlexRow(
		fluidui.Button(lokyn.L("Cancel")).ID("singular-cancel").Variant(fluidui.Outline).CloseTarget("singular-ask"),
		confirm,
	).WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
		if a.askSingular.Get() { // A closed dialog is not hidden.
			d.question.drawn(a, ui, w, true)
		}
	})).ID("singular-ask").Title(lokyn.L("Make this key singular?")).
		BindDescription(fluidui.Computed(d.questionNote, func(note string) string {
			text := lokyn.L("A singular key has one text in each language. The other plural texts are removed. You can undo this.")
			if note != "" {
				text += "\n" + note
			}
			return text
		})).
		CancelID("singular-cancel").BindOpen(a.askSingular)
}
