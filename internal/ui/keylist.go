package ui

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const keyList = "keys"

// selection is the key that the detail is about, if On. The empty text is a key too.
type selection struct {
	Key engine.Key
	On  bool
}

// keyRow is a key in the list. The zero value is none, unlike the row of the empty key.
type keyRow struct {
	workspace.KeyRow
	Is      bool
	CanTick bool // It is an unused key in the list of those.
	Ticked  bool
}

// ID identifies the row in the list, where empty means none.
func (r keyRow) ID() string {
	if !r.Is {
		return ""
	}
	return "=" + string(r.Key)
}

// String is what typing in the list looks for.
func (r keyRow) String() string { return oneLine(string(r.Key)) }

// oneLine shows a key in one line.
func oneLine(key string) string {
	if key == "" {
		return lokyn.L("(empty key)")
	}
	return strings.Join(strings.Fields(key), " ")
}

// shownKeys is what the list shows, and what for. It belongs to showKeys.
type shownKeys struct {
	session        *session
	filter, search string
	rows           []keyRow
}

// showKeys brings the list up to date. It takes some milliseconds with many keys, so
// mostly refresh calls it. The UI thread only does if it needs the rows of a search that
// was typed just now.
func (a *App) showKeys(s *session) {
	a.listing.Lock()
	defer a.listing.Unlock()
	next := shownKeys{session: s, filter: a.filter.Get(), search: a.search.Get()}
	if filter, ok := keyFilters[next.filter]; ok {
		found := s.ws.Keys(filter, next.search)
		next.rows = make([]keyRow, len(found))
		for i, row := range found {
			next.rows[i] = keyRow{KeyRow: row, Is: true}
		}
	}
	before := a.shown
	same := before.session == s && before.filter == next.filter && before.search == next.search
	// A selected key that no longer belongs here, mostly since the user has just
	// completed it, stays until another one is selected.
	if chosen := a.selected.Get(); chosen.On && same && indexOf(before.rows, chosen.Key) >= 0 && indexOf(next.rows, chosen.Key) < 0 {
		if k, ok := s.ws.Key(chosen.Key); ok {
			at, _ := slices.BinarySearchFunc(next.rows, chosen.Key, compareKeys)
			next.rows = slices.Insert(next.rows, at, keyRow{KeyRow: k.KeyRow, Is: true})
		}
	}
	a.addTicks(&next, before.session != s)
	a.shown = next
	if !same || !slices.Equal(before.rows, next.rows) {
		a.rows.Set(next.rows)
	}
	a.noRows.Set(noRowsText(next))
	if asked := a.toReveal.Swap(false); asked || !same {
		a.post(a.revealSelected)
	}
}

// compareKeys has the order of Workspace.Keys.
func compareKeys(row keyRow, key engine.Key) int {
	return cmp.Or(strings.Compare(strings.ToLower(string(row.Key)), strings.ToLower(string(key))), cmp.Compare(row.Key, key))
}

func indexOf(rows []keyRow, key engine.Key) int {
	return slices.IndexFunc(rows, func(r keyRow) bool { return r.Key == key })
}

func noRowsText(shown shownKeys) string {
	switch {
	case len(shown.rows) > 0:
		return ""
	case shown.search != "":
		return lokyn.L("Nothing matches your search here. Change it, or choose All keys.")
	case shown.filter == filterAll:
		return lokyn.L("No key was found in the code. Use one there, such as lokyn.L(\"Save\"), or add a key by hand.")
	case shown.filter == filterMissing:
		return lokyn.L("Every key has its texts in all languages.")
	}
	return lokyn.L("There are no such keys.")
}

func (a *App) listPanel() fluidui.Element {
	chosen := chosenRow[keyRow]{
		get: func() keyRow {
			chosen := a.selected.Get()
			return keyRow{KeyRow: workspace.KeyRow{Key: chosen.Key}, Is: chosen.On}
		},
		set:   func(r keyRow) { a.selected.Set(selection{r.Key, true}) },
		watch: func(f func()) func() { return a.selected.Watch(func(selection) { f() }) },
		none:  func(r keyRow) bool { return !r.Is },
	}
	list := onRowEnter(fluidui.List(a.rows, a.keyRowElement).ID(keyList).Key(keyRow.ID).Select(chosen).
		AccessibleName(lokyn.L("Keys")), a.editFirst)
	some := func(on fluidui.Ref[bool], none fluidui.Ref[string]) fluidui.Ref[bool] {
		return fluidui.Computed2(on, none, func(on bool, none string) bool { return on && none == "" })
	}
	why := func(on fluidui.Ref[bool], none fluidui.Ref[string]) fluidui.Ref[bool] {
		return fluidui.Computed2(on, none, func(on bool, none string) bool { return on && none != "" })
	}
	keys, expressions, renames := a.showsKeys(), a.shows(filterExpressions), a.shows(filterRenames)
	return fluidui.FlexColumn(
		a.filterChoice(),
		fluidui.FlexRow(
			fluidui.Input().ID(searchField).Placeholder(lokyn.L("Search…")).
				AccessibleName(lokyn.L("Search this list")).
				WithTooltip(withShortcut(lokyn.L("Search this list"), shortcut("F"))).
				BindValue(a.search).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
			iconButton("new-key", lucide.Plus, lokyn.L("New key"), shortcut("N"), a.askNewKey).BindVisible(keys),
		).Gap(4).Align(fluidui.AlignCenter).Fluid().NoShrink(),
		fluidui.Text("").ID("no-rows").BindText(a.noRows).Muted().BindVisible(why(keys, a.noRows)),
		list.Fluid().BindVisible(some(keys, a.noRows)),
		fluidui.Text("").ID("no-expressions").BindText(a.noExpressions).Muted().BindVisible(why(expressions, a.noExpressions)),
		a.expressionListElement().Fluid().BindVisible(some(expressions, a.noExpressions)),
		fluidui.Text("").ID("no-renames").BindText(a.renames.none).Muted().BindVisible(why(renames, a.renames.none)),
		a.renameListElement().Fluid().BindVisible(some(renames, a.renames.none)),
	).ID(listPanel).Gap(8).NoShrink().Height(fluidui.Percent(100))
}

// keyRowElement shows the state by the shape of the icon, not only by its colour.
func (a *App) keyRowElement(r keyRow) fluidui.Element {
	icon, ink, state := lucide.Check, fluidui.ColorMutedForeground, lokyn.L("Complete")
	switch {
	case r.Problem:
		icon, ink, state = lucide.TriangleAlert, fluidui.ColorDestructive, lokyn.L("Problem")
	case r.Missing:
		icon, ink, state = lucide.CircleDashed, fluidui.ColorForeground, lokyn.L("Text missing")
	case r.Unused:
		icon, state = lucide.Unlink, lokyn.L("Unused")
	}
	var tags []string
	if r.New {
		tags = append(tags, lokyn.L("new"))
	}
	if r.Plural {
		tags = append(tags, lokyn.L("plural"))
	}
	var parts []fluidui.Element
	if r.CanTick {
		parts = append(parts, fluidui.Checkbox().ID("tick").AccessibleName(fmt.Sprintf(lokyn.L("Tick %s"), r)).Checked(r.Ticked).NoShrink().
			OnChange(func(on bool) { a.tickKey(r.Key, on) }))
	}
	return fluidui.FlexRow(append(parts,
		fluidui.NewIcon(icon, fluidui.IconOptions{Color: ink}).ID("state").Size(16, 16).NoShrink().
			AccessibleName(state).WithTooltip(state),
		fluidui.Text(r.String()).ID("name").Truncate().Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
		fluidui.Text(strings.Join(tags, ", ")).ID("tags").Muted().FontSize(12).NoShrink(),
	)...).Gap(8).Align(fluidui.AlignCenter).Padding(3, 4, 3, 0)
}

// slotOf returns the widget that shows a row of a list, if it is near the view. Only the
// place of a slot tells which row it has.
func slotOf(ui *fluidui.UI, list string, row int) (slot *fluidui.Widget, height float64) {
	for n := 0; ; n++ {
		w, ok := ui.Lookup(list + ":row:" + strconv.Itoa(n))
		if !ok {
			return nil, height
		}
		if w.Hidden || w.Bounds.H == 0 {
			continue
		}
		height = w.Bounds.H
		if int(math.Round(w.Bounds.Y/height)) == row {
			return w, height
		}
	}
}

// revealSelected scrolls the list to the selected key, or else to the top.
func (a *App) revealSelected(ui *fluidui.UI) {
	row := 0
	if chosen := a.selected.Get(); chosen.On {
		row = max(0, indexOf(a.rows.Get(), chosen.Key))
	}
	if slot, height := slotOf(ui, keyList, row); slot == nil || row == 0 {
		_ = ui.ScrollTo(keyList, 0, max(0, float64(row)-2)*height)
	}
}

// enterList moves the focus from the search field to the list, on the selected key or
// else the first.
func (a *App) enterList() {
	s := a.current()
	if s == nil {
		return
	}
	if a.filter.Get() == filterExpressions {
		a.enterExpressions(s)
		return
	}
	if a.filter.Get() == filterRenames {
		a.enterRenames()
		return
	}
	a.showKeys(s)
	rows := a.rows.Get()
	if len(rows) == 0 {
		return
	}
	chosen := a.selected.Get()
	row := -1
	if chosen.On {
		row = indexOf(rows, chosen.Key)
	}
	if row < 0 {
		row = 0
		a.selected.Set(selection{rows[0].Key, true})
	}
	a.focusRow(keyList, row)
}

// focusRow moves the focus to a row of a list, which first scrolls there if it has to.
func (a *App) focusRow(list string, row int) {
	const layouts = 5 // The row appears with the next one, or the one after.
	var try func(left int) func(ui *fluidui.UI)
	try = func(left int) func(ui *fluidui.UI) {
		return func(ui *fluidui.UI) {
			slot, height := slotOf(ui, list, row)
			if slot != nil {
				ui.FocusWidget(slot.ID)
			} else if left > 0 {
				_ = ui.ScrollTo(list, 0, max(0, float64(row)-2)*height)
				a.post(try(left - 1))
			}
		}
	}
	a.post(try(layouts))
}

// find goes to the search field.
func (a *App) find(ui *fluidui.UI) {
	a.post(func(ui *fluidui.UI) {
		if ui.FocusWidget(searchField) {
			_ = ui.SetSelection(searchField, 0, len([]rune(a.search.Get())))
		}
	})
}

// nextMissing selects the next key in the list that lacks a text, and goes to it.
func (a *App) nextMissing() {
	if s := a.current(); s != nil {
		a.showKeys(s)
	}
	rows := a.rows.Get()
	chosen := a.selected.Get()
	from := -1
	if chosen.On {
		from = indexOf(rows, chosen.Key)
	}
	for step := 1; step <= len(rows); step++ {
		next := rows[(from+step+len(rows))%len(rows)]
		if !next.Missing || chosen.On && next.Key == chosen.Key {
			continue
		}
		a.post(func(ui *fluidui.UI) {
			a.selected.Set(selection{next.Key, true})
			a.showDetail(ui)
			a.post(a.detail.focusEmpty) // A field that has the focus would not take the new text.
		})
		return
	}
	a.info.Set(lokyn.L("No other key in this list lacks a text."))
}

// reveal selects a key and shows it in the list, with another filter if it has to be.
func (a *App) reveal(key engine.Key) {
	s := a.current()
	if s == nil {
		return
	}
	filter, ok := keyFilters[a.filter.Get()]
	if !ok || !slices.ContainsFunc(s.ws.Keys(filter, a.search.Get()), func(r workspace.KeyRow) bool { return r.Key == key }) {
		a.filter.Set(filterAll)
		a.search.Set("")
	}
	a.selected.Set(selection{key, true})
	a.toReveal.Store(true)
	s.touch()
}
