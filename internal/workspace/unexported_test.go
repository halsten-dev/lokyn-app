package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

func report(t *testing.T, w *Workspace) ExportReport {
	t.Helper()
	r, err := w.CheckExport()
	must(t, err)
	return r
}

// An export does only what the user has seen, also if something changes at the last moment.
func TestExportReported(t *testing.T) {
	setup := func(t *testing.T) (*Workspace, string) {
		root := newProject(t, files{"a.go": source(calls("a"), `lokyn.L(x)`), "tr/en.json": `{"b": "B"}`})
		w := open(t, root)
		must(t, w.SetText("a", "en", FormOne, "A"))
		return w, root
	}
	t.Run("as shown", func(t *testing.T) {
		w, root := setup(t)
		must(t, w.ExportReported(report(t, w)))
		requireDirty(t, w, false)
		if got := snapshot(t, root)["tr/en.json"]; got != indented(`"a": "A"`, `"b": "B"`) {
			t.Errorf("exported %q", got)
		}
	})
	for name, change := range map[string]func(*testing.T, *Workspace, string){
		"another expression": func(t *testing.T, w *Workspace, root string) {
			write(t, root, files{"b.go": source(`lokyn.L(y)`)})
			rescan(t, w)
		},
		"one less": func(t *testing.T, w *Workspace, _ string) {
			must(t, ignoreShown(w, expression(t, w, "x").Var))
		},
		"a broken file": func(t *testing.T, w *Workspace, root string) { write(t, root, files{"b.go": "package"}); rescan(t, w) },
		"an empty key":  func(t *testing.T, w *Workspace, _ string) { must(t, w.CreateKey("made", false)) },
		"another folder": func(t *testing.T, w *Workspace, root string) {
			must(t, w.UpdateProject("new", []string{"en", "fr"}))
			must(t, w.CreateKey("m", false))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w, root := setup(t)
			r := report(t, w)
			change(t, w, root)
			before := snapshot(t, root)
			requireError(t, w.ExportReported(r), ErrReportOutdated)
			requireSnapshot(t, root, before)
			requireDirty(t, w, true)
			must(t, w.ExportReported(report(t, w)))
			requireDirty(t, w, false)
		})
	}
	t.Run("files", func(t *testing.T) {
		w, root := setup(t)
		none := report(t, w)
		write(t, root, files{"tr/en.json": `{"b": "outside"}`})
		requireError(t, w.ExportReported(none), ErrChangedOnDisk)
		named := report(t, w)
		if !slices.Equal(named.ChangedOnDisk, []string{"tr/en.json"}) {
			t.Fatalf("changed: %q", named.ChangedOnDisk)
		}
		// The same file, but what it holds now was there for nobody to see.
		write(t, root, files{"tr/en.json": `{"b": "newer"}`})
		requireError(t, w.ExportReported(named), ErrChangedOnDisk)
		write(t, root, files{"tr/en.json": `{"b": "outside"}`, "tr/fr.json": `{"b": "new file"}`})
		requireError(t, w.ExportReported(named), ErrChangedOnDisk)
		if got := snapshot(t, root); got["tr/en.json"] != `{"b": "outside"}` || got["tr/fr.json"] != `{"b": "new file"}` {
			t.Fatalf("overwritten: %q", got)
		}
		must(t, w.ExportReported(report(t, w)))
		if got := snapshot(t, root)["tr/en.json"]; got != indented(`"a": "A"`, `"b": "B"`) {
			t.Errorf("exported %q", got)
		}
	})
	t.Run("without a report of the files", func(t *testing.T) {
		w, root := setup(t)
		write(t, root, files{"tr/en.json": `{"b": "outside"}`})
		requireError(t, w.ExportReported(ExportReport{Unresolved: report(t, w).Unresolved}), ErrReportOutdated)
		if got := snapshot(t, root)["tr/en.json"]; got != `{"b": "outside"}` {
			t.Errorf("overwritten: %q", got)
		}
	})
}

func TestUnexported(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls("a", "b"), `lokyn.L(x)`), "tr/en.json": `{"a": "A", "old": "O"}`})
	w := open(t, root)
	if u := w.Unexported(); !u.None() {
		t.Errorf("nothing is edited, but %+v", u)
	}
	must(t, w.SetText("a", "en", FormOne, "new"))
	must(t, ignoreShown(w, expression(t, w, "x").Var))
	must(t, w.RemoveUnused([]engine.Key{"old"}))
	must(t, w.CreateKey("made", false))
	u := w.Unexported()
	if u.None() || !u.Dirty || !slices.Equal(u.Keys, []engine.Key{"a", "made", "old"}) || !slices.Equal(u.Expressions, []string{"x (a.go)"}) {
		t.Errorf("unexported: %+v", u)
	}
	must(t, w.Export(false))
	if u := w.Unexported(); !u.None() || len(u.Keys)+len(u.Expressions) != 0 {
		t.Errorf("after the export: %+v", u)
	}
	must(t, w.UpdateProject("new", []string{"en", "fr"}))
	if u := w.Unexported(); u.None() || !slices.Contains(u.Keys, "a") {
		t.Errorf("texts that came along are in no file here: %+v", u)
	}
}

// Only the edits that the user has seen are dropped.
func TestDropOnlyWhatWasSeen(t *testing.T) {
	setup := func(t *testing.T) (*Workspace, Unexported) {
		w := openDraft(t, newProject(t, files{"a.go": source(calls("a")), "tr/en.json": `{"a": "A"}`}), t.TempDir())
		must(t, w.SetText("a", "en", FormOne, "seen"))
		flush(t, w)
		seen := w.Unexported()
		must(t, w.SetText("a", "fr", FormOne, "later"))
		return w, seen
	}
	t.Run("reload", func(t *testing.T) {
		w, seen := setup(t)
		requireError(t, w.ReloadSeen(seen), ErrEditsChanged)
		requireTexts(t, w, "a", "en=seen fr=later")
		must(t, w.ReloadSeen(w.Unexported()))
		requireTexts(t, w, "a", "en=A fr=")
		requireDraft(t, w, false)
	})
	t.Run("close", func(t *testing.T) {
		w, seen := setup(t)
		requireError(t, w.CloseDiscarding(seen, false), ErrEditsChanged)
		requireTexts(t, w, "a", "en=seen fr=later")
		flush(t, w) // They are still protected.
		requireDraft(t, w, true)
		must(t, w.CloseDiscarding(w.Unexported(), false))
		requireDraft(t, w, false)
		must(t, w.Close()) // It is closed already.
		requireDraft(t, w, false)
	})
	t.Run("an edit while the draft is removed", func(t *testing.T) {
		w, _ := setup(t)
		seen := w.Unexported()
		removeFile = func(path string) error {
			must(t, w.SetText("a", "fr", FormOne, "latest"))
			return os.Remove(path)
		}
		defer func() { removeFile = os.Remove }()
		requireError(t, w.CloseDiscarding(seen, false), ErrEditsChanged)
		removeFile = os.Remove
		flush(t, w)
		requireDraft(t, w, true)
		requireTexts(t, w, "a", "en=seen fr=latest")
	})
	t.Run("a draft that cannot be removed", func(t *testing.T) {
		w, _ := setup(t)
		must(t, os.Remove(w.draft.path))
		must(t, os.MkdirAll(filepath.Join(w.draft.path, "x"), 0o700))
		if err := w.CloseDiscarding(w.Unexported(), false); err == nil || !strings.Contains(err.Error(), w.draft.path) {
			t.Errorf("error = %v", err)
		}
		requireTexts(t, w, "a", "en=seen fr=later")      // Still open.
		must(t, w.CloseDiscarding(w.Unexported(), true)) // The user knows by now.
	})
	t.Run("an undecided draft stays", func(t *testing.T) {
		w, _ := setup(t)
		again := crash(t, w)
		must(t, again.SetText("a", "fr", FormOne, "other"))
		must(t, again.CloseDiscarding(again.Unexported(), false))
		requireDraft(t, again, true)
	})
}

// A draft that cannot be read is offered once it can, or put aside, but never lost.
func TestRetryAndSetAsideADraft(t *testing.T) {
	setup := func(t *testing.T) (w *Workspace, path string) {
		first := openDraft(t, newProject(t, files{"a.go": source(calls("a"))}), t.TempDir())
		must(t, first.SetText("a", "en", FormOne, "earlier"))
		flush(t, first)
		path = first.draft.path
		first.Abandon()
		must(t, os.Rename(path, path+".real"))
		must(t, os.Mkdir(path, 0o700)) // It cannot be read.
		w = openDraft(t, first.root, filepath.Dir(path))
		if !w.DraftBlocked() || w.DraftError() == nil {
			t.Fatalf("blocked = %v, error = %v", w.DraftBlocked(), w.DraftError())
		}
		return w, path
	}
	t.Run("again", func(t *testing.T) {
		w, path := setup(t)
		if err := w.RetryDraft(); err == nil || !w.DraftBlocked() {
			t.Errorf("error = %v, blocked = %v", err, w.DraftBlocked())
		}
		must(t, os.Remove(path))
		must(t, os.Rename(path+".real", path))
		// The question about the draft comes before any edit.
		must(t, w.SetText("a", "fr", FormOne, "new"))
		requireError(t, w.RetryDraft(), ErrUnexported)
		if w.Undo(); !w.DraftBlocked() {
			t.Error("not blocked any more")
		}
		notified := 0
		defer w.OnChange(func() { notified++ })()
		must(t, w.RetryDraft())
		if _, ok := w.Draft(); !ok || w.DraftBlocked() || w.DraftError() != nil || notified == 0 {
			t.Fatalf("offered: %v, error = %v", ok, w.DraftError())
		}
		must(t, w.RestoreDraft())
		requireTexts(t, w, "a", "en=earlier fr=")
	})
	t.Run("aside", func(t *testing.T) {
		w, path := setup(t)
		must(t, os.WriteFile(filepath.Join(path, "x"), []byte("precious"), 0o600))
		aside := strings.TrimSuffix(path, ".json") + ".corrupt"
		must(t, os.WriteFile(aside, []byte("older"), 0o600))
		must(t, w.SetText("a", "fr", FormOne, "new"))
		kept, err := w.SetDraftAside()
		must(t, err)
		if w.DraftBlocked() || w.DraftError() != nil {
			t.Errorf("error = %v", w.DraftError())
		}
		if content, _ := os.ReadFile(aside); string(content) != "older" {
			t.Errorf("an older one is now %q", content)
		}
		if content, _ := os.ReadFile(filepath.Join(kept, "x")); string(content) != "precious" {
			t.Errorf("%s holds %q", kept, content)
		}
		flush(t, w) // Edits made before are protected as well.
		requireDraft(t, crash(t, w), true)
	})
}

func TestChangeProjectAsShown(t *testing.T) {
	w := openFiles(t, files{"a.go": source(calls("a")), "tr/de.json": `{"a": "De"}`})
	was := w.Project()
	must(t, w.UpdateProject("tr", []string{"en", "fr", "de"}))
	requireError(t, w.ChangeProject(was, "tr", []string{"en"}), ErrProjectChanged)
	requireTexts(t, w, "a", "en= fr= de=De")
	must(t, w.ChangeProject(w.Project(), "tr", []string{"en"}))
	requireTexts(t, w, "a", "en=")
}

// Texts that came along to a folder without a file are in no file there.
func TestRemovedLanguageWithoutAFile(t *testing.T) {
	w := openFiles(t, files{"a.go": source(calls("a")), "tr/fr.json": `{"a": "Fr"}`})
	must(t, w.UpdateProject("new", []string{"en", "fr"}))
	requireError(t, w.UpdateProject("new", []string{"en"}), ErrUnexported)
	requireTexts(t, w, "a", "en= fr=Fr")
	must(t, w.Export(false))
	must(t, w.UpdateProject("new", []string{"en"}))
}
