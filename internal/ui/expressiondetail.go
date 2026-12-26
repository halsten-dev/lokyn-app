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

const codeView = "expression-code"

// expressionMode tells what the detail is about.
type expressionMode int

const (
	noExpression expressionMode = iota
	inCode
	goneExpression // It was in the code when it was shown. What is shown is from then.
	storedList     // A stored list whose expression is not in the code.
)

// linkEditor is the selected expression with its list of keys. It belongs to the UI
// thread, except its properties.
type linkEditor struct {
	session *session
	shown   engine.Var
	mode    expressionMode
	detail  workspace.ExpressionDetail // What is on screen. Decisions are about this code.
	stored  engine.Keys                // The list without the user's changes.
	changed bool                       // The code is another than when the user began.
	origin  expressionRow              // The shown one, as it was when it still needed the user.
	edits   map[engine.Var]*linkEdit
	checks  linkChecks
	code    *fluidui.TextView

	suggestions []workspace.LinkSuggestion // As they are on screen.

	is                          *fluidui.Property[expressionMode]
	title, state, places        *fluidui.Property[string]
	notice, why, conflicts      *fluidui.Property[string]
	hint                        *fluidui.Property[string] // What adding a key did.
	rows                        *fluidui.Property[[]linkRow]
	chosen                      *fluidui.Property[linkRow]
	edited, canConfirm          *fluidui.Property[bool]
	canIgnore, canReset, hasAny *fluidui.Property[bool]
	typed                       *fluidui.Property[string]
	ignoreLabel, listTitle      *fluidui.Property[string]
}

func newLinkEditor() linkEditor {
	on, text := fluidui.NewProperty[bool], fluidui.NewProperty[string]
	return linkEditor{edits: map[engine.Var]*linkEdit{}, is: fluidui.NewProperty(noExpression),
		title: text(""), state: text(""), places: text(""), notice: text(""), why: text(""), conflicts: text(""), hint: text(""),
		checks: linkChecks{round: &atomic.Int64{}},
		rows:   fluidui.NewProperty([]linkRow(nil)), chosen: fluidui.NewProperty(linkRow{}),
		edited: on(false), canConfirm: on(false), canIgnore: on(false), canReset: on(false), hasAny: on(false),
		typed: text(""), ignoreLabel: text(""), listTitle: text("")}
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
	if a.filter.Get() != filterExpressions {
		return // It would slow down the other views, and is up to date once it is on the page.
	}
	if s == nil {
		v = ""
	}
	switched := v != d.shown
	if switched {
		_ = ui.CloseCombobox(addKey) // While it still belongs to the one before.
		d.shown, d.mode, d.changed, d.origin = v, noExpression, false, expressionRow{}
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
		case known && now.Fingerprint != d.detail.Fingerprint:
			d.changed = true
		case !known && edit != nil:
			d.changed = edit.changed || now.Fingerprint != edit.shown.Fingerprint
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
		d.mode, d.detail, d.changed = goneExpression, edit.shown, false
	case isStored:
		d.mode, d.stored = storedList, stored.Keys
		d.detail = workspace.ExpressionDetail{ExpressionRow: workspace.ExpressionRow{Var: v, Expression: stored.Expression, File: stored.File},
			Scope: stored.Scope, Keys: stored.Keys, Ignored: stored.Ignored}
	default:
		d.mode = noExpression // The stored list was deleted.
	}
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
	case d.mode == inCode && d.changed && d.isEdited():
		return lokyn.L("The code of this expression has changed in the meantime. You see the new code. Your list is as you left it: compare the two before you confirm.")
	case d.mode == inCode && d.changed:
		return lokyn.L("The code of this expression has changed in the meantime. You see the new code.")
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

func (a *App) expressionPanel() fluidui.Element {
	d := &a.links
	mode := func(modes ...expressionMode) fluidui.Ref[bool] {
		return fluidui.Computed(d.is, func(is expressionMode) bool { return slices.Contains(modes, is) })
	}
	both := func(a, b fluidui.Ref[bool]) fluidui.Ref[bool] {
		return fluidui.Computed2(a, b, func(a, b bool) bool { return a && b })
	}
	small := func(id string, text fluidui.Ref[string]) fluidui.Element {
		return fluidui.Text("").ID(id).BindText(text).Muted().FontSize(13).Fluid().BindVisible(filled(text))
	}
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
		small("links-hint", d.hint),
		a.linkList(),
		fluidui.FlexColumn().ID(suggestionBox).Fluid(),
		fluidui.Text("").ID("links-conflicts").BindText(d.conflicts).Tone(fluidui.ToneDestructive).FontSize(13).Fluid().
			BindVisible(filled(d.conflicts)),
		small("links-why", d.why),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Confirm list")).ID(confirmButton).BindEnabled(d.canConfirm).OnClick(a.confirmLinks).
				BindVisible(mode(inCode)),
			fluidui.Button(lokyn.L("Discard changes")).ID("links-cancel").Variant(fluidui.Outline).OnClick(a.discardLinks).
				BindVisible(d.edited),
			fluidui.Button("").ID("links-ignore").BindText(d.ignoreLabel).Variant(fluidui.Outline).BindEnabled(d.canIgnore).
				OnClick(a.ignoreExpression).BindVisible(both(mode(inCode), filled(d.ignoreLabel))),
			fluidui.Button(lokyn.L("Reset")).ID("links-reset").Variant(fluidui.Outline).BindEnabled(d.canReset).
				WithTooltip(lokyn.L("Forget this decision and its list. You can undo this.")).
				OnClick(a.resetExpression).BindVisible(both(mode(inCode), d.hasAny)),
			fluidui.Button(lokyn.L("Delete this list")).ID("links-delete").Variant(fluidui.Outline).
				WithTooltip(lokyn.L("You can undo this.")).OnClick(a.deleteStoredList).BindVisible(mode(storedList)),
			fluidui.Button(lokyn.L("Next open expression")).ID(nextExpressionButton).Variant(fluidui.Ghost).
				WithTooltip(withShortcut(lokyn.L("Go to the next expression that needs a decision"), shortcut("Enter"))).
				OnClick(a.nextExpression),
		).Gap(8).Wrap(),
		fluidui.Text(lokyn.L("Ignore an expression if its texts need no translation. The program may then show texts that the app does not know about, and keys used only here count as unused. You can undo this.")).
			ID("ignore-help").Muted().FontSize(13).Fluid().BindVisible(both(mode(inCode), filled(d.ignoreLabel))),
	).Gap(8).Grow(1).Basis(fluidui.Px(340)).MinWidth(fluidui.Px(0))

	return fluidui.FlexColumn(
		fluidui.FlexColumn(
			fluidui.Text(lokyn.L("What are these expressions?")).Weight(600),
			fluidui.Text(lokyn.L("Most texts have a fixed key in the code, as in lokyn.L(\"Save\"). In lokyn.L(status) the program chooses the key while it runs. The app cannot know the keys then, so you list them: every key that the expression can stand for. If one is missing, its text stays untranslated in your program.")),
			fluidui.Text(lokyn.L("Select an expression in the list. Nothing is linked before you confirm it.")).Muted(),
		).ID("no-expression").Gap(8).Fluid().BindVisible(mode(noExpression)),
		fluidui.ScrollArea(fluidui.FlexColumn(
			fluidui.Text("").ID("expression-title").BindText(d.title).Weight(600).FontSize(16).
				WithFontFamily(fluidui.MonospaceFont).Fluid(),
			small("expression-places", d.places),
			fluidui.Text("").ID("expression-state").BindText(d.state).Fluid().BindVisible(filled(d.state)),
			notice("expression-notice", fluidui.ToneWarning, d.notice).Fluid(),
			fluidui.FlexRow(left, right).GapXY(12, 20).Wrap().Align(fluidui.AlignStart).Fluid(),
		).Gap(10).Fluid().Padding(0, 12, 8, 4)).ID("expression-scroll").Fill().
			BindVisible(mode(inCode, goneExpression, storedList)),
	).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)).Height(fluidui.Percent(100))
}
