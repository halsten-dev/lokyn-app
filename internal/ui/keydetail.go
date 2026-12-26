package ui

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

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
	composing bool        // An input method shows text in a field that is not in it yet.

	shown, isProblem, keyIsText *fluidui.Property[bool]
	title, state, problem, uses *fluidui.Property[string]
}

// languageView is a language in the detail.
type languageView struct {
	lang    engine.Lang
	missing *fluidui.Property[bool]
	extra   *fluidui.Property[string] // The forms that cannot be edited.
	fields  []*textField              // One, or two for a plural.
}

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

func newKeyDetail() keyDetail {
	on, text := fluidui.NewProperty[bool], fluidui.NewProperty[string]
	return keyDetail{shown: on(false), isProblem: on(false), keyIsText: on(false),
		title: text(""), state: text(""), problem: text(""), uses: text("")}
}

func newTextField(lang engine.Lang, form workspace.Form) *textField {
	name := "one"
	if form == workspace.FormOther {
		name = "other"
	}
	return &textField{id: fmt.Sprintf("text:%s:%s", lang, name), lang: lang, form: form, text: fluidui.NewProperty(""),
		other: fluidui.NewProperty(""), hasOther: fluidui.NewProperty(false)}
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

func textOf(t engine.Translation, f workspace.Form) string {
	if f == workspace.FormOther {
		return t.OtherValue
	}
	return t.OneValue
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

func titleOf(key engine.Key) string {
	if key == "" {
		return oneLine("")
	}
	return string(key)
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

const (
	fieldsBox  = "fields"
	fieldsForm = "fields-form"
)

// shapeOf tells which fields the translations need.
func shapeOf(translations []engine.Translation) string {
	shape := ""
	for _, t := range translations {
		shape += fmt.Sprintf("%s %v,", t.Lang, t.IsPlural)
	}
	return shape
}

// arrange makes the fields for these translations, unless this key has them already. A
// field that the user is in goes on as it is.
func (a *App) arrange(ui *fluidui.UI, translations []engine.Translation, switched bool) {
	d := &a.detail
	shape := shapeOf(translations)
	if shape == d.shape && !switched {
		return
	}
	d.building, d.composing = true, false
	defer func() { d.building = false }()

	focused := ui.Focused()
	anchor, caret, _ := ui.Selection(focused)
	if d.shape != "" {
		_ = ui.Remove(fieldsForm)
	}
	field := func(t engine.Translation, form workspace.Form) *textField {
		f := newTextField(t.Lang, form)
		if known := d.field(f.id); known != nil && !switched {
			return known
		}
		f.text.Set(textOf(t, form))
		return f
	}
	languages := make([]*languageView, len(translations))
	for i, t := range translations {
		l := &languageView{lang: t.Lang, missing: fluidui.NewProperty(false), extra: fluidui.NewProperty("")}
		l.fields = append(l.fields, field(t, workspace.FormOne))
		if t.IsPlural {
			l.fields = append(l.fields, field(t, workspace.FormOther))
		}
		languages[i] = l
	}
	d.languages, d.shape = languages, shape
	parts := make([]fluidui.Element, len(languages))
	for i, l := range languages {
		parts[i] = a.languageForm(l, i == 0)
	}
	if err := ui.AddChildTree(fieldsBox, fluidui.FlexColumn(parts...).ID(fieldsForm).Gap(16).Fluid()); err != nil {
		d.shape, d.languages = "", nil
		a.fail(err)
		return
	}
	if d.field(focused) != nil && !switched {
		ui.RestoreFocus(focused)
		_ = ui.SetSelection(focused, anchor, caret)
	}
}

func (a *App) languageForm(l *languageView, isMain bool) fluidui.Element {
	head := []fluidui.Element{fluidui.Text(string(l.lang)).Weight(600)}
	if isMain {
		head = append(head, fluidui.Text(lokyn.L("main language")).Muted().FontSize(13))
	}
	head = append(head,
		fluidui.FlexRow(
			fluidui.NewIcon(lucide.CircleDashed, fluidui.IconOptions{}).Size(14, 14).NoShrink(),
			fluidui.Text(lokyn.L("Missing")).Tone(fluidui.ToneWarning).FontSize(13),
		).ID("missing:"+string(l.lang)).Gap(4).Align(fluidui.AlignCenter).BindVisible(l.missing),
		fluidui.FlexRow().Grow(1))
	if isMain {
		head = append(head, fluidui.Button(lokyn.L("Use key as text")).ID("use-key").Variant(fluidui.Ghost).
			BindVisible(fluidui.Computed(a.detail.keyIsText, func(is bool) bool { return !is })).OnClick(a.useKey))
	}
	parts := []fluidui.Element{fluidui.FlexRow(head...).Gap(8).Align(fluidui.AlignCenter).Fluid().MinHeight(fluidui.Px(36)).Wrap()}
	for _, f := range l.fields {
		name := string(l.lang)
		if len(l.fields) > 1 {
			label := lokyn.L("One")
			if f.form == workspace.FormOther {
				label = lokyn.L("Other")
			}
			name += " " + label
			parts = append(parts, fluidui.Text(label).Muted().FontSize(13))
		}
		parts = append(parts, a.fieldElement(f, name))
	}
	parts = append(parts, fluidui.Text("").BindText(l.extra).Muted().FontSize(13).BindVisible(filled(l.extra)))
	return fluidui.FlexColumn(parts...).Gap(4).Fluid()
}

func (a *App) fieldElement(f *textField, name string) fluidui.Element {
	other := fluidui.Computed(f.other, func(text string) string {
		if text == "" {
			return lokyn.L("This text was removed elsewhere in the meantime.")
		}
		return fmt.Sprintf(lokyn.L(`This text was changed elsewhere in the meantime, to: "%s"`), text)
	})
	return fluidui.FlexColumn(
		fluidui.Textarea().ID(f.id).AccessibleName(name).BindValue(f.text).Fluid().
			OnChange(func(text string) { a.typed(f, text) }).WithBeforeLayout(fitText),
		fluidui.FlexRow(
			fluidui.Text("").BindText(other).Tone(fluidui.ToneWarning).FontSize(13).
				Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
			fluidui.Button(lokyn.L("Use it")).ID(f.id+":use").Variant(fluidui.Outline).OnClick(func() { a.useOther(f) }),
		).ID(f.id+":other").Gap(8).Align(fluidui.AlignCenter).Fluid().BindVisible(f.hasOther),
	).Gap(4).Fluid()
}

// fitText makes a field as high as its text, within limits. Beyond them it scrolls.
func fitText(ui *fluidui.UI, w *fluidui.Widget) {
	const border, least, most = 18, 2, 10
	size, line := 14., 20.
	if ui.Viewport.W < 768 { // As the toolkit does.
		size, line = 16, 24
	}
	rows := 0.
	for _, text := range strings.Split(w.Text, "\n") {
		width, _ := ui.MeasureWidget(&fluidui.Widget{Kind: fluidui.TextKind, Text: text, Size: size})
		rows += max(1, math.Ceil(width/max(1, w.Bounds.W-28)))
		if rows >= most {
			break
		}
	}
	w.Flex.Height = fluidui.Px(border + line*min(max(rows, least), most)*ui.TextScale())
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
		a.showDetail(ui)              // Enter may also have selected the key just now.
		a.post(func(ui *fluidui.UI) { // A field that has the focus would not take the new text.
			if fields := a.detail.fields(); a.detail.shown.Get() && len(fields) > 0 {
				fields[0].enter(ui)
			}
		})
	})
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
	if !plural && !a.askSingular.Get() && d.session.ws.PluralTextLost(d.key.Key) {
		a.askSingular.Set(true)
		return
	}
	if err := d.session.ws.SetPlural(d.key.Key, plural); err != nil {
		a.fail(err)
	}
}

func (a *App) singularDialog() fluidui.Element {
	return fluidui.AlertDialog(fluidui.FlexRow(
		fluidui.Button(lokyn.L("Cancel")).ID("singular-cancel").Variant(fluidui.Outline).CloseTarget("singular-ask"),
		fluidui.Button(lokyn.L("Make singular")).ID("singular-confirm").Variant(fluidui.Destructive).CloseTarget("singular-ask").
			OnClick(func() {
				if s := a.detail.session; s != nil && a.detail.key.On {
					if err := s.ws.SetPlural(a.detail.key.Key, false); err != nil {
						a.fail(err)
					}
				}
			}),
	)).ID("singular-ask").Title(lokyn.L("Make this key singular?")).
		Description(lokyn.L("A singular key has one text in each language. The other plural texts are removed. You can undo this.")).
		CancelID("singular-cancel").BindOpen(a.askSingular)
}

// stateText tells the state of a key in plain words.
func stateText(k workspace.KeyDetail) string {
	var lines, missing []string
	for _, t := range k.Translations {
		if t.OneValue == "" || k.Plural && t.OtherValue == "" {
			missing = append(missing, string(t.Lang))
		}
	}
	if len(missing) > 0 {
		lines = append(lines, fmt.Sprintf(lokyn.L("Missing: %s"), strings.Join(missing, ", ")))
	} else {
		lines = append(lines, lokyn.L("Complete: every language has its text."))
	}
	switch {
	case k.New:
		lines = append(lines, lokyn.L("New: the code uses it, but it is not in the translation files yet."))
	case k.Unused:
		lines = append(lines, lokyn.L("Unused: the code does not use it. It is kept until you remove it."))
	case len(k.Uses) == 0:
		lines = append(lines, lokyn.L("Added by hand: the code does not use it yet."))
	}
	return strings.Join(lines, "\n")
}

// usesText lists where the code uses a key, by type if it is a problem.
func usesText(k workspace.KeyDetail) string {
	if len(k.Uses) == 0 {
		return ""
	}
	places := map[bool][]string{}
	for _, use := range k.Uses {
		places[use.Plural] = append(places[use.Plural], fmt.Sprintf("%s:%d", use.File, use.Line))
	}
	list := func(title string, places []string) string {
		return title + "\n" + strings.Join(slices.Compact(places), "\n")
	}
	if !k.Problem {
		return list(lokyn.L("Used in the code:"), append(places[false], places[true]...))
	}
	var parts []string
	if len(places[false]) > 0 {
		parts = append(parts, list(lokyn.L("Used in the code as singular:"), places[false]))
	}
	if len(places[true]) > 0 {
		parts = append(parts, list(lokyn.L("Used in the code as plural:"), places[true]))
	}
	return strings.Join(parts, "\n")
}

// extraText shows the plural forms that the app keeps but does not edit.
func extraText(t engine.Translation) string {
	var lines []string
	for _, form := range slices.Sorted(maps.Keys(t.Extra)) {
		if t.Extra[form] != "" {
			lines = append(lines, form+": "+t.Extra[form])
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return lokyn.L("Other forms, which are kept as they are:") + "\n" + strings.Join(lines, "\n")
}
