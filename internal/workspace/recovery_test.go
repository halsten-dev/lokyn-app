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
