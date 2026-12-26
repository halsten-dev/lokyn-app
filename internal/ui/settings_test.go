package ui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/deepl"
	"github.com/halsten-dev/lokyn-app/internal/settings"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const secret = "0123-secret-key:fx"

// useServer has keys tested with a server of the test.
func useServer(t *testing.T, answer http.HandlerFunc) (use func(*App), stop func()) {
	t.Helper()
	server := httptest.NewServer(answer)
	t.Cleanup(server.Close)
	return func(a *App) {
		a.checkKey = func(ctx context.Context, key string) error { return deepl.NewAt(server.URL, key).Check(ctx) }
	}, server.Close
}

// openSettings starts the app on its settings.
func openSettings(t *testing.T, c Config, prepare ...func(*App)) (*App, *harness) {
	t.Helper()
	a, x := start(t, c, prepare...)
	x.waitOn(openButton)
	x.click("open-settings")
	x.waitOn(keyField)
	return a, x
}

func (x *harness) enterKey(key string) {
	x.t.Helper()
	x.click(keyField)
	x.key("a", ctrl)
	x.typeText(key)
}

func TestSettingsTestKey(t *testing.T) {
	t.Parallel()
	status := http.StatusOK
	var sent string
	use, stop := useServer(t, func(w http.ResponseWriter, r *http.Request) {
		sent = r.Header.Get("Authorization")
		w.WriteHeader(status)
		_, _ = fmt.Fprintf(w, `{"message": "about %s"}`, secret)
	})
	a, x := openSettings(t, testConfig(t), use)
	result := func(want string) {
		t.Helper()
		x.click("key-test")
		x.wait(func() bool { return strings.Contains(x.find("key-result").Text, want) })
		if strings.Contains(x.find("key-result").Text, "secret") {
			t.Error("the message has the key")
		}
	}
	result("Enter a key first")
	x.enterKey(secret)
	if x.on("key-result") {
		t.Error("the result is about another key")
	}
	result("DeepL accepts this key")
	if sent != "DeepL-Auth-Key "+secret { // It is not saved yet.
		t.Errorf("tested %q", sent)
	}
	if a.translator() != nil {
		t.Error("testing saves the key")
	}
	status = http.StatusForbidden
	result("DeepL refused this key")
	status = 456
	result("usage limit")
	status = http.StatusTeapot
	result("418")
	stop()
	result("could not be reached")
}

func TestSettingsCancelTheTest(t *testing.T) {
	t.Parallel()
	arrived := make(chan struct{}, 9)
	use, _ := useServer(t, func(_ http.ResponseWriter, r *http.Request) { arrived <- struct{}{}; <-r.Context().Done() })
	_, x := openSettings(t, testConfig(t), use)
	x.enterKey(secret)
	x.click("key-test")
	<-arrived
	x.waitOn("key-cancel")
	x.click("key-cancel")
	x.wait(func() bool { return x.on("key-test") && !x.on("key-cancel") })
	if text := x.find("key-result").Text; text != "" {
		t.Errorf("after cancelling: %q", text)
	}
	// Another key makes the test outdated.
	x.click("key-test")
	<-arrived
	x.click(keyField)
	x.typeText("x")
	x.wait(func() bool { return x.on("key-test") && !x.on("key-cancel") })
	if x.on("key-result") {
		t.Error("a result about another key")
	}
}

// The key is on no way out of the window but the one to DeepL.
func TestSettingsKeyIsHidden(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Settings.DeepLKey = settings.NewKey(secret)
	a, x := openSettings(t, c)
	copied := &clipboard{}
	x.ui.Clipboard = copied
	check := func() {
		t.Helper()
		for _, w := range x.ui.Inspect() {
			if strings.Contains(fmt.Sprintf("%+v", w), "secret") {
				t.Errorf("the automation sees %+v", w)
			}
		}
		if text := fmt.Sprintf("%+v", x.ui.AccessibilityTree()); strings.Contains(text, "secret") {
			t.Error("the accessibility tree has the key")
		}
		for _, e := range x.ui.AccessibilityAnnouncements(0) {
			if strings.Contains(fmt.Sprintf("%+v", e), "secret") {
				t.Errorf("announced: %+v", e)
			}
		}
	}
	check()
	field := func() string { w, _ := x.ui.Lookup(keyField); return w.Text } // As the field has it, not as anybody sees it.
	if field() != secret {
		t.Error("the field does not hold the saved key")
	}
	x.click(keyField)
	x.key("a", ctrl)
	x.key("c", ctrl)
	x.key("x", ctrl)
	if copied.text != "" {
		t.Errorf("copied %q", copied.text)
	}
	x.enterKey(secret + "2")
	check()
	if !a.keyForm.key.Secret() {
		t.Error("a recording of the window would have the key")
	}
	if text := fmt.Sprintf("%+v %+v", a.settings, a.config); strings.Contains(text, "secret") {
		t.Errorf("printed: %s", text)
	}
	x.click("settings-back")
	x.wait(func() bool { return a.keyForm.key.Get() == "" && field() == "" }) // It is not kept longer than needed.
	x.click("open-settings")
	x.wait(func() bool { return field() == secret })
	x.key(fluidui.KeyTab, plain) // The field has the focus now, and Back is not clicked.
	a.showSettings()
	x.click(keyField)
	x.typeText("typed")
	a.show(pageStart)
	x.wait(func() bool { return field() == "" })
}

func TestSettingsSave(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	a, x := start(t, c, (&fakeTranslator{}).use)
	x.waitOn("project-name")
	x.click(translateLarge)
	x.waitOn("no-deepl-settings")
	x.click("no-deepl-settings")
	x.waitOn(keyField)
	if x.on("language-later") {
		t.Error("the language did not change")
	}
	x.enterKey(" " + secret + " ")
	a.keyForm.language.Set("fr")
	x.waitOn("language-later")
	x.click("settings-save")
	x.waitText("The settings are saved")
	if x.find("language-later").Text == "" {
		t.Error("nothing tells when the language changes")
	}
	x.click("settings-back")
	x.waitOn("project-name")
	x.click(translateLarge) // Without opening the project again.
	x.waitOn("translate-keep")
	x.click("translate-keep")
	x.wait(func() bool { return a.text("one", "fr") == "fr(One)" })

	saved, err := settings.Load(c.ConfigDir, t.TempDir())
	must(t, err)
	if saved.DeepLKey.Text() != secret || saved.Language != "fr" || len(saved.Recent) != 1 {
		t.Errorf("saved %+v", saved)
	}
	if content := a.disk(t, engine.PROJECT_DIR_NAME+"/"+engine.PROJECT_FILE_NAME); strings.Contains(content, "secret") {
		t.Error("the project has the key")
	}
}

// Taking the key away counts at once too.
func TestSettingsRemoveTheKey(t *testing.T) {
	t.Parallel()
	a, x := project(t, small)
	a.showSettings()
	x.waitOn(keyField)
	x.click(keyField)
	x.key("a", ctrl)
	x.key(fluidui.KeyBackspace, plain)
	x.click("settings-save")
	x.waitText("The settings are saved")
	if _, err := a.current().ws.TranslateKey(t.Context(), "apple", false); !errors.Is(err, workspace.ErrNoTranslator) {
		t.Errorf("error = %v", err)
	}
}

func TestSettingsThatCouldNotBeRead(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	file := filepath.Join(c.ConfigDir, "settings.toml")
	must(t, os.WriteFile(file, []byte("not = [settings"), 0o600))
	c.Settings, c.SettingsErr = settings.Load(c.ConfigDir, t.TempDir())
	if c.SettingsErr == nil {
		t.Fatal("no error")
	}
	a, x := start(t, c)
	a.updateSettings(func(s *settings.Settings) { s.AddRecent("/shop") })
	if content, _ := os.ReadFile(file); string(content) != "not = [settings" {
		t.Fatalf("replaced without being asked: %q", content)
	}
	x.waitOn("settings-problem")
	x.click("open-settings")
	x.waitOn(keyField)
	if !x.sees("replaces the old file") {
		t.Error("nothing tells what saving does")
	}
	x.enterKey(secret)
	x.click("settings-save")
	x.waitText("The settings are saved")
	if x.sees("replaces the old file") {
		t.Error("the warning stays")
	}
	x.click("settings-back")
	x.waitOn(openButton)
	if x.on("settings-problem") {
		t.Error("the problem stays")
	}
	a.updateSettings(func(s *settings.Settings) { s.AddRecent("/other") })
	saved, err := settings.Load(c.ConfigDir, t.TempDir())
	must(t, err)
	if saved.DeepLKey.Text() != secret || !slices.Equal(saved.Recent, []string{"/other", "/shop"}) {
		t.Errorf("saved %+v", saved)
	}
}

func TestSettingsCannotBeSaved(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.ConfigDir = filepath.Join(c.ConfigDir, "file")
	must(t, os.WriteFile(c.ConfigDir, nil, 0o600))
	a, x := openSettings(t, c)
	x.enterKey(secret)
	x.click("settings-save")
	x.waitText("until you close the app")
	if a.problem.Get() == "" || strings.Contains(a.problem.Get(), "secret") {
		t.Errorf("the reason is %q", a.problem.Get())
	}

	c.ConfigDir = "" // There is no user folder. The folder of the program is not one.
	_, x = openSettings(t, c)
	x.enterKey(secret)
	x.click("settings-save")
	x.waitText("until you close the app")
	if _, err := os.Stat("settings.toml"); err == nil {
		_ = os.Remove("settings.toml")
		t.Error("saved into the current folder")
	}
}

// openProjectSettings opens twoKeys on its settings.
func openProjectSettings(t *testing.T) (*App, *harness) {
	t.Helper()
	a, x := project(t, twoKeys)
	x.click("project-settings")
	x.waitOn("project-save")
	x.wait(func() bool { return x.find("project-export").Text == "tr" && len(a.projectForm.languages.Get()) == 2 })
	return a, x
}

func (a *App) setLanguages(x *harness, all ...string) {
	a.post(func(ui *fluidui.UI) { _ = a.projectForm.tags.SetTags(all) })
	x.settle()
	a.projectForm.languages.Set(all)
	x.settle()
}

func TestProjectSettingsRemoveALanguage(t *testing.T) {
	t.Parallel()
	a, x := openProjectSettings(t)
	if x.on("project-changes") {
		t.Error("nothing is changed yet")
	}
	a.setLanguages(x, "en")
	if text := x.find("project-changes").Text; !strings.Contains(text, "tr/fr.json stays") || !strings.Contains(text, "fr") {
		t.Errorf("the page says %q", text)
	}
	x.click("project-save")
	x.waitOn("project-name")
	x.waitText("project settings are saved")
	if got := a.current().ws.Project().ManagedLanguages; !slices.Equal(got, []engine.Lang{"en"}) {
		t.Errorf("languages %q", got)
	}
	a.requireDisk(t, "tr/fr.json", `"a": "Ah"`)
}

func TestProjectSettingsWithUnexportedTexts(t *testing.T) {
	t.Parallel()
	a, x := openProjectSettings(t)
	must(t, a.current().ws.SetText("b", "fr", workspace.FormOne, "Beh"))
	a.setLanguages(x, "en")
	x.click("project-save")
	x.waitText("Export or undo them first")
	if a.text("b", "fr") != "Beh" || !x.on("project-save") {
		t.Error("the text is gone, or what was entered")
	}
}

func TestProjectSettingsFolder(t *testing.T) {
	t.Parallel()
	f := &fakeWatch{}
	a, x := project(t, twoKeys, f.use)
	x.click("project-settings")
	x.waitOn("project-save")
	x.click("project-export")
	x.key("a", ctrl)
	x.typeText("../out")
	x.click("project-save")
	x.waitOn("project-export-error")
	x.click("project-export")
	x.key("a", ctrl)
	x.typeText("new")
	if text := x.find("project-changes").Text; !strings.Contains(text, "The files in tr stay") {
		t.Errorf("the page says %q", text)
	}
	x.click("project-save")
	x.waitOn("project-name")
	x.wait(func() bool { _, _, folder, _ := f.state(); return folder == "new" })
	a.requireDisk(t, "tr/fr.json", `"a": "Ah"`)
	if a.text("a", "fr") != "Ah" || a.disk(t, "new/fr.json") != "" {
		t.Error("the texts did not come along, or were exported")
	}

	// The watching follows a folder that comes with a reload too.
	p := a.current().ws.Project()
	p, err := p.WithSettings("tr", []string{"en", "fr"})
	must(t, err)
	must(t, engine.ProjectSave(&p))
	_, _, _, on := f.state()
	done := make(chan struct{})
	go func() { on(1); close(done) }() // As the watcher does. Stopping it there would never end.
	x.waitOn("outside")
	<-done
	x.click("outside-decide")
	x.waitOn("export-reload")
	x.click("export-reload")
	x.wait(func() bool { _, _, folder, _ := f.state(); return folder == "tr" })
}

// What was chosen for other settings than there are now does not count.
func TestProjectSettingsChangedOutside(t *testing.T) {
	t.Parallel()
	a, x := openProjectSettings(t)
	a.setLanguages(x, "en", "fr", "de")
	x.pass(700 * ms)
	a.refreshing.Lock()
	must(t, a.current().ws.UpdateProject("tr", []string{"en", "fr", "it"}))
	x.press1("project-save")
	x.wait(func() bool { return strings.Contains(a.problem.Get(), "changed outside the app") })
	a.refreshing.Unlock()
	if got := a.current().ws.Project().ManagedLanguages; !slices.Contains(got, "it") {
		t.Errorf("languages %q", got)
	}
}

// A project that is opened from elsewhere does not get the settings of the one before.
func TestProjectSettingsOfAnotherProject(t *testing.T) {
	t.Parallel()
	a, x := openProjectSettings(t)
	a.setLanguages(x, "en")
	a.OpenProject(newProject(t, "second"))
	x.waitProject("second")
	a.saveProject() // Whatever calls it.
	time.Sleep(20 * time.Millisecond)
	if got := a.current().ws.Project().ManagedLanguages; len(got) != 2 {
		t.Errorf("languages %q", got)
	}
	x.click("project-settings")
	x.wait(func() bool { return x.on("project-save") && len(a.projectForm.languages.Get()) == 2 })
}

// A running translation ends first, and what it brought is kept.
func TestProjectSettingsDuringATranslation(t *testing.T) {
	t.Parallel()
	f, started := waitingTranslator()
	a, x := project(t, files{"a.go": twoKeys["a.go"], "tr/en.json": twoKeys["tr/en.json"]}, f.use)
	x.click(translateLarge)
	x.waitOn("translate-keep")
	x.click("translate-keep")
	<-started
	x.click("project-settings")
	x.waitOn("project-save")
	a.setLanguages(x, "en", "fr", "de")
	x.click("project-save")
	x.wait(func() bool { return len(a.current().ws.Project().ManagedLanguages) == 3 })
	if got := a.text("a", "fr"); got != "fr(A)" {
		t.Errorf("the translation is %q", got)
	}
}

func TestSettingsSmallWindow(t *testing.T) {
	t.Parallel()
	a, x := openProjectSettings(t)
	x.ui.Viewport.W, x.ui.Viewport.H = 480, 400
	x.settle()
	for page, ids := range map[string][]string{
		pageProject:  {"project-export", "project-languages::input", "project-save", "project-back"},
		pageSettings: {keyField, "key-test", "settings-language", "settings-save", "settings-back"},
	} {
		a.page.Set(page)
		x.settle()
		for _, id := range ids {
			x.reach(id)
		}
		for _, w := range x.ui.Inspect() {
			if !w.Hidden && w.Text != "" && w.Bounds.X+w.Bounds.W > 480 {
				t.Errorf("%s: %q ends at %v", page, w.Text, w.Bounds.X+w.Bounds.W)
			}
		}
	}
	a.page.Set(pageWorkspace)
	x.settle()
	if b := x.find(exportButton).Bounds; b.X+b.W > 480 {
		t.Errorf("Export is at %+v", b)
	}
}

// A project file can have no languages, for example after it was edited by hand.
func TestProjectWithoutLanguages(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	files, err := engine.LoadProject(c.Path)
	must(t, err)
	files.Project.ManagedLanguages = nil
	must(t, engine.ProjectSave(&files.Project))
	a, x := start(t, c, (&fakeTranslator{}).use)
	x.waitOn("project-name")
	x.waitOn("no-language")
	x.pick("one")
	if text := x.find("key-state").Text; strings.Contains(text, "Complete") {
		t.Errorf("without a language the key is %q", text)
	}
	x.click("new-key")
	x.waitOn("new-key-name")
	x.key(fluidui.KeyEscape, plain)
	x.click(translateLarge)
	x.settle()
	for _, id := range []string{"translate-cancel", "no-deepl-cancel"} {
		if x.on(id) {
			x.click(id)
		}
	}
	x.click(exportButton)
	x.wait(func() bool { return !a.exporting.busy.Get() })
	if a.problem.Get() != "" {
		t.Errorf("exporting says %q", a.problem.Get())
	}
	if text := a.info.Get(); !strings.Contains(text, "Exported") || strings.Contains(text, "missing") {
		t.Errorf("exporting says %q", text)
	}

	x.click("no-language-settings")
	x.waitOn("project-save")
	x.click("project-save")
	x.waitOn("project-languages-error")
	a.setLanguages(x, "en")
	if text := x.find("project-changes").Text; !strings.Contains(text, "en is new") {
		t.Errorf("the page says %q", text)
	}
	a.setLanguages(x, "en", "fr")
	x.click("project-save")
	x.waitOn("project-name")
	if a.text("one", "en") != "One" {
		t.Error("the texts are not loaded")
	}
	x.wait(func() bool { return !x.on("no-language") })
}
