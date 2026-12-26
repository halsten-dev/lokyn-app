package ui

import (
	"errors"
	"fmt"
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
	accepted []workspace.LostText // What the question names.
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
	if plural {
		a.typeChosen(ui, s, k, s.ws.SetPlural(key, true))
		return
	}
	err := s.ws.MakeSingular(key, nil)
	if errors.Is(err, workspace.ErrTextsLost) {
		c.session, c.key = s, key
		a.nameLost()
		c.askedNow.Set("")
		a.askSingular.Set(true)
		return
	}
	a.typeChosen(ui, s, k, err)
}

// typeChosen follows a choice. before is the key as it was.
func (a *App) typeChosen(ui *fluidui.UI, s *session, before workspace.KeyDetail, err error) {
	if err != nil {
		a.fail(err)
		return
	}
	if now, ok := s.ws.Key(before.Key); ok && now.Problem && knownAs(now) == knownAs(before) {
		text := lokyn.L("The texts have this type already. Only a change of the code can solve the problem.")
		a.detail.choice.note.Set(text)
		ui.Announce(text)
	}
}

// makeSingular is the answer to the question. The workspace drops the texts only if they are
// still the ones that the question names.
func (a *App) makeSingular() {
	c, ui := &a.detail.choice, a.ui.Load()
	allowed := c.asked.allows(a, c.lost.Get())
	if ui == nil || c.session == nil || !a.askSingular.Get() {
		return
	}
	if !allowed {
		a.tellTooEarly(c.askedNow)
		return
	}
	s := c.session
	before, _ := s.ws.Key(c.key)
	err := s.ws.MakeSingular(c.key, c.accepted)
	if errors.Is(err, workspace.ErrTextsLost) {
		if a.nameLost(); len(c.accepted) > 0 {
			a.tellTooEarly(c.askedNow)
			return
		}
		err = s.ws.MakeSingular(c.key, nil) // Nothing is lost any more, or the key is gone.
	}
	a.askSingular.Set(false)
	c.session = nil
	a.typeChosen(ui, s, before, err)
}

// nameLost brings the question up to date with the texts that would go.
func (a *App) nameLost() {
	c := &a.detail.choice
	c.accepted = c.session.ws.LostTexts(c.key)
	lines := make([]string, len(c.accepted))
	for i, l := range c.accepted {
		lines[i] = fmt.Sprintf(`• %s %s: "%s"`, l.Lang, l.Form, l.Text)
	}
	c.lost.Set(strings.Join(lines, "\n"))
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
	return fluidui.Dialog( // An alert dialog can hold only buttons.
		smallText("singular-note", c.askedNow),
		scrollingText("singular-lost", c.lost),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Cancel")).ID("singular-cancel").Variant(fluidui.Outline).CloseTarget("singular-ask"),
			confirm,
		).WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
			if a.askSingular.Get() { // A closed dialog is not hidden.
				c.asked.draw(a, ui, w, c.lost.Get())
			}
		})).ID("singular-ask").Title(lokyn.L("Make this key singular?")).
		Description(lokyn.L("A singular key has one text in each language. You can undo this. These texts are removed:")).
		BindOpen(a.askSingular)
}
