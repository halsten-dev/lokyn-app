package ui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/halsten-dev/lokyn-app/internal/settings"
)

const openButton = "open"

// recentProject is a row in the list of recent projects.
type recentProject struct {
	Path string
	Gone bool // The folder does not exist.
}

func (p recentProject) String() string { return filepath.Base(p.Path) }

func (a *App) startPage() fluidui.Element {
	hasRecent := fluidui.Computed(a.recent, func(all []recentProject) bool { return len(all) > 0 })
	hasNone := fluidui.Computed(hasRecent, func(some bool) bool { return !some })
	list := fluidui.List(a.recent, a.recentRow).ID("recent").
		Key(func(p recentProject) string { return p.Path }).
		OnRow(func(p recentProject) error {
			a.OpenProject(p.Path)
			return nil
		})
	unreadable := ""
	if a.config.SettingsErr != nil {
		unreadable = lokyn.L("The app settings could not be read. The app uses its defaults and does not save anything over them until you save the settings.") +
			"\n" + detail(a.config.SettingsErr)
	}

	return fluidui.FlexColumn(
		fluidui.FlexColumn(
			fluidui.FlexRow(
				fluidui.FlexColumn(
					title("Lokyn"),
					fluidui.Text(lokyn.L("Translate the texts of your program.")).Muted(),
				).Gap(4).Grow(1).Basis(fluidui.Px(0)),
				fluidui.Button(lokyn.L("Settings")).ID("open-settings").Variant(fluidui.Ghost).
					OnClick(func() { a.show(pageSettings) }),
			).Gap(16).Align(fluidui.AlignStart).NoShrink(),
			notice("settings-problem", fluidui.ToneWarning, fluidui.NewProperty(unreadable)),
			fluidui.FlexRow(
				fluidui.Button(lokyn.L("Open folder…")).ID(openButton).OnClick(a.pickFolder),
			).NoShrink(),
			fluidui.Text(lokyn.L("Choose the folder of a program that uses the Lokyn library. If it has no project yet, you can create one.")).
				ID("start-hint").Muted().NoShrink().BindVisible(hasNone),
			fluidui.FlexColumn(
				fluidui.Text(lokyn.L("Recent projects")).Weight(600).NoShrink(),
				list.Fluid().Grow(1).MinHeight(fluidui.Px(0)),
			).Gap(8).Grow(1).MinHeight(fluidui.Px(0)).Fluid().BindVisible(hasRecent),
		).Gap(20).Fluid().MaxWidth(fluidui.Px(contentWidth)).Grow(1).MinHeight(fluidui.Px(0)),
	).Fill().Align(fluidui.AlignCenter).Padding(32, 24, 24, 24)
}

func (a *App) recentRow(p recentProject) fluidui.Element {
	place := fluidui.Text(p.Path).ID("path").Muted()
	if p.Gone {
		place = fluidui.Text(lokyn.L("Folder not found") + " · " + p.Path).ID("path").Tone(fluidui.ToneDestructive)
	}
	return fluidui.FlexRow(
		fluidui.FlexColumn(
			fluidui.Text(p.String()).ID("name").Weight(500).Truncate(),
			place.FontSize(12).Truncate(),
		).Gap(2).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
		fluidui.NewButton(lokyn.L("Remove from this list"), fluidui.ButtonProps{
			Variant: fluidui.Ghost, IconOnly: true, Icons: fluidui.IconSlots{Leading: lucide.X},
		}).ID("remove").OnClick(func() { go a.removeRecent(p.Path) }),
	).Gap(12).Align(fluidui.AlignCenter).Padding(8, 0, 8, 0)
}

func (a *App) removeRecent(path string) {
	a.problem.Set("") // It is mostly about this folder.
	a.updateSettings(func(s *settings.Settings) {
		// Not in place: copies of the settings share the list.
		s.Recent = slices.DeleteFunc(slices.Clone(s.Recent), func(other string) bool { return other == path })
	})
}

// showRecent shows a list of projects, with what is known about them already.
func (a *App) showRecent(paths []string) {
	a.recent.Update(func(before []recentProject) []recentProject {
		all := make([]recentProject, len(paths))
		for i, path := range paths {
			all[i] = recentProject{path, slices.Contains(before, recentProject{path, true})}
		}
		return all
	})
}

// checkRecent looks which folders are gone. A folder on a network can take long to
// answer, so it is not called on the UI thread.
func (a *App) checkRecent() {
	gone := make(map[string]bool)
	for _, p := range a.recent.Get() {
		_, err := os.Stat(p.Path)
		gone[p.Path] = errors.Is(err, fs.ErrNotExist)
	}
	a.recent.Update(func(all []recentProject) []recentProject {
		for i, p := range all {
			all[i].Gone = gone[p.Path]
		}
		return all
	})
}

// pickFolder asks for a folder and opens it.
func (a *App) pickFolder() {
	if a.picking.Swap(true) {
		return // The dialog is open already.
	}
	go func() {
		defer a.picking.Store(false)
		dir, err := a.config.PickFolder(lokyn.L("Choose the folder of your program"))
		if err != nil {
			a.fail(err)
		} else if dir != "" {
			a.OpenProject(dir)
		}
	}()
}

// settingsPage is a placeholder.
func (a *App) settingsPage() fluidui.Element {
	return column(
		title(lokyn.L("Settings")),
		fluidui.Text(lokyn.L("There is nothing to set yet.")).Muted(),
		fluidui.FlexRow(fluidui.Button(lokyn.L("Back")).ID("settings-back").Variant(fluidui.Outline).OnClick(a.goHome)),
	)
}
