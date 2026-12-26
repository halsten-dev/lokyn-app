// Command lokyn-app manages the translation files of projects that use lokyn.
package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/halsten-dev/lokyn-app/internal/settings"
	"github.com/halsten-dev/lokyn-app/internal/ui"
)

const (
	appFolder = "lokyn-app"
	// appID is also in wails.yaml, and in the desktop entry, by which Linux knows what icon
	// and name a window has.
	appID = "dev.halsten.lokyn"
)

//go:embed build/appicon.png
var icon []byte

//go:embed translations
var translations embed.FS

func main() {
	config, err := os.UserConfigDir()
	c := ui.Config{SettingsErr: err}
	if err == nil {
		c.ConfigDir = filepath.Join(config, appFolder)
		c.StateDir = stateDir(runtime.GOOS, c.ConfigDir)
		c.Settings, c.SettingsErr = settings.Load(c.ConfigDir, filepath.Join(config, "lokyn-cli"))
	}
	lokyn.Init()
	if err := lokyn.AddTranslationFS(translations, "translations"); err != nil {
		log.Fatal(err)
	}
	if c.Settings.Language != "" {
		lokyn.SetLanguage(c.Settings.Language)
	}
	cwd, _ := os.Getwd()
	c.Path = folderArg(os.Args, cwd)

	var app *application.App
	var win atomic.Pointer[application.WebviewWindow]
	c.PickFolder = func(title string) (string, error) {
		return app.Dialog.OpenFile().SetTitle(title).CanChooseDirectories(true).CanChooseFiles(false).
			AttachToWindow(win.Load()).PromptForSingleSelection()
	}
	c.Raise = func() {
		if w := win.Load(); w != nil {
			w.UnMinimise() // Restore would also undo a maximised window.
			w.Show()
			w.Focus()
		}
	}
	content := ui.New(c)
	end := ending{leave: content.LeaveThen}
	if runtime.GOOS == "windows" {
		// At the end of the session Windows does not wait for the project to be left.
		end.save = content.SaveDraft
	}
	app = application.New(application.Options{
		Name:  "Lokyn",
		Icon:  icon,
		Linux: application.LinuxOptions{ApplicationID: appID},
		Mac:   application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: appID,
			OnSecondInstanceLaunch: func(second application.SecondInstanceData) {
				if dir := folderArg(second.Args, second.WorkingDir); dir != "" {
					content.OpenProject(dir)
				}
				c.Raise()
			},
		},
		// For the ways to quit that do not close the window first.
		ShouldQuit: func() bool { return end.quit(func() { app.Quit() }) },
		// If another project was opened in the last moment.
		OnShutdown: func() { _ = content.Leave() },
	})
	w := app.Window.NewFluidUIWindow(application.FluidUIWindowOptions{
		Title: "Lokyn", Width: 960, Height: 640, MinWidth: 480, MinHeight: 400,
		Content: window.Content(content.Content, window.WithView(func(v *window.View) { content.Attach(v.UI) })),
	})
	win.Store(w)

	w.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !end.may(w.Close) {
			e.Cancel()
		}
	})
	setWindowIcon()
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// ending lets the app end only after the open project is left.
type ending struct {
	leave func(then func()) // Returns at once, and calls then unless the user stays.
	left  atomic.Bool
	save  func() // Saves the edits at once. Nil if the system waits until they are.
}

// quit is may for the end of the whole app.
func (e *ending) quit(again func()) bool {
	if e.save != nil && !e.left.Load() {
		e.save()
	}
	return e.may(again)
}

// may reports whether the app may end now. If not, it leaves the project and then calls
// again, which has to ask once more. It does not wait, since the UI thread asks.
func (e *ending) may(again func()) bool {
	if e.left.Load() {
		return true
	}
	e.leave(func() {
		e.left.Store(true)
		again()
	})
	return false
}

// folderArg returns the folder among the arguments of a start in the folder cwd as an
// absolute path, or "". The first argument is the program.
func folderArg(args []string, cwd string) string {
	for i, arg := range args {
		if i == 0 || arg == "" || strings.HasPrefix(arg, "-") { // macOS adds options.
			continue
		}
		if filepath.IsAbs(arg) {
			return filepath.Clean(arg)
		}
		return filepath.Join(cwd, arg)
	}
	return ""
}

// stateDir returns the folder of the recovery drafts.
func stateDir(system, configDir string) string {
	if system != "linux" {
		return configDir
	}
	state := os.Getenv("XDG_STATE_HOME")
	if !filepath.IsAbs(state) {
		home, err := os.UserHomeDir()
		if err != nil {
			return configDir
		}
		state = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(state, appFolder)
}
