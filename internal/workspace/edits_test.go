package workspace

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

func requireError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("error = %v, want %v", err, want)
	}
}

func TestSetTextUndoRedo(t *testing.T) {
	w := openFiles(t, files{
		"a.go":       source(`lokyn.L("a")`, `lokyn.P("p", 2)`),
		"tr/en.json": `{"a": "A", "p": {"One": "1", "Other": "2", "few": "3"}}`,
	})
	if w.Dirty() || w.CanUndo() || w.CanRedo() || w.Undo() {
		t.Error("a workspace starts with edits")
	}
	requireError(t, w.Redo(), ErrNothingToRedo)
	must(t, w.SetText("a", "en", FormOne, "B"))
	must(t, w.SetText("a", "en", FormOne, "Be"))
	must(t, w.SetText("a", "en", FormOne, "Bed\nroom"))
	must(t, w.SetText("a", "fr", FormOne, "Lit"))
	must(t, w.SetText("p", "en", FormOther, "many"))
	must(t, w.SetText("p", "en", FormOne, "one"))
	requireTexts(t, w, "a", "en=Bed\nroom fr=Lit")
	requireTexts(t, w, "p", "en=one/many+few:3 fr=/")

	steps := []struct{ a, p string }{
		{"en=A fr=", "en=1/2+few:3 fr=/"},
		{"en=Bed\nroom fr=", "en=1/2+few:3 fr=/"},
		{"en=Bed\nroom fr=Lit", "en=1/2+few:3 fr=/"},
		{"en=Bed\nroom fr=Lit", "en=1/many+few:3 fr=/"},
		{"en=Bed\nroom fr=Lit", "en=one/many+few:3 fr=/"},
	}
	check := func(i int) {
		t.Helper()
		requireTexts(t, w, "a", steps[i].a)
		requireTexts(t, w, "p", steps[i].p)
		if w.Dirty() != (i > 0) || w.CanUndo() != (i > 0) || w.CanRedo() != (i < len(steps)-1) {
			t.Errorf("step %d: dirty %v, can undo %v, can redo %v", i, w.Dirty(), w.CanUndo(), w.CanRedo())
		}
	}
	for i := len(steps) - 2; i >= 0; i-- {
		if !w.Undo() {
			t.Fatal("cannot undo")
		}
		check(i)
	}
	for i := 1; i < len(steps); i++ {
		must(t, w.Redo())
		check(i)
	}

	// Typing after an undo or redo is a new step and ends what can be redone.
	must(t, w.SetText("p", "en", FormOne, "uno"))
	w.Undo()
	requireTexts(t, w, "p", steps[4].p)
	must(t, w.SetText("a", "fr", FormOne, "x"))
	if w.CanRedo() {
		t.Error("can redo after an edit")
	}
}

func TestTypingTheOldTextIsNoEdit(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`), "tr/en.json": `{"a": "A"}`})
	for _, lang := range []engine.Lang{"en", "fr"} {
		old := detail(t, w, "a")
		text := map[engine.Lang]string{"en": "A", "fr": ""}[lang]
		must(t, w.SetText("a", lang, FormOne, "AB"))
		must(t, w.SetText("a", lang, FormOne, text))
		if w.Dirty() || w.CanUndo() {
			t.Errorf("%s: dirty %v, can undo %v", lang, w.Dirty(), w.CanUndo())
		}
		if got := detail(t, w, "a"); got.KeyRow != old.KeyRow {
			t.Errorf("row = %+v, want %+v", got.KeyRow, old.KeyRow)
		}
	}
}

func TestUndoIsLimited(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`)})
	for i := range 250 {
		must(t, w.SetText("a", []engine.Lang{"en", "fr"}[i%2], FormOne, fmt.Sprint(i)))
	}
	steps := 0
	for w.Undo() {
		steps++
	}
	if steps != 200 || !w.Dirty() {
		t.Errorf("%d steps, dirty %v", steps, w.Dirty())
	}
	requireTexts(t, w, "a", "en=48 fr=49")
}

func TestSetTextErrors(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`)})
	requireError(t, w.SetText("unknown", "en", FormOne, "x"), ErrUnknownKey)
	for name, err := range map[string]error{
		"language not managed": w.SetText("a", "de", FormOne, "x"),
		"form of a singular":   w.SetText("a", "en", FormOther, "x"),
	} {
		if err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if w.CanUndo() {
		t.Error("a refused edit is in the history")
	}
}

func TestUseKeyAsText(t *testing.T) {
	w := openFiles(t, files{
		"a.go":       source(`lokyn.L("a")`, `lokyn.P("p", 2)`, `lokyn.P("item", 2)`),
		"tr/en.json": `{"a": "A", "item": {"Other": "items"}}`,
		"tr/fr.json": `{"a": "B"}`,
	})
	must(t, w.UseKeyAsText("a"))
	must(t, w.UseKeyAsText("p"))
	must(t, w.UseKeyAsText("item"))
	requireTexts(t, w, "a", "en=a fr=B")
	requireTexts(t, w, "p", "en=p/p fr=/")
	requireTexts(t, w, "item", "en=item/items fr=/")
	for w.Undo() {
	}
	requireTexts(t, w, "a", "en=A fr=B")
	if w.Dirty() {
		t.Error("dirty after undoing everything")
	}
	requireError(t, w.UseKeyAsText("unknown"), ErrUnknownKey)
}

func TestCreateKey(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L("a")`), "tr/en.json": `{"b": "B"}`})
	w := open(t, root)
	requireError(t, w.CreateKey("  ", false), ErrKeyEmpty)
	requireError(t, w.CreateKey("a", false), ErrKeyExists)
	requireError(t, w.CreateKey("b", true), ErrKeyExists)
	must(t, w.CreateKey("m", true))
	requireError(t, w.CreateKey("m", true), ErrKeyExists)
	requireKeys(t, w, FilterMissing, "a b m")
	requireKeys(t, w, FilterNew, "a")
	requireTexts(t, w, "m", "en=/ fr=/")
	if !w.Dirty() {
		t.Error("not dirty")
	}

	// It is not Unused until the project is next opened, with or without text.
	rescan(t, w)
	requireKeys(t, w, FilterUnused, "b")
	must(t, w.SetText("m", "en", FormOther, "M"))
	rescan(t, w)
	requireKeys(t, w, FilterUnused, "b")
	requireKeys(t, w, FilterAll, "a b m")

	w.Undo()
	w.Undo()
	requireKeys(t, w, FilterAll, "a b")
	must(t, w.Redo())
	requireKeys(t, w, FilterAll, "a b m")
}

func TestSetPlural(t *testing.T) {
	w := openFiles(t, files{
		"a.go": source(`lokyn.P("toPlural", 2)`, `lokyn.L("toSingular")`, `lokyn.L("few")`),
		"tr/en.json": `{"toPlural": "T", "toSingular": {"One": "1", "Other": "2"},
			"few": {"few": "F"}, "same": {"One": "S", "Other": "S"}, "mixed": "M"}`,
		"tr/fr.json": `{"toSingular": {"Other": "2"}, "mixed": {"One": "1", "Other": "2"}}`,
	})
	// Until the user decides, stored translations keep their type, even retyped.
	requireKeys(t, w, FilterProblems, "few toPlural toSingular")
	must(t, w.SetText("toPlural", "en", FormOne, ""))
	must(t, w.SetText("toPlural", "en", FormOne, "T2"))
	requireTexts(t, w, "toPlural", "en=T2 fr=")

	for key, want := range map[engine.Key]bool{"toPlural": false, "toSingular": true, "few": true, "same": false, "mixed": true, "unknown": false} {
		if got := w.LostTexts(key); (len(got) > 0) != want {
			t.Errorf("LostTexts(%q) = %q", key, got)
		}
	}

	must(t, w.SetPlural("toPlural", true))
	must(t, w.SetPlural("toSingular", false))
	must(t, w.SetPlural("few", false))
	must(t, w.SetPlural("mixed", true))
	requireTexts(t, w, "toPlural", "en=T2/T2 fr=/")
	requireTexts(t, w, "toSingular", "en=1 fr=2")
	requireTexts(t, w, "few", "en= fr=")
	requireTexts(t, w, "mixed", "en=M/M fr=1/2")
	requireKeys(t, w, FilterProblems, "")

	// The result can be exported: a singular with other forms could not.
	project := w.Project()
	w.mu.Lock()
	data := engine.KeyLangMap{}
	for key, e := range w.current.keys {
		data[key] = e.texts
	}
	w.mu.Unlock()
	project.LocationPath = t.TempDir()
	must(t, engine.ExportAllTranslations(&project, data))

	w.Undo()
	w.Undo()
	requireTexts(t, w, "few", "en=/+few:F fr=/")
	w.Undo()
	requireTexts(t, w, "toSingular", "en=1/2 fr=/2")
	must(t, w.SetPlural("toSingular", true)) // Nothing to change.
	if !w.CanRedo() {
		t.Error("an edit without effect ended the redo steps")
	}
	requireError(t, w.SetPlural("unknown", true), ErrUnknownKey)
}

func TestSetPluralWithoutText(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("both")`, `lokyn.P("both", 2)`)})
	must(t, w.SetPlural("both", true))
	requireTexts(t, w, "both", "en=/ fr=/")
	must(t, w.CreateKey("m", false))
	must(t, w.SetPlural("m", true))
	requireTexts(t, w, "m", "en=/ fr=/")
}

func TestRemoveUnused(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L("used")`, `lokyn.L(x)`, `lokyn.L(y)`), "tr/en.json": `{"used": "U", "a": "A", "b": "B", "l": "L"}`})
	both := []engine.Key{"a", "b"}
	locked := func(w *Workspace, want Lock) {
		t.Helper()
		if got := w.RemovalLock(); got != want {
			t.Errorf("lock = %d, want %d", got, want)
		}
		requireError(t, w.RemoveUnused(both), ErrLocked)
		if w.Dirty() {
			t.Error("a refused removal changed something")
		}
	}

	link(t, root, "x", "l")
	locked(open(t, root), LockedByExpressions) // y is unresolved.

	review := func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
		p.IgnoreVariable(vars["y"], all)
		p.VarsFingerprint[vars["x"].Var] = "other code"
	}
	decide(t, root, review)
	locked(open(t, root), LockedByExpressions) // x is to review.

	link(t, root, "x", "l")
	write(t, root, files{"broken.go": "package"})
	w := open(t, root)
	locked(w, LockedByBrokenFiles)
	write(t, root, files{"broken.go": "package example\n"})
	rescan(t, w)

	if got := w.RemovalLock(); got != Unlocked {
		t.Errorf("lock = %d", got)
	}
	must(t, w.CreateKey("manual", false))
	for _, key := range []engine.Key{"used", "l", "manual", "unknown"} {
		requireError(t, w.RemoveUnused([]engine.Key{"a", key}), ErrNotUnused)
	}
	requireKeys(t, w, FilterUnused, "a b")
	w.Undo()

	must(t, w.RemoveUnused(nil))
	if w.CanUndo() {
		t.Error("removing nothing is a step")
	}
	must(t, w.RemoveUnused(both))
	requireKeys(t, w, FilterAll, "l used")
	w.Undo()
	requireKeys(t, w, FilterUnused, "a b")
	requireTexts(t, w, "a", "en=A fr=")
	if w.Dirty() {
		t.Error("dirty after undoing the removal")
	}
}

// The code can change between a removal and its repetition.
func TestRedoChecksRemovalsAgain(t *testing.T) {
	for name, tc := range map[string]struct {
		code string
		want error
	}{
		"key in use":            {source(`lokyn.L("a")`), ErrNotUnused},
		"unresolved expression": {source(`lokyn.L(x)`), ErrLocked},
		"broken file":           {"package", ErrLocked},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": source(), "tr/en.json": `{"a": "A", "b": "B"}`})
			w := open(t, root)
			must(t, w.RemoveUnused([]engine.Key{"a", "b"}))
			must(t, w.CreateKey("c", false))
			w.Undo()
			w.Undo()
			write(t, root, files{"a.go": tc.code})
			rescan(t, w)
			notified := false
			defer w.OnChange(func() { notified = true })()
			requireError(t, w.Redo(), tc.want)
			requireKeys(t, w, FilterAll, "a b")
			requireTexts(t, w, "a", "en=A fr=")
			if notified || w.Dirty() || w.CanUndo() || !w.CanRedo() {
				t.Errorf("notified %v, dirty %v, can undo %v, can redo %v", notified, w.Dirty(), w.CanUndo(), w.CanRedo())
			}

			// The step waits until it is allowed, and stays a removal.
			write(t, root, files{"a.go": source()})
			rescan(t, w)
			must(t, w.Redo())
			requireKeys(t, w, FilterAll, "")
			w.Undo()
			write(t, root, files{"a.go": tc.code})
			rescan(t, w)
			requireError(t, w.Redo(), tc.want)
			write(t, root, files{"a.go": source()})
			rescan(t, w)
			must(t, w.Redo())
			must(t, w.Redo())
			requireKeys(t, w, FilterAll, "c")
		})
	}
}

// Undo and redo of the other edits change only what the edit itself did.
func TestOtherStepsAfterARescan(t *testing.T) {
	root := newProject(t, files{"a.go": source(), "tr/en.json": `{"a": "A"}`})
	w := open(t, root)
	must(t, w.SetPlural("a", true))
	must(t, w.CreateKey("c", false))
	must(t, w.SetText("c", "en", FormOne, "C"))
	write(t, root, files{"a.go": source(`lokyn.P("a", 2)`, `lokyn.L("c")`, `lokyn.L(x)`)})
	rescan(t, w)
	w.Undo() // The text of c, typed by the user.
	w.Undo()
	requireTexts(t, w, "a", "en=A/A fr=/")
	requireTexts(t, w, "c", "en= fr=")
	w.Undo()
	requireTexts(t, w, "a", "en=A fr=")
	for range 3 {
		must(t, w.Redo())
	}
	requireTexts(t, w, "a", "en=A/A fr=/")
	requireTexts(t, w, "c", "en=C fr=")
}

func TestUndoRemoval(t *testing.T) {
	w := openFiles(t, files{"a.go": "package a\n", "tr/en.json": `{"a": "A", "b": "B", "c": "C"}`})
	a, b := []engine.Key{"a"}, []engine.Key{"b"}
	if w.IsLastRemoval(a) || w.IsLastRemoval(nil) || w.UndoRemoval(a) {
		t.Error("there is no removal yet")
	}
	must(t, w.RemoveUnused(a))
	must(t, w.RemoveUnused(b))
	if w.IsLastRemoval(a) || !w.IsLastRemoval(b) || w.UndoRemoval(a) {
		t.Error("the last removal is the one of b")
	}
	must(t, w.SetText("c", "en", FormOne, "new"))
	if w.IsLastRemoval(b) || w.UndoRemoval(b) {
		t.Error("the last step is a text")
	}
	w.Undo()
	if !w.UndoRemoval(b) || !w.CanRedo() {
		t.Error("the removal was not undone")
	}
	requireKeys(t, w, FilterAll, "b c")
}

// Texts are only dropped if the user has seen exactly these.
func TestMakeSingular(t *testing.T) {
	w := openFiles(t, files{
		"a.go":       source(`lokyn.L("k")`, `lokyn.P("k", 2)`, `lokyn.L("same")`),
		"tr/en.json": `{"k": {"One": "1", "Other": "2", "few": "3", "two": "1"}, "same": {"One": "S", "Other": "S"}}`,
		"tr/fr.json": `{"k": {"Other": "deux", "many": "beaucoup"}}`,
	})
	want := []LostText{{"en", "Other", "2"}, {"en", "few", "3"}, {"fr", "many", "beaucoup"}}
	shown := w.LostTexts("k")
	if !slices.Equal(shown, want) {
		t.Errorf("lost: %q, want %q", shown, want)
	}
	if got := append(w.LostTexts("same"), w.LostTexts("unknown")...); len(got) != 0 {
		t.Errorf("lost: %q", got)
	}
	const before = "en=1/2+few:3+two:1 fr=/deux+many:beaucoup"
	requireError(t, w.MakeSingular("k", nil), ErrTextsLost)
	requireTexts(t, w, "k", before)
	must(t, w.SetText("k", "en", FormOther, "new")) // While the user reads.
	requireError(t, w.MakeSingular("k", want), ErrTextsLost)
	requireTexts(t, w, "k", "en=1/new+few:3+two:1 fr=/deux+many:beaucoup")
	must(t, w.MakeSingular("k", w.LostTexts("k")))
	requireTexts(t, w, "k", "en=1 fr=deux")
	must(t, w.MakeSingular("same", nil))
	requireTexts(t, w, "same", "en=S fr=")
	requireError(t, w.MakeSingular("unknown", nil), ErrUnknownKey)
	w.Undo()
	w.Undo()
	w.Undo()
	requireTexts(t, w, "k", before)
}
