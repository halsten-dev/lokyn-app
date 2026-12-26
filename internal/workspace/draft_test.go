package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/halsten-dev/lokyn-app/engine"
)

func openDraft(t *testing.T, root, dir string) *Workspace {
	t.Helper()
	w, err := Open(root, Options{DraftDir: dir})
	must(t, err)
	t.Cleanup(func() { _ = w.Close() })
	return w
}

// flush writes the draft now rather than soon.
func flush(t *testing.T, w *Workspace) {
	t.Helper()
	_, err := w.syncDraft(false)
	must(t, err)
}

// requireDraft tells whether there is a draft file for w.
func requireDraft(t *testing.T, w *Workspace, want bool) {
	t.Helper()
	if _, err := os.Stat(w.draft.path); (err == nil) != want {
		t.Errorf("draft: %v, want one: %v", err, want)
	}
}

// crash writes the draft of w and opens the project again, without closing w.
func crash(t *testing.T, w *Workspace) *Workspace {
	t.Helper()
	flush(t, w)
	requireDraft(t, w, true)
	return openDraft(t, w.root, filepath.Dir(w.draft.path))
}

func TestDraftIsWrittenSoon(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"))})
	dir := filepath.Join(t.TempDir(), "state", "app")
	synctest.Test(t, func(t *testing.T) {
		w, err := Open(root, Options{DraftDir: dir})
		must(t, err)
		requireDraft(t, w, false)
		// Typing on does not put it off.
		for i := range 20 {
			must(t, w.SetText("a", "en", FormOne, strings.Repeat("x", i+1)))
			time.Sleep(100 * time.Millisecond)
		}
		synctest.Wait()
		requireDraft(t, w, true)
		time.Sleep(2 * time.Second)
		synctest.Wait()
		content, err := os.ReadFile(w.draft.path)
		must(t, err)
		if !strings.Contains(string(content), strings.Repeat("x", 20)) {
			t.Errorf("draft = %s", content)
		}
		if runtime.GOOS != "windows" {
			for path, want := range map[string]os.FileMode{w.draft.path: 0o600, dir: 0o700, filepath.Dir(dir): 0o700} {
				info, err := os.Stat(path)
				must(t, err)
				if got := info.Mode().Perm(); got != want {
					t.Errorf("%s has mode %o, want %o", path, got, want)
				}
			}
		}

		w.Undo()
		time.Sleep(2 * time.Second)
		synctest.Wait()
		requireDirty(t, w, false)
		requireDraft(t, w, false)

		// A write that is due does not bring back a draft.
		must(t, w.SetText("a", "en", FormOne, "y"))
		must(t, w.Export(false))
		time.Sleep(2 * time.Second)
		synctest.Wait()
		requireDraft(t, w, false)
		must(t, w.SetText("a", "en", FormOne, "z"))
		must(t, w.DiscardDraft())
		time.Sleep(2 * time.Second)
		synctest.Wait()
		requireDraft(t, w, false)
		must(t, w.Close())
		requireDraft(t, w, false)
	})
}

func TestCloseWritesTheDraft(t *testing.T) {
	root, dir := newProject(t, files{"a.go": source(calls("a"))}), t.TempDir()
	w := openDraft(t, root, dir)
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.Close())
	must(t, w.Close())
	requireDraft(t, w, true)
	before := time.Now()

	again := openDraft(t, root, dir)
	info, ok := again.Draft()
	if !ok || info.FilesChanged || info.SavedAt.After(before) || before.Sub(info.SavedAt) > time.Minute {
		t.Errorf("draft = %+v, %v", info, ok)
	}
	requireDirty(t, again, false)
	requireTexts(t, again, "a", "en= fr=")
	must(t, again.RestoreDraft())
	requireTexts(t, again, "a", "en=A fr=")
	requireDirty(t, again, true)
	if _, ok := again.Draft(); ok {
		t.Error("offered again")
	}
	requireDraft(t, again, true)
	requireError(t, again.RestoreDraft(), ErrNoDraft)
	again.Undo()
	requireDirty(t, again, false)
	flush(t, again)
	requireDraft(t, again, false)
}

func TestDraftOverChangedFiles(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", "b"), `lokyn.P("p", 2)`),
		"tr/en.json": `{"a": "A", "b": "B", "p": {"One": "1", "Other": "2"}, "gone": "G", "stays": "S"}`, "tr/fr.json": `{"a": "F"}`})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "en", FormOne, "mine"))
	must(t, w.SetText("p", "en", FormOther, "mine"))
	must(t, w.RemoveUnused([]engine.Key{"gone", "stays"}))
	must(t, w.CreateKey("made", true))
	flush(t, w)
	write(t, root, files{"tr/en.json": `{"a": "out", "b": "out", "p": {"One": "out", "Other": "out"}, "gone": "G", "stays": "out"}`,
		"tr/fr.json": `{"a": "out"}`})
	again := crash(t, w)
	if info, _ := again.Draft(); !info.FilesChanged {
		t.Error("the change of the files is not told")
	}
	requireError(t, again.RestoreDraft(), ErrDraftIncomplete) // For the key "stays".
	requireTexts(t, again, "a", "en=mine fr=out")
	requireTexts(t, again, "b", "en=out fr=")
	requireTexts(t, again, "p", "en=out/mine fr=/")
	requireKeys(t, again, FilterAll, "a b made p stays")
	requireTexts(t, again, "stays", "en=out fr=")
	if d := detail(t, again, "made"); !d.Plural || d.Unused {
		t.Errorf("made = %+v", d)
	}
	must(t, again.Export(false))
	requireDraft(t, again, false)
	for again.Undo() {
	}
	requireTexts(t, again, "a", "en=out fr=out")
}

func TestDraftOfARename(t *testing.T) {
	const en, fr = `{"` + typo + `": "` + typo + `"}`, `{"` + typo + `": "Fait"}`
	setup := func(t *testing.T) (*Workspace, string) {
		root := newProject(t, files{"a.go": source(calls(corrected), `lokyn.L(x)`), "tr/en.json": en, "tr/fr.json": fr})
		w := openDraft(t, root, t.TempDir())
		must(t, linkFree(w))
		must(t, w.ConfirmRename(typo, corrected, true))
		must(t, w.SetText(corrected, "en", FormOne, "mine"))
		return w, root
	}
	t.Run("same files", func(t *testing.T) {
		w, _ := setup(t)
		again := crash(t, w)
		must(t, again.RestoreDraft())
		requireTexts(t, again, corrected, "en=mine fr=Fait")
		requireKeys(t, again, FilterUnused, "")
	})
	t.Run("old text changed", func(t *testing.T) {
		w, root := setup(t)
		write(t, root, files{"tr/fr.json": `{"` + typo + `": "out"}`})
		again := crash(t, w)
		must(t, again.RestoreDraft())
		requireTexts(t, again, corrected, "en=mine fr=out")
	})
	t.Run("old text removed", func(t *testing.T) {
		w, root := setup(t)
		write(t, root, files{"tr/fr.json": "{}"})
		again := crash(t, w)
		must(t, again.RestoreDraft())
		requireTexts(t, again, corrected, "en=mine fr=")
	})
	t.Run("old key gone", func(t *testing.T) {
		w, root := setup(t)
		write(t, root, files{"tr/en.json": "{}", "tr/fr.json": "{}"})
		again := crash(t, w)
		must(t, again.RestoreDraft())
		requireTexts(t, again, corrected, "en=mine fr=Fait")
	})
	t.Run("old key used again", func(t *testing.T) {
		w, root := setup(t)
		write(t, root, files{"a.go": source(calls(typo))})
		again := crash(t, w)
		requireError(t, again.RestoreDraft(), ErrDraftIncomplete)
		requireTexts(t, again, corrected, "en=mine fr=Fait")
		requireTexts(t, again, typo, "en="+typo+" fr=Fait")
	})
	t.Run("new key has text", func(t *testing.T) {
		w, root := setup(t)
		write(t, root, files{"tr/fr.json": `{"` + typo + `": "Fait", "` + corrected + `": "out"}`})
		again := crash(t, w)
		requireError(t, again.RestoreDraft(), ErrDraftIncomplete)
		requireTexts(t, again, corrected, "en=mine fr=out")
		requireTexts(t, again, typo, "en="+typo+" fr=Fait")
	})
}

func TestDraftOfLinks(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", "b"), `lokyn.L(x)`, `lokyn.L(y)`, `lokyn.L(x + y)`, `lokyn.L(y + x)`)})
	link(t, root, "y", "a")
	w := openDraft(t, root, t.TempDir())
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"b"}))
	must(t, resetShown(w, expression(t, w, "y").Var))
	must(t, ignoreShown(w, expression(t, w, "x + y").Var))
	must(t, linkShown(w, expression(t, w, "y + x").Var, engine.Keys{"b"}))
	flush(t, w)
	same := openDraft(t, root, filepath.Dir(w.draft.path))
	must(t, same.RestoreDraft())
	requireLink(t, same, "x", engine.VariableLinked, "b")
	requireLink(t, same, "y", engine.VariableUnresolved)
	requireLink(t, same, "x + y", engine.VariableIgnored)

	// The code of one changed since, and the expression of another is gone.
	flush(t, w)
	write(t, root, files{"a.go": source(calls("a", "b"), `lokyn.L(x)`, `lokyn.L(x)`, `lokyn.L(y)`, `lokyn.L(x + y)`)})
	again := openDraft(t, root, filepath.Dir(w.draft.path))
	must(t, again.RestoreDraft())
	requireLink(t, again, "x", engine.VariableReview, "b")
	if n := len(again.current.links.fingerprints); n != 2 {
		t.Errorf("%d fingerprints, want none for the expression that is gone", n)
	}
}

func TestDraftsThatCannotBeUsed(t *testing.T) {
	root, dir := newProject(t, files{"a.go": source(calls("a"))}), t.TempDir()
	path := openDraft(t, root, dir).draft.path
	put := func(content string) *Workspace {
		t.Helper()
		must(t, os.WriteFile(path, []byte(content), 0o600))
		w := openDraft(t, root, dir)
		if _, ok := w.Draft(); ok {
			t.Errorf("%q is offered", content)
		}
		if err := w.DraftError(); err == nil || !strings.Contains(err.Error(), dir) {
			t.Errorf("%q: error = %v", content, err)
		}
		must(t, w.SetText("a", "en", FormOne, "A"))
		_ = w.Close()
		return w
	}
	for _, corrupt := range []string{"{", "", "[]", "{}", `{"Version": 1, "Keys": 3}`} {
		put(corrupt)
		aside := strings.TrimSuffix(path, ".json") + ".corrupt"
		kept, err := os.ReadFile(aside)
		must(t, err)
		must(t, os.Remove(aside))
		if string(kept) != corrupt {
			t.Errorf("kept %q, want %q", kept, corrupt)
		}
		if content, err := os.ReadFile(path); err != nil || string(content) == corrupt {
			t.Errorf("no new draft: %q, %v", content, err)
		}
	}
	for _, foreign := range []string{`{"Version": 2, "Keys": 3}`, `{"Version": 1, "Project": "/other"}`} {
		w := put(foreign)
		must(t, w.DiscardDraft())
		if content, err := os.ReadFile(path); err != nil || string(content) != foreign {
			t.Errorf("the draft is now %q, %v", content, err)
		}
	}
}

func TestDraftsOfTwoProjects(t *testing.T) {
	dir := t.TempDir()
	a, b := openDraft(t, newProject(t, files{"a.go": source(calls("a"))}), dir), openDraft(t, newProject(t, nil), dir)
	must(t, a.SetText("a", "en", FormOne, "A"))
	flush(t, a)
	requireDraft(t, a, true)
	requireDraft(t, b, false)
	if again := openDraft(t, b.root, dir); again.DraftError() != nil {
		t.Error(again.DraftError())
	} else if _, ok := again.Draft(); ok {
		t.Error("offered the draft of another project")
	}
	var stored draftFile
	content, err := os.ReadFile(a.draft.path)
	must(t, err)
	must(t, json.Unmarshal(content, &stored))
	if real, _ := filepath.EvalSymlinks(a.root); stored.Project != real {
		t.Errorf("project = %q, want %q", stored.Project, real)
	}
}

// The draft of an earlier session waits for the user, whatever happens.
func TestPendingDraft(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", "b"))})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "en", FormOne, "old"))
	again := crash(t, w)
	must(t, again.SetText("b", "en", FormOne, "new"))
	requireError(t, again.RestoreDraft(), ErrUnexported)
	if _, err := again.syncDraft(false); !errors.Is(err, ErrDraftPending) || !errors.Is(again.DraftError(), ErrDraftPending) {
		t.Errorf("errors = %v, %v", err, again.DraftError())
	}
	must(t, again.Export(false))
	must(t, again.DraftError())
	must(t, again.RestoreDraft())
	requireTexts(t, again, "a", "en=old fr=")
	requireTexts(t, again, "b", "en=new fr=")

	last := crash(t, w)
	must(t, last.SetText("b", "en", FormOne, "newer"))
	must(t, last.DiscardDraft())
	requireDraft(t, last, false)
	if _, ok := last.Draft(); ok {
		t.Error("still offered")
	}
	requireTexts(t, last, "b", "en=newer fr=")
	must(t, last.SetText("b", "en", FormOne, "newest"))
	flush(t, last)
	requireDraft(t, last, true)
	must(t, last.Reload())
	requireDraft(t, last, false)
}

func TestDraftOfARemovedLanguage(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"))})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "fr", FormOne, "F"))
	flush(t, w)
	other := open(t, root)
	must(t, other.UpdateProject("tr", []string{"en"}))
	again := openDraft(t, root, filepath.Dir(w.draft.path))
	if err := again.RestoreDraft(); err == nil || !strings.Contains(err.Error(), `"fr"`) {
		t.Errorf("error = %v", err)
	}
	must(t, again.UpdateProject("tr", []string{"en", "fr"}))
	must(t, again.RestoreDraft())
	requireTexts(t, again, "a", "en= fr=F")
}

func TestDraftCannotBeWritten(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"))})
	file := filepath.Join(t.TempDir(), "file")
	w := openDraft(t, root, file)
	must(t, os.WriteFile(file, nil, 0o600)) // No folder can be there now.
	synctest.Test(t, func(t *testing.T) {
		var notified atomic.Int32 // From the background as well.
		defer w.OnChange(func() { notified.Add(1) })()
		must(t, w.SetText("a", "en", FormOne, "A"))
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if err := w.DraftError(); err == nil || !strings.Contains(err.Error(), file) || notified.Load() != 2 {
			t.Errorf("error = %v after %d notifications", err, notified.Load())
		}
		requireTexts(t, w, "a", "en=A fr=")
		must(t, os.Remove(file))
		must(t, w.SetText("a", "en", FormOne, "B"))
		time.Sleep(2 * time.Second)
		synctest.Wait()
		must(t, w.DraftError())
		requireDraft(t, w, true)
	})
}

func TestFilesConcurrentUse(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", "b")), "tr/en.json": `{"a": "A"}`})
	w := openDraft(t, root, t.TempDir())
	var all sync.WaitGroup
	for i := range 4 {
		all.Go(func() {
			defer w.OnChange(func() { _, _ = w.CheckDisk(); w.Draft() })()
			for j := range 15 {
				_ = w.SetText("a", "en", FormOne, strings.Repeat("x", i*20+j))
				switch (i + j) % 6 {
				case 0:
					_ = w.Export(j%2 == 0)
				case 1:
					_ = w.Reload()
				case 2:
					_ = w.UpdateProject("tr", slices.Concat([]string{"en"}, []string{"fr", "de"}[:j%3]))
				case 3:
					_, _ = w.syncDraft(true)
					_ = w.DiscardDraft()
				case 4:
					_ = w.Rescan()
					_, _ = w.CheckExport()
				case 5:
					w.Undo()
					_ = w.RestoreDraft()
				}
				_ = w.DraftError()
			}
		})
	}
	all.Wait()
	must(t, w.Export(true))
	requireDirty(t, w, false)
	requireDraft(t, w, false)
	if want, got := texts(t, w, "a"), texts(t, open(t, root), "a"); got != want {
		t.Errorf("exported %q, want %q", got, want)
	}
}

func TestDraftOfAnUndoneExport(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"))})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.Export(false))
	w.Undo()
	again := crash(t, w)
	must(t, again.RestoreDraft())
	requireTexts(t, again, "a", "en= fr=")
	requireDirty(t, again, true)
	flush(t, again)
	requireDraft(t, again, true)
	must(t, again.Export(false))
	requireFile(t, root, "tr/en.json", "{}\n")
}

func TestDiscardedDraftStaysAway(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"), `lokyn.L(x)`)})
	link(t, root, "x", "a")
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.DiscardDraft())
	links := w.current.links
	write(t, root, files{"a.go": source(calls("a"))})
	rescan(t, w)
	if w.current.links == links {
		t.Fatal("the scan dropped no token")
	}
	flush(t, w)
	requireDraft(t, w, false)
	// An edit and back is a new edit.
	w.Undo()
	must(t, w.Redo())
	flush(t, w)
	requireDraft(t, w, true)
	must(t, w.DiscardDraft())
	must(t, w.UpdateProject("tr", []string{"en", "fr", "de"})) // Not an edit either.
	must(t, w.Close())
	requireDraft(t, w, false)
}

func TestCloseWithABlockedDraft(t *testing.T) {
	root, dir := newProject(t, files{"a.go": source(calls("a"))}), t.TempDir()
	path := openDraft(t, root, dir).draft.path
	must(t, os.WriteFile(path, []byte(`{"Version": 2}`), 0o600))
	must(t, openDraft(t, root, dir).Close())
	w := openDraft(t, root, dir)
	must(t, w.SetText("a", "en", FormOne, "A"))
	if err := w.Close(); err == nil || !strings.Contains(err.Error(), "newer version") {
		t.Errorf("error = %v", err)
	}
	w = openDraft(t, root, dir)
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.DiscardDraft()) // The user knows.
	must(t, w.Close())
}

// What cannot be applied is reported and stays in the draft.
func TestDraftThatOnlyPartlyFits(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", corrected)),
		"tr/en.json": `{"gone": "G", "changed": "C", "` + typo + `": "T"}`})
	store(t, root, map[engine.Var]engine.Keys{"dropped": {"a"}})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.DeleteInactiveLink("dropped"))
	must(t, w.ConfirmRename(typo, corrected, true))
	must(t, w.RemoveUnused([]engine.Key{"gone", "changed"}))
	flush(t, w)

	store(t, root, map[engine.Var]engine.Keys{"dropped": {"b"}})
	write(t, root, files{"a.go": source(calls("a", corrected, typo), `lokyn.L(x)`),
		"tr/en.json": `{"gone": "G", "changed": "out", "` + typo + `": "T"}`})
	again := crash(t, w)
	check := func(w *Workspace, want string) {
		t.Helper()
		err := w.RestoreDraft()
		requireError(t, err, ErrDraftIncomplete)
		for _, name := range []string{`"gone"`, `"changed"`, `"` + typo + `"`, "dropped"} {
			if !strings.Contains(err.Error(), name) {
				t.Errorf("error %q does not name %s", err, name)
			}
		}
		requireTexts(t, w, "a", want)
		requireTexts(t, w, corrected, "en=T fr=")
		requireTexts(t, w, "changed", "en=out fr=")
	}
	check(again, "en=A fr=")
	// More edits do not remove those parts from the draft, nor does undoing all.
	must(t, again.SetText("a", "fr", FormOne, "F"))
	again = crash(t, again)
	check(again, "en=A fr=F")
	for again.Undo() {
	}
	requireDirty(t, again, false)
	again = crash(t, again)
	requireError(t, again.RestoreDraft(), ErrDraftIncomplete)
	requireDraft(t, again, true)

	// They are only told, not tried again.
	write(t, root, files{"a.go": source(calls("a", corrected))})
	again = crash(t, again)
	requireError(t, again.RestoreDraft(), ErrDraftIncomplete)
	requireKeys(t, again, FilterUnused, "changed gone "+typo)
	if n := len(again.LeftOut()); n != 4 {
		t.Errorf("%d parts left out, want 4", n)
	}
	must(t, again.Export(false))
	requireDraft(t, again, false)
	if len(again.LeftOut()) > 0 {
		t.Error("still told after the export")
	}
}

// A rename that was left out must not bring back the texts from then.
func TestLeftOutRenameAndNewerEdits(t *testing.T) {
	setup := func(t *testing.T) (*Workspace, string) {
		root := newProject(t, files{"a.go": source(calls(corrected)), "tr/en.json": `{"` + typo + `": "T"}`, "tr/fr.json": `{"` + typo + `": "Fait"}`})
		w := openDraft(t, root, t.TempDir())
		must(t, w.ConfirmRename(typo, corrected, true))
		must(t, w.SetText(corrected, "en", FormOne, "mine1"))
		flush(t, w)
		write(t, root, files{"tr/fr.json": `{"` + typo + `": "Fait", "` + corrected + `": "out"}`})
		again := crash(t, w)
		err := again.RestoreDraft()
		requireError(t, err, ErrDraftIncomplete)
		requireTexts(t, again, corrected, "en=mine1 fr=out")
		// The text that had no place can still be read.
		if left := again.LeftOut(); len(left) != 1 || len(left[0].Texts) != 1 || left[0].Texts[0].OneValue != "Fait" ||
			!strings.Contains(err.Error(), "Fait") {
			t.Errorf("left out %+v, error %v", left, err)
		}
		return again, root
	}
	for name, text := range map[string]string{"new text": "mine2", "emptied": ""} {
		t.Run(name, func(t *testing.T) {
			w, root := setup(t)
			must(t, w.SetText(corrected, "en", FormOne, text))
			for range 3 {
				w = crash(t, w)
				requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
				requireTexts(t, w, corrected, "en="+text+" fr=out")
			}
			must(t, w.Export(false))
			requireTexts(t, open(t, root), corrected, "en="+text+" fr=out")
		})
	}
	t.Run("old key gone", func(t *testing.T) {
		w, root := setup(t)
		must(t, w.SetText(corrected, "en", FormOne, "mine2"))
		must(t, w.RemoveUnused([]engine.Key{typo}))
		flush(t, w)
		write(t, root, files{"tr/en.json": "{}", "tr/fr.json": `{"` + corrected + `": "out"}`})
		w = crash(t, w)
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireTexts(t, w, corrected, "en=mine2 fr=out")
	})
	t.Run("old key gone at once", func(t *testing.T) {
		root := newProject(t, files{"a.go": source(calls(corrected)), "tr/fr.json": `{"` + typo + `": "Fait"}`})
		w := openDraft(t, root, t.TempDir())
		must(t, w.ConfirmRename(typo, corrected, true))
		flush(t, w)
		write(t, root, files{"tr/fr.json": `{"` + corrected + `": "out"}`})
		w = crash(t, w)
		// Otherwise "Fait" would be nowhere any more.
		if err := w.RestoreDraft(); !errors.Is(err, ErrDraftIncomplete) || !strings.Contains(err.Error(), "Fait") {
			t.Errorf("error = %v", err)
		}
		requireTexts(t, w, corrected, "en= fr=out")
	})
	t.Run("another rename", func(t *testing.T) {
		w, root := setup(t)
		must(t, w.SetText(corrected, "en", FormOne, "mine2"))
		const next = "Successfully exported!"
		flush(t, w)
		write(t, root, files{"a.go": source(calls(next))})
		rescan(t, w)
		must(t, w.RemoveUnused([]engine.Key{typo}))
		must(t, w.ConfirmRename(corrected, next, true))
		w = crash(t, w)
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		requireTexts(t, w, next, "en=mine2 fr=out")
		if _, ok := w.Key(corrected); ok {
			t.Error("the key that was renamed is back")
		}
	})
}

func TestLeftOutIsACopyWithEveryForm(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.P("` + corrected + `", 2)`),
		"tr/fr.json": `{"` + typo + `": {"one": "Un", "few": "Peu", "other": "Autres"}}`})
	w := openDraft(t, root, t.TempDir())
	must(t, w.ConfirmRename(typo, corrected, true))
	flush(t, w)
	write(t, root, files{"tr/fr.json": `{"` + typo + `": {"one": "Un", "few": "Peu", "other": "Autres"}, "` +
		corrected + `": {"one": "out", "few": "out", "other": "out"}}`})
	w = crash(t, w)
	err := w.RestoreDraft()
	requireError(t, err, ErrDraftIncomplete)
	if !strings.Contains(err.Error(), `few "Peu"`) {
		t.Errorf("error %q lacks the form few", err)
	}

	left := w.LeftOut()
	if len(left) != 1 || len(left[0].Texts) != 1 {
		t.Fatalf("left out %+v", left)
	}
	left[0].Texts[0].Extra["few"] = "changed"
	left[0].Texts[0].OneValue = "changed"
	*left[0].RenamedFrom = "changed"
	again := w.LeftOut()[0]
	if text := again.Texts[0]; text.Extra["few"] != "Peu" || text.OneValue != "Un" || *again.RenamedFrom != typo {
		t.Errorf("a change of the result reached the workspace: %v", again)
	}
}

// A project that cannot be closed goes on as if nobody had tried.
func TestCloseFailsAndIsTriedAgain(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", "b"))})
	dir := filepath.Join(t.TempDir(), "state")
	synctest.Test(t, func(t *testing.T) {
		w, err := Open(root, Options{DraftDir: dir})
		must(t, err)
		var told atomic.Int32
		w.OnChange(func() { told.Add(1) })
		must(t, os.WriteFile(dir, nil, 0o600)) // No folder, so no draft can be written.
		must(t, w.SetText("a", "en", FormOne, "A"))
		for range 2 {
			if w.Close() == nil {
				t.Fatal("closed without a draft")
			}
		}
		if w.DraftError() == nil {
			t.Error("no draft error")
		}

		must(t, os.Remove(dir))
		before := told.Load()
		must(t, w.SetText("b", "en", FormOne, "B"))
		if told.Load() == before {
			t.Error("not notified any more")
		}
		time.Sleep(2 * draftDelay)
		synctest.Wait()
		requireDraft(t, w, true)
		must(t, w.SetText("b", "en", FormOne, "B2"))
		must(t, w.Close())

		again, err := Open(root, Options{DraftDir: dir})
		must(t, err)
		must(t, again.RestoreDraft())
		requireTexts(t, again, "a", "en=A fr=")
		requireTexts(t, again, "b", "en=B2 fr=")
		must(t, again.Close())
	})
}

func TestSaveDraftAtOnce(t *testing.T) {
	root, dir := newProject(t, files{"a.go": source(`lokyn.L("a")`)}), t.TempDir()
	w, err := Open(root, Options{DraftDir: dir})
	must(t, err)
	must(t, w.SetText("a", "en", FormOne, "A"))
	must(t, w.SaveDraft())
	w.Abandon() // As if the process had ended.
	w, err = Open(root, Options{DraftDir: dir})
	must(t, err)
	must(t, w.RestoreDraft())
	requireTexts(t, w, "a", "en=A fr=")
	must(t, w.Close())

	w = open(t, root) // No folder for drafts.
	must(t, w.SetText("a", "en", FormOne, "A"))
	if w.SaveDraft() == nil {
		t.Error("unsaved edits count as saved")
	}
	w.Abandon()
}

func TestAbandon(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a"))})
	dir := filepath.Join(t.TempDir(), "state")
	synctest.Test(t, func(t *testing.T) {
		w, err := Open(root, Options{DraftDir: dir})
		must(t, err)
		must(t, w.SetText("a", "en", FormOne, "A"))
		flush(t, w)
		must(t, w.SetText("a", "en", FormOne, "B"))
		w.Abandon()
		must(t, w.Close())
		time.Sleep(2 * draftDelay)
		synctest.Wait()

		// What had been saved before stays.
		again, err := Open(root, Options{DraftDir: dir})
		must(t, err)
		must(t, again.RestoreDraft())
		requireTexts(t, again, "a", "en=A fr=")
		must(t, again.Close())
	})
}

func TestCloseWithoutDrafts(t *testing.T) {
	w := openDraft(t, newProject(t, files{"a.go": source(calls("a"))}), "")
	must(t, w.SetText("a", "en", FormOne, "A"))
	if w.Close() == nil {
		t.Error("the edits are lost without a word")
	}
	w.Undo()
	must(t, w.Close())
}

func TestCancelledRescan(t *testing.T) {
	w := openFiles(t, files{"a.go": source(calls("a"))})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	told := false
	w.OnChange(func() { told = true })
	if err := w.RescanContext(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	if told || len(w.Broken()) != 0 {
		t.Error("a cancelled scan left a trace")
	}
}
