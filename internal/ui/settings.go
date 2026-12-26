package ui

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/deepl"
	"github.com/halsten-dev/lokyn-app/internal/settings"
)

const (
	keyField       = "settings-key"
	saveSettingsID = "settings-save"
)

// settingsForm holds what the user enters in the settings of the app. The key stays in it only as
// long as the page is there.
type settingsForm struct {
	key, language *fluidui.Property[string]
	result        *fluidui.Property[string] // Of the test, or empty.
	testing       *fluidui.Property[bool]
	saving        *fluidui.Property[bool]
	saved         *fluidui.Property[string] // What the last saving did, or empty.
	drawn         gate[string]
	note          *fluidui.Property[string]

	mu     *sync.Mutex // Guards what follows.
	test   int         // Only the newest test counts.
	cancel context.CancelFunc
}

func newSettingsForm() settingsForm {
	on, text := fluidui.NewProperty[bool], fluidui.NewProperty[string]
	f := settingsForm{key: text(""), language: text(""), result: text(""), testing: on(false), saving: on(false), saved: text(""),
		note: text(""), mu: &sync.Mutex{}}
	f.key.MarkSecret()
	return f
}

// languages are those that the app has texts in, under their own names.
var languages = []fluidui.SelectOption{{Value: "en", Label: "English"}, {Value: "fr", Label: "Français"}, {Value: "de", Label: "Deutsch"}}

// showSettings shows the settings as they are now.
func (a *App) showSettings() {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := &a.keyForm
	f.key.Set(a.settings.DeepLKey.Text())
	f.language.Set(a.settings.Language)
	a.show(pageSettings)
}

// forget ends a test and drops the key.
func (f *settingsForm) forget() {
	f.stopTest()
	f.key.Set("")
	f.saved.Set("")
	f.note.Set("")
}

// stopTest cancels a test, and drops the result of the last one.
func (f *settingsForm) stopTest() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.test++
	if f.cancel != nil {
		f.cancel()
		f.cancel = nil
	}
	f.testing.Set(false)
	f.result.Set("")
}

// testKey asks DeepL about the key in the field, whether it is saved or not.
func (a *App) testKey() {
	f := &a.keyForm
	f.stopTest()
	key := strings.TrimSpace(f.key.Get())
	ctx, cancel := context.WithCancel(context.Background())
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancel = cancel
	f.testing.Set(true)
	test := f.test
	go func() {
		err := a.checkKey(ctx, key)
		cancel()
		text := testedText(err)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.test != test {
			return // It was cancelled, or is about another key.
		}
		f.cancel = nil
		f.testing.Set(false)
		f.result.Set(text)
		a.post(func(ui *fluidui.UI) { ui.Announce(text) })
	}()
}

// testedText tells what DeepL says about a key, on the page where the key is.
func testedText(err error) string {
	var connection *url.Error
	switch {
	case err == nil:
		return lokyn.L("DeepL accepts this key.")
	case errors.Is(err, deepl.ErrNoKey):
		return lokyn.L("Enter a key first. You find it in your DeepL account, under API keys.")
	case errors.Is(err, deepl.ErrKeyRefused):
		return lokyn.L("DeepL refused this key. Copy it again from your DeepL account, under API keys.")
	case errors.As(err, &connection):
		return lokyn.L("DeepL could not be reached. Check your connection to the internet and try again.") + "\n" + detail(err)
	}
	return message(err)
}

// saveSettings keeps what the user entered and uses it at once. It replaces a file that could
// not be read, since the page says so.
func (a *App) saveSettings() {
	f := &a.keyForm
	if f.saving.Get() {
		return
	}
	if !f.drawn.allows(a, a.replacedSettings.Get()) {
		a.tellTooEarly(f.note)
		return
	}
	key, language := settings.NewKey(strings.TrimSpace(f.key.Get())), f.language.Get()
	a.problem.Set("")
	f.note.Set("")
	f.saved.Set("")
	f.saving.Set(true)
	go func() {
		defer f.saving.Set(false)
		err := a.changeSettings(func(s *settings.Settings) {
			s.DeepLKey = key
			if language != "" {
				s.Language = language
			}
		}, true)
		if s := a.current(); s != nil {
			s.ws.SetTranslator(a.translator())
		}
		text := lokyn.L("The settings are saved.")
		if err != nil {
			a.fail(err)
			text = lokyn.L("The settings could not be saved. They count until you close the app.")
		}
		f.saved.Set(text)
		a.post(func(ui *fluidui.UI) { ui.Announce(text) })
	}()
}

var errNoConfigDir = errors.New("the user folder for settings was not found")

// updateSettings changes the settings and saves them, unless that would replace settings
// that could not be read. Not to be called on the UI thread.
func (a *App) updateSettings(change func(*settings.Settings)) {
	if err := a.changeSettings(change, false); err != nil {
		a.fail(err)
	}
}

// changeSettings is updateSettings. If asked is true, the user wants them saved in any case.
func (a *App) changeSettings(change func(*settings.Settings), asked bool) error {
	a.saving.Lock()
	defer a.saving.Unlock()
	a.mu.Lock()
	change(&a.settings)
	s := a.settings
	a.mu.Unlock()
	a.showRecent(s.Recent)
	switch {
	case a.settingsErr != nil && !asked:
		return nil
	case a.config.ConfigDir == "":
		return errNoConfigDir // A file without a folder would go into the current one.
	}
	if err := settings.Save(a.config.ConfigDir, s); err != nil {
		return err
	}
	if a.settingsErr != nil {
		a.settingsErr = nil
		a.settingsProblem.Set(a.startProblem())
		a.replacedSettings.Set("")
	}
	return nil
}

// startProblem tells what is wrong with the user's own files, or is empty. Called with
// saving, or before there is a window.
func (a *App) startProblem() string {
	var problems []string
	if a.settingsErr != nil {
		problems = append(problems, lokyn.L("The app settings could not be read. The app uses its defaults and does not save anything over them until you save the settings.")+
			"\n"+detail(a.settingsErr))
	}
	if text := a.noDraftsText(); text != "" {
		problems = append(problems, text)
	}
	return strings.Join(problems, "\n")
}

// replacedText says what saving does to settings that could not be read, or is empty.
func (a *App) replacedText() string {
	if a.settingsErr == nil || a.config.ConfigDir == "" {
		return ""
	}
	return lokyn.L("The app settings could not be read. Saving replaces the old file with what is here.") + "\n" + detail(a.settingsErr)
}

func (a *App) settingsPage() fluidui.Element {
	f := &a.keyForm
	part := func(label, help string, parts ...fluidui.Element) fluidui.Element {
		return fluidui.FlexColumn(append([]fluidui.Element{
			fluidui.Text(label).Weight(600), fluidui.Text(help).Muted().FontSize(13),
		}, parts...)...).Gap(6).Fluid()
	}
	key := fluidui.Input().ID(keyField).AccessibleName(lokyn.L("DeepL key")).BindValue(f.key).Fluid().
		OnChange(func(string) { f.stopTest(); f.saved.Set("") })
	key.Widget.Password = true
	// The toolkit masks the text and takes Copy out of the menu, but not from the keyboard.
	key.Widget.OnKey = func(k fluidui.Key, mods fluidui.Modifiers) bool {
		return (mods.Control || mods.Meta) && (k == fluidui.KeyC || k == fluidui.KeyX)
	}
	later := fluidui.Computed(f.language, func(language string) string {
		if language == a.config.Settings.Language {
			return ""
		}
		return lokyn.L("The app uses the new language the next time it starts, once you have saved it.")
	})
	idle := fluidui.Computed(f.saving, func(on bool) bool { return !on })
	return column(
		title(lokyn.L("Settings")),
		notice("settings-replaced", fluidui.ToneWarning, a.replacedSettings),
		part(lokyn.L("DeepL key"), lokyn.L("The app translates with DeepL. The key is in your DeepL account, under API keys. A free account is enough. The key stays on this computer and is never written into a project."),
			key,
			fluidui.FlexRow(
				fluidui.Button(lokyn.L("Test key")).ID("key-test").Variant(fluidui.Outline).OnClick(a.testKey).
					BindVisible(fluidui.Computed(f.testing, func(on bool) bool { return !on })),
				fluidui.Text(lokyn.L("Asking DeepL…")).ID("key-testing").BindVisible(f.testing),
				fluidui.Button(lokyn.L("Cancel")).ID("key-cancel").Variant(fluidui.Outline).OnClick(f.stopTest).BindVisible(f.testing),
			).Gap(8).Align(fluidui.AlignCenter),
			fluidui.Text("").ID("key-result").BindText(f.result).Fluid().BindVisible(filled(f.result))),
		part(lokyn.L("Language"), lokyn.L("The language of the app itself, not of your projects."),
			fluidui.Select().ID("settings-language").AccessibleName(lokyn.L("Language")).Options(languages).BindValue(f.language).Fluid().
				OnOpenChange(func(open bool) {
					if !open {
						a.popupClosed()
					}
				}),
			fluidui.Text("").ID("language-later").BindText(later).Fluid().BindVisible(filled(later))),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Save")).ID(saveSettingsID).BindEnabled(idle).OnClick(a.saveSettings),
			fluidui.Button(lokyn.L("Back")).ID("settings-back").Variant(fluidui.Outline).OnClick(a.goHome),
			fluidui.Text("").ID("settings-saved").BindText(f.saved).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
		).Gap(8).Align(fluidui.AlignCenter).Fluid().WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
			f.drawn.draw(a, ui, w, a.replacedSettings.Get())
		}),
		smallText("settings-note", f.note),
	)
}
