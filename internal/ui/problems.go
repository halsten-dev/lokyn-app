package ui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	singularButton = "make-singular"
	pluralButton   = "make-plural"
)

// typeChoice is the choice between singular and plural for a key that is a problem.
type typeChoice struct {
	drawn gate[string] // What is on screen, as knownAs.
	note  *fluidui.Property[string]

	// The question before texts are lost. It stays about this key, whichever is shown by then.
	session  *session
	key      engine.Key
	knownAs  string
	lost     *fluidui.Property[string]
	asked    gate[string]
	askedNow *fluidui.Property[string] // The note in the question.
}

func newTypeChoice() typeChoice {
	text := fluidui.NewProperty[string]
	return typeChoice{note: text(""), lost: text(""), askedNow: text("")}
}

// knownAs holds everything that the type of a key is chosen by.
func knownAs(k workspace.KeyDetail) string { return fmt.Sprintf("%+v", k) }

// setPlural picks the type of the key on screen, after a question if that loses texts.
func (a *App) setPlural(plural bool) {
	d, ui := &a.detail, a.ui.Load()
	c := &d.choice
	allowed := c.drawn.allows(a, d.known)
	if ui == nil || d.session == nil || !d.key.On {
		return
	}
	s, key := d.session, d.key.Key
	k, ok := s.ws.Key(key)
	if !allowed || a.selected.Get() != d.key || !ok || knownAs(k) != d.known {
		a.showDetail(ui)
		a.tellTooEarly(c.note)
		return
	}
	c.note.Set("")
	if !plural && s.ws.PluralTextLost(key) {
		c.session, c.key, c.knownAs = s, key, d.known
		c.lost.Set(lostTexts(k))
		c.askedNow.Set("")
		a.askSingular.Set(true)
		return
	}
	a.applyType(ui, s, key, plural)
}

func (a *App) applyType(ui *fluidui.UI, s *session, key engine.Key, plural bool) {
	before, _ := s.ws.Key(key)
	if err := s.ws.SetPlural(key, plural); err != nil {
		a.fail(err)
		return
	}
	if now, ok := s.ws.Key(key); ok && now.Problem && knownAs(now) == knownAs(before) {
		text := lokyn.L("The texts have this type already. Only a change of the code can solve the problem.")
		a.detail.choice.note.Set(text)
		ui.Announce(text)
	}
}

// makeSingular is the answer to the question.
func (a *App) makeSingular() {
	c, ui := &a.detail.choice, a.ui.Load()
	allowed := c.asked.allows(a, c.knownAs)
	if ui == nil || c.session == nil || !a.askSingular.Get() {
		return
	}
	k, ok := c.session.ws.Key(c.key)
	if now := knownAs(k); ok && now != c.knownAs { // Other texts would be lost by now.
		c.knownAs, allowed = now, false
		c.lost.Set(lostTexts(k))
	}
	if ok && !allowed {
		a.tellTooEarly(c.askedNow)
		return
	}
	a.askSingular.Set(false)
	s := c.session
	c.session = nil
	a.applyType(ui, s, c.key, false) // It tells if there is no such key any more.
}

// lostTexts lists the texts that a key loses if it becomes singular.
func lostTexts(k workspace.KeyDetail) string {
	var lines []string
	for _, t := range k.Translations {
		if !t.IsPlural {
			continue
		}
		kept := t.OneValue
		if kept == "" {
			kept = t.OtherValue
		}
		add := func(form, text string) {
			if text != "" && text != kept {
				lines = append(lines, fmt.Sprintf(`%s %s: "%s"`, t.Lang, form, shorten(text)))
			}
		}
		add(lokyn.L("Other"), t.OtherValue)
		for _, form := range slices.Sorted(maps.Keys(t.Extra)) {
			add(form, t.Extra[form])
		}
	}
	// The dialog shows line breaks as spaces.
	const most = 5
	if rest := len(lines) - most; rest > 0 {
		lines = append(lines[:most], fmt.Sprintf(lokyn.P("and %d more", rest), rest))
	}
	return strings.Join(lines, "; ")
}

// shorten cuts a text that only has to be recognized.
func shorten(text string) string {
	const most = 60
	if runes := []rune(oneLine(text)); len(runes) > most {
		return string(runes[:most]) + "…"
	}
	return oneLine(text)
}

// problemBox tells what is wrong with the key, with both uses, and has the choice.
func (a *App) problemBox() fluidui.Element {
	d := &a.detail
	choose := func(id, label string, plural bool) fluidui.Element {
		return fluidui.Button(label).ID(id).Variant(fluidui.Outline).OnClick(func() { a.setPlural(plural) })
	}
	return fluidui.FlexColumn(
		fluidui.Text("").BindText(d.problem).Tone(fluidui.ToneDestructive),
		fluidui.Text("").ID("problem-uses").BindText(d.uses).FontSize(13),
		fluidui.FlexRow(
			choose(singularButton, lokyn.L("Make singular"), false),
			choose(pluralButton, lokyn.L("Make plural"), true),
		).Gap(8).Wrap(),
		smallText("problem-note", d.choice.note),
	).ID("problem-key").Gap(10).Padding(10, 12, 10, 12).Fluid().NoShrink().
		Background(fluidui.Solid(fluidui.ColorMuted)).Radius(8).BindVisible(d.isProblem).
		WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) { d.choice.drawn.draw(a, ui, w, d.known) })
}

func (a *App) singularDialog() fluidui.Element {
	c := &a.detail.choice
	confirm := fluidui.Button(lokyn.L("Make singular")).ID("singular-confirm").Variant(fluidui.Destructive).OnClick(a.makeSingular)
	confirm.Widget.OnPointer = a.notePress
	return fluidui.AlertDialog(fluidui.FlexRow(
		fluidui.Button(lokyn.L("Cancel")).ID("singular-cancel").Variant(fluidui.Outline).CloseTarget("singular-ask"),
		confirm,
	).WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
		if a.askSingular.Get() { // A closed dialog is not hidden.
			c.asked.draw(a, ui, w, c.knownAs)
		}
	})).ID("singular-ask").Title(lokyn.L("Make this key singular?")).
		BindDescription(fluidui.Computed2(c.lost, c.askedNow, func(lost, note string) string {
			text := lokyn.L("A singular key has one text in each language. You can undo this. These texts are removed:") + " " + lost
			if note != "" {
				text = note + " " + text
			}
			return text
		})).
		CancelID("singular-cancel").BindOpen(a.askSingular)
}
