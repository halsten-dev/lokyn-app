package ui

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	backButton   = "back"
	filterPanel  = "filter-panel"
	filterSelect = "filter-select"
	listPanel    = "list-panel"
	panels       = "panels"
	searchField  = "search"

	translateLarge = "translate-missing"
	translateSmall = "translate-missing-small" // In its place if the window is narrow.
)

// projectView is what the workspace page shows of the open project as a whole.
type projectView struct {
	Name             string
	Counts           workspace.Counts
	Renames          int
	CanUndo, CanRedo bool
	Broken           string // Names the source files that cannot be read, or is empty.
	Lock             workspace.Lock
	// Pending means that the user has to decide about the draft of an earlier session,
	// before anything can be edited.
	Pending      bool
	Draft        workspace.DraftInfo
	DraftProblem string
	DraftBlocked bool // The user can try to read the earlier draft again, or put it aside.
	LeftOut      string
	NoLanguage   bool // Nothing can be translated or missing.
}

// refresh shows the current state of a project, if it is still the open one. It can take
// some milliseconds, so it is not called on the UI thread.
func (a *App) refresh(s *session) {
	a.refreshing.Lock()
	defer a.refreshing.Unlock()
	if a.current() != s {
		return
	}
	w := s.ws
	renames := w.Renames()
	v := projectView{Name: filepath.Base(s.root), Counts: w.Counts(), Renames: len(renames),
		CanUndo: w.CanUndo(), CanRedo: w.CanRedo(), Broken: brokenText(w.Broken()), Lock: w.RemovalLock(),
		NoLanguage: len(w.Project().ManagedLanguages) == 0}
	draft, pending := w.Draft()
	v.Pending, v.Draft = pending, draft
	if err := w.DraftError(); err != nil {
		v.DraftBlocked = w.DraftBlocked()
		v.DraftProblem = draftProblemText(err, v.DraftBlocked)
	}
	if left := w.LeftOut(); len(left) > 0 {
		v.LeftOut = bullets(leftOutTexts(left))
	}
	a.view.Set(v)
	a.showFilters(v)
	a.showKeys(s)
	a.showExpressions(s)
	a.showRenames(renames)
	a.post(a.showDetail)
	a.post(a.showExpression)
	a.post(a.showRename)
	a.post(func(*fluidui.UI) { a.checkRemoved() })
}

// resetPage forgets what the page showed of the project before.
func (a *App) resetPage() {
	a.filter.Set(filterAll)
	a.search.Set("")
	a.selected.Set(selection{})
	a.expression.Set("")
	a.renames.selected.Set(renameRow{})
	a.unused.noList()
	a.unused.note.Set("")
	a.info.Set("")
	a.recovery.note.Set("")
	a.translation.reset()
	for _, open := range a.dialogs() {
		open.Set(false)
	}
}

// dialogs returns the state of every dialog over the page.
func (a *App) dialogs() []*fluidui.Property[bool] {
	return []*fluidui.Property[bool]{a.askDiscard, a.newKey.open, a.askSingular, a.unused.askRemove, a.unused.askBroken, a.translation.ask, a.translation.noKey,
		a.exporting.open, a.leaveOpen}
}

// ready reports whether the page can be used now.
func (a *App) ready() bool {
	if a.page.Get() != pageWorkspace || a.loading.Get() != "" || a.view.Get().Pending || a.current() == nil {
		return false
	}
	for _, open := range a.dialogs() {
		if open.Get() {
			return false
		}
	}
	return true
}

func (a *App) workspacePage() fluidui.Element {
	text := func(f func(projectView) string) fluidui.Ref[string] { return fluidui.Computed(a.view, f) }
	outside := fluidui.Computed(a.outside, func(on bool) string {
		if !on {
			return ""
		}
		return lokyn.L("The project's files were changed outside the app. Your edits that are not exported are kept.")
	})
	noLanguage := text(func(v projectView) string {
		if !v.NoLanguage || v.Pending { // The question about a draft has its own way there.
			return ""
		}
		return message(workspace.ErrNoLanguage)
	})
	rescan := func(id string) fluidui.Element {
		return fluidui.Button(lokyn.L("Rescan")).ID(id).Variant(fluidui.Outline).OnClick(a.rescanNow)
	}
	locked := fluidui.Computed2(a.filter, a.view, func(id string, v projectView) string {
		if id != filterExpressions {
			return ""
		}
		return lockedText(v)
	})
	// The toolbar comes before the panels, so they are fitted before both.
	return fluidui.ScrollArea(fluidui.FlexColumn(
		a.toolbar(),
		notice("no-language", fluidui.ToneWarning, noLanguage,
			fluidui.Button(lokyn.L("Project settings")).ID("no-language-settings").Variant(fluidui.Outline).OnClick(a.openProjectSettings)),
		notice("no-drafts", fluidui.ToneWarning, fluidui.NewProperty(a.noDraftsText())),
		notice("watching", fluidui.ToneNone, a.watching, rescan("rescan")),
		notice("scanning", fluidui.ToneWarning, a.scanning, rescan("rescan-failed")),
		notice("broken", fluidui.ToneWarning, text(func(v projectView) string { return v.Broken })),
		notice("outside", fluidui.ToneWarning, outside,
			fluidui.Button(lokyn.L("Reload or overwrite…")).ID("outside-decide").Variant(fluidui.Outline).
				BindEnabled(a.exporting.idle()).OnClick(a.decideFiles)),
		a.draftNotice(),
		notice("info", fluidui.ToneNone, a.info,
			fluidui.Button(lokyn.L("Close")).ID("info-close").Variant(fluidui.Ghost).OnClick(func() { a.info.Set("") })),
		a.recoveryQuestion(),
		fluidui.FlexColumn(
			a.leftOutNotice(),
			a.translationPanel(),
			notice("locked", fluidui.ToneNone, locked),
			a.unusedPanel(),
			fluidui.FlexRow(
				a.filterPanel(),
				fluidui.FlexRow(
					a.listPanel(),
					a.detailPanel().BindVisible(a.showsKeys()),
					a.expressionPanel().BindVisible(a.shows(filterExpressions)),
					a.renamePanel().BindVisible(a.shows(filterRenames)),
				).Gap(16).Grow(1).Basis(fluidui.Px(0)).
					MinWidth(fluidui.Px(0)).Height(fluidui.Percent(100)),
			).ID(panels).Gap(16).Fluid().Grow(1).Basis(fluidui.Px(0)).MinHeight(fluidui.Px(minPageHeight)),
		).Gap(12).Fluid().Grow(1).BindVisible(a.decided()),
	).Gap(12).Padding(16, 16, 16, 16).Fluid().MinHeight(fluidui.Percent(100))).Fill().WithBeforeLayout(a.fitPanels)
}

// decided tells whether nothing waits for the user's decision about a draft.
func (a *App) decided() fluidui.Ref[bool] {
	return fluidui.Computed(a.view, func(v projectView) bool { return !v.Pending })
}

// fitPanels gives the filters a column of their own, and a button its text, only if there
// is room for it.
func (a *App) fitPanels(ui *fluidui.UI, _ *fluidui.Widget) {
	width := ui.Viewport.W
	narrow := width < 760
	set := func(id string, f func(*fluidui.Widget)) {
		if w, ok := ui.Lookup(id); ok {
			f(w)
		}
	}
	set(filterPanel, func(w *fluidui.Widget) { w.Hidden = narrow })
	set(translateLarge, func(w *fluidui.Widget) { w.Hidden = narrow })
	set(translateSmall, func(w *fluidui.Widget) { w.Hidden = !narrow })
	set(filterSelect, func(w *fluidui.Widget) { w.Hidden = !narrow })
	part := 0.33
	if narrow {
		part = 0.41
	}
	height := float64(minPageHeight)
	if a.filter.Get() == filterExpressions { // The code needs the room more.
		part -= 0.05
		if !isLow(ui) {
			height = 420 // For the buttons, which do not scroll with the rest.
		}
	}
	set(panels, func(w *fluidui.Widget) { w.Flex.MinHeight = fluidui.Px(height) })
	set(listPanel, func(w *fluidui.Widget) { w.Flex.Width = fluidui.Px(min(width*part, 380)) })
}

func (a *App) toolbar() fluidui.Element {
	can := func(f func(projectView) bool) fluidui.Ref[bool] { return fluidui.Computed(a.view, f) }
	return fluidui.FlexRow(
		iconButton(backButton, lucide.ArrowLeft, lokyn.L("Back to the projects"), "", a.back),
		fluidui.Text("").ID("project-name").FontSize(20).Weight(600).
			BindText(fluidui.Computed(a.view, func(v projectView) string { return v.Name })).Truncate().
			Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(60)),
		fluidui.FlexRow(
			iconButton("undo", lucide.Undo2, lokyn.L("Undo"), shortcut("Z"), a.undo).
				BindEnabled(can(func(v projectView) bool { return v.CanUndo })),
			iconButton("redo", lucide.Redo2, lokyn.L("Redo"), shortcut("Shift", "Z"), a.redo).
				BindEnabled(can(func(v projectView) bool { return v.CanRedo })),
			iconButton("rescan-project", lucide.RefreshCw, lokyn.L("Rescan the code"), shortcut("R"), a.rescanNow),
			fluidui.Button(lokyn.L("Translate missing…")).ID(translateLarge).Variant(fluidui.Outline).
				WithTooltip(withShortcut(lokyn.L("Translate every missing text with DeepL"), shortcut("Shift", "T"))).
				BindEnabled(a.translation.idle()).OnClick(a.translateMissing),
			iconButton(translateSmall, lucide.Languages, lokyn.L("Translate every missing text with DeepL"),
				shortcut("Shift", "T"), a.translateMissing).BindEnabled(a.translation.idle()),
			iconButton("project-settings", lucide.Settings, lokyn.L("Project settings"), "", a.openProjectSettings),
			fluidui.Button(lokyn.L("Export")).ID("export-project").
				WithTooltip(withShortcut(lokyn.L("Write the texts into the project"), shortcut("E"))).
				BindEnabled(a.exporting.idle()).OnClick(a.export),
		).Gap(4).Align(fluidui.AlignCenter).NoShrink().BindVisible(a.decided()),
	).Gap(8).Align(fluidui.AlignCenter).Fluid().NoShrink()
}

func iconButton(id string, icon lucide.Icon, label, keys string, do func()) fluidui.Element {
	return fluidui.NewButton(label, fluidui.ButtonProps{
		Variant: fluidui.Ghost, IconOnly: true, Icons: fluidui.IconSlots{Leading: icon},
	}).ID(id).WithTooltip(withShortcut(label, keys)).OnClick(do)
}

// shortcut names Ctrl, or Command on macOS, with the given keys.
func shortcut(keys ...string) string {
	if runtime.GOOS == "darwin" {
		return "⌘" + strings.NewReplacer("Shift", "⇧", "Enter", "↩").Replace(strings.Join(keys, ""))
	}
	names := []string{lokyn.L("Ctrl")}
	for _, key := range keys {
		switch key {
		case "Shift":
			key = lokyn.L("Shift")
		case "Enter":
			key = lokyn.L("Enter")
		}
		names = append(names, key)
	}
	return strings.Join(names, "+")
}

func withShortcut(text, keys string) string {
	if keys == "" {
		return text
	}
	return text + " (" + keys + ")"
}

// onKey handles the shortcuts of the page. It comes before the editing of texts.
func (a *App) onKey(ui *fluidui.UI, key fluidui.Key, mods fluidui.Modifiers) bool {
	if !a.ready() {
		return false
	}
	if mods == (fluidui.Modifiers{}) {
		if ui.Focused() == searchField && (key == fluidui.KeyDown || key == fluidui.KeyEnter) {
			a.enterList()
			return true
		}
		if ui.Focused() == addKeyInput && key == fluidui.KeyEnter { // Its choices are closed.
			a.addTyped()
			return true
		}
		return false
	}
	command, other := mods.Control, mods.Meta
	if runtime.GOOS == "darwin" {
		command, other = other, command
	}
	if !command || other || mods.Alt {
		return false
	}
	switch key = fluidui.Key(strings.ToLower(string(key))); {
	case key == fluidui.KeyV && ui.Focused() == addKeyInput && ui.Clipboard != nil:
		a.pasteKeys(ui)
	case inTextField(ui) && (key == fluidui.KeyZ || key == fluidui.KeyY):
		// The field has an undo of its own. That of the app could change something else.
		a.tellNoUndo(ui, key == fluidui.KeyY || mods.Shift)
		return false
	case key == fluidui.KeyZ:
		if mods.Shift {
			a.redo()
		} else {
			a.undo()
		}
	case key == fluidui.KeyT && mods.Shift:
		a.translateMissing()
	case mods.Shift:
		return false
	case key == fluidui.KeyT:
		a.translateSelected()
	case key == fluidui.KeyF:
		a.find(ui)
	case key == fluidui.KeyR:
		a.rescanNow()
	case key == fluidui.KeyN:
		a.askNewKey()
	case key == fluidui.KeyE:
		a.export()
	case key == fluidui.KeyEnter:
		if a.filter.Get() == filterExpressions {
			a.nextExpression()
		} else {
			a.nextMissing()
		}
	default:
		return false
	}
	return true
}

func inTextField(ui *fluidui.UI) bool {
	w, ok := ui.Lookup(ui.Focused())
	return ok && (w.Kind == fluidui.InputKind || w.Kind == fluidui.TextareaKind)
}

// tellNoUndo says why the shortcut does nothing if the field has nothing to undo, and
// where the undo of the project is.
func (a *App) tellNoUndo(ui *fluidui.UI, redo bool) {
	command, can := fluidui.EditUndo, a.view.Get().CanUndo
	text, elsewhere := lokyn.L("There is nothing to undo."), lokyn.L("This field has nothing to undo. Use the Undo button to take back the last change in the project.")
	if redo {
		command, can = fluidui.EditRedo, a.view.Get().CanRedo
		text, elsewhere = lokyn.L("There is nothing to redo."), lokyn.L("This field has nothing to redo. Use the Redo button to repeat the last change in the project.")
	}
	switch {
	case ui.CurrentEditTarget().Supports(command):
		a.info.Set("")
	case can:
		a.info.Set(elsewhere)
	default:
		a.info.Set(text)
	}
}

func (a *App) undo() {
	if s := a.current(); s != nil {
		a.info.Set("")
		a.problem.Set("")
		s.ws.Undo()
	}
}

func (a *App) redo() {
	s := a.current()
	if s == nil {
		return
	}
	a.info.Set("")
	a.problem.Set("")
	if err := s.ws.Redo(); err != nil {
		a.fail(err)
	}
}
