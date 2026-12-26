package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

func requireFile(t *testing.T, root, name, want string) {
	t.Helper()
	if got := snapshot(t, root)[name]; got != want {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func moveTo(t *testing.T, w *Workspace, dir string) {
	t.Helper()
	must(t, w.UpdateProject(dir, []string{"en", "fr"}))
}

// Texts that only came along to a folder without files are no edits.
func TestFolderWithATypo(t *testing.T) {
	for name, reopen := range map[string]bool{"at once": false, "after a crash": true} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls("a", "b")), "tr/en.json": `{"a": "OLD", "b": "OLD", "unused": "U"}`,
				"locales/en.json": `{"a": "REAL", "b": "REAL", "unused": "U"}`})
			w := openDraft(t, root, t.TempDir())
			moveTo(t, w, "lcoales")
			requireTexts(t, w, "a", "en=OLD fr=")
			requireDirty(t, w, true)
			must(t, w.SetText("b", "en", FormOne, "mine"))
			must(t, w.RemoveUnused([]engine.Key{"unused"}))
			if reopen {
				w = crash(t, w)
				must(t, w.RestoreDraft())
				requireTexts(t, w, "a", "en=OLD fr=")
				requireTexts(t, w, "b", "en=mine fr=")
				requireDirty(t, w, true)
			}
			moveTo(t, w, "locales")
			requireTexts(t, w, "a", "en=REAL fr=")
			requireTexts(t, w, "b", "en=mine fr=")
			must(t, w.Export(false))
			requireFile(t, root, "locales/en.json", indented(`"a": "REAL"`, `"b": "mine"`))
			requireDirty(t, w, false)
		})
	}
}

func TestFolderAndBack(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "OLD"}`})
	w := open(t, root)
	moveTo(t, w, "new")
	write(t, root, files{"tr/en.json": `{"a": "OUTSIDE"}`})
	moveTo(t, w, "tr")
	requireTexts(t, w, "a", "en=OUTSIDE fr=")
	requireDirty(t, w, false)
	must(t, w.Export(false))
	requireFile(t, root, "tr/en.json", indented(`"a": "OUTSIDE"`))
}

// The file can also come between a crash and the restoring.
func TestCarriedTextsMeetAFile(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", "b", "c")), "tr/en.json": `{"a": "OLD", "b": "OLD", "c": "OLD"}`})
	w := openDraft(t, root, t.TempDir())
	moveTo(t, w, "new")
	must(t, w.SetText("b", "en", FormOne, "mine"))
	flush(t, w)
	write(t, root, files{"new/en.json": `{"a": "REAL", "b": "REAL"}`})
	again := crash(t, w)
	requireError(t, again.RestoreDraft(), ErrDraftIncomplete) // Two texts are in no file any more.
	if left := again.LeftOut(); len(left) != 2 || left[0].Key != "a" || left[1].Key != "c" {
		t.Errorf("left out: %v", left)
	}
	requireTexts(t, again, "a", "en=REAL fr=")
	requireTexts(t, again, "b", "en=mine fr=")
	requireTexts(t, again, "c", "en= fr=")
}

func TestCarriedTextsAlone(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "OLD"}`, "tr/fr.json": `{"a": "F"}`})
	w := openDraft(t, root, t.TempDir())
	moveTo(t, w, "new")
	w = crash(t, w)
	must(t, w.RestoreDraft())
	requireTexts(t, w, "a", "en=OLD fr=F")
	// Nobody edited the French text, but no file of this folder has it.
	requireError(t, w.UpdateProject("new", []string{"en"}), ErrUnexported)
	must(t, w.Export(false))
	must(t, w.UpdateProject("new", []string{"en"}))
	requireFile(t, root, "new/en.json", indented(`"a": "OLD"`))
	requireFile(t, root, "new/fr.json", indented(`"a": "F"`))
	requireDirty(t, w, false)
}

func TestHistoryAcrossAnUpdate(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`, "tr/fr.json": `{"a": "F"}`})
	w := open(t, root)
	must(t, w.SetText("a", "fr", FormOne, "F1"))
	must(t, w.Export(false))
	must(t, w.SetText("a", "en", FormOne, "A1"))
	w.Undo()
	must(t, w.UpdateProject("tr", []string{"en", "de"}))
	if w.CanRedo() {
		t.Error("redo was kept")
	}
	if !w.CanUndo() {
		t.Error("undo was cleared")
	}
	before := snapshot(t, root)["tr/fr.json"]
	w.Undo() // The French text, which is not shown any more.
	requireTexts(t, w, "a", "en=A de=")
	if _, ok := w.current.keys["a"].texts["fr"]; ok {
		t.Error("the French text is back")
	}
	must(t, w.Export(false))
	requireFile(t, root, "tr/fr.json", before)
	must(t, w.UpdateProject("tr", []string{"en", "fr"}))
	requireTexts(t, w, "a", "en=A fr=F1")
	requireDirty(t, w, false)
	w.Undo()
	must(t, w.Export(false))
	requireFile(t, root, "tr/fr.json", before)
}

func TestUpdateThatFailsNotifies(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"))})
	w := open(t, root)
	write(t, root, files{".lokyn/lokynproj.json": snapshot(t, root)[".lokyn/lokynproj.json"] + "\n"})
	seen := []int{}
	defer w.OnChange(func() { seen = append(seen, len(w.Project().ManagedLanguages)) })()
	requireError(t, w.UpdateProject("tr", []string{"en"}), ErrChangedOnDisk)
	if len(seen) != 1 || seen[0] != 2 {
		t.Errorf("seen = %v", seen)
	}
}

func TestUpdateToABlankFile(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`, "new/en.json": " \n"})
	w := open(t, root)
	moveTo(t, w, "new")
	requireTexts(t, w, "a", "en=A fr=")
	must(t, os.WriteFile(filepath.Join(root, "new", "en.json"), []byte(`{"a": "REAL"}`), 0o644))
	requireError(t, w.Export(false), ErrChangedOnDisk)
}

// Emptied texts are edits, also when undo emptied them. These were found by
// TestRandomEditsAndFiles.
func TestEmptiedTextsAcrossAnUpdate(t *testing.T) {
	setup := func(t *testing.T) *Workspace {
		w := openFiles(t, files{"a.go": source(calls("a")), "other/en.json": `{"a": "REAL"}`})
		must(t, w.SetText("a", "en", FormOne, "A"))
		must(t, w.Export(false))
		return w
	}
	t.Run("removed language", func(t *testing.T) {
		w := setup(t)
		w.Undo()
		requireError(t, w.UpdateProject("tr", []string{"fr"}), ErrUnexported)
	})
	t.Run("other folder", func(t *testing.T) {
		w := setup(t)
		w.Undo()
		moveTo(t, w, "other")
		requireTexts(t, w, "a", "en= fr=")
		requireDirty(t, w, true)
	})
	t.Run("folder without a file", func(t *testing.T) {
		w := setup(t)
		must(t, w.SetText("a", "en", FormOne, ""))
		moveTo(t, w, "new")
		requireDirty(t, w, true)
		moveTo(t, w, "other")
		requireTexts(t, w, "a", "en= fr=")
	})
}
