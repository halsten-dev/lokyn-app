package ui

import (
	"fmt"
	"math"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// languageView is a language in the detail.
type languageView struct {
	lang    engine.Lang
	missing *fluidui.Property[bool]
	extra   *fluidui.Property[string] // The forms that cannot be edited.
	fields  []*textField              // One, or two for a plural.
}

const (
	fieldsBox  = "fields"
	fieldsForm = "fields-form"
)

// shapeOf tells which fields the translations need. It is never empty, also if there are no
// languages, since an empty shape means that there is no form.
func shapeOf(translations []engine.Translation) string {
	shape := "fields:"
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
			fluidui.Text(lokyn.L("Text missing")).Tone(fluidui.ToneWarning).FontSize(13),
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
