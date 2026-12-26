package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	renameList    = "renames"
	renameButton  = "rename-confirm"
	dismissButton = "rename-dismiss"
)

// renameRow is a suggestion in the list. The zero value is none.
type renameRow struct {
	workspace.Rename
	Is bool
}

func (r renameRow) ID() string {
	if !r.Is {
		return ""
	}
	return fmt.Sprintf("%d:%s%s", len(r.Old), r.Old, r.New)
}

// String is what typing in the list looks for.
func (r renameRow) String() string { return oneLine(string(r.Old)) }

func (r renameRow) sameKeys(o renameRow) bool {
	return r.Is == o.Is && r.Old == o.Old && r.New == o.New
}

func indexOfRename(rows []renameRow, wanted renameRow) int {
	return slices.IndexFunc(rows, wanted.sameKeys)
}

// renameView is the list of suggestions and the selected one. What belongs to the UI
// thread is the part that is shown.
type renameView struct {
	rows     *fluidui.Property[[]renameRow]
	none     *fluidui.Property[string] // Why there are none, or empty.
	selected *fluidui.Property[renameRow]

	session *session
	shown   renameRow // With its warning as it is on screen.
	drawn   gate[renameBase]

	is, uncertain, busy *fluidui.Property[bool]
	old, new, about     *fluidui.Property[string]
	note                *fluidui.Property[string]
}

// renameBase is everything that a decision about a suggestion is based on.
type renameBase struct {
	session         *session
	shown, selected renameRow
	about           string
	busy            bool
}

func newRenameView() renameView {
	on, text := fluidui.NewProperty[bool], fluidui.NewProperty[string]
	return renameView{rows: fluidui.NewProperty([]renameRow(nil)), none: text(""), selected: fluidui.NewProperty(renameRow{}),
		is: on(false), uncertain: on(false), busy: on(false), old: text(""), new: text(""), about: text(""), note: text("")}
}

func (v *renameView) base() renameBase {
	return renameBase{v.session, v.shown, v.selected.Get(), v.about.Get(), v.busy.Get()}
}

// showRenames brings the list up to date. refresh calls it with all suggestions.
func (a *App) showRenames(all []workspace.Rename) {
	v, search := &a.renames, strings.ToLower(a.search.Get())
	var rows []renameRow
	for _, r := range all {
		if strings.Contains(strings.ToLower(string(r.Old)), search) || strings.Contains(strings.ToLower(string(r.New)), search) {
			rows = append(rows, renameRow{r, true})
		}
	}
	if !slices.Equal(rows, v.rows.Get()) {
		v.rows.Set(rows)
	}
	text := ""
	if len(rows) == 0 {
		text = lokyn.L("No suggestion matches your search. Change it to see the others.")
	}
	v.none.Set(text)
}

// showRename shows the selected suggestion. If it is gone, none is: another one in its place
// could be taken for it. It runs on the UI thread.
func (a *App) showRename(*fluidui.UI) {
	v, s, chosen := &a.renames, a.current(), a.renames.selected.Get()
	rows := v.rows.Get()
	at := indexOfRename(rows, chosen)
	if a.filter.Get() != filterRenames || s == nil || !chosen.Is || at < 0 {
		if chosen.Is && at < 0 {
			v.selected.Set(renameRow{})
		}
		v.session, v.shown = nil, renameRow{}
		v.is.Set(false)
		return
	}
	if !v.shown.sameKeys(chosen) {
		v.note.Set("")
	}
	v.session, v.shown = s, rows[at]
	v.old.Set(titleOf(chosen.Old))
	v.new.Set(titleOf(chosen.New))
	v.uncertain.Set(rows[at].Uncertain)
	v.about.Set(renameText(s.ws, chosen.Rename))
	v.is.Set(true)
}

// renameText tells which texts move, and where the code uses the new key.
func renameText(w *workspace.Workspace, r workspace.Rename) string {
	lines := []string{lokyn.L("These texts move to the new key:")}
	from, _ := w.Key(r.Old)
	replaced := false
	for i, t := range from.Translations {
		texts := []string{t.OneValue}
		if t.IsPlural {
			texts = append(texts, t.OtherValue)
		}
		replaced = replaced || i == 0 && slices.Contains(texts, string(r.Old))
		texts = slices.DeleteFunc(texts, func(text string) bool { return text == "" })
		if len(texts) > 0 {
			lines = append(lines, fmt.Sprintf("%s: %s", t.Lang, strings.Join(texts, " / ")))
		}
		if extra := extraText(t); extra != "" {
			lines = append(lines, extra)
		}
	}
	if replaced {
		lines = append(lines, "", lokyn.L("In the main language the text is the old key. It becomes the new one."))
	}
	if to, _ := w.Key(r.New); len(to.Uses) > 0 {
		lines = append(lines, "", usesText(to))
	}
	return strings.Join(lines, "\n")
}

// confirmRename moves the texts to the new key. Comparing the keys can take a while, so it
// runs in the background, and first without holding up the rest of the app.
func (a *App) confirmRename() {
	a.decideRename(func(s *session, r renameRow) error {
		now := s.ws.Renames()
		if !slices.ContainsFunc(now, func(n workspace.Rename) bool {
			return n.Old == r.Old && n.New == r.New && (r.Uncertain || !n.Uncertain) // Without a warning, there must be none.
		}) {
			return fmt.Errorf("renaming key %q to %q: %w", r.Old, r.New, workspace.ErrRenameOutdated)
		}
		return s.ws.ConfirmRename(r.Old, r.New)
	}, func(r renameRow) string {
		return fmt.Sprintf(lokyn.L(`"%s" was renamed to "%s".`), oneLine(string(r.Old)), oneLine(string(r.New)))
	})
}

func (a *App) dismissRename() {
	a.decideRename(func(s *session, r renameRow) error {
		s.ws.DismissRename(r.Old, r.New)
		return nil
	}, func(r renameRow) string {
		return fmt.Sprintf(lokyn.L(`"%s" will not be suggested again until the project is opened the next time.`), oneLine(string(r.New)))
	})
}

// decideRename runs a decision about the suggestion on screen, and then goes on to the next
// one. Leaving the project waits for it, so that it is done completely or not at all.
func (a *App) decideRename(do func(*session, renameRow) error, done func(renameRow) string) {
	v := &a.renames
	base := v.base()
	allowed := v.drawn.allows(a, base)
	if base.session == nil || base.session != a.current() || !base.shown.Is || base.busy {
		return
	}
	if !allowed || !base.selected.sameKeys(base.shown) {
		a.tellTooEarly(v.note)
		return
	}
	s, r := base.session, base.shown
	at := indexOfRename(v.rows.Get(), r)
	v.note.Set("")
	a.problem.Set("")
	v.busy.Set(true)
	if !s.run(func(ctx context.Context) {
		err := ctx.Err()
		if err == nil {
			err = do(s, r)
			a.refresh(s) // The list is up to date when the next one is selected.
		}
		a.post(func(ui *fluidui.UI) {
			v.busy.Set(false)
			if a.current() != s || ctx.Err() != nil {
				return
			}
			if err != nil {
				a.fail(err)
				return
			}
			a.nextRename(ui, r, at, done(r))
		})
	}) {
		v.busy.Set(false)
	}
}

// nextRename selects what took the place of a suggestion that is decided, unless the user
// has selected another one meanwhile.
func (a *App) nextRename(ui *fluidui.UI, decided renameRow, at int, done string) {
	v := &a.renames
	ui.Announce(done)
	rows := v.rows.Get()
	if a.filter.Get() != filterRenames || len(rows) == 0 {
		a.info.Set(done)
		return
	}
	if chosen := v.selected.Get(); !chosen.Is || chosen.sameKeys(decided) {
		v.selected.Set(rows[min(max(at, 0), len(rows)-1)])
	}
	a.showRename(ui)
	v.note.Set(done)
	a.post(func(ui *fluidui.UI) {
		if ui.Focused() == "" {
			ui.RestoreFocus(renameButton)
		}
	})
}

// renameRowElement has the new key below the old one, since both can be long.
func renameRowElement(r renameRow) fluidui.Element {
	return fluidui.FlexRow(
		fluidui.NewIcon(lucide.Replace, fluidui.IconOptions{Color: fluidui.ColorMutedForeground}).Size(16, 16).NoShrink(),
		fluidui.FlexColumn(
			fluidui.Text(r.String()).ID("old").Muted().Truncate(),
			fluidui.Text("→ "+oneLine(string(r.New))).ID("new").Truncate(),
		).Gap(1).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
	).Gap(8).Align(fluidui.AlignCenter).Padding(3, 4, 3, 0)
}

func (a *App) renameListElement() fluidui.Element {
	v := &a.renames
	chosen := chosenRow[renameRow]{
		get:   v.selected.Get,
		set:   func(r renameRow) { v.selected.Set(r) },
		watch: func(f func()) func() { return v.selected.Watch(func(renameRow) { f() }) },
		none:  func(r renameRow) bool { return !r.Is },
	}
	return onRowEnter(fluidui.List(v.rows, renameRowElement).ID(renameList).Key(renameRow.ID).Select(chosen).
		AccessibleName(lokyn.L("Possible renames")), func() {
		a.post(func(ui *fluidui.UI) {
			a.showRename(ui)
			a.post(func(ui *fluidui.UI) { ui.RestoreFocus(renameButton) }) // Once it is on the page.
		})
	})
}

// enterRenames moves the focus from the search field to the list.
func (a *App) enterRenames() {
	v := &a.renames
	rows := v.rows.Get()
	if len(rows) == 0 {
		return
	}
	row := indexOfRename(rows, v.selected.Get())
	if row < 0 {
		row = 0
		v.selected.Set(rows[0])
	}
	a.focusRow(renameList, row)
}

func (a *App) renamePanel() fluidui.Element {
	v := &a.renames
	none := fluidui.Computed(v.is, func(on bool) bool { return !on })
	idle := fluidui.Computed(v.busy, func(on bool) bool { return !on })
	key := func(id, label string, text fluidui.Ref[string]) fluidui.Element {
		return fluidui.FlexColumn(
			fluidui.Text(label).Muted().FontSize(13),
			fluidui.Text("").ID(id).BindText(text).Weight(600).FontSize(16).Fluid(),
		).Gap(2).Fluid()
	}
	return fluidui.FlexColumn(
		fluidui.FlexColumn(
			fluidui.Text(lokyn.L("The code has new keys that look like unused ones. If you changed a key in the code, rename it here too, and its texts are kept.")),
			fluidui.Text(lokyn.L("Select a suggestion in the list.")).Muted(),
		).ID("no-rename").Gap(8).Fluid().BindVisible(none),
		fluidui.ScrollArea(fluidui.FlexColumn(
			key("rename-old", lokyn.L("Unused key"), v.old),
			key("rename-new", lokyn.L("New key in the code"), v.new),
			fluidui.Text(lokyn.L("Rename moves all texts to the new key, also in the lists of expressions. The old key is gone then. You can undo this.")).
				Muted().FontSize(13).Fluid(),
			fluidui.FlexRow(
				fluidui.NewIcon(lucide.TriangleAlert, fluidui.IconOptions{Color: fluidui.ColorDestructive}).Size(16, 16).NoShrink(),
				fluidui.Text(lokyn.L("Some expressions are undecided, and the program may still use the old key through one of them. Its text would be missing there. If you are not sure, decide on the expressions first.")).
					Tone(fluidui.ToneWarning).FontSize(14).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
			).ID("rename-warning").Gap(10).Padding(10, 12, 10, 12).Fluid().NoShrink().
				Background(fluidui.Solid(fluidui.ColorMuted)).Radius(8).BindVisible(v.uncertain),
			fluidui.FlexRow(
				fluidui.Button(lokyn.L("Rename")).ID(renameButton).BindEnabled(idle).OnClick(a.confirmRename),
				fluidui.Button(lokyn.L("Dismiss")).ID(dismissButton).Variant(fluidui.Outline).BindEnabled(idle).
					WithTooltip(lokyn.L("These are different keys. Do not suggest this again.")).OnClick(a.dismissRename),
			).Gap(8).Wrap(),
			smallText("rename-note", v.note),
			fluidui.Text("").ID("rename-about").BindText(v.about).Fluid(),
		).Gap(12).Fluid().Padding(0, 12, 8, 4)).ID("rename-scroll").Fill().BindVisible(v.is),
	).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)).Height(fluidui.Percent(100)).
		WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) { v.drawn.draw(a, ui, w, v.base()) })
}
