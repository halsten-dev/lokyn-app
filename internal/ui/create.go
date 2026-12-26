package ui

import (
	"errors"
	"fmt"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/settings"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const (
	exportField    = "export"
	languagesField = "languages"
)

// folderForm holds the settings of a project as the user enters them.
type folderForm struct {
	exportID, languagesID     string // Of the fields.
	export                    *fluidui.Property[string]
	languages                 *fluidui.Property[[]string]
	exportError, languagesErr *fluidui.Property[string]
	tags                      *fluidui.TagInput // Belongs to the UI thread.
}

func newFolderForm(exportID, languagesID string) folderForm {
	text := fluidui.NewProperty[string]
	return folderForm{exportID: exportID, languagesID: languagesID, export: text(""), languages: fluidui.NewProperty([]string(nil)),
		exportError: text(""), languagesErr: text("")}
}

// createForm holds what the user enters for a new project.
type createForm struct {
	folderForm
	folder *fluidui.Property[string]
}

func newCreateForm() createForm {
	return createForm{folderForm: newFolderForm(exportField, languagesField), folder: fluidui.NewProperty("")}
}

func formField(id, label, help string, parts ...fluidui.Element) fluidui.Element {
	return fluidui.FlexColumn(append([]fluidui.Element{
		fluidui.Text(label).Weight(600),
		fluidui.Text(help).ID(id + "-help").Muted().FontSize(13),
	}, parts...)...).Gap(6).Fluid()
}

func (a *App) exportPart(f *folderForm) fluidui.Element {
	return formField(f.exportID, lokyn.L("Folder for the translations"),
		lokyn.L("A folder inside the project, where your program loads its translations from. It is created if needed."),
		fluidui.Input().ID(f.exportID).AccessibleName(lokyn.L("Folder for the translations")).
			Placeholder("translations").BindValue(f.export).Fluid().
			OnChange(func(string) { f.exportError.Set("") }),
		fieldError(f.exportID+"-error", f.exportError))
}

func (a *App) languagesPart(f *folderForm) fluidui.Element {
	mainLanguage := fluidui.Computed(f.languages, func(all []string) string {
		if len(all) == 0 {
			return ""
		}
		return fmt.Sprintf(lokyn.L("Main language: %s"), all[0])
	})
	return formField(f.languagesID, lokyn.L("Languages"),
		lokyn.L("Language codes such as en, fr or pt-BR. Press Enter after each one. The first is the main language, which the others are translated from."),
		tabToInput(fluidui.NewTagInput(fluidui.TagInputOptions{
			Label: lokyn.L("Languages"),
			// The project has the rules for languages. The field's own message about
			// duplicates could not be translated.
			AllowDuplicates: true,
			Separators:      []rune{',', ';', ' '},
			OnChange: func(s fluidui.TagInputState) {
				f.languagesErr.Set("")
				f.languages.Set(s.Tags)
			},
		})).ID(f.languagesID).Into(&f.tags).Fluid(),
		fluidui.Text("").ID(f.languagesID+"-main").BindText(mainLanguage).FontSize(13).BindVisible(filled(mainLanguage)),
		fieldError(f.languagesID+"-error", f.languagesErr))
}

func (a *App) createPage() fluidui.Element {
	f := &a.create
	return column(
		fluidui.FlexColumn(
			title(lokyn.L("Create a project")),
			fluidui.Text(lokyn.L("This folder has no Lokyn project yet:")).Muted(),
			fluidui.Text("").ID("create-folder").BindText(f.folder),
		).Gap(6).Fluid(),
		a.exportPart(&f.folderForm),
		a.languagesPart(&f.folderForm),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Create project")).ID("create").OnClick(a.createProject),
			fluidui.Button(lokyn.L("Back")).ID("create-back").Variant(fluidui.Outline).OnClick(a.goHome),
		).Gap(8),
	)
}

// showCreate prepares the form for a folder. What the user has typed stays if the form is
// on screen already.
func (a *App) showCreate(folder string) {
	f := &a.create
	f.folder.Set(folder)
	if a.page.Get() == pageCreate {
		return
	}
	f.exportError.Set("")
	f.languagesErr.Set("")
	a.setField(exportField, f.export, "")
	a.post(func(*fluidui.UI) { _ = f.tags.SetTags(nil) })
}

// createProject is called on the UI thread.
func (a *App) createProject() {
	f := &a.create
	folder, export, languages := f.folder.Get(), f.export.Get(), f.languages.Get()
	if _, err := engine.ProjectNew(folder, export, languages); a.showFieldErrors(&f.folderForm, err) {
		return
	}
	// It cannot be cancelled, since the project may exist already.
	a.mu.Lock()
	n := a.begin(lokyn.L("Creating the project…"), false)
	a.mu.Unlock()
	go func() {
		w, err := workspace.Create(folder, export, languages, a.options())
		if err != nil {
			a.finish(n, pageCreate, func() { a.fail(err) })
			return
		}
		// It exists now, whether it can be shown or not.
		root := w.Project().LocationPath
		a.updateSettings(func(s *settings.Settings) { s.AddRecent(root) })
		a.adopt(n, w, root)
	}()
}

// showFieldErrors shows the errors that are about a field and goes to the first of them.
// It returns whether there are any.
func (a *App) showFieldErrors(f *folderForm, err error) bool {
	f.exportError.Set("")
	f.languagesErr.Set("")
	first := ""
	var language *engine.LanguageError
	if errors.As(err, &language) {
		f.languagesErr.Set(message(language))
		first = f.languagesID + "::input"
	} else if errors.Is(err, engine.ErrNoLanguage) {
		f.languagesErr.Set(message(engine.ErrNoLanguage))
		first = f.languagesID + "::input"
	}
	if errors.Is(err, engine.ErrExportDir) {
		f.exportError.Set(message(engine.ErrExportDir))
		first = f.exportID
	}
	if first == "" {
		return false
	}
	a.post(func(ui *fluidui.UI) { ui.FocusWidget(first) })
	return true
}

// tabToInput takes the frame of a tag input out of the keyboard order. It can take the
// focus, but what is typed there is lost.
func tabToInput(tags fluidui.Element) fluidui.Element {
	tags.Children[0] = tags.Children[0].WithTabStop(func() bool { return false })
	return tags
}
