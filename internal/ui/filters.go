package ui

import (
	"fmt"
	"strconv"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// The values of App.filter.
const (
	filterAll         = "all"
	filterMissing     = "missing"
	filterNew         = "new"
	filterUnused      = "unused"
	filterRenames     = "renames"
	filterExpressions = "expressions"
	filterProblems    = "problems"
)

// keyFilters holds the filters that show keys.
var keyFilters = map[string]workspace.Filter{
	filterAll: workspace.FilterAll, filterMissing: workspace.FilterMissing, filterNew: workspace.FilterNew,
	filterUnused: workspace.FilterUnused, filterProblems: workspace.FilterProblems,
}

// isLater tells whether the view of a filter does not exist yet.
func isLater(id string) bool { return !isKeys(id) && id != filterExpressions }

func isKeys(id string) bool {
	_, keys := keyFilters[id]
	return keys
}

func (a *App) showsKeys() fluidui.Ref[bool] { return fluidui.Computed(a.filter, isKeys) }

func (a *App) showsExpressions() fluidui.Ref[bool] {
	return fluidui.Computed(a.filter, func(id string) bool { return id == filterExpressions })
}

type filterRow struct {
	ID, Label string
	Count     int
}

// filterRows returns the filters to offer. Problems and renames only appear if there are
// any.
func filterRows(v projectView) []filterRow {
	rows := []filterRow{
		{filterAll, lokyn.L("All keys"), v.Counts.All},
		{filterMissing, lokyn.L("Missing"), v.Counts.Missing},
		{filterNew, lokyn.L("New"), v.Counts.New},
		{filterUnused, lokyn.L("Unused"), v.Counts.Unused},
	}
	if v.Renames > 0 {
		rows = append(rows, filterRow{filterRenames, lokyn.L("Possible renames"), v.Renames})
	}
	rows = append(rows, filterRow{filterExpressions, lokyn.L("Expressions"), v.Counts.Expressions})
	if v.Counts.Problems > 0 {
		rows = append(rows, filterRow{filterProblems, lokyn.L("Problems"), v.Counts.Problems})
	}
	return rows
}

// showFilters is called by refresh.
func (a *App) showFilters(v projectView) {
	rows := filterRows(v)
	a.filters.Set(rows)
	for _, row := range rows {
		if row.ID == a.filter.Get() {
			return
		}
	}
	a.filter.Set(filterAll) // The last problem was solved.
}

// filterPanel is the column of filters. A narrow window has filterChoice in its place.
func (a *App) filterPanel() fluidui.Element {
	row := func(r filterRow) fluidui.Element {
		return fluidui.FlexRow(
			fluidui.Text(r.Label).ID("label").Truncate().Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
			fluidui.Text(strconv.Itoa(r.Count)).ID("count").Muted(),
		).Gap(8).Align(fluidui.AlignCenter).Padding(4, 0, 4, 0)
	}
	chosen := chosenRow[filterRow]{
		get:   func() filterRow { return filterRow{ID: a.filter.Get()} },
		set:   func(r filterRow) { a.filter.Set(r.ID) },
		watch: func(f func()) func() { return a.filter.Watch(func(string) { f() }) },
		none:  func(r filterRow) bool { return r.ID == "" },
	}
	return fluidui.FlexColumn(
		fluidui.List(a.filters, row).ID("filters").Key(func(r filterRow) string { return r.ID }).Select(chosen).
			AccessibleName(lokyn.L("Filters")).Fluid(),
	).ID(filterPanel).Width(fluidui.Px(200)).Height(fluidui.Percent(100)).NoShrink()
}

func (a *App) filterChoice() fluidui.Element {
	return fluidui.Select().ID(filterSelect).OnOpenChange(func(open bool) {
		if !open {
			a.popupClosed()
		}
	}).AccessibleName(lokyn.L("Filters")).
		BindOptions(fluidui.Computed(a.filters, filterOptions)).BindValue(a.filter).Fluid()
}

// filterOptions has the count first, where a long name in a narrow window cannot hide it.
func filterOptions(rows []filterRow) []fluidui.SelectOption {
	options := make([]fluidui.SelectOption, len(rows))
	for i, r := range rows {
		options[i] = fluidui.SelectOption{Value: r.ID, Label: fmt.Sprintf("%d · %s", r.Count, r.Label)}
	}
	return options
}

// laterPanel stands for the views that do not exist yet.
func (a *App) laterPanel() fluidui.Element {
	text := fluidui.Computed2(a.filter, a.view, func(id string, v projectView) string {
		switch id {
		case filterRenames:
			return fmt.Sprintf(lokyn.P("%d keys may have been renamed in the code.", v.Renames), v.Renames)
		}
		return ""
	})
	return fluidui.FlexColumn(
		fluidui.Text("").BindText(text).Weight(600),
		fluidui.Text(lokyn.L("This view comes with a later version of the app.")).Muted(),
	).ID("later").Gap(6).Grow(1).Basis(fluidui.Px(0))
}

// chosenRow connects the chosen row of a list with a property that holds only what
// identifies it. A list clears its choice when the row is gone, but what the page shows
// is not for the list to decide.
type chosenRow[T any] struct {
	get   func() T
	set   func(T)
	watch func(func()) (cancel func())
	none  func(T) bool
}

func (c chosenRow[T]) Get() T { return c.get() }

func (c chosenRow[T]) Set(row T) {
	if !c.none(row) {
		c.set(row)
	}
}

func (c chosenRow[T]) Watch(f func(T)) (cancel func()) {
	return c.watch(func() { f(c.get()) })
}
