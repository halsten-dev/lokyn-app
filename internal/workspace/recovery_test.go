package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

// onDisk changes the settings in the project file, as another branch would.
func onDisk(t *testing.T, root, dir string, langs ...engine.Lang) {
	t.Helper()
	files, err := engine.LoadProject(root)
	must(t, err)
	p := files.Project
	p.ExportDir, p.ManagedLanguages = dir, langs
	must(t, engine.ProjectSave(&p))
}

func requirePending(t *testing.T, w *Workspace, langs ...engine.Lang) DraftInfo {
	t.Helper()
	info, ok := w.Draft()
	if !ok || !slices.Equal(info.Languages, langs) {
		t.Fatalf("pending %v, languages %q, want %q", ok, info.Languages, langs)
	}
	return info
}

// A pending draft survives a change of the settings, and can be restored after it.
func TestSettingsWhileADraftIsPending(t *testing.T) {
	for name, dir := range map[string]string{"same folder": "tr", "new folder": "new", "folder with files": "other"} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls("a", "b")), "tr/en.json": `{"a": "A", "b": "B"}`, "tr/fr.json": `{"b": "Bé"}`,
				"other/en.json": `{"b": "other"}`})
			w := openDraft(t, root, t.TempDir())
			must(t, w.SetText("a", "fr", FormOne, "F"))
			must(t, w.SetText("a", "en", FormOne, "mine"))
			flush(t, w)
			onDisk(t, root, "tr", "en")
			w = openDraft(t, root, filepath.Dir(w.draft.path))
			seen := requirePending(t, w, "fr")
			before, err := os.ReadFile(w.draft.path)
			must(t, err)
			var languages *DraftLanguagesError
			if err := w.RestoreSeen(seen); !errors.As(err, &languages) || !slices.Equal(languages.Languages, []engine.Lang{"fr"}) || !strings.Contains(err.Error(), `"fr"`) {
				t.Fatalf("error = %v", err)
			}
			must(t, w.ChangeProject(w.Project(), dir, []string{"en", "fr"}))
			if now, err := os.ReadFile(w.draft.path); err != nil || !bytes.Equal(now, before) {
				t.Fatalf("the draft is now %q, %v", now, err)
			}
			requireError(t, w.RestoreSeen(seen), ErrDraftOutdated)
			must(t, w.RestoreSeen(requirePending(t, w)))
			requireTexts(t, w, "a", "en=mine fr=F")
			want := map[string]string{"tr": "en=B fr=Bé", "new": "en=B fr=", "other": "en=other fr="}[dir]
			requireTexts(t, w, "b", want)
			w = crash(t, w)
			must(t, w.RestoreDraft())
			requireTexts(t, w, "a", "en=mine fr=F")
			requireTexts(t, w, "b", want)
		})
	}
}

// Texts of a draft that no file holds are needed as much as the edits.
func TestCarriedTextsOfARemovedLanguage(t *testing.T) {
	setup := func(t *testing.T) (root, dir string) {
		root = newProject(t, files{"a.go": source(calls("a", "b")), "tr/en.json": `{"a": "A"}`, "tr/fr.json": `{"a": "F", "b": "G"}`})
		w := openDraft(t, root, t.TempDir())
		moveTo(t, w, "new")
		flush(t, w)
		w.Abandon()
		return root, filepath.Dir(w.draft.path)
	}
	t.Run("language", func(t *testing.T) {
		root, dir := setup(t)
		onDisk(t, root, "new", "en")
		w := openDraft(t, root, dir)
		requirePending(t, w, "fr")
		var languages *DraftLanguagesError
		if err := w.RestoreDraft(); !errors.As(err, &languages) {
			t.Fatalf("error = %v", err)
		}
		must(t, w.UpdateProject("new", []string{"en", "fr"}))
		must(t, w.RestoreDraft())
		requireTexts(t, w, "a", "en=A fr=F")
	})
	// A file that appeared meanwhile counts, but what it does not have is not dropped in silence.
	t.Run("file", func(t *testing.T) {
		root, dir := setup(t)
		write(t, root, files{"new/fr.json": `{"a": "other"}`})
		w := openDraft(t, root, dir)
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireTexts(t, w, "a", "en=A fr=other")
		left := w.LeftOut()
		if len(left) != 2 || left[0].Key != "a" || left[1].Key != "b" || left[0].Texts[0].OneValue != "F" || left[1].Texts[0].OneValue != "G" {
			t.Errorf("left out: %v", left)
		}
	})
}

func TestRestoreOverOtherFiles(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "fr", FormOne, "F"))
	w = crash(t, w)
	seen := requirePending(t, w)
	write(t, root, files{"tr/en.json": `{"a": "B"}`})
	changed, err := w.CheckDisk()
	must(t, err)
	if !changed {
		t.Fatal("not noticed")
	}
	requireError(t, w.RestoreSeen(seen), ErrDraftOutdated)
	must(t, w.RestoreSeen(requirePending(t, w)))
	requireTexts(t, w, "a", "en=B fr=F")
}

// What was set aside before stays, also if the next draft is corrupt.
func TestSetAsideReplacesNothing(t *testing.T) {
	root, dir := newProject(t, files{"a.go": source(calls("a"))}), t.TempDir()
	w := openDraft(t, root, dir)
	path := w.draft.path
	must(t, os.Mkdir(path, 0o700))
	w = openDraft(t, root, dir)
	must(t, os.Remove(path))
	must(t, os.WriteFile(path, []byte("precious"), 0o600))
	kept, err := w.SetDraftAside()
	must(t, err)
	must(t, os.WriteFile(path, []byte("{corrupt"), 0o600))
	w = openDraft(t, root, dir)
	if content, _ := os.ReadFile(kept); string(content) != "precious" {
		t.Errorf("%s holds %q", kept, content)
	}
	if err := w.DraftError(); err == nil || !strings.Contains(err.Error(), ".corrupt-2") {
		t.Errorf("error = %v", err)
	}
}

func TestProjectWithoutLanguages(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"), `lokyn.L(x)`), "tr/en.json": `{"a": "A"}`})
	onDisk(t, root, "tr")
	w := openDraft(t, root, t.TempDir())
	w.SetTranslator(&fake{})
	for what, err := range map[string]error{
		"text": w.SetText("a", "en", FormOne, "x"), "key as text": w.UseKeyAsText("a"),
		"translate": func() error { _, err := w.TranslateMissing(t.Context(), false, nil); return err }(),
	} {
		if err == nil {
			t.Errorf("%s: no error", what)
		}
	}
	requireError(t, w.UseKeyAsText("a"), ErrNoLanguage)
	if w.WouldReplace("a") {
		t.Error("there is nothing to replace")
	}
	must(t, w.CreateKey("made", false))
	must(t, w.SetPlural("made", true))
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"a"}))
	must(t, w.ExportReported(report(t, w)))
	requireFile(t, root, "tr/en.json", `{"a": "A"}`)
	must(t, w.ChangeProject(w.Project(), "tr", []string{"en"}))
	requireTexts(t, w, "a", "en=A")
	must(t, w.SetText("a", "en", FormOne, "x"))
	must(t, w.Export(false))
}

// requireLeftOut checks that something names every one of parts together.
func requireLeftOut(t *testing.T, w *Workspace, parts ...string) {
	t.Helper()
	if !slices.ContainsFunc(w.LeftOut(), func(l LeftOut) bool {
		return !slices.ContainsFunc(parts, func(part string) bool { return !strings.Contains(l.String(), part) })
	}) {
		t.Errorf("left out %v, want one with %q", w.LeftOut(), parts)
	}
}

// Texts that came along from a folder can be newer than those of the draft.
func TestCarriedTextsMeetOthersThatCameAlong(t *testing.T) {
	const plurals = `{"One": "1", "Few": "2", "Other": "3"}`
	for name, c := range map[string]struct {
		code, before, now string // In tr/en.json.
		edit              func(t *testing.T, w *Workspace)
		want              string
		left              []string
	}{
		"singular":     {calls("a"), `"A"`, `"NEWER"`, nil, "en=NEWER fr=F", []string{`key "a"`, `en text "A"`}},
		"plural":       {`lokyn.P("a", 2)`, plurals, `{"One": "1", "Few": "2", "Other": "NEWER"}`, nil, "en=1/NEWER+Few:2 fr=/F", []string{`"1" / "3" / Few "2"`}},
		"one form few": {`lokyn.P("a", 2)`, plurals, `{"One": "1", "Few": "NEWER", "Other": "3"}`, nil, "en=1/3+Few:NEWER fr=/F", []string{`"1" / "3" / Few "2"`}},
		"other type":   {calls("a"), `"A"`, plurals, nil, "en=1/3+Few:2 fr=F", []string{`en text "A"`}},
		// The edit counts, but the form that it did not touch is in the draft only.
		"edit of one form": {`lokyn.P("a", 2)`, plurals, `{"One": "x", "Few": "2", "Other": "NEWER"}`,
			func(t *testing.T, w *Workspace) { must(t, w.SetText("a", "en", FormOne, "mine")) }, "en=mine/NEWER+Few:2 fr=/F", []string{`"mine" / "3" / Few "2"`}},
		"edit of all": {calls("a"), `"A"`, `"NEWER"`,
			func(t *testing.T, w *Workspace) { must(t, w.SetText("a", "en", FormOne, "mine")) }, "en=mine fr=F", nil},
		"same": {calls("a"), `"A"`, `"A"`, nil, "en=A fr=F", nil},
		"none": {calls("a"), `"A"`, `""`, nil, "en=A fr=F", nil},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": source(c.code), "tr/en.json": `{"a": ` + c.before + `}`})
			w := openDraft(t, root, t.TempDir())
			moveTo(t, w, "new")
			form := FormOne
			if strings.Contains(c.code, "lokyn.P") {
				form = FormOther
			}
			must(t, w.SetText("a", "fr", form, "F"))
			if c.edit != nil {
				c.edit(t, w)
			}
			flush(t, w)
			w.Abandon()

			write(t, root, files{"tr/en.json": `{"a": ` + c.now + `}`})
			onDisk(t, root, "tr", "en")
			w = openDraft(t, root, filepath.Dir(w.draft.path))
			must(t, w.ChangeProject(w.Project(), "new", []string{"en", "fr"}))
			err := w.RestoreSeen(requirePending(t, w))
			if len(c.left) == 0 {
				must(t, err)
			} else {
				requireError(t, err, ErrDraftIncomplete)
				requireLeftOut(t, w, c.left...)
			}
			requireTexts(t, w, "a", c.want)
			w = crash(t, w)
			if err := w.RestoreDraft(); (err != nil) != (len(c.left) > 0) {
				t.Fatalf("the second time: %v", err)
			}
			requireTexts(t, w, "a", c.want)
		})
	}
}

// The same if the draft has moved the texts to another key.
func TestCarriedTextsOfARenamedKey(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls(corrected)), "tr/en.json": `{"` + typo + `": "T"}`})
	w := openDraft(t, root, t.TempDir())
	moveTo(t, w, "new")
	must(t, w.ConfirmRename(typo, corrected, true))
	flush(t, w)
	w.Abandon()
	write(t, root, files{"tr/en.json": `{"` + typo + `": "NEWER"}`})
	onDisk(t, root, "tr", "en", "fr")
	w = openDraft(t, root, filepath.Dir(w.draft.path))
	moveTo(t, w, "new")
	requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
	requireTexts(t, w, corrected, "en=NEWER fr=")
	requireLeftOut(t, w, corrected, `en text "T"`)
}

// A rename was possible because of decisions about expressions, which come first again.
func TestDraftOfARenameAfterADecision(t *testing.T) {
	setup := func(t *testing.T, decide func(*Workspace, engine.Var) error) (*Workspace, string) {
		root := newProject(t, files{"a.go": source(calls("a", corrected), `lokyn.L(x)`, `lokyn.L(y)`), "tr/en.json": `{"` + typo + `": "T"}`})
		link(t, root, "x", typo)
		link(t, root, "y", "a")
		w := openDraft(t, root, t.TempDir())
		must(t, decide(w, expression(t, w, "x").Var))
		must(t, w.ConfirmRename(typo, corrected, true))
		return w, root
	}
	other := func(w *Workspace, x engine.Var) error { return linkShown(w, x, engine.Keys{"a"}) }

	t.Run("other key", func(t *testing.T) {
		w, _ := setup(t, other)
		w = crash(t, w)
		must(t, w.RestoreDraft())
		requireLink(t, w, "x", engine.VariableLinked, "a")
		requireTexts(t, w, corrected, "en=T fr=")
		requireKeys(t, w, FilterUnused, "")

		// Each step can be undone and repeated.
		must(t, w.SetText("a", "en", FormOne, "A"))
		if !w.Undo() || !w.Undo() {
			t.Fatal("nothing to undo")
		}
		requireTexts(t, w, corrected, "en=T fr=")
		requireLink(t, w, "x", engine.VariableReview, "a") // Settled only when everything is there.
		if !w.Undo() {
			t.Fatal("nothing to undo")
		}
		requireTexts(t, w, typo, "en=T fr=")
		requireLink(t, w, "x", engine.VariableReview, "a")
		if !w.Undo() {
			t.Fatal("nothing to undo")
		}
		requireLink(t, w, "x", engine.VariableLinked, typo)
		requireDirty(t, w, false)
		if w.Undo() {
			t.Error("there is another step")
		}
		for range 4 {
			must(t, w.Redo())
		}
		requireLink(t, w, "x", engine.VariableLinked, "a")
		requireTexts(t, w, corrected, "en=T fr=")
		requireTexts(t, w, "a", "en=A fr=")
	})
	t.Run("ignored", func(t *testing.T) {
		w, _ := setup(t, ignoreShown)
		w = crash(t, w)
		must(t, w.RestoreDraft())
		requireLink(t, w, "x", engine.VariableIgnored, corrected)
		requireTexts(t, w, corrected, "en=T fr=")
	})
	t.Run("new key", func(t *testing.T) { // As if the rename had changed the list.
		w, _ := setup(t, other)
		must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{corrected}))
		w = crash(t, w)
		must(t, w.RestoreDraft())
		requireLink(t, w, "x", engine.VariableLinked, corrected)
		requireTexts(t, w, corrected, "en=T fr=")
	})
	t.Run("old key again", func(t *testing.T) {
		w, _ := setup(t, other)
		must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{typo}))
		if u := w.Unexported(); len(u.Expressions) > 0 {
			t.Errorf("%q have the decision that the files hold", u.Expressions)
		}
		w = crash(t, w)
		must(t, w.RestoreDraft())
		requireLink(t, w, "x", engine.VariableLinked, typo)
		requireTexts(t, w, corrected, "en=T fr=")
		requireTexts(t, w, typo, "en= fr=")
	})
	t.Run("reset", func(t *testing.T) {
		w, _ := setup(t, other)
		must(t, resetShown(w, expression(t, w, "x").Var))
		w = crash(t, w)
		must(t, w.RestoreDraft())
		requireLink(t, w, "x", engine.VariableUnresolved)
		requireTexts(t, w, corrected, "en=T fr=")
	})
	t.Run("old key linked by someone else", func(t *testing.T) {
		w, root := setup(t, other)
		flush(t, w)
		w.Abandon()
		link(t, root, "y", typo)
		w = openDraft(t, root, filepath.Dir(w.draft.path))
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireLeftOut(t, w, "rename", typo, corrected)
		requireLink(t, w, "x", engine.VariableLinked, "a")
		requireLink(t, w, "y", engine.VariableLinked, typo)
		requireTexts(t, w, typo, "en=T fr=")
		requireTexts(t, w, corrected, "en=T fr=")
	})
	// The draft cannot tell whether the user chose the new key or the rename put it there.
	t.Run("another decision by someone else", func(t *testing.T) {
		w, root := setup(t, other)
		must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{corrected}))
		flush(t, w)
		w.Abandon()
		link(t, root, "x", "a")
		w = openDraft(t, root, filepath.Dir(w.draft.path))
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireLeftOut(t, w, "link of", "x", corrected)
		requireLink(t, w, "x", engine.VariableReview, "a")
	})
	// An unreleased version compared the links after the renames.
	t.Run("draft of before", func(t *testing.T) {
		w, _ := setup(t, other)
		flush(t, w)
		path := w.draft.path
		w.Abandon()
		content, err := os.ReadFile(path)
		must(t, err)
		old := bytes.Replace(content, []byte(`"Loaded":{"Keys":["`+typo+`"]`), []byte(`"Loaded":{"Keys":["`+corrected+`"]`), 1)
		must(t, os.WriteFile(path, old, 0o600))
		w = openDraft(t, w.project.LocationPath, filepath.Dir(path))
		// It looks as if the project had changed the link.
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireLeftOut(t, w, "x", "project", typo)
		requireLink(t, w, "x", engine.VariableReview, "a")
		requireTexts(t, w, corrected, "en=T fr=")
	})
}

// Removals stay out as long as an expression is undecided, since it may need the key. They
// are named, and what they would have removed is still there.
func TestRemovalsOfADraftStayLocked(t *testing.T) {
	t.Run("undone creation", func(t *testing.T) {
		w := openDraft(t, newProject(t, files{"a.go": source(`lokyn.L(x)`)}), t.TempDir())
		must(t, w.CreateKey("made", false))
		must(t, w.SetText("made", "en", FormOne, "M"))
		must(t, w.Export(false))
		for w.Undo() {
		}
		w = crash(t, w)
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireTexts(t, w, "made", "en=M fr=")
		requireLeftOut(t, w, `removal of key "made"`)
	})
	t.Run("reset", func(t *testing.T) {
		root := newProject(t, files{"a.go": source(calls("a"), `lokyn.L(x)`), "tr/en.json": `{"a": "A", "old": "O"}`})
		link(t, root, "x", "a")
		w := openDraft(t, root, t.TempDir())
		must(t, w.RemoveUnused([]engine.Key{"old"}))
		must(t, resetShown(w, expression(t, w, "x").Var))
		w = crash(t, w)
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireTexts(t, w, "old", "en=O fr=")
		requireTexts(t, w, "a", "en=A fr=")
		requireLink(t, w, "x", engine.VariableUnresolved)
		requireLeftOut(t, w, `removal of key "old"`)
	})
	t.Run("rename and language", func(t *testing.T) {
		root := newProject(t, files{"a.go": source(calls(corrected), `lokyn.L(x)`), "tr/en.json": `{"` + typo + `": "T"}`,
			"tr/de.json": `{"` + corrected + `": "D"}`})
		w := openDraft(t, root, t.TempDir())
		must(t, w.ConfirmRename(typo, corrected, true))
		must(t, w.ChangeProject(w.Project(), "tr", []string{"en", "fr", "de"}))
		requireTexts(t, w, corrected, "en=T fr= de=D")
		w = crash(t, w)
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireTexts(t, w, corrected, "en=T fr= de=D")
		requireTexts(t, w, typo, "en=T fr= de=")
		requireLeftOut(t, w, typo)
	})
}
