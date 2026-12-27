package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

func requireDirty(t *testing.T, w *Workspace, want bool) {
	t.Helper()
	if got := w.Dirty(); got != want {
		t.Errorf("dirty = %v, want %v", got, want)
	}
}

func requireChanged(t *testing.T, w *Workspace, want bool) {
	t.Helper()
	changed, err := w.CheckDisk()
	must(t, err)
	if changed != want {
		t.Errorf("changed on disk = %v, want %v", changed, want)
	}
}

func requireSnapshot(t *testing.T, root string, want map[string]string) {
	t.Helper()
	if got := snapshot(t, root); !maps.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

// indented is the format of an export.
func indented(entries ...string) string {
	if len(entries) == 0 {
		return "{}\n"
	}
	return "{\n\t" + strings.Join(entries, ",\n\t") + "\n}\n"
}

func TestExport(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"), `lokyn.L(x)`), "tr/en.json": `{"b": "B"}`})
	w := open(t, root)
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.SetText("a", "fr", FormOne, "Fr"))
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"b"}))
	notified := 0
	defer w.OnChange(func() { notified++ })()
	must(t, w.Export(false))
	requireDirty(t, w, false)
	if notified != 1 {
		t.Errorf("notified %d times", notified)
	}
	got := snapshot(t, root)
	if got["tr/en.json"] != indented(`"a": "A"`, `"b": "B"`) || got["tr/fr.json"] != indented(`"a": "Fr"`) {
		t.Errorf("exported %q", got)
	}
	requireKeys(t, w, FilterNew, "")
	requireChanged(t, w, false) // It is the app's own change.

	again := open(t, root)
	requireTexts(t, again, "a", "en=A fr=Fr")
	requireLink(t, again, "x", engine.VariableLinked, "b")
	must(t, again.Export(false))
	requireSnapshot(t, root, got)
}

func TestExportOfAFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that cannot be written")
	}
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": "{}"})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "en", FormOne, "A"))
	flush(t, w)
	before := snapshot(t, root)
	// The translations can be prepared, but not the project file.
	dir := filepath.Join(root, ".lokyn")
	must(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	must(t, linkFree(w))
	if err := w.Export(false); err == nil {
		t.Fatal("no error")
	}
	requireSnapshot(t, root, before)
	requireDirty(t, w, true)
	requireTexts(t, w, "a", "en=A fr=")
	requireDraft(t, w, true)
	must(t, os.Chmod(dir, 0o755))
	must(t, w.Export(false))
	requireDirty(t, w, false)
	requireDraft(t, w, false)
}

// linkFree changes the stored links, so that the project file has to be written.
func linkFree(w *Workspace) error {
	return w.change(func() (bool, error) {
		project := w.projectWithLinks().CloneVariableLinks()
		project.VarsKeysLink["gone"] = engine.Keys{"a"}
		return w.commitLinks(project), nil
	})
}

func TestOnlyExportWrites(t *testing.T) {
	w, f, root := openFake(t, files{"a.go": source(calls("a", corrected), `lokyn.L(x)`),
		"tr/en.json": `{"a": "A", "b": "B", "` + typo + `": "x"}`})
	before := snapshot(t, root)
	v := expression(t, w, "x").Var
	must(t, w.SetText("a", "fr", FormOne, "x"))
	must(t, w.UseKeyAsText("a"))
	must(t, w.CreateKey("c", false))
	must(t, w.SetPlural("c", true))
	must(t, w.ConfirmRename(typo, corrected, true))
	must(t, linkShown(w, v, engine.Keys{"a"}))
	must(t, resetShown(w, v))
	must(t, ignoreShown(w, v))
	must(t, w.RemoveUnused([]engine.Key{"b"}))
	_, err := w.TranslateMissing(t.Context(), true, nil)
	must(t, err)
	if len(f.texts) == 0 {
		t.Error("nothing was translated")
	}
	w.Undo()
	must(t, w.Redo())
	rescan(t, w)
	_, err = w.CheckExport()
	must(t, err)
	requireChanged(t, w, false)
	_ = w.Close() // There are edits and no drafts.
	w.Abandon()
	requireSnapshot(t, root, before)
}

func TestCheckExport(t *testing.T) {
	root := newProject(t, files{
		"a.go":       source(`lokyn.L("both")`, `lokyn.P("both", 2)`, `lokyn.L(x)`, `lokyn.L(y)`, calls("missing")),
		"tr/en.json": `{"both": "B", "noone": {"Other": "o"}, "missing": "m"}`,
		"tr/fr.json": `{"both": "B", "noone": {"One": "o", "Other": "o"}}`,
	})
	link(t, root, "y", "missing")
	w := open(t, root)
	write(t, root, files{"a.go": source(`lokyn.L("both")`, `lokyn.P("both", 2)`, `lokyn.L(x)`, `if x == "" {`, `lokyn.L(y)`, `}`, calls("missing")), "b.go": "package"})
	rescan(t, w)
	write(t, root, files{"tr/fr.json": "{}"})
	must(t, w.SetText("missing", "en", FormOne, "M"))
	r, err := w.CheckExport()
	must(t, err)
	if len(r.Unresolved)+len(r.Review) != 2 || len(r.Unresolved) == 0 || len(r.Broken) != 1 || r.Missing != 2 ||
		!slices.Equal(r.Problems, []engine.Key{"both"}) || !slices.Equal(r.NoOne, []engine.Key{"noone"}) ||
		!slices.Equal(r.ChangedOnDisk, []string{"tr/fr.json"}) {
		t.Errorf("report = %+v", r)
	}
	if !r.NeedsConfirmation() || (ExportReport{Missing: 3}).NeedsConfirmation() {
		t.Error("wrong confirmation")
	}
	for i := range reflect.TypeFor[ExportReport]().NumField() {
		one := reflect.New(reflect.TypeFor[ExportReport]()).Elem()
		if field := one.Field(i); field.Kind() == reflect.Slice {
			field.Set(reflect.MakeSlice(field.Type(), 1, 1))
			if !one.Interface().(ExportReport).NeedsConfirmation() {
				t.Errorf("%s needs no confirmation", one.Type().Field(i).Name)
			}
		}
	}
}

func TestOutsideChanges(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`})
	w := open(t, root)
	requireChanged(t, w, false)
	must(t, w.SetText("a", "en", FormOne, "x"))
	w.Undo()
	write(t, root, files{"tr/en.json": `{"a": "outside"}`, "tr/fr.json": `{"a": "added"}`})
	requireChanged(t, w, true)
	requireTexts(t, w, "a", "en=outside fr=added")
	if w.Dirty() || w.CanUndo() || w.CanRedo() {
		t.Error("the history was kept")
	}
	requireChanged(t, w, false)

	must(t, w.SetText("a", "en", FormOne, "mine"))
	for _, change := range []func(){
		func() { write(t, root, files{"tr/en.json": `{"a": "again"}`}) },
		func() { must(t, os.Remove(filepath.Join(root, "tr/fr.json"))) },
	} {
		change()
		before := snapshot(t, root)
		requireChanged(t, w, true)
		requireError(t, w.Export(false), ErrChangedOnDisk)
		requireSnapshot(t, root, before)
		requireTexts(t, w, "a", "en=mine fr=added")
		requireDirty(t, w, true)
		if !w.CanUndo() {
			t.Error("undo was cleared")
		}
	}
	must(t, w.Export(true))
	requireDirty(t, w, false)
	requireChanged(t, w, false)
	requireTexts(t, open(t, root), "a", "en=mine fr=added")

	// A missing file that is added counts as well.
	must(t, os.Remove(filepath.Join(root, "tr/fr.json")))
	requireChanged(t, w, true)
	requireTexts(t, w, "a", "en=mine fr=")
	must(t, w.SetText("a", "en", FormOne, "x"))
	write(t, root, files{"tr/fr.json": `{}`})
	requireError(t, w.Export(false), ErrChangedOnDisk)
	must(t, w.Reload())
	requireTexts(t, w, "a", "en=mine fr=")
	requireDirty(t, w, false)
}

// A project file that changed outside is noticed too, with its links.
func TestOutsideLinks(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"), `lokyn.L(x)`)})
	w := open(t, root)
	link(t, root, "x", "a")
	must(t, w.SetText("a", "en", FormOne, "A"))
	requireError(t, w.Export(false), ErrChangedOnDisk)
	w.Undo()
	requireChanged(t, w, true)
	requireLink(t, w, "x", engine.VariableLinked, "a")
}

func TestReloadOfBrokenFiles(t *testing.T) {
	for name, content := range map[string]string{"half": `{"a": "A`, "empty": "", "blank": " \n\t", "mark": "\uFEFF\n"} {
		for _, file := range []string{"tr/en.json", ".lokyn/lokynproj.json"} {
			t.Run(name+" "+filepath.Base(file), func(t *testing.T) {
				root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`})
				w := open(t, root)
				whole := snapshot(t, root)[file]
				write(t, root, files{file: content})
				if _, err := w.CheckDisk(); err == nil || !strings.Contains(err.Error(), filepath.Base(file)) {
					t.Errorf("CheckDisk: %v", err)
				}
				if err := w.Reload(); err == nil {
					t.Error("Reload gave no error")
				}
				requireTexts(t, w, "a", "en=A fr=")
				write(t, root, files{file: whole})
				requireChanged(t, w, false)
			})
		}
	}
	root := newProject(t, files{"tr/en.json": `{"a": "A"}`})
	w := open(t, root)
	must(t, os.Remove(filepath.Join(root, "tr/en.json")))
	must(t, os.Mkdir(filepath.Join(root, "tr/en.json"), 0o755)) // Cannot be read as a file.
	if _, err := w.CheckDisk(); err == nil {
		t.Error("no error")
	}
	requireTexts(t, w, "a", "en=A fr=")
}

func TestFilesDuringATranslation(t *testing.T) {
	w, f, root := openFake(t, files{"a.go": source(calls("a"))})
	job := start(t.Context(), t, w, f, false)
	job.expect("a")
	write(t, root, files{"tr/fr.json": `{"a": "outside"}`})
	before := snapshot(t, root)
	requireError(t, w.Export(true), ErrTranslating)
	requireError(t, w.Reload(), ErrTranslating)
	requireError(t, w.RestoreDraft(), ErrTranslating)
	requireError(t, w.UpdateProject("other", []string{"en"}), ErrTranslating)
	requireChanged(t, w, true)
	requireTexts(t, w, "a", "en= fr=")
	requireSnapshot(t, root, before)
	job.answers <- "x"
	must(t, job.finish())
	requireTexts(t, w, "a", "en=a fr=x")
	requireError(t, w.Export(false), ErrChangedOnDisk)
}

func TestUndoAcrossExports(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"))})
	w := open(t, root)
	must(t, w.SetText("a", "en", FormOne, "1"))
	must(t, w.Export(false))
	must(t, w.SetText("a", "en", FormOne, "2")) // A new step, though in the same field.
	requireDirty(t, w, true)
	w.Undo()
	requireTexts(t, w, "a", "en=1 fr=")
	requireDirty(t, w, false)
	w.Undo()
	requireTexts(t, w, "a", "en= fr=")
	requireDirty(t, w, true)
	must(t, w.Redo())
	requireDirty(t, w, false)
	must(t, w.Redo())
	requireDirty(t, w, true)
	w.Undo()
	w.Undo()
	must(t, w.Export(false))
	requireDirty(t, w, false)
	requireKeys(t, w, FilterNew, "a")
	if got := snapshot(t, root)["tr/en.json"]; got != "{}\n" {
		t.Errorf("exported %q", got)
	}
	must(t, w.Redo())
	requireDirty(t, w, true)
}

func TestRedoARemovalAcrossAnExport(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"b": "", "c": "C"}`})
	w := open(t, root)
	requireKeys(t, w, FilterUnused, "b c")
	must(t, w.RemoveUnused([]engine.Key{"b", "c"}))
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.Export(false))
	w.Undo()
	w.Undo()
	requireKeys(t, w, FilterUnused, "c")
	must(t, w.Redo())
	must(t, w.Redo())
	requireDirty(t, w, false)
	requireKeys(t, w, FilterAll, "a")

	root = newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"b": ""}`})
	w = open(t, root)
	must(t, w.RemoveUnused([]engine.Key{"b"}))
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.Export(false))
	w.Undo()
	w.Undo()
	must(t, w.Redo())
	must(t, w.Redo())
	requireTexts(t, w, "a", "en=A fr=")
}

func TestExportOfARename(t *testing.T) {
	w, root := openTypo(t, source(calls(corrected), `lokyn.L(x)`))
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{typo}))
	must(t, resetShown(w, expression(t, w, "x").Var))
	must(t, w.ConfirmRename(typo, corrected, true))
	want := texts(t, w, corrected)
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{corrected}))
	must(t, w.Export(false))
	again := open(t, root)
	requireTexts(t, again, corrected, want)
	requireLink(t, again, "x", engine.VariableLinked, corrected)
	if _, ok := again.Key(typo); ok {
		t.Error("the old key is still there")
	}

	// The new key is not New any more, but the rename can be repeated.
	w.Undo()
	w.Undo()
	requireDirty(t, w, true)
	requireKeys(t, w, FilterUnused, typo)
	must(t, w.Redo())
	must(t, w.Redo())
	requireDirty(t, w, false)
	requireTexts(t, w, corrected, want)
}

func TestExportOfAManualKey(t *testing.T) {
	root := newProject(t, files{"a.go": source()})
	w := open(t, root)
	must(t, w.CreateKey("made", true))
	must(t, w.CreateKey("bare", false))
	must(t, w.SetText("made", "en", FormOther, "many"))
	must(t, w.Export(false))
	requireKeys(t, w, FilterUnused, "")
	// It stays a manual key while the project is open, whatever happens to the files.
	write(t, root, files{"tr/fr.json": `{"other": "o"}`})
	requireChanged(t, w, true)
	requireKeys(t, w, FilterUnused, "other")
	requireKeys(t, w, FilterAll, "bare made other")

	again := open(t, root)
	requireKeys(t, again, FilterUnused, "made other") // Files hold no key without text.
	requireTexts(t, again, "made", "en=/many fr=/")
}

func TestUpdateProject(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"), `lokyn.L(x)`), "tr/en.json": `{"a": "A"}`,
		"tr/fr.json": `{"a": "F", "onlyfr": "x"}`, "tr/de.json": `{"a": "D", "onlyde": "y"}`})
	w := open(t, root)
	must(t, w.SetText("a", "en", FormOne, "edited"))
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"a"}))
	before := snapshot(t, root)
	must(t, w.UpdateProject("tr", []string{"de", "en"}))
	const projectFile = ".lokyn/lokynproj.json"
	after := snapshot(t, root)
	if after[projectFile] == before[projectFile] {
		t.Error("the project file was not saved")
	}
	before[projectFile] = after[projectFile]
	requireSnapshot(t, root, before)
	requireTexts(t, w, "a", "de=D en=edited")
	requireKeys(t, w, FilterAll, "a onlyde")
	requireDirty(t, w, true)
	requireChanged(t, w, false)
	requireLink(t, open(t, root), "x", engine.VariableUnresolved)

	// Undo does not take back the languages, nor the texts that were loaded.
	w.Undo()
	w.Undo()
	requireTexts(t, w, "a", "de=D en=A")
	requireDirty(t, w, false)
	must(t, w.Redo())
	must(t, w.Redo())
	must(t, w.Export(false))
	requireTexts(t, open(t, root), "a", "de=D en=edited")
	if got := snapshot(t, root)["tr/fr.json"]; got != before["tr/fr.json"] {
		t.Errorf("fr.json = %q", got)
	}
	must(t, w.UpdateProject("tr", []string{"en", "fr"}))
	requireTexts(t, w, "a", "en=edited fr=F")
	requireDirty(t, w, false)
}

func TestUpdateProjectRefused(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/de.json": `{`})
	w := open(t, root)
	must(t, w.SetText("a", "fr", FormOne, "F"))
	before := snapshot(t, root)
	requireError(t, w.UpdateProject("tr", []string{"en"}), ErrUnexported)
	for _, langs := range [][]string{nil, {"en", "en"}, {"en", "fr", "de"}} {
		if err := w.UpdateProject("tr", langs); err == nil {
			t.Errorf("accepted %q", langs)
		}
	}
	if err := w.UpdateProject("../out", []string{"en", "fr"}); err == nil {
		t.Error("accepted a folder outside")
	}
	link := snapshot(t, root)[".lokyn/lokynproj.json"]
	write(t, root, files{".lokyn/lokynproj.json": link + "\n"})
	requireError(t, w.UpdateProject("tr", []string{"fr", "en"}), ErrChangedOnDisk)
	write(t, root, files{".lokyn/lokynproj.json": link})
	requireSnapshot(t, root, before)
	if got := w.Project().ManagedLanguages; !slices.Equal(got, []engine.Lang{"en", "fr"}) {
		t.Errorf("languages = %q", got)
	}
	requireTexts(t, w, "a", "en= fr=F")
}

func TestUpdateProjectFolder(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", "b")), "tr/en.json": `{"a": "A", "b": "B"}`, "tr/fr.json": `{"a": "F"}`,
		"new/en.json": `{"a": "N", "b": "NB"}`})
	w := open(t, root)
	must(t, w.SetText("b", "en", FormOne, "mine"))
	must(t, w.UpdateProject("new", []string{"en", "fr"}))
	requireTexts(t, w, "a", "en=N fr=F") // There is no French file yet, so its text stays.
	requireTexts(t, w, "b", "en=mine fr=")
	requireDirty(t, w, true)
	w.Undo()
	requireTexts(t, w, "b", "en=NB fr=")
	requireDirty(t, w, true)
	must(t, w.Export(false))
	requireTexts(t, open(t, root), "a", "en=N fr=F")
	if got := snapshot(t, root)["tr/fr.json"]; got != `{"a": "F"}` {
		t.Errorf("the old file is %q", got)
	}
}

func TestMergeText(t *testing.T) {
	one := func(text string) *engine.Translation { return &engine.Translation{OneValue: text} }
	both := func(a, b string) *engine.Translation {
		return &engine.Translation{OneValue: a, OtherValue: b, IsPlural: true}
	}
	for name, tc := range map[string]struct{ base, mine, theirs, want *engine.Translation }{
		"untouched":               {one("a"), one("a"), one("t"), one("t")},
		"untouched and removed":   {one("a"), one("a"), nil, nil},
		"edited":                  {one("a"), one("m"), one("t"), one("m")},
		"edited and removed":      {one("a"), one("m"), nil, one("m")},
		"new":                     {nil, one("m"), nil, one("m")},
		"other form":              {both("a", "b"), both("a", "m"), both("t", "b"), both("t", "m")},
		"emptied":                 {both("a", "b"), nil, both("a", "t"), both("", "")},
		"type changed":            {one("a"), both("a", "a"), one("t"), both("a", "a")},
		"type changed outside":    {one("a"), one("m"), both("t", "u"), both("m", "u")},
		"plural edited, singular": {both("a", "b"), both("a", "m"), one("t"), both("t", "m")},
		"emptied before":          {both("", ""), one("m"), both("t", "u"), both("m", "u")},
		"other forms": {
			&engine.Translation{OneValue: "a", OtherValue: "b", IsPlural: true, Extra: map[string]string{"few": "f"}},
			both("a", "b"),
			&engine.Translation{OneValue: "t", OtherValue: "b", IsPlural: true, Extra: map[string]string{"few": "f"}},
			both("t", "b"),
		},
	} {
		if got := mergeText(tc.base, tc.mine, tc.theirs); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

func TestEditsWhileFilesAreRead(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`})
	w, f := open(t, root), &fake{}
	w.SetTranslator(f)
	during := func(do func()) {
		w.loadFiles = func(dir string) (engine.ProjectFiles, error) {
			loaded, err := engine.LoadProject(dir)
			do()
			return loaded, err
		}
	}
	write(t, root, files{"tr/en.json": `{"a": "outside"}`})
	during(func() { must(t, w.SetText("a", "fr", FormOne, "mine")) })
	requireChanged(t, w, true)
	requireTexts(t, w, "a", "en=A fr=mine")
	if !w.Dirty() || !w.CanUndo() {
		t.Error("the edit was lost")
	}
	requireError(t, w.Export(false), ErrChangedOnDisk)
	w.Undo()

	var job *running
	during(func() {
		job = start(t.Context(), t, w, f, false)
		job.expect("A")
	})
	requireChanged(t, w, true)
	requireTexts(t, w, "a", "en=A fr=")
	job.answers <- "x"
	must(t, job.finish())
	w.Undo()
	during(func() {
		job = start(t.Context(), t, w, f, false)
		job.expect("A")
	})
	requireError(t, w.Reload(), ErrTranslating)
	job.answers <- "x"
	must(t, job.finish())
	requireTexts(t, w, "a", "en=A fr=x")
}

func TestEditsWhileFilesAreWritten(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"))})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "en", FormOne, "A"))
	w.writeFiles = func(p *engine.Project, data engine.KeyLangMap, s engine.Stamps) (engine.Stamps, error) {
		must(t, w.SetText("a", "en", FormOne, "AB")) // Typed on in the same field.
		return engine.Export(p, data, s)
	}
	must(t, w.Export(false))
	requireTexts(t, w, "a", "en=AB fr=")
	requireDirty(t, w, true)
	requireDraft(t, w, true)
	again := openDraft(t, root, filepath.Dir(w.draft.path))
	requireTexts(t, again, "a", "en=A fr=")
	if info, ok := again.Draft(); !ok || info.FilesChanged {
		t.Errorf("draft = %+v, %v", info, ok)
	}
	must(t, again.RestoreDraft())
	requireTexts(t, again, "a", "en=AB fr=")
}

func TestCheckExportOfKeysMadeByHand(t *testing.T) {
	w := openFiles(t, files{"a.go": source(calls("used")), "tr/en.json": `{"b": ""}`})
	for _, key := range []engine.Key{"text", "bare", "Bare2"} {
		must(t, w.CreateKey(key, false))
	}
	must(t, w.SetText("text", "fr", FormOne, "T"))
	r, err := w.CheckExport()
	must(t, err)
	if !slices.Equal(r.EmptyManual, []engine.Key{"bare", "Bare2"}) || !r.NeedsConfirmation() {
		t.Errorf("report = %+v", r)
	}
	write(t, w.root, files{"a.go": source(calls("used", "bare", "Bare2"))}) // Now the code keeps them.
	rescan(t, w)
	if r, err = w.CheckExport(); err != nil || len(r.EmptyManual) != 0 {
		t.Errorf("report = %+v, %v", r, err)
	}
}

// twice has a key with two texts, as a merge of two branches can leave it.
const twice = "{\n\t\"a\": \"first\",\n\t\"b\": \"B\",\n\t\"a\": \"second\"\n}\n"

func TestOpenWithAKeyTwice(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/fr.json": twice})
	before := snapshot(t, root)
	_, err := Open(root, Options{})
	var duplicate *engine.DuplicateKeyError
	if !errors.As(err, &duplicate) || duplicate.Key != "a" || duplicate.Lines != [2]int{2, 4} || duplicate.File != filepath.Join(root, "tr", "fr.json") {
		t.Errorf("err = %v", err)
	}
	requireSnapshot(t, root, before)

	write(t, root, files{"tr/fr.json": `{"a": "same", "a": "same"}`})
	w := open(t, root)
	requireTexts(t, w, "a", "en= fr=same")
}

// No export replaces a translation file that cannot be read, since nobody can tell which
// texts go with it.
func TestExportOverAnUnreadableFile(t *testing.T) {
	for name, content := range map[string]string{"key twice": twice, "form twice": `{"a": {"One": "1", "One": "2"}}`, "half": `{"a": "A`} {
		for _, edited := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, edited: %v", name, edited), func(t *testing.T) {
				root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`, "tr/fr.json": `{"a": "F"}`})
				w := openDraft(t, root, t.TempDir())
				want := "en=A fr=F"
				if edited {
					must(t, w.SetText("a", "en", FormOne, "mine"))
					want = "en=mine fr=F"
				}
				write(t, root, files{"tr/fr.json": `{"a": "outside"}`})
				seen, err := w.CheckExport()
				must(t, err)
				write(t, root, files{"tr/fr.json": content})
				before := snapshot(t, root)

				names := func(what string, err error) {
					t.Helper()
					if err == nil || !strings.Contains(err.Error(), "fr.json") || errors.Is(err, ErrChangedOnDisk) {
						t.Errorf("%s: %v", what, err)
					}
				}
				if changed, err := w.CheckDisk(); edited && (err != nil || !changed) {
					t.Errorf("CheckDisk: %v, %v", changed, err)
				} else if !edited {
					names("CheckDisk", err)
				}
				names("Reload", w.Reload())
				report, err := w.CheckExport()
				names("CheckExport", err)
				if err := w.ExportReported(report); err == nil {
					t.Error("exported a report of files that cannot be read")
				}
				requireError(t, w.ExportReported(seen), ErrChangedOnDisk)
				requireError(t, w.Export(false), ErrChangedOnDisk)
				names("Export", w.Export(true))
				requireSnapshot(t, root, before)
				requireTexts(t, w, "a", want)
				requireDirty(t, w, edited)

				write(t, root, files{"tr/fr.json": `{"a": "corrected"}`})
				report, err = w.CheckExport()
				must(t, err)
				must(t, w.ExportReported(report))
				requireTexts(t, open(t, root), "a", want)
			})
		}
	}
}

// Two lists for an expression are both the user's. Neither is dropped without a word.
func TestTwoListsForAnExpression(t *testing.T) {
	const file = ".lokyn/lokynproj.json"
	for _, edited := range []bool{false, true} {
		t.Run(fmt.Sprintf("edited: %v", edited), func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls("a", "b"), `lokyn.L(x)`), "tr/en.json": `{"a": "A"}`})
			link(t, root, "x", "a")
			w := openDraft(t, root, t.TempDir())
			if edited {
				must(t, w.SetText("a", "en", FormOne, "mine"))
			}
			whole := snapshot(t, root)[file]
			x := expression(t, w, "x").Var
			id := string(jsonOf(t, x))
			two := strings.Replace(whole, id+`:["a"]`, id+`:["a"],`+id+`:["b"]`, 1)
			if two == whole {
				t.Fatalf("no list in %s", whole)
			}
			write(t, root, files{file: whole + "\n"})
			seen, err := w.CheckExport()
			must(t, err)
			write(t, root, files{file: two})
			before := snapshot(t, root)

			names := func(what string, err error) {
				t.Helper()
				var twice *engine.DuplicateDecisionError
				if !errors.As(err, &twice) || twice.Var != x || twice.File != filepath.Join(root, file) {
					t.Errorf("%s: %v", what, err)
				}
			}
			_, err = Open(root, Options{})
			names("Open", err)
			if !edited {
				_, err = w.CheckDisk()
				names("CheckDisk", err)
			}
			names("Reload", w.Reload())
			report, err := w.CheckExport()
			names("CheckExport", err)
			if err := w.ExportReported(report); err == nil {
				t.Error("exported a report of files that cannot be read")
			}
			requireError(t, w.ExportReported(seen), ErrChangedOnDisk)
			requireError(t, w.Export(false), ErrChangedOnDisk)
			names("Export", w.Export(true))
			requireError(t, w.UpdateProject("tr", []string{"fr", "en"}), ErrChangedOnDisk)
			requireSnapshot(t, root, before)
			requireLink(t, w, "x", engine.VariableLinked, "a")
			requireDirty(t, w, edited)

			write(t, root, files{file: whole + "\n"})
			report, err = w.CheckExport()
			must(t, err)
			must(t, w.ExportReported(report))
			requireLink(t, open(t, root), "x", engine.VariableLinked, "a")
		})
	}
}

func jsonOf(t *testing.T, value any) []byte {
	t.Helper()
	content, err := json.Marshal(value)
	must(t, err)
	return content
}

func TestUpdateProjectWithAKeyTwice(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`, "tr/de.json": twice, "other/fr.json": twice})
	w := open(t, root)
	before := snapshot(t, root)
	for _, err := range []error{w.UpdateProject("tr", []string{"en", "fr", "de"}), w.UpdateProject("other", []string{"en", "fr"})} {
		var duplicate *engine.DuplicateKeyError
		if !errors.As(err, &duplicate) {
			t.Errorf("err = %v", err)
		}
	}
	requireSnapshot(t, root, before)
	requireTexts(t, w, "a", "en=A fr=")
}
