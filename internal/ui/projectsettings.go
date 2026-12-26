package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const saveProjectButton = "project-save"

// projectForm holds what the user enters for the open project.
type projectForm struct {
	folderForm
	changes *fluidui.Property[string] // What saving would do, or empty.
	note    *fluidui.Property[string]
	drawn   gate[string]

	// These belong to the UI thread.
	session *session
	was     engine.Project // As the form was filled.
}

func newProjectForm() projectForm {
	return projectForm{folderForm: newFolderForm("project-export", "project-languages"),
		changes: fluidui.NewProperty(""), note: fluidui.NewProperty("")}
}

// openProjectSettings fills the form with the settings of the open project.
func (a *App) openProjectSettings() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.session == nil || a.leaves > 0 {
		return
	}
	a.fillProjectForm(a.session)
	a.show(pageProject)
}

func (a *App) fillProjectForm(s *session) {
	f := &a.projectForm
	f.session, f.was = s, s.ws.Project()
	names := make([]string, len(f.was.ManagedLanguages))
	for i, lang := range f.was.ManagedLanguages {
		names[i] = string(lang)
	}
	f.exportError.Set("")
	f.languagesErr.Set("")
	f.note.Set("")
	f.export.Set(f.was.ExportDir)
	f.languages.Set(names)
	a.post(func(*fluidui.UI) { _ = f.tags.SetTags(names) })
}

// showChanges tells what saving would do with what is entered now.
func (a *App) showChanges() {
	f := &a.projectForm
	f.note.Set("")
	next, err := f.was.WithSettings(f.export.Get(), f.languages.Get())
	if f.session == nil || err != nil {
		f.changes.Set("") // Saving tells what is wrong.
		return
	}
	f.changes.Set(changesText(f.was, next, a.view.Get().CanRedo))
}

// changesText tells what other settings do to the files and the texts, or is empty if they are
// the same.
func changesText(was, next engine.Project, canRedo bool) string {
	var lines []string
	add := func(line string) { lines = append(lines, "• "+line) }
	file := func(p engine.Project, lang engine.Lang) string { return p.ExportDir + "/" + string(lang) + ".json" }
	if was.ExportDir != next.ExportDir {
		add(fmt.Sprintf(lokyn.L("The files in %s stay as they are, and the app does not use them any more."), was.ExportDir))
		add(fmt.Sprintf(lokyn.L("The files in %s are loaded and count instead of the texts that are here now. Edits that are not exported are kept. If a language has no file there, its texts come along, and the next export writes them."), next.ExportDir))
	}
	for _, lang := range was.ManagedLanguages {
		if !slices.Contains(next.ManagedLanguages, lang) {
			add(fmt.Sprintf(lokyn.L("The app does not manage %s any more. Its file %s stays as it is, if there is one. Its texts disappear from the app, and come back from the file if you add the language again."), lang, file(was, lang)))
		}
	}
	for _, lang := range next.ManagedLanguages {
		if !slices.Contains(was.ManagedLanguages, lang) {
			add(fmt.Sprintf(lokyn.L("%s is new. Its texts are loaded from %s if there is such a file."), lang, file(next, lang)))
		}
	}
	if len(was.ManagedLanguages) > 0 && was.ManagedLanguages[0] != next.ManagedLanguages[0] { // A project file can have none.
		add(fmt.Sprintf(lokyn.L("%s becomes the main language, which the others are translated from."), next.ManagedLanguages[0]))
	}
	if len(lines) == 0 {
		if slices.Equal(was.ManagedLanguages, next.ManagedLanguages) {
			return ""
		}
		add(lokyn.L("The order of the languages changes."))
	}
	if canRedo {
		add(lokyn.L("What you have undone cannot be redone after this. Undo stays possible."))
	}
	return strings.Join(lines, "\n")
}

// saveProject writes the settings into the project, if they are for the project that is open.
func (a *App) saveProject() {
	f := &a.projectForm
	s, was, export, langs := f.session, f.was, f.export.Get(), f.languages.Get()
	if s == nil || s != a.current() || a.exporting.busy.Get() {
		return
	}
	if _, err := was.WithSettings(export, langs); a.showFieldErrors(&f.folderForm, err) {
		return
	}
	if !f.drawn.allows(a, f.changes.Get()) {
		a.tellTooEarly(f.note)
		return
	}
	f.note.Set("")
	a.fileJob(func(ctx context.Context, now *session) {
		if now != s {
			return
		}
		err := workspace.ErrTranslating
		for errors.Is(err, workspace.ErrTranslating) && ctx.Err() == nil {
			a.translation.finish(ctx)
			err = s.ws.ChangeProject(was, export, langs)
		}
		if err != nil {
			a.fail(err)
			if errors.Is(err, workspace.ErrProjectChanged) {
				a.post(func(*fluidui.UI) {
					if a.current() == s && f.session == s {
						a.fillProjectForm(s)
					}
				})
			}
			return
		}
		a.info.Set(lokyn.L("The project settings are saved."))
		a.post(func(*fluidui.UI) {
			if a.current() == s && a.page.Get() == pageProject {
				a.goHome()
			}
		})
	})
}

func (a *App) projectPage() fluidui.Element {
	f := &a.projectForm
	watch := func() { a.post(func(*fluidui.UI) { a.showChanges() }) }
	f.export.Watch(func(string) { watch() })
	f.languages.Watch(func([]string) { watch() })
	return column(
		title(lokyn.L("Project settings")),
		a.exportPart(&f.folderForm),
		a.languagesPart(&f.folderForm),
		fluidui.FlexColumn(
			fluidui.Text(lokyn.L("Saving writes these settings into the project at once:")).Weight(600),
			fluidui.Text("").ID("project-changes").BindText(f.changes).Fluid(),
		).Gap(6).Fluid().BindVisible(filled(f.changes)),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Save")).ID(saveProjectButton).BindEnabled(a.exporting.idle()).OnClick(a.saveProject),
			fluidui.Button(lokyn.L("Back")).ID("project-back").Variant(fluidui.Outline).OnClick(a.goHome),
			fluidui.Button(lokyn.L("App settings")).ID("project-app-settings").Variant(fluidui.Ghost).OnClick(a.showSettings),
		).Gap(8).WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) { f.drawn.draw(a, ui, w, f.changes.Get()) }),
		smallText("project-note", f.note),
	)
}
