package ui

import (
	"cmp"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const expressionList = "expressions"

// expressionRow is an expression in the list, or a stored list of keys whose expression is
// not in the code.
type expressionRow struct {
	workspace.ExpressionRow
	Gone   bool // It is not in the code.
	Edited bool // Its list has changes that are not confirmed.
}

func (r expressionRow) ID() string {
	if r.Var == "" {
		return ""
	}
	return "=" + string(r.Var)
}

// String is what typing in the list looks for.
func (r expressionRow) String() string { return oneLine(r.Expression) }

// open tells whether the user has something left to do with it.
func (r expressionRow) open() bool {
	return r.Edited || !r.Gone && (r.Status == engine.VariableUnresolved || r.Status == engine.VariableReview)
}

func (r expressionRow) rank() int {
	if r.Gone {
		return 9
	}
	return slices.Index([]engine.VariableStatus{
		engine.VariableUnresolved, engine.VariableReview, engine.VariableLinked, engine.VariableIgnored}, r.Status)
}

// compareExpressions has the order of Workspace.Expressions, with those that are gone at
// the end.
func compareExpressions(a, b expressionRow) int {
	return cmp.Or(cmp.Compare(a.rank(), b.rank()), cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Var, b.Var))
}

func indexOfExpression(rows []expressionRow, v engine.Var) int {
	return slices.IndexFunc(rows, func(r expressionRow) bool { return r.Var == v })
}

// unconfirmedLists holds the expressions whose lists have changes that are not confirmed.
// It is never changed, only replaced.
type unconfirmedLists struct {
	session *session
	rows    map[engine.Var]workspace.ExpressionRow // As they were shown last.
}

// in returns those of a session.
func (u unconfirmedLists) in(s *session) map[engine.Var]workspace.ExpressionRow {
	if u.session != s {
		return nil
	}
	return u.rows
}

// shownExpressions is what the list shows, and what for. It belongs to showExpressions.
type shownExpressions struct {
	session *session
	on      bool // The list is on the page.
	search  string
	rows    []expressionRow
}

// showExpressions brings the list of expressions up to date, as showKeys does.
func (a *App) showExpressions(s *session) {
	a.listing.Lock()
	defer a.listing.Unlock()
	next := shownExpressions{session: s, on: a.filter.Get() == filterExpressions, search: a.search.Get()}
	before := a.shownVars
	same := before.session == s && before.on == next.on && before.search == next.search
	if next.on {
		next.rows = a.expressionRows(s, next.search, before.rows, same)
	}
	a.shownVars = next
	if !same || !slices.Equal(before.rows, next.rows) {
		a.expressionRowsShown.Set(next.rows)
	}
	text := ""
	if len(next.rows) == 0 {
		text = lokyn.L("The code has no such expressions. There is nothing to do here.")
		if next.search != "" {
			text = lokyn.L("No expression matches your search. Change it to see the others.")
		}
	}
	a.noExpressions.Set(text)
}

func (a *App) expressionRows(s *session, search string, before []expressionRow, same bool) []expressionRow {
	edited := a.unconfirmed.Get().in(s)
	var rows []expressionRow
	for _, r := range s.ws.Expressions(search) {
		_, is := edited[r.Var]
		rows = append(rows, expressionRow{ExpressionRow: r, Edited: is})
	}
	wanted := strings.ToLower(search)
	matches := func(text string) bool { return strings.Contains(strings.ToLower(text), wanted) }
	for _, l := range s.ws.InactiveLinks() {
		if matches(l.Expression) || matches(l.File) || slices.ContainsFunc(l.Keys, func(k engine.Key) bool { return matches(string(k)) }) {
			_, is := edited[l.Var]
			rows = append(rows, expressionRow{ExpressionRow: workspace.ExpressionRow{Var: l.Var, Expression: l.Expression, File: l.File}, Gone: true, Edited: is})
		}
	}
	keep := func(r expressionRow) {
		if indexOfExpression(rows, r.Var) < 0 {
			rows = append(rows, r)
		}
	}
	// An unconfirmed list can always be found, also once its expression is gone.
	for v, r := range edited {
		if _, ok := s.ws.Expression(v); !ok {
			keep(expressionRow{r, true, true})
		}
	}
	// The selected one stays until the user leaves it.
	if i := indexOfExpression(before, a.expression.Get()); same && i >= 0 {
		r := before[i]
		if d, ok := s.ws.Expression(r.Var); ok {
			r.ExpressionRow = d.ExpressionRow
		} else {
			r.Gone = true
		}
		keep(r)
	}
	slices.SortStableFunc(rows, compareExpressions)
	return rows
}

// expressionRowElement tells the state in words, not only by the icon.
func expressionRowElement(r expressionRow) fluidui.Element {
	icon, ink, state := lucide.Link, fluidui.ColorMutedForeground, lokyn.L("Linked")
	switch {
	case r.Edited:
		icon, ink, state = lucide.Pencil, fluidui.ColorForeground, lokyn.L("Unconfirmed changes")
	case r.Gone && r.File == "":
		icon, state = lucide.FileX, lokyn.L("From the older tool")
	case r.Gone:
		icon, state = lucide.FileX, lokyn.L("Not in the code")
	case r.Status == engine.VariableUnresolved:
		icon, ink, state = lucide.CircleQuestionMark, fluidui.ColorForeground, lokyn.L("No list yet")
	case r.Status == engine.VariableReview:
		icon, ink, state = lucide.Eye, fluidui.ColorForeground, lokyn.L("To review")
	case r.Status == engine.VariableIgnored:
		icon, state = lucide.Ban, lokyn.L("Ignored")
	}
	if r.Problem {
		icon, ink, state = lucide.TriangleAlert, fluidui.ColorDestructive, state+", "+lokyn.L("Problem")
	}
	if r.File != "" {
		// The end is cut first, and the detail has the whole path.
		state += " · " + place(path.Base(r.File), r.Line)
		if folder := path.Dir(r.File); folder != "." {
			state += " · " + folder
		}
	}
	return fluidui.FlexRow(
		fluidui.NewIcon(icon, fluidui.IconOptions{Color: ink}).ID("state").Size(16, 16).NoShrink(),
		fluidui.FlexColumn(
			fluidui.Text(r.String()).ID("name").Truncate(),
			fluidui.Text(state).ID("about").Muted().FontSize(12).Truncate(),
		).Gap(1).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
	).Gap(8).Align(fluidui.AlignCenter).Padding(3, 4, 3, 0)
}

func place(file string, line int) string {
	if line == 0 {
		return file
	}
	return fmt.Sprintf("%s:%d", file, line)
}

func (a *App) expressionListElement() fluidui.Element {
	chosen := chosenRow[expressionRow]{
		get: func() expressionRow {
			return expressionRow{ExpressionRow: workspace.ExpressionRow{Var: a.expression.Get()}}
		},
		set:   func(r expressionRow) { a.expression.Set(r.Var) },
		watch: func(f func()) func() { return a.expression.Watch(func(engine.Var) { f() }) },
		none:  func(r expressionRow) bool { return r.Var == "" },
	}
	return onRowEnter(fluidui.List(a.expressionRowsShown, expressionRowElement).ID(expressionList).Key(expressionRow.ID).
		Select(chosen).AccessibleName(lokyn.L("Expressions")), a.editLinks)
}

// lockedText says why unused keys stay as long as expressions are open.
func lockedText(v projectView) string {
	n := v.Counts.Expressions
	if n == 0 {
		return ""
	}
	return fmt.Sprintf(lokyn.P("Unused keys cannot be removed while %d expressions are undecided, because these may stand for them.", n), n)
}

// enterExpressions moves the focus from the search field to the list.
func (a *App) enterExpressions(s *session) {
	a.showExpressions(s)
	rows := a.expressionRowsShown.Get()
	if len(rows) == 0 {
		return
	}
	row := indexOfExpression(rows, a.expression.Get())
	if row < 0 {
		row = 0
		a.expression.Set(rows[0].Var)
	}
	a.focusRow(expressionList, row)
}

// editLinks goes from the list to the field that adds keys.
func (a *App) editLinks() {
	a.held(fluidui.KeyEnter) // Mostly it was that, which must not go on in the field.
	a.post(func(ui *fluidui.UI) {
		a.showExpression(ui)
		a.post(func(ui *fluidui.UI) { ui.FocusWidget(addKeyInput) }) // Once it is on the page.
	})
}

// nextExpression selects the next expression in the list that needs the user.
func (a *App) nextExpression() {
	s := a.current()
	if s == nil {
		return
	}
	a.showExpressions(s)
	shown := a.expression.Get()
	var first, next *expressionRow
	for _, r := range a.expressionRowsShown.Get() {
		if !r.open() || r.Var == shown {
			continue
		}
		if first == nil {
			first = &r
		}
		// A decision has moved the shown one down in the list. What counts is where it was.
		if next == nil && a.links.origin.Var == shown && compareExpressions(r, a.links.origin) > 0 {
			next = &r
		}
	}
	if next = cmp.Or(next, first); next == nil {
		text := lokyn.L("No other expression is undecided.")
		if a.view.Get().Counts.Expressions > 0 && a.search.Get() != "" {
			text = lokyn.L("No other expression that matches your search is undecided.")
		}
		a.info.Set(text)
		return
	}
	a.expression.Set(next.Var)
	a.editLinks()
}
