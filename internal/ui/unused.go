package ui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	unusedPart   = "unused-panel"
	removeButton = "remove-unused"
	undoRemoval  = "undo-removal"
)

// ticked is what the ticks in the list of unused keys come to. It is never changed, only
// replaced, so that the same pointer means the same keys.
type ticked struct {
	session int64        // The ID of the project, or 0 if the list is not one of unused keys.
	keys    []engine.Key // Those in the list. Only they are removed.
	hidden  int          // How many ticked keys the search hides.
	all     int          // How many keys in the list can be ticked.
}

// unusedKeys is what the view of unused keys has beyond the list.
type unusedKeys struct {
	ticks map[engine.Key]bool // Guarded by App.listing. Only unused keys are in it.

	ticked *fluidui.Property[*ticked]
	allOn  *fluidui.Property[bool] // The box that ticks all.
	drawn  gate[removalBase]
	note   *fluidui.Property[string]
	// removed holds the keys that the page offers to bring back, and from the project they
	// are of. Only the UI thread sets them.
	removed *fluidui.Property[[]engine.Key]
	from    *session

	askBroken *fluidui.Property[bool]
	broken    *fluidui.Property[string]
}

// noTicks is for a list in which nothing can be ticked.
var noTicks = &ticked{}

// removalBase is everything that removing keys is based on.
type removalBase struct {
	session *session
	ticked  *ticked
	lock    workspace.Lock
}

func newUnusedKeys() unusedKeys {
	return unusedKeys{ticked: fluidui.NewProperty(noTicks), allOn: fluidui.NewProperty(false), note: fluidui.NewProperty(""),
		removed: fluidui.NewProperty([]engine.Key(nil)), askBroken: fluidui.NewProperty(false), broken: fluidui.NewProperty("")}
}

// addTicks puts the ticks into the rows of the list. A tick belongs to a key and goes when
// the key is not unused any more. Called with listing.
func (a *App) addTicks(next *shownKeys, another bool) {
	u := &a.unused
	if another {
		u.ticks = nil
	}
	if next.filter != filterUnused { // The ticks are kept, but nothing shows them.
		u.noList()
		return
	}
	if len(u.ticks) > 0 {
		ticks := map[engine.Key]bool{}
		for _, r := range next.session.ws.Keys(workspace.FilterUnused, "") {
			if u.ticks[r.Key] {
				ticks[r.Key] = true
			}
		}
		u.ticks = ticks
	}
	for i, r := range next.rows {
		next.rows[i].CanTick, next.rows[i].Ticked = r.Unused, u.ticks[r.Key]
	}
	a.countTicks(next.session, next.rows)
}

// noList is for when the list is not one of unused keys any more.
func (u *unusedKeys) noList() {
	u.ticked.Set(noTicks)
	u.allOn.Set(false)
}

// countTicks is called with listing.
func (a *App) countTicks(s *session, rows []keyRow) {
	u, now := &a.unused, &ticked{session: s.id}
	for _, r := range rows {
		if r.CanTick {
			now.all++
		}
		if r.Ticked {
			now.keys = append(now.keys, r.Key)
		}
	}
	now.hidden = len(u.ticks) - len(now.keys)
	if before := u.ticked.Get(); before.session != now.session || before.all != now.all || before.hidden != now.hidden || !slices.Equal(before.keys, now.keys) {
		u.ticked.Set(now)
	}
	u.allOn.Set(now.all > 0 && len(now.keys) == now.all)
}

// tick ticks those keys in the list that change chooses, or takes their ticks away.
func (a *App) tick(change func(keyRow) (on bool)) {
	a.listing.Lock()
	defer a.listing.Unlock()
	if a.shown.session != a.current() || a.shown.filter != filterUnused {
		return
	}
	u, rows := &a.unused, slices.Clone(a.shown.rows)
	if u.ticks == nil {
		u.ticks = map[engine.Key]bool{}
	}
	for i, r := range rows {
		if !r.CanTick {
			continue
		}
		if rows[i].Ticked = change(r); rows[i].Ticked {
			u.ticks[r.Key] = true
		} else {
			delete(u.ticks, r.Key)
		}
	}
	u.note.Set("")
	a.shown.rows = rows
	a.rows.Set(rows)
	a.countTicks(a.shown.session, rows)
}

func (a *App) tickKey(key engine.Key, on bool) {
	a.tick(func(r keyRow) bool { return on && r.Key == key || r.Ticked && r.Key != key })
}

// removalBase has no ticks unless they are those of the list on screen, for this project. The
// list can be behind the filter and the open project.
func (a *App) removalBase() removalBase {
	base := removalBase{a.current(), a.unused.ticked.Get(), a.view.Get().Lock}
	if base.session == nil || base.ticked.session != base.session.id {
		base.ticked = noTicks
	}
	return base
}

// removeTicked removes the ticked keys in the list. The workspace checks again that all of
// them are unused, and removes none otherwise.
func (a *App) removeTicked() {
	u, base := &a.unused, a.removalBase()
	allowed := u.drawn.allows(a, base)
	if base.session == nil || a.filter.Get() != filterUnused || len(base.ticked.keys) == 0 || base.lock != workspace.Unlocked {
		return
	}
	if !allowed {
		a.tellTooEarly(u.note)
		return
	}
	u.note.Set("")
	a.problem.Set("")
	if err := base.session.ws.RemoveUnused(base.ticked.keys); err != nil {
		a.fail(err)
		return
	}
	u.from = base.session
	u.removed.Set(base.ticked.keys)
	a.showKeys(base.session) // So that nothing can be pressed for keys that are gone.
	a.post(func(ui *fluidui.UI) {
		ui.Announce(removedText(len(base.ticked.keys)))
		ui.RestoreFocus(undoRemoval)
	})
}

func removedText(n int) string { return fmt.Sprintf(lokyn.P("%d keys were removed.", n), n) }

// undoRemoved brings the keys of the message back, but undoes nothing else.
func (a *App) undoRemoved() {
	u := &a.unused
	if u.from == nil || u.from != a.current() {
		return
	}
	undone := u.from.ws.UndoRemoval(u.removed.Get())
	a.checkRemoved()
	text := ""
	if !undone {
		text = lokyn.L("The keys were not brought back, because something else was changed after they were removed. Use Undo at the top of the page to go back step by step.")
	}
	u.note.Set(text)
	a.post(func(ui *fluidui.UI) {
		if text != "" {
			ui.Announce(text)
		}
		ui.RestoreFocus(searchField)
	})
}

// checkRemoved takes the message away once undoing would be about something else.
func (a *App) checkRemoved() {
	u := &a.unused
	if u.from != nil && (u.from != a.current() || !u.from.ws.IsLastRemoval(u.removed.Get())) {
		u.from = nil
		u.removed.Set(nil)
	}
}

// removalLockText says why no key can be removed now, or is empty.
func removalLockText(v projectView) string {
	switch {
	case v.Counts.Unused == 0:
		return ""
	case v.Lock == workspace.LockedByBrokenFiles:
		return lokyn.L("Unused keys cannot be removed while some source files cannot be read, because these may use them.")
	case v.Lock == workspace.LockedByExpressions:
		return lockedText(v)
	}
	return ""
}

func (a *App) openExpressions() {
	a.search.Set("")
	a.filter.Set(filterExpressions)
	a.nextExpression()
}

func (a *App) showBroken() {
	s := a.current()
	if s == nil {
		return
	}
	var lines []string
	for _, b := range s.ws.Broken() {
		file := b.File
		if file == "." {
			file = s.root
		}
		lines = append(lines, "• "+file+"\n   "+detail(b.Err))
	}
	if len(lines) == 0 {
		return // They were corrected just now.
	}
	a.unused.broken.Set(strings.Join(lines, "\n"))
	a.unused.askBroken.Set(true)
}

// unusedPanel is above the list and the detail, since it needs more room than the list has.
func (a *App) unusedPanel() fluidui.Element {
	u := &a.unused
	reason := fluidui.Computed(a.view, removalLockText)
	lockedBy := func(lock workspace.Lock) fluidui.Ref[bool] {
		return fluidui.Computed(a.view, func(v projectView) bool { return v.Counts.Unused > 0 && v.Lock == lock })
	}
	count := func(f func(*ticked) string) fluidui.Ref[string] { return fluidui.Computed(u.ticked, f) }
	hidden := count(func(t *ticked) string {
		if t.hidden == 0 {
			return ""
		}
		return fmt.Sprintf(lokyn.P("%d more ticked keys are not in the list because of the search. They stay.", t.hidden), t.hidden)
	})
	removed := fluidui.Computed(u.removed, func(keys []engine.Key) string {
		if len(keys) == 0 {
			return ""
		}
		return removedText(len(keys))
	})
	return fluidui.FlexColumn(
		fluidui.FlexRow(
			fluidui.FlexRow(
				fluidui.Checkbox().ID("tick-all").AccessibleName(lokyn.L("Tick all keys in the list")).BindChecked(u.allOn).
					BindEnabled(fluidui.Computed(u.ticked, func(t *ticked) bool { return t.all > 0 })).
					OnChange(func(on bool) { a.tick(func(keyRow) bool { return on }) }),
				fluidui.Text("").ID("ticked").BindText(count(func(t *ticked) string {
					return fmt.Sprintf(lokyn.L("%d of %d ticked"), len(t.keys), t.all)
				})),
			).Gap(8).Align(fluidui.AlignCenter),
			fluidui.Button("").ID(removeButton).Variant(fluidui.Destructive).Small().
				BindText(count(func(t *ticked) string {
					if len(t.keys) == 0 {
						return lokyn.L("Remove")
					}
					return fmt.Sprintf(lokyn.P("Remove %d keys", len(t.keys)), len(t.keys))
				})).
				BindEnabled(fluidui.Computed2(u.ticked, a.view, func(t *ticked, v projectView) bool {
					return len(t.keys) > 0 && v.Lock == workspace.Unlocked
				})).OnClick(a.removeTicked),
			fluidui.FlexRow(
				fluidui.Text("").ID("removed-text").BindText(removed),
				fluidui.Button(lokyn.L("Undo")).ID(undoRemoval).Variant(fluidui.Outline).Small().OnClick(a.undoRemoved),
			).ID("removed").Gap(8).Align(fluidui.AlignCenter).BindVisible(filled(removed)),
		).Gap(12).Align(fluidui.AlignCenter).Wrap().Fluid(),
		smallText("remove-note", u.note),
		smallText("remove-hidden", hidden),
		notice("remove-locked", fluidui.ToneNone, reason,
			fluidui.Button(lokyn.L("Show the expressions")).ID("locked-expressions").Variant(fluidui.Outline).Small().
				BindVisible(lockedBy(workspace.LockedByExpressions)).OnClick(a.openExpressions),
			fluidui.Button(lokyn.L("Show the files")).ID("locked-files").Variant(fluidui.Outline).Small().
				BindVisible(lockedBy(workspace.LockedByBrokenFiles)).OnClick(a.showBroken)).Fluid(),
	).ID(unusedPart).Gap(8).Fluid().NoShrink().BindVisible(fluidui.Computed(a.filter, func(id string) bool { return id == filterUnused })).
		WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) { u.drawn.draw(a, ui, w, a.removalBase()) })
}

// brokenDialog names all files that cannot be read. The notice on the page has only some.
func (a *App) brokenDialog() fluidui.Element {
	return fluidui.Dialog(
		scrollingText("broken-files", a.unused.broken),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Close")).ID("broken-close").Variant(fluidui.Outline).CloseTarget("broken-ask"),
			fluidui.Button(lokyn.L("Rescan")).ID("broken-rescan").CloseTarget("broken-ask").OnClick(a.rescanNow),
		).Gap(8),
	).ID("broken-ask").Title(lokyn.L("Files that cannot be read")).
		Description(lokyn.L("Correct these files in your editor. The app notices it, or choose Rescan.")).
		BindOpen(a.unused.askBroken)
}
