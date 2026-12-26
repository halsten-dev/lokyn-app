package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	confirmButton        = "links-confirm"
	nextExpressionButton = "next-expression"
	linkListID           = "links"
)

// linkEdit is what the user changed in the list of an expression and has not confirmed.
// It stays while they look at other expressions and keys, until they confirm or discard
// it, or leave the project after a question.
type linkEdit struct {
	keys  engine.Keys
	typed string // What is in the field and not in the list yet.
	// shown is the expression as the user last saw it, and changed that its code is not
	// the one that they began with.
	shown   workspace.ExpressionDetail
	changed whatChanged
}

// linkRow is a row in the list of keys: a key, or below it an existing key that can be
// taken instead.
type linkRow struct {
	Key       engine.Key
	Similar   engine.Key
	IsSimilar bool
	Is        bool   // Unlike the zero value.
	State     string // In words.
	Exists    bool
	Conflict  bool
	Fixed     bool // It cannot be changed.
}

func (r linkRow) ID() string {
	switch {
	case !r.Is:
		return ""
	case r.IsSimilar:
		return fmt.Sprintf("~%d:%s%s", len(r.Key), r.Key, r.Similar)
	}
	return "=" + string(r.Key)
}

func (r linkRow) String() string {
	if r.IsSimilar {
		return oneLine(string(r.Similar))
	}
	return oneLine(string(r.Key))
}

func (d *linkEditor) edit() *linkEdit { return d.edits[d.shown] }

// keys returns the list as the user sees it. It must not be changed.
func (d *linkEditor) keys() engine.Keys {
	if e := d.edit(); e != nil {
		return e.keys
	}
	return d.stored
}

func (d *linkEditor) typedText() string {
	if e := d.edit(); e != nil {
		return e.typed
	}
	return ""
}

func (d *linkEditor) isEdited() bool { return d.edit() != nil }

// change replaces what the user has entered for the shown expression. If that is what is
// stored, there is no edit any more.
func (a *App) change(keys engine.Keys, typed string) {
	d := &a.links
	if d.mode != inCode {
		return
	}
	if strings.TrimSpace(typed) == "" {
		typed = ""
	}
	if typed == "" && sameKeys(keys, d.stored) {
		delete(d.edits, d.shown)
	} else {
		d.edits[d.shown] = &linkEdit{keys: keys, typed: typed, shown: d.detail, changed: d.changed}
	}
	d.typed.Set(typed)
	a.publishEdits()
}

// shownStays returns a function that tells whether the same is still on screen: the
// expression, its code and its stored list.
func (a *App) shownStays() func() bool {
	d := &a.links
	session, shown, token := d.session, d.shown, d.detail.Token
	return func() bool {
		return session != nil && a.current() == session && d.session == session && d.shown == shown && d.detail.Token == token
	}
}

// aboutShown makes a handler that runs do on the UI thread a moment later, unless something
// else is on screen by then: do is about what the user saw.
func (a *App) aboutShown(do func(ui *fluidui.UI)) func() {
	return func() {
		same := a.shownStays()
		a.post(func(ui *fluidui.UI) {
			if same() {
				do(ui)
			}
		})
	}
}

// dropEqualEdits forgets the edits that are what is stored by now, for example after an undo.
func (a *App) dropEqualEdits() {
	d, dropped := &a.links, false
	for v, e := range d.edits {
		if now, ok := d.session.ws.Expression(v); ok && e.typed == "" && sameKeys(e.keys, now.Keys) {
			delete(d.edits, v)
			dropped = true
		}
	}
	if dropped {
		a.publishEdits()
	}
}

func sameKeys(a, b engine.Keys) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// publishEdits tells the list, and whoever leaves the project, which lists have changes.
func (a *App) publishEdits() {
	d := &a.links
	next := unconfirmedLists{rows: make(map[engine.Var]workspace.ExpressionRow, len(d.edits))}
	if d.session != nil {
		next.session = d.session.id
	}
	for v, e := range d.edits {
		next.rows[v] = e.shown.ExpressionRow
	}
	before := a.unconfirmed.Get()
	a.unconfirmed.Set(next)
	if s := d.session; s != nil && !sameSet(before.in(s), next.rows) {
		s.touch()
	}
}

func sameSet(a, b map[engine.Var]workspace.ExpressionRow) bool {
	for v := range a {
		if _, ok := b[v]; !ok {
			return false
		}
	}
	return len(a) == len(b)
}

// addKeys puts keys at the end of the list and tells what it did.
func (a *App) addKeys(ui *fluidui.UI, added []engine.Key, typed string) {
	d := &a.links
	keys := slices.Clone(d.keys())
	twice := 0
	for _, key := range added {
		if slices.Contains(keys, key) {
			twice++
			continue
		}
		keys = append(keys, key)
	}
	n := len(added) - twice
	var hint string
	switch {
	case n == 0 && twice == 1:
		hint = fmt.Sprintf(lokyn.L(`"%s" is in the list already.`), oneLine(string(added[0])))
	case n == 0:
		hint = lokyn.L("All these keys are in the list already.")
	case twice > 0:
		hint = fmt.Sprintf(lokyn.P("%d keys were added.", n), n) + " " +
			fmt.Sprintf(lokyn.P("%d were in the list already.", twice), twice)
	case n == 1:
		hint = fmt.Sprintf(lokyn.L(`"%s" was added. Confirm the list when it is complete.`), oneLine(string(added[0])))
	default:
		hint = fmt.Sprintf(lokyn.P("%d keys were added. Confirm the list when it is complete.", n), n)
	}
	a.change(keys, typed)
	d.hint.Set(hint)
	ui.Announce(hint)
	a.showExpression(ui)
	if len(added) > 0 { // The list scrolls to it.
		key := added[len(added)-1]
		rows := d.rows.Get()
		if i := slices.IndexFunc(rows, func(r linkRow) bool { return r.Key == key && !r.IsSimilar }); i >= 0 {
			d.chosen.Set(rows[i])
		}
	}
}

// removeKey takes a key out of the list, and puts another one in its place if there is one.
func (a *App) removeKey(ui *fluidui.UI, key engine.Key, instead ...engine.Key) {
	d := &a.links
	at := slices.Index(d.keys(), key)
	if at < 0 || d.mode != inCode {
		return
	}
	row := slices.IndexFunc(d.rows.Get(), func(r linkRow) bool { return r.Key == key })
	inList := strings.HasPrefix(ui.Focused(), linkListID+":")
	keys := slices.Delete(slices.Clone(d.keys()), at, at+1)
	for _, other := range instead {
		if !slices.Contains(keys, other) {
			keys = slices.Insert(keys, at, other)
		}
	}
	a.change(keys, d.typedText())
	d.hint.Set("")
	a.showExpression(ui)
	if !inList {
		return
	}
	// The list moves the focus to the row that takes the place of this one, as long as it
	// still has the focus then. Only the choice is left to do.
	if rows := d.rows.Get(); len(rows) > 0 {
		d.chosen.Set(rows[min(row, len(rows)-1)])
	} else {
		a.post(func(ui *fluidui.UI) { ui.RestoreFocus(addKeyInput) })
	}
}

// showLinks shows the list of keys, what each key means, and what can be done now.
func (a *App) showLinks(ui *fluidui.UI) {
	d := &a.links
	keys, edited, fixed := d.keys(), d.isEdited(), d.mode != inCode
	checked := fixed || a.checkLinks(ui)

	a.showSuggestions(ui)
	var rows []linkRow
	var conflicts []string
	for _, key := range keys {
		r := linkRow{Key: key, Is: true, Fixed: fixed}
		c, known := d.checks.known[key]
		switch {
		case fixed:
		case !known:
			r.State = lokyn.L("checking…")
		default:
			r.State, r.Exists, r.Conflict = c.state(), !c.WillBeCreated, c.Conflict != ""
			if r.Conflict {
				conflicts = append(conflicts, fmt.Sprintf(`"%s": %s`, oneLine(string(key)), c.Conflict))
			}
		}
		rows = append(rows, r)
		if fixed || !known {
			continue
		}
		for _, similar := range c.Similar {
			if !slices.Contains(keys, similar) {
				rows = append(rows, linkRow{Key: key, Similar: similar, IsSimilar: true, Is: true, Exists: true})
			}
		}
	}
	if !slices.Equal(rows, d.rows.Get()) {
		d.rows.Set(rows)
	}
	const most = 3
	if rest := len(conflicts) - most; rest > 0 {
		conflicts = append(conflicts[:most], fmt.Sprintf(lokyn.P("and %d more", rest), rest))
	}
	d.conflicts.Set(strings.Join(conflicts, "\n"))
	d.listTitle.Set(fmt.Sprintf(lokyn.P("Keys it can stand for (%d)", len(keys)), len(keys)))
	d.edited.Set(edited)
	d.typed.Set(d.typedText())

	why, can := "", false
	switch status := d.detail.Status; {
	case fixed && d.typedText() != "":
		why = fmt.Sprintf(lokyn.L(`You had typed "%s", but not added it.`), d.typedText())
	case fixed:
	case d.typedText() != "":
		why = fmt.Sprintf(lokyn.L(`"%s" is in the field, but not in the list yet. Add it, or clear the field.`), d.typedText())
	case len(keys) == 0:
		why = lokyn.L("Add at least one key to confirm the list. If the expression needs none, ignore it.")
	case len(conflicts) > 0:
		why = lokyn.L("The list cannot be confirmed as long as a key does not fit. Take another key, or change the type of the key.")
	case !checked:
		why = lokyn.L("The keys are being checked…")
	case !edited && status == engine.VariableLinked:
		why = lokyn.L("This list is confirmed.")
	case edited:
		why, can = lokyn.L("Your changes do not count before you confirm the list."), true
	case status == engine.VariableIgnored:
		why, can = lokyn.L("If you confirm the list, its keys count as used again."), true
	default:
		why, can = lokyn.L("Confirm the list if it is complete and still right."), true
	}
	d.why.Set(why)
	a.enableConfirm(ui, can)
	// Both would leave the user's changes in the dark.
	d.canIgnore.Set(!fixed && !edited && d.detail.Status != engine.VariableIgnored)
	d.canReset.Set(!fixed && !edited && d.detail.Status != engine.VariableUnresolved)
}

// enableConfirm keeps the focus on the button if it is only disabled for a moment.
func (a *App) enableConfirm(ui *fluidui.UI, can bool) {
	d := &a.links
	if ui.Focused() == confirmButton && !can {
		d.checks.focused = true
	}
	d.canConfirm.Set(can)
	if can && d.checks.focused {
		d.checks.focused = false
		a.post(func(ui *fluidui.UI) {
			if ui.Focused() == "" {
				ui.RestoreFocus(confirmButton)
			}
		})
	}
}

// decisionButtons are those that need a.decision, besides the ones of suggestions.
var decisionButtons = []string{confirmButton, "links-cancel", "links-ignore", "links-reset", "links-delete"}

func isDecision(id string) bool {
	return slices.Contains(decisionButtons, id) || strings.HasPrefix(id, "suggestion-") && strings.HasSuffix(id, "-ignore")
}

// decision makes the handler of a button that decides something. It counts only if
// everything that it is based on was on screen for a while before the press began.
func (a *App) decision(do func()) func() {
	d := &a.links
	return func() {
		if d.drawn.wasSeen(a) && d.isDrawn() {
			do()
			return
		}
		d.tellTooEarly(a)
	}
}

func (d *linkEditor) tellTooEarly(a *App) {
	d.hint.Set(tooEarly())
	if ui := a.ui.Load(); ui != nil {
		ui.Announce(tooEarly())
	}
}

// confirmLinks links the expression to the list on screen. Only the button calls it.
func (a *App) confirmLinks() {
	a.decideShown(func(ui *fluidui.UI, d *linkEditor) (bool, error) {
		if !d.checks.current(a) {
			// The project has changed since the keys were checked. What the user saw
			// counts only if it is still the same.
			token, rows := d.detail.Token, d.rows.Get()
			a.showExpression(ui)
			if d.mode != inCode || d.detail.Token != token || !slices.Equal(rows, d.rows.Get()) {
				return false, workspace.ErrExpressionChanged
			}
		}
		if !d.canConfirm.Get() {
			return false, nil
		}
		return true, d.session.ws.Link(d.shown, d.detail.Token, slices.Clone(d.keys()))
	}, lokyn.L("The list is confirmed."))
}

func (a *App) ignoreExpression() {
	a.decideShown(func(_ *fluidui.UI, d *linkEditor) (bool, error) {
		if d.isEdited() {
			return false, nil
		}
		return true, d.session.ws.Ignore(d.shown, d.detail.Token)
	}, lokyn.L("The expression is ignored."))
}

func (a *App) resetExpression() {
	a.decideShown(func(_ *fluidui.UI, d *linkEditor) (bool, error) {
		if d.isEdited() {
			return false, nil
		}
		return true, d.session.ws.Reset(d.shown, d.detail.Token)
	}, lokyn.L("The decision was reset."))
}

// decideShown runs a decision about the code that is on screen. If the workspace refuses
// it because there is other code by now, the user sees that code and has to decide again.
// decide reports whether there was anything to decide.
func (a *App) decideShown(decide func(*fluidui.UI, *linkEditor) (bool, error), done string) {
	d, ui := &a.links, a.ui.Load()
	if ui == nil || d.mode != inCode || d.session == nil || d.session != a.current() || !d.isDrawn() {
		return
	}
	a.problem.Set("")
	decided, err := decide(ui, d)
	if err != nil {
		a.showExpression(ui)
		if errors.Is(err, workspace.ErrExpressionChanged) || errors.Is(err, workspace.ErrUnknownExpression) {
			text := d.notice.Get()
			if text == "" {
				text = lokyn.L("This was changed in the meantime, so nothing was decided. Look at it, then decide again.")
				d.hint.Set(text)
			}
			ui.Announce(text)
		} else {
			a.fail(err)
		}
		return
	}
	if !decided {
		return
	}
	delete(d.edits, d.shown)
	d.changed = nothingChanged
	a.publishEdits()
	a.showExpression(ui)
	d.checks.focused = false
	d.hint.Set(done)
	ui.Announce(done)
	a.post(func(ui *fluidui.UI) { ui.RestoreFocus(nextExpressionButton) })
}

// discardLinks gives up what the user has not confirmed.
func (a *App) discardLinks() {
	d := &a.links
	seen := d.edit()
	a.aboutShown(func(ui *fluidui.UI) {
		if seen == nil || d.edit() != seen {
			return
		}
		delete(d.edits, d.shown)
		d.hint.Set("")
		a.publishEdits()
		_ = ui.CloseCombobox(addKey)
		_ = ui.SetComboboxQuery(addKey, "")
		if d.mode == goneExpression {
			d.mode = noExpression // Its stored list is shown, if it has one.
		}
		a.showExpression(ui)
		a.typeKey("")
		a.post(func(ui *fluidui.UI) { ui.RestoreFocus(addKeyInput) })
	})()
}

func (a *App) deleteStoredList() {
	d := &a.links
	if d.mode != storedList || d.session == nil {
		return
	}
	if now, ok := d.inactive(d.shown); !ok || !slices.Equal(now.Keys, d.stored) {
		a.post(a.showExpression) // It is another list by now.
		return
	}
	if err := d.session.ws.DeleteInactiveLink(d.shown); err != nil {
		a.fail(err)
	}
}

func (a *App) linkList() fluidui.Element {
	d := &a.links
	list := fluidui.List(d.rows, a.linkRowElement).ID(linkListID).Key(linkRow.ID).Select(d.chosen).
		AccessibleName(lokyn.L("Keys it can stand for"))
	list = onRowKey(list, fluidui.KeyDelete, func(_ *fluidui.UI, row int) {
		if a.isHeld() {
			return
		}
		if rows := d.rows.Get(); row < len(rows) && !rows[row].IsSimilar && !rows[row].Fixed {
			a.aboutShown(func(ui *fluidui.UI) { a.removeKey(ui, rows[row].Key) })()
		}
	})
	fit := func(ui *fluidui.UI, w *fluidui.Widget) {
		_, height := slotOf(ui, linkListID, 0)
		w.Flex.Height = fluidui.Px(min(max(height, 30)*float64(len(d.rows.Get())), max(120, ui.Viewport.H*0.34)))
	}
	some := fluidui.Computed(d.rows, func(rows []linkRow) bool { return len(rows) > 0 })
	// A row can cut a long key, and two long keys can differ only at the end.
	long := fluidui.Computed(d.chosen, func(r linkRow) string {
		text := string(r.Key)
		if r.IsSimilar {
			text = string(r.Similar)
		}
		if !r.Is || len(text) < 24 && !strings.Contains(text, "\n") {
			return ""
		}
		return lokyn.L("Selected key:") + "\n" + text
	})
	return fluidui.FlexColumn(
		list.Fluid().Height(fluidui.Px(30)).NoShrink().WithBeforeLayout(fit),
		fluidui.Text("").ID("links-chosen").BindText(long).Muted().FontSize(13).Fluid().BindVisible(filled(long)),
	).Gap(6).Fluid().NoShrink().BindVisible(some)
}

func (a *App) linkRowElement(r linkRow) fluidui.Element {
	name := fluidui.Text(r.String()).ID("name").Truncate()
	if r.IsSimilar {
		return fluidui.FlexRow(
			fluidui.NewIcon(lucide.CornerDownRight, fluidui.IconOptions{Color: fluidui.ColorMutedForeground}).Size(16, 16).NoShrink(),
			fluidui.FlexColumn(
				name,
				fluidui.Text(lokyn.L("similar, exists already")).Muted().FontSize(12).Truncate(),
			).Gap(1).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
			fluidui.Button(lokyn.L("Use instead")).ID("use").Variant(fluidui.Outline).Small().NoShrink().
				OnClick(a.aboutShown(func(ui *fluidui.UI) { a.removeKey(ui, r.Key, r.Similar) })),
		).Gap(8).Align(fluidui.AlignCenter).Padding(2, 0, 2, 16)
	}
	icon, ink, tone := lucide.Check, fluidui.ColorMutedForeground, fluidui.ToneMuted
	switch {
	case r.Conflict:
		icon, ink, tone = lucide.TriangleAlert, fluidui.ColorDestructive, fluidui.ToneDestructive
	case r.Fixed:
		icon = lucide.Minus
	case !r.Exists:
		icon, ink, tone = lucide.CirclePlus, fluidui.ColorForeground, fluidui.ToneWarning
	}
	words := []fluidui.Element{name}
	if r.State != "" {
		words = append(words, fluidui.Text(r.State).ID("about").Tone(tone).FontSize(12).Truncate())
	}
	parts := []fluidui.Element{
		fluidui.NewIcon(icon, fluidui.IconOptions{Color: ink}).Size(16, 16).NoShrink(),
		fluidui.FlexColumn(words...).Gap(1).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
	}
	if r.Exists {
		parts = append(parts, iconButton("open", lucide.ArrowUpRight, lokyn.L("Show its texts"), "", func() { a.reveal(r.Key) }))
	}
	if !r.Fixed {
		parts = append(parts, iconButton("remove", lucide.X, lokyn.L("Take out of the list"), "",
			a.aboutShown(func(ui *fluidui.UI) { a.removeKey(ui, r.Key) })))
	}
	return fluidui.FlexRow(parts...).Gap(8).Align(fluidui.AlignCenter).Padding(2, 0, 2, 0)
}
