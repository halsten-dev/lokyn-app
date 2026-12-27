package ui

import (
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/syntax"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	codeView       = "expression-code"
	expressionPart = "expression-panel"
)

// expressionMode tells what the detail is about.
type expressionMode int

const (
	noExpression expressionMode = iota
	inCode
	goneExpression // It was in the code when it was shown. What is shown is from then.
	storedList     // A stored list whose expression is not in the code.
)

// whatChanged tells what is not as it was when the user began. The later ones count more.
type whatChanged int

const (
	nothingChanged  whatChanged = iota
	decisionChanged             // The stored list or status.
	codeChanged
)

// decisionBase is everything that a decision is based on, and whether it is possible.
type decisionBase struct {
	session  *session
	v        engine.Var
	token    string
	mode     expressionMode
	typed    string
	choosing bool // The choices cover a part of it.
	can      [4]bool
	keys     engine.Keys
	rows     []linkRow
}

func (d *linkEditor) base() decisionBase {
	return decisionBase{d.session, d.shown, d.detail.Token, d.mode, d.typedText(), d.choosing,
		[4]bool{d.canConfirm.Get(), d.edited.Get(), d.canIgnore.Get(), d.canReset.Get()}, d.keys(), d.rows.Get()}
}

func (b decisionBase) equal(c decisionBase) bool {
	return b.session == c.session && b.v == c.v && b.token == c.token && b.mode == c.mode && b.typed == c.typed &&
		b.choosing == c.choosing && b.can == c.can && slices.Equal(b.keys, c.keys) && slices.Equal(b.rows, c.rows)
}

// drawnBase is what the last frame showed. The rest of linkEditor can be ahead of it: a
// decision that was refused has loaded the new code, which nobody has seen yet.
type drawnBase struct {
	onScreen
	base decisionBase
}

func (d *linkEditor) isDrawn() bool { return d.drawn.base.equal(d.base()) }

func (a *App) noteDrawn(ui *fluidui.UI, w *fluidui.Widget) {
	d := &a.links
	base := d.base()
	d.drawn.drawn(a, ui, w, d.drawn.base.equal(base))
	d.drawn.base = base
}

// The two places for the buttons.
const (
	decideInside = "decide-inside"
	decideBelow  = "decide-below"
)

// isLow tells whether the window has no room for buttons that do not scroll.
func isLow(ui *fluidui.UI) bool { return ui.Viewport.H < 560 }

// linkEditor is the selected expression with its list of keys. It belongs to the UI
// thread, except its properties.
type linkEditor struct {
	session *session
	shown   engine.Var
	mode    expressionMode
	detail  workspace.ExpressionDetail // What is on screen. Decisions are about this code.
	stored  engine.Keys                // The list without the user's changes.
	changed whatChanged
	origin  expressionRow // The shown one, as it was when it still needed the user.
	edits   map[engine.Var]*linkEdit
	checks  linkChecks
	code    *fluidui.TextView

	suggestions  []workspace.LinkSuggestion // As they are on screen.
	suggestedFor string                     // The text of the expression that they were shown for.
	drawn        drawnBase
	choosing     bool         // The choices of the field are open.
	choices      fluidui.Rect // Where they are, or were last.
	field        fieldText
	isInside     bool // The buttons scroll with the rest.

	is                     *fluidui.Property[expressionMode]
	title, state, places   *fluidui.Property[string]
	notice, why, conflicts *fluidui.Property[string]
	hint                   *fluidui.Property[string] // What adding a key did.
	rows                   *fluidui.Property[[]linkRow]
	chosen                 *fluidui.Property[linkRow]
	edited, canConfirm     *fluidui.Property[bool]
	canIgnore, canReset    *fluidui.Property[bool]
	typed                  *fluidui.Property[string]
	listTitle              *fluidui.Property[string]
}

func newLinkEditor() linkEditor {
	on, text := fluidui.NewProperty[bool], fluidui.NewProperty[string]
	return linkEditor{edits: map[engine.Var]*linkEdit{}, is: fluidui.NewProperty(noExpression),
		title: text(""), state: text(""), places: text(""), notice: text(""), why: text(""), conflicts: text(""), hint: text(""),
		checks: linkChecks{round: &atomic.Int64{}},
		rows:   fluidui.NewProperty([]linkRow(nil)), chosen: fluidui.NewProperty(linkRow{}),
		edited: on(false), canConfirm: on(false), canIgnore: on(false), canReset: on(false),
		typed: text(""), listTitle: text("")}
}

// showExpression shows the current state of the selected expression. It never changes a
// list that the user has changed. It runs on the UI thread.
func (a *App) showExpression(ui *fluidui.UI) {
	d, s, v := &a.links, a.current(), a.expression.Get()
	if s != d.session {
		d.session, d.shown, d.mode, d.edits = s, "", noExpression, map[engine.Var]*linkEdit{}
		d.is.Set(noExpression)
		a.publishEdits()
	}
	if s != nil {
		a.dropEqualEdits()
	}
	if a.filter.Get() != filterExpressions {
		return // It would slow down the other views, and is up to date once it is on the page.
	}
	if s == nil {
		v = ""
	}
	switched := v != d.shown
	if switched {
		_ = ui.CloseCombobox(addKey) // While it still belongs to the one before.
		d.shown, d.mode, d.changed, d.origin = v, noExpression, nothingChanged, expressionRow{}
		d.hint.Set("")
	}
	a.loadExpression(v)
	if d.mode == noExpression && v != "" {
		a.expression.Set("")
		d.shown = ""
	}
	if switched {
		_ = ui.SetComboboxQuery(addKey, d.typedText())
		a.typeKey(d.typedText()) // The choices are for this expression, also if the text is the same.
		d.checks.focused = false
	}
	d.is.Set(d.mode)
	if d.mode == noExpression {
		return
	}
	d.title.Set(d.detail.Expression)
	d.state.Set(d.stateText())
	d.places.Set(d.placesText())
	d.notice.Set(d.noticeText())
	d.showCode()
	a.showLinks(ui)
}

// loadExpression reads the selected expression.
func (a *App) loadExpression(v engine.Var) {
	d := &a.links
	if v == "" {
		d.mode = noExpression
		return
	}
	edit := d.edits[v]
	stored, isStored := d.inactive(v)
	if now, ok := d.session.ws.Expression(v); ok {
		known := d.mode == inCode || d.mode == goneExpression
		switch {
		case known:
			// Without an edit the decision was the user's own, or its state says it all.
			if what := compareShown(d.detail, now); what == codeChanged || edit != nil {
				d.changed = max(d.changed, what)
			}
		case edit != nil:
			d.changed = max(edit.changed, compareShown(edit.shown, now))
		}
		d.mode, d.detail, d.stored = inCode, now, now.Keys
		if row := (expressionRow{ExpressionRow: now.ExpressionRow}); row.open() {
			d.origin = row
		}
		if edit != nil {
			edit.shown, edit.changed = now, d.changed
			a.publishEdits()
		}
		return
	}
	switch {
	case d.mode == inCode || d.mode == goneExpression:
		d.mode = goneExpression
	case edit != nil:
		d.mode, d.detail, d.changed = goneExpression, edit.shown, nothingChanged
	case isStored:
		d.mode, d.stored = storedList, stored.Keys
		d.detail = workspace.ExpressionDetail{ExpressionRow: workspace.ExpressionRow{Var: v, Expression: stored.Expression, File: stored.File},
			Scope: stored.Scope, Keys: stored.Keys, Ignored: stored.Ignored}
	default:
		d.mode = noExpression // The stored list was deleted.
	}
}

// compareShown tells what the user would see of the difference.
func compareShown(before, now workspace.ExpressionDetail) whatChanged {
	switch {
	case before.Code != now.Code:
		return codeChanged
	case before.Token != now.Token:
		return decisionChanged
	}
	return nothingChanged
}

// inactive returns the stored list of an expression that is not in the code.
func (d *linkEditor) inactive(v engine.Var) (workspace.InactiveLink, bool) {
	all := d.session.ws.InactiveLinks()
	if i := slices.IndexFunc(all, func(l workspace.InactiveLink) bool { return l.Var == v }); i >= 0 {
		return all[i], true
	}
	return workspace.InactiveLink{}, false
}

func (d *linkEditor) stateText() string {
	e := d.detail
	switch {
	case d.mode == goneExpression:
		return ""
	case d.mode == storedList && e.File == "":
		return lokyn.L("A list from the older command-line tool, for every expression with this text. It counts for nothing. Expressions that it may be for show it as a suggestion.")
	case d.mode == storedList:
		return lokyn.L("This expression is not in the code any more. Its list is kept in case it comes back, but the keys do not count as used.")
	case e.Status == engine.VariableUnresolved:
		return lokyn.L("The program chooses this key while it runs. List every key that it can be, and confirm the list.")
	case e.Status == engine.VariableReview && !e.Recorded:
		return lokyn.L("To review: the app does not know for which code this decision was made, for example because it is from the command-line tool. Compare it with the code, then confirm or correct it.")
	case e.Status == engine.VariableReview && e.Ignored:
		return lokyn.L("To review: the code has changed since you chose to ignore this expression. Look at it, then ignore it again or list its keys.")
	case e.Status == engine.VariableReview:
		return lokyn.L("To review: the code has changed since you confirmed this list. Compare the two, then confirm the list or correct it.")
	case e.Status == engine.VariableIgnored && len(e.Keys) > 0:
		return lokyn.L("Ignored: the program may show texts here that the app does not know about. The keys below are kept, but do not count as used.")
	case e.Status == engine.VariableIgnored:
		return lokyn.L("Ignored: the program may show texts here that the app does not know about.")
	}
	return lokyn.L("Linked: this expression stands for the keys below, and they count as used.")
}

func (d *linkEditor) placesText() string {
	e := d.detail
	if e.File == "" {
		return ""
	}
	parts := []string{place(e.File, e.Line)}
	if n := len(e.Snippets); n > 1 {
		parts[0] = fmt.Sprintf(lokyn.P("%s, used %d times", n), e.File, n)
	}
	if scope := scopeText(e.Scope); scope != "" {
		parts = append(parts, fmt.Sprintf(lokyn.L("in %s"), scope))
	}
	if d.mode != storedList {
		parts = append(parts, d.typeText())
	}
	return strings.Join(parts, " · ")
}

func (d *linkEditor) typeText() string {
	var one, many bool
	for _, s := range d.detail.Snippets {
		one, many = one || !s.Location.Plural, many || s.Location.Plural
	}
	switch {
	case one && many:
		return lokyn.L("used as singular and as plural")
	case d.detail.Plural:
		return lokyn.L("plural")
	}
	return lokyn.L("singular")
}

// noticeText tells what happened to the code while the user was at it.
func (d *linkEditor) noticeText() string {
	switch {
	case d.mode == goneExpression && d.isEdited():
		return lokyn.L("This expression is not in the code any more, so your changes cannot be confirmed. They stay here until you discard them.")
	case d.mode == goneExpression:
		return lokyn.L("This expression is not in the code any more. You see what it was before.")
	case d.mode == inCode && d.changed == codeChanged && d.isEdited():
		return lokyn.L("The code shown here is different now: it was changed, or another expression has taken this place. Your list is as you left it. Compare the two before you confirm.")
	case d.mode == inCode && d.changed == codeChanged:
		return lokyn.L("The code shown here is different now: it was changed, or another expression has taken this place.")
	case d.mode == inCode && d.changed == decisionChanged && d.isEdited():
		return lokyn.L("The stored decision was changed in the meantime, for example by Undo. Your list is as you left it.")
	}
	return ""
}

func (d *linkEditor) showCode() {
	if d.code == nil {
		return
	}
	text := codeText(d.detail.Snippets, d.detail.Expression)
	_ = d.code.SetLanguage(syntax.ForFilename(d.detail.File))
	if text != d.code.Text() {
		_ = d.code.SetText(text) // This scrolls to the start.
	}
}

// expressionIs tells whether the page is in one of these modes.
func (a *App) expressionIs(modes ...expressionMode) fluidui.Ref[bool] {
	return fluidui.Computed(a.links.is, func(is expressionMode) bool { return slices.Contains(modes, is) })
}

func smallText(id string, text fluidui.Ref[string]) fluidui.Element {
	return fluidui.Text("").ID(id).BindText(text).Muted().FontSize(13).Fluid().BindVisible(filled(text))
}

func (a *App) expressionPanel() fluidui.Element {
	d := &a.links
	mode, small := a.expressionIs, smallText
	code := fluidui.NewTextView(fluidui.TextViewOptions{}).ID(codeView).Into(&d.code).
		AccessibleName(lokyn.L("The code around the expression")).Fluid().NoShrink().Height(fluidui.Px(120)).
		Background(fluidui.Solid(fluidui.ColorMuted)).Radius(8).
		WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
			const scrollbar = 12
			w.Flex.Height = fluidui.Px(min(w.ContentHeight+scrollbar, max(140, ui.Viewport.H*0.29)))
		}).BindVisible(mode(inCode, goneExpression))

	left := fluidui.FlexColumn(code).Grow(1).Basis(fluidui.Px(380)).MinWidth(fluidui.Px(0))
	right := fluidui.FlexColumn(
		fluidui.Text("").ID("links-title").BindText(d.listTitle).Weight(600),
		a.addKeyRow().BindVisible(mode(inCode)),
		fluidui.FlexColumn().ID(suggestionBox).Fluid(), // Above the list, which can grow.
		a.linkList(),
		fluidui.Text("").ID("links-conflicts").BindText(d.conflicts).Tone(fluidui.ToneDestructive).FontSize(13).Fluid().
			BindVisible(filled(d.conflicts)),
		fluidui.Text(lokyn.L("Ignore an expression if its texts need no translation. The program may then show texts that the app does not know about, and keys used only here count as unused. You can undo this.")).
			ID("ignore-help").Muted().FontSize(13).Fluid().BindVisible(mode(inCode)),
	).Gap(8).Grow(1).Basis(fluidui.Px(340)).MinWidth(fluidui.Px(0))

	return fluidui.FlexColumn(
		fluidui.ScrollArea(fluidui.FlexColumn(
			fluidui.Text(lokyn.L("What are these expressions?")).Weight(600),
			fluidui.Text(lokyn.L("Most texts have a fixed key in the code, as in lokyn.L(\"Save\"). In lokyn.L(status) the program chooses the key while it runs. The app cannot know the keys then, so you list them: every key that the expression can stand for. If one is missing, its text stays untranslated in your program.")),
			fluidui.Text(lokyn.L("Select an expression in the list. An expression is undecided until you confirm its list or ignore it.")).Muted(),
		).Gap(8).Fluid().Padding(0, 12, 8, 0)).ID("no-expression").Fluid().
			Grow(1).Basis(fluidui.Px(0)).MinHeight(fluidui.Px(0)).BindVisible(mode(noExpression)),
		fluidui.ScrollArea(fluidui.FlexColumn(
			fluidui.Text("").ID("expression-title").BindText(d.title).Weight(600).FontSize(16).
				WithFontFamily(fluidui.MonospaceFont).Fluid(),
			small("expression-places", d.places),
			fluidui.Text("").ID("expression-state").BindText(d.state).Fluid().BindVisible(filled(d.state)),
			notice("expression-notice", fluidui.ToneWarning, d.notice).Fluid(),
			fluidui.FlexRow(left, right).GapXY(12, 20).Wrap().Align(fluidui.AlignStart).Fluid(),
			fluidui.FlexColumn().ID(decideInside).Fluid(),
		).Gap(10).Fluid().Padding(0, 12, 8, 4)).ID("expression-scroll").Fluid().
			Grow(1).Basis(fluidui.Px(0)).MinHeight(fluidui.Px(0)).BindVisible(mode(inCode, goneExpression, storedList)),
		fluidui.FlexColumn(a.decideBar(false)).ID(decideBelow).Fluid().NoShrink().BindVisible(mode(inCode, goneExpression, storedList)),
	).ID(expressionPart).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)).Height(fluidui.Percent(100)).
		WithBeforeLayout(func(ui *fluidui.UI, _ *fluidui.Widget) {
			if isLow(ui) != d.isInside {
				a.post(a.placeDecideBar)
			}
		})
}

// decideBar has the buttons for the decision. None of them is ever hidden while the others
// can be used. So none can take the place of another one that was just clicked. The texts
// that come and go are on the side where they move no button: above them at the bottom of
// the page, and below them inside the part that scrolls.
func (a *App) decideBar(inside bool) fluidui.Element {
	d := &a.links
	inUse := a.expressionIs(inCode, goneExpression)
	button := func(id, label string, variant fluidui.Variant, do func()) fluidui.Element {
		return fluidui.Button(label).ID(id).Variant(variant).Small().OnClick(do)
	}
	texts := fluidui.FlexColumn(
		smallText("links-hint", d.hint),
		smallText("links-why", d.why),
	).Gap(6).Fluid()
	buttons := fluidui.FlexColumn(
		fluidui.FlexRow(
			button(confirmButton, lokyn.L("Confirm list"), fluidui.Default, a.decision(a.confirmLinks)).BindEnabled(d.canConfirm).BindVisible(inUse),
			button("links-cancel", lokyn.L("Discard changes"), fluidui.Outline, a.decision(a.discardLinks)).BindEnabled(d.edited).BindVisible(inUse),
			button("links-ignore", lokyn.L("Ignore"), fluidui.Outline, a.decision(a.ignoreExpression)).BindEnabled(d.canIgnore).BindVisible(inUse),
			button("links-reset", lokyn.L("Reset"), fluidui.Outline, a.decision(a.resetExpression)).BindEnabled(d.canReset).BindVisible(inUse),
			button("links-delete", lokyn.L("Delete this list"), fluidui.Outline, a.decision(a.deleteStoredList)).BindVisible(a.expressionIs(storedList)).
				WithTooltip(lokyn.L("You can undo this.")),
			button(nextExpressionButton, lokyn.L("Next undecided expression"), fluidui.Ghost, a.nextExpression).
				WithTooltip(withShortcut(lokyn.L("Go to the next undecided expression"), shortcut("Enter"))),
		).Gap(6).Wrap(),
		fluidui.Text(lokyn.L("Reset drops the confirmed list and the decision. You can undo this.")).ID("reset-help").
			Muted().FontSize(12).Fluid().BindVisible(inUse),
	).Gap(6).Fluid()
	parts, side := []fluidui.Element{texts, buttons}, 12.
	if inside {
		parts, side = []fluidui.Element{buttons, texts}, 0
	}
	return fluidui.FlexColumn(parts...).ID("links-decide").Gap(6).Fluid().NoShrink().Padding(8, side, 0, side/3).
		WithBeforeLayout(a.noteDrawn)
}

// placeDecideBar puts the buttons where the height of the window wants them.
func (a *App) placeDecideBar(ui *fluidui.UI) {
	d, low := &a.links, isLow(ui)
	if low == d.isInside {
		return
	}
	place, focused := decideBelow, ui.Focused()
	if low {
		place = decideInside
	}
	ui.Remove("links-decide")
	if err := ui.AddChildTree(place, a.decideBar(low)); err != nil {
		a.fail(err)
		return
	}
	d.isInside = low
	if focused != ui.Focused() {
		a.post(func(ui *fluidui.UI) { ui.RestoreFocus(focused) })
	}
}
