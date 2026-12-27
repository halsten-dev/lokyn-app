// Package ui is the window of the app. It shows the rules of the workspace and has none
// of its own.
package ui

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/deepl"
	"github.com/halsten-dev/lokyn-app/internal/settings"
	"github.com/halsten-dev/lokyn-app/internal/watch"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// Config holds what the app needs from the system.
type Config struct {
	Settings settings.Settings
	// SettingsErr tells why the settings could not be read. As long as it is set,
	// nothing is saved over them.
	SettingsErr error
	ConfigDir   string // Of the settings.
	StateDir    string // Of the recovery drafts.
	Path        string // A folder to open at the start, or empty.
	// PickFolder asks the user for a folder. It returns "" if the user cancels, and is
	// never called on the UI thread.
	PickFolder func(title string) (string, error)
	// Raise brings the window to the front, when a question appears that the app needs an
	// answer to before it can end. It may be nil.
	Raise func()
}

// The pages.
const (
	pageStart     = "start"
	pageCreate    = "create"
	pageWorkspace = "workspace"
	pageSettings  = "settings" // Of the app.
	pageProject   = "project-settings"
)

// App is the content of the window. Its exported methods can be called from any
// goroutine.
//
// Fluid UI runs every Do action of a window one after the other, so nothing slow is done
// in one, nor on the UI thread: it gets a goroutine of its own, and properties and post
// bring the result back.
type App struct {
	config Config
	ui     atomic.Pointer[fluidui.UI]

	page        *fluidui.Property[string]
	loading     *fluidui.Property[string] // What is being opened, for the user, or empty.
	cancellable *fluidui.Property[bool]
	problem     *fluidui.Property[string] // Why the last action failed, or empty.
	// leaveProblem is the text of question, or empty.
	leaveProblem *fluidui.Property[string]
	leaveOpen    *fluidui.Property[bool]
	leaveEdits   *fluidui.Property[bool] // The question is about edits, which can be exported.

	recent *fluidui.Property[[]recentProject]
	create createForm
	view   *fluidui.Property[projectView]
	// watching and scanning tell why the window may be out of date, or are empty.
	watching, scanning *fluidui.Property[string]
	// outside tells that files and unexported edits have both changed.
	outside    *fluidui.Property[bool]
	deciding   *fluidui.Property[bool] // The draft is being restored or discarded.
	askDiscard *fluidui.Property[bool]

	// What the list of keys shows is chosen by filter, one of the filter constants, and
	// by search. selected is the key of the detail.
	filter, search *fluidui.Property[string]
	selected       *fluidui.Property[selection]
	filters        *fluidui.Property[[]filterRow]
	rows           *fluidui.Property[[]keyRow]
	noRows         *fluidui.Property[string] // Why there are none, or empty.
	info           *fluidui.Property[string] // What the last action did not do, or empty.
	listing        sync.Mutex                // Guards shown and shownVars.
	shown          shownKeys
	shownVars      shownExpressions
	toReveal       atomic.Bool // The list has to scroll to the selected key.
	detail         keyDetail   // Belongs to the UI thread, except its properties.
	askSingular    *fluidui.Property[bool]
	unused         unusedKeys
	renames        renameView
	newKey         newKeyForm
	translation    translation
	exporting      exporting
	recovery       recovery
	keyForm        settingsForm
	projectForm    projectForm
	// settingsProblem is about the user's own files. replacedSettings says that saving replaces
	// settings that could not be read. Both can be empty.
	settingsProblem, replacedSettings *fluidui.Property[string]

	// expression is the selected one, or empty.
	expression          *fluidui.Property[engine.Var]
	expressionRowsShown *fluidui.Property[[]expressionRow]
	noExpressions       *fluidui.Property[string] // Why there are none, or empty.
	links               linkEditor                // Belongs to the UI thread, except its properties.
	unconfirmed         *fluidui.Property[unconfirmedLists]
	version             atomic.Int64 // Counts the changes of the open project.
	clicks              clicks
	frame               int64 // Counts the frames. Belongs to the UI thread.
	leaveDrawn          leaveDrawn
	leaveNote           *fluidui.Property[string]

	picking atomic.Bool
	saving  sync.Mutex // Held while the settings are written. Taken before mu.
	// settingsErr tells why the settings could not be read. Until the user saves others, the
	// file stays as it is. Guarded by saving.
	settingsErr error
	// switching is held while the open project is replaced or closed, which can take
	// some time. Never taken on the UI thread. Taken before mu.
	switching  sync.Mutex
	refreshing sync.Mutex // Keeps an older view from replacing a newer one.

	mu       sync.Mutex // Guards what follows and is only held for a moment.
	settings settings.Settings
	opening  int    // Counts the requests to open a project. Only the newest one matters.
	waiting  bool   // The newest request has not ended.
	next     string // The page to show once nothing is opened or left, or empty for the current one.
	leaves   int    // How often a project is being left, or is about to be.
	// afterLeave is what LeaveThen has to do once the project that is being left is closed.
	afterLeave func()
	session    *session
	question   *leaveQuestion

	// Replaced by tests.
	openWorkspace func(dir string, o workspace.Options) (*workspace.Workspace, error)
	startWatch    func(root string, extra []string, on func(watch.Kind)) (stop func(), err error)
	newTranslator func(key string) workspace.Translator
	checkKey      func(ctx context.Context, key string) error
	closed        func(root string) // Told when a project that nobody waits for is closed.
	checkLink     func(*workspace.Workspace, engine.Var, engine.Key) (keyCheck, bool)
	// checkTime is how long the UI thread may check keys before the rest goes to the
	// background.
	checkTime time.Duration
	now       func() time.Time
}

func New(c Config) *App {
	a := &App{
		config:       c,
		page:         fluidui.NewProperty(pageStart),
		loading:      fluidui.NewProperty(""),
		cancellable:  fluidui.NewProperty(false),
		problem:      fluidui.NewProperty(""),
		leaveProblem: fluidui.NewProperty(""),
		recent:       fluidui.NewProperty([]recentProject(nil)),
		create:       newCreateForm(),
		view:         fluidui.NewProperty(projectView{}),
		watching:     fluidui.NewProperty(""),
		scanning:     fluidui.NewProperty(""),
		outside:      fluidui.NewProperty(false),
		deciding:     fluidui.NewProperty(false),
		askDiscard:   fluidui.NewProperty(false),
		filter:       fluidui.NewProperty(filterAll),
		search:       fluidui.NewProperty(""),
		selected:     fluidui.NewProperty(selection{}),
		filters:      fluidui.NewProperty(filterRows(projectView{})),
		rows:         fluidui.NewProperty([]keyRow(nil)),
		noRows:       fluidui.NewProperty(""),
		info:         fluidui.NewProperty(""),
		detail:       newKeyDetail(),
		askSingular:  fluidui.NewProperty(false),
		unused:       newUnusedKeys(),
		renames:      newRenameView(),
		leaveNote:    fluidui.NewProperty(""),
		newKey:       newNewKeyForm(),
		translation:  newTranslation(),
		exporting:    newExporting(),
		recovery:     newRecovery(),
		keyForm:      newSettingsForm(),
		projectForm:  newProjectForm(),
		settingsErr:  c.SettingsErr,
		leaveOpen:    fluidui.NewProperty(false),
		leaveEdits:   fluidui.NewProperty(false),

		expression:          fluidui.NewProperty(engine.Var("")),
		expressionRowsShown: fluidui.NewProperty([]expressionRow(nil)),
		noExpressions:       fluidui.NewProperty(""),
		links:               newLinkEditor(),
		unconfirmed:         fluidui.NewProperty(unconfirmedLists{}),

		settings:      c.Settings,
		openWorkspace: workspace.Open,
		startWatch:    watch.Start,
		newTranslator: func(key string) workspace.Translator { return deepl.New(key) },
		checkKey:      func(ctx context.Context, key string) error { return deepl.New(key).Check(ctx) },
		closed:        func(string) {},
		checkLink:     checkLink,
		checkTime:     8 * time.Millisecond,
		now:           time.Now,
	}
	a.settingsProblem = fluidui.NewProperty(a.startProblem())
	a.replacedSettings = fluidui.NewProperty(a.replacedText())
	show := func() {
		if s := a.current(); s != nil {
			s.touch()
		}
	}
	a.filter.Watch(func(string) {
		a.info.Set("")
		show()
		a.post(a.showExpression)
		a.post(a.showRename)
	})
	a.search.Watch(func(string) { a.info.Set(""); show() })
	a.selected.Watch(func(selection) {
		a.info.Set("")
		show()
		a.post(a.showDetail)
	})
	a.expression.Watch(func(engine.Var) {
		a.info.Set("")
		show()
		a.post(a.showExpression)
	})
	a.renames.selected.Watch(func(renameRow) {
		a.info.Set("")
		a.post(a.showRename)
	})
	a.showRecent(c.Settings.Recent)
	return a
}

// Attach gives the app the UI that shows its Content, and starts it.
func (a *App) Attach(ui *fluidui.UI) {
	a.ui.Store(ui)
	ui.OnKey = func(key fluidui.Key, mods fluidui.Modifiers) bool { return a.onKey(ui, key, mods) }
	ui.OnEvent = a.onFieldEvent
	if locale, err := fluidui.NewLocale(a.config.Settings.Language); err == nil {
		ui.SetLocale(locale) // The toolkit's own words.
	}
	go a.checkRecent()
	if a.config.Path != "" {
		a.OpenProject(a.config.Path)
	} else {
		a.focus(openButton)
	}
}

// minPageHeight is what the notices leave to the page. If the window is too small for
// both, all of it scrolls.
const minPageHeight = 280

// Content is everything in the window.
func (a *App) Content() fluidui.Element {
	pages := fluidui.Pages(a.page).
		Page(pageStart, a.startPage()).
		Page(pageCreate, a.createPage()).
		Page(pageWorkspace, a.workspacePage()).
		Page(pageSettings, a.settingsPage()).
		Page(pageProject, a.projectPage())
	return a.guardClicks(fluidui.FlexColumn(
		fluidui.ScrollArea(fluidui.FlexColumn(
			notice("problem", fluidui.ToneDestructive, a.problem,
				fluidui.Button(lokyn.L("Close")).ID("problem-dismiss").Variant(fluidui.Ghost).Small().
					OnClick(func() { a.problem.Set("") })).Margin(16, 24, 0, 24),
			a.loadingPanel(),
			fluidui.FlexColumn(pages).Fluid().Grow(1).Basis(fluidui.Px(0)).MinHeight(fluidui.Px(minPageHeight)).
				BindVisible(fluidui.Computed(a.loading, func(what string) bool { return what == "" })),
		).Fluid().MinHeight(fluidui.Percent(100))).Fill(),
		a.discardDialog(),
		a.singularDialog(),
		a.removeDialog(),
		a.brokenDialog(),
		a.newKeyDialog(),
		a.translationDialog(),
		a.noDeepLDialog(),
		a.exportDialog(),
		a.leaveDialog(),
	).Fill())
}

// loadingPanel takes the place of the pages, so that nothing below can be used.
func (a *App) loadingPanel() fluidui.Element {
	return fluidui.FlexColumn(
		fluidui.NewSpinner(),
		fluidui.Text("").ID("loading").BindText(a.loading).TextAlign(fluidui.TextAlignCenter),
		fluidui.Button(lokyn.L("Cancel")).ID("cancel-opening").Variant(fluidui.Outline).
			BindVisible(a.cancellable).OnClick(a.cancelOpening),
	).Gap(16).Padding(24).Grow(1).Fluid().Align(fluidui.AlignCenter).Justify(fluidui.JustifyCenter).
		BindVisible(filled(a.loading))
}

// post runs f on the UI thread, if there is a window.
func (a *App) post(f func(ui *fluidui.UI)) {
	if ui := a.ui.Load(); ui != nil {
		ui.Post(func() { f(ui) })
	}
}

// focus moves the keyboard focus to a control of a page that was just shown, unless the
// user is somewhere already.
func (a *App) focus(id string) {
	a.post(func(ui *fluidui.UI) {
		if ui.Focused() == "" {
			ui.RestoreFocus(id) // FocusWidget would open the tooltip, even after a click.
		}
	})
}

// setField changes a text field from outside, but never under the user's hands.
func (a *App) setField(id string, field *fluidui.Property[string], text string) {
	a.post(func(ui *fluidui.UI) {
		if ui.Focused() != id {
			field.Set(text)
		}
	})
}

// fail tells the user why an action failed.
func (a *App) fail(err error) { a.problem.Set(message(err)) }
