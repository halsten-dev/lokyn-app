package workspace

import (
	"fmt"
	"path/filepath"
	"slices"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

// walk undoes every step, repeats them all, and calls check in each state. start is true for
// the one that the files hold, without any step.
func walk(t *testing.T, w *Workspace, check func(start bool)) {
	t.Helper()
	check(!w.CanUndo())
	n := 0
	for ; w.Undo(); n++ {
		check(!w.CanUndo())
	}
	for range n {
		must(t, w.Redo())
		check(false)
	}
}

// requireAsked checks that nothing is exported or removed without a question.
func requireAsked(t *testing.T, w *Workspace) {
	t.Helper()
	if seen := report(t, w); !seen.NeedsConfirmation() || w.removalLock() == Unlocked {
		t.Errorf("exporting asks: %v, removal is locked: %v; x is %v %q",
			seen.NeedsConfirmation(), w.removalLock() != Unlocked, expression(t, w, "x").Status, expression(t, w, "x").Keys)
	}
}

func isSettled(d ExpressionDetail) bool {
	return d.Status == engine.VariableLinked || d.Status == engine.VariableIgnored
}

// On the way back there is no link that the user never made, nor one to a key whose texts are
// still at the old one.
func TestUndoOfARestoredRename(t *testing.T) {
	for name, last := range map[string]engine.Keys{
		"old key": {typo}, "new key": {corrected}, "other key": {"a"}, "several with the old key": {"b", typo, "a"}, "several with the new key": {"b", corrected},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls("a", "b", corrected), `lokyn.L(x)`), "tr/en.json": `{"` + typo + `": "T"}`})
			link(t, root, "x", typo)
			w := openDraft(t, root, t.TempDir())
			x := expression(t, w, "x").Var
			must(t, linkShown(w, x, engine.Keys{"a"}))
			must(t, w.ConfirmRename(typo, corrected, true))
			if !slices.Equal(last, engine.Keys{"a"}) {
				must(t, linkShown(w, x, last))
			}
			w = crash(t, w)
			must(t, w.RestoreDraft())
			requireLink(t, w, "x", engine.VariableLinked, last...)
			requireTexts(t, w, corrected, "en=T fr=")
			walk(t, w, func(start bool) {
				d := expression(t, w, "x")
				_, renamed := w.current.keys[corrected]
				switch {
				case start:
					requireLink(t, w, "x", engine.VariableLinked, typo)
				case !isSettled(d):
					requireAsked(t, w)
				case !slices.Equal(d.Keys, last) || !renamed:
					t.Errorf("settled with %q, renamed: %v", d.Keys, renamed)
				}
			})
			requireLink(t, w, "x", engine.VariableLinked, last...)
		})
	}
}

// Someone else has decided about the same expression since. Nobody has decided between the two.
func TestDecisionsOfBothSides(t *testing.T) {
	const before, after = `lokyn.L(x)`, `if true { lokyn.L(x) }`
	mine := map[string]struct {
		do   func(t *testing.T, w *Workspace, root string, x engine.Var)
		want engine.VariableStatus
		keys engine.Keys
	}{
		"add": {func(t *testing.T, w *Workspace, _ string, x engine.Var) {
			must(t, linkShown(w, x, engine.Keys{"a", "b"}))
		}, engine.VariableReview, engine.Keys{"a", "b"}},
		"confirm again": {func(t *testing.T, w *Workspace, root string, x engine.Var) {
			write(t, root, files{"a.go": source(calls("b"), after)})
			rescan(t, w)
			requireLink(t, w, "x", engine.VariableReview, "a")
			must(t, linkShown(w, x, engine.Keys{"a"}))
		}, engine.VariableReview, engine.Keys{"a"}},
		"ignore": {func(t *testing.T, w *Workspace, _ string, x engine.Var) { must(t, ignoreShown(w, x)) }, engine.VariableReview, engine.Keys{"a"}},
		"reset":  {func(t *testing.T, w *Workspace, _ string, x engine.Var) { must(t, resetShown(w, x)) }, engine.VariableUnresolved, nil},
	}
	theirs := map[string]struct {
		do    func(t *testing.T, root string)
		named string
	}{
		"rename": {func(t *testing.T, root string) {
			write(t, root, files{"tr/en.json": `{"a2": "A", "b": "B"}`})
			link(t, root, "x", "a2")
		}, `to ["a2"]`},
		"ignore": {func(t *testing.T, root string) {
			decide(t, root, func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
				p.IgnoreVariable(vars["x"], all)
			})
		}, "ignore"},
		"reset": {func(t *testing.T, root string) {
			decide(t, root, func(p *engine.Project, vars map[string]engine.DiscoveredVar, _ engine.DiscoveredVars) {
				p.ResetVariable(vars["x"].Var)
			})
		}, "no decision"},
	}
	for mineName, my := range mine {
		for theirName, their := range theirs {
			t.Run(mineName+" and "+theirName, func(t *testing.T) {
				root := newProject(t, files{"a.go": source(calls("b"), before), "tr/en.json": `{"a": "A", "b": "B"}`})
				link(t, root, "x", "a")
				w := openDraft(t, root, t.TempDir())
				my.do(t, w, root, expression(t, w, "x").Var)
				flush(t, w)
				w.Abandon()
				their.do(t, root)
				w = openDraft(t, root, filepath.Dir(w.draft.path))
				err := w.RestoreDraft()
				if mineName == theirName { // The same decision is no conflict.
					must(t, err)
					return
				}
				requireError(t, err, ErrDraftIncomplete)
				for range 2 { // Also after another crash.
					requireLink(t, w, "x", my.want, my.keys...)
					requireLeftOut(t, w, "x", "project", their.named)
					walk(t, w, func(start bool) {
						if !start {
							requireAsked(t, w)
						}
					})
					w = crash(t, w)
					requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
				}
			})
		}
	}
	// The project got the same decision by hand or from the CLI, which has no fingerprint. The
	// user has seen the code, so nothing is open.
	for name, my := range mine {
		if name != "add" && name != "ignore" {
			continue
		}
		t.Run("only the user's "+name+" has a fingerprint", func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls("b"), before), "tr/en.json": `{"a": "A", "b": "B"}`})
			link(t, root, "x", "a")
			w := openDraft(t, root, t.TempDir())
			x := expression(t, w, "x").Var
			my.do(t, w, root, x)
			flush(t, w)
			w.Abandon()
			decide(t, root, func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
				if name == "add" {
					must(t, p.LinkVariable(vars["x"], all, my.keys))
				} else {
					p.IgnoreVariable(vars["x"], all)
				}
				clear(p.VarsFingerprint)
			})
			w = openDraft(t, root, filepath.Dir(w.draft.path))
			requireLink(t, w, "x", engine.VariableReview, my.keys...)
			must(t, w.RestoreDraft())
			if d := expression(t, w, "x"); !isSettled(d) || !slices.Equal(d.Keys, my.keys) {
				t.Errorf("x is %v with %q", d.Status, d.Keys)
			}
		})
	}
	// The user has not decided about the list of the draft yet, and someone else confirms it.
	t.Run("a list to review", func(t *testing.T) {
		root := newProject(t, files{"a.go": source(calls("b"), before), "tr/en.json": `{"a": "A", "b": "B"}`})
		link(t, root, "x", "a")
		w := openDraft(t, root, t.TempDir())
		must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"b"}))
		flush(t, w)
		w.Abandon()
		link(t, root, "x", "a", "b")
		w = openDraft(t, root, filepath.Dir(w.draft.path))
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete)
		flush(t, w)
		w.Abandon()
		link(t, root, "x", "b")
		w = openDraft(t, root, filepath.Dir(w.draft.path))
		requireError(t, w.RestoreDraft(), ErrDraftIncomplete) // Still told.
		requireLink(t, w, "x", engine.VariableReview, "b")
	})
	t.Run("the same list", func(t *testing.T) {
		root := newProject(t, files{"a.go": source(calls("b"), before), "tr/en.json": `{"a": "A", "b": "B"}`})
		link(t, root, "x", "a")
		w := openDraft(t, root, t.TempDir())
		must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"b"}))
		flush(t, w)
		w.Abandon()
		link(t, root, "x", "b")
		w = openDraft(t, root, filepath.Dir(w.draft.path))
		must(t, w.RestoreDraft())
		requireLink(t, w, "x", engine.VariableLinked, "b")
	})
}

// Texts and links end up where they were, also if a name was used twice.
func TestDraftOfSeveralRenames(t *testing.T) {
	const a, b, c = "Exported all the files", "Exported all the filez", "Exported all the filess"
	type step struct {
		code     []string // The keys in it then.
		old, new engine.Key
	}
	for name, test := range map[string]struct {
		texts string
		first []string
		steps []step
		want  map[engine.Key]string
		gone  []engine.Key
	}{
		"chain": {`{"` + a + `": "TA"}`, []string{a}, []step{{[]string{b}, a, b}, {[]string{c}, b, c}},
			map[engine.Key]string{c: "TA"}, []engine.Key{a, b}},
		"B to A, C to B": {`{"` + b + `": "TB", "` + c + `": "TC"}`, []string{b, c}, []step{{[]string{a, c}, b, a}, {[]string{a, b}, c, b}},
			map[engine.Key]string{a: "TB", b: "TC"}, []engine.Key{c}},
		"A to B, C to A": {`{"` + a + `": "TA", "` + c + `": "TC"}`, []string{a, c}, []step{{[]string{b, c}, a, b}, {[]string{b, a}, c, a}},
			map[engine.Key]string{b: "TA", a: "TC"}, []engine.Key{c}},
	} {
		for _, export := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, export between: %v", name, export), func(t *testing.T) {
				calling := func(keys []string) string { return source(calls(append(keys, "other")...), `lokyn.L(x)`) }
				root := newProject(t, files{"a.go": calling(test.first), "tr/en.json": test.texts})
				link(t, root, "x", "other")
				w := openDraft(t, root, t.TempDir())
				for i, s := range test.steps {
					write(t, root, files{"a.go": calling(s.code)})
					rescan(t, w)
					if i > 0 && export {
						must(t, w.Export(false))
					}
					// The app suggests to use a name again only after an export.
					must(t, w.change(func() (bool, error) {
						pair := renamePair{s.old, s.new}
						w.commitRename(w.current.renamed(pair, w.project.ManagedLanguages), pair)
						return true, nil
					}))
				}
				last := test.steps[1].new
				must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"other", last}))
				check := func() {
					t.Helper()
					for key, text := range test.want {
						requireTexts(t, w, key, "en="+text+" fr=")
					}
					for _, key := range test.gone {
						if _, ok := w.Key(key); ok {
							t.Errorf("%q is back", key)
						}
					}
					requireLink(t, w, "x", engine.VariableLinked, "other", last)
				}
				check()
				w = crash(t, w)
				must(t, w.RestoreDraft())
				check()
				walk(t, w, func(start bool) {
					if d := expression(t, w, "x"); !start && isSettled(d) && !slices.Equal(d.Keys, engine.Keys{"other", last}) {
						t.Errorf("settled with %q", d.Keys)
					}
				})
				check()
			})
		}
	}
}

// A restore repeats a rename before the change of the type that made it possible. Undoing it
// is no dead end: repeating asks for no more than the restore did.
func TestRedoOfARestoredRename(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls(corrected)), "tr/en.json": `{"` + typo + `": {"One": "T", "Other": "T"}}`})
	w := openDraft(t, root, t.TempDir())
	must(t, w.SetPlural(typo, false))
	must(t, w.ConfirmRename(typo, corrected, true))
	want := texts(t, w, corrected)
	w = crash(t, w)
	must(t, w.RestoreDraft())
	walk(t, w, func(bool) {})
	requireTexts(t, w, corrected, want)

	// But not less: the old key can be in use by now.
	for w.Undo() {
	}
	write(t, root, files{"a.go": source(calls(corrected, typo))})
	rescan(t, w)
	requireError(t, w.Redo(), ErrRenameOutdated)
}

// The code can change after a restore too. What the draft brings itself, here the type, does
// not count against it.
func TestRedoOfARestoredRenameChecksTheCode(t *testing.T) {
	for name, code := range map[string]string{
		"new key gone":        source(calls("a")),
		"new key only linked": source(`lokyn.L(x)`),
		"new key is plural":   source(fmt.Sprintf("lokyn.P(%q, 2)", corrected)),
		"new key is both":     source(calls(corrected), fmt.Sprintf("lokyn.P(%q, 2)", corrected)),
	} {
		for _, typeChanged := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, type changed: %v", name, typeChanged), func(t *testing.T) {
				good, en := source(calls(corrected), `lokyn.L(x)`), `{"`+typo+`": "T"}`
				if typeChanged {
					en = `{"` + typo + `": {"One": "T", "Other": "T"}}`
				}
				root := newProject(t, files{"a.go": good, "tr/en.json": en})
				link(t, root, "x", corrected)
				w := openDraft(t, root, t.TempDir())
				if typeChanged {
					must(t, w.SetPlural(typo, false))
				}
				must(t, w.ConfirmRename(typo, corrected, true))
				w = crash(t, w)
				must(t, w.RestoreDraft())
				for w.Undo() {
				}
				for range 2 { // Undoing the repeated step keeps its mark.
					write(t, root, files{"a.go": code})
					rescan(t, w)
					var err error
					for err == nil {
						err = w.Redo()
					}
					requireError(t, err, ErrRenameOutdated)
					texts(t, w, typo) // Fails if the key is gone.
					write(t, root, files{"a.go": good})
					rescan(t, w)
					for w.CanRedo() {
						must(t, w.Redo())
					}
					requireTexts(t, w, corrected, "en=T fr=")
					for w.Undo() {
					}
				}
			})
		}
	}
}

// A draft is restored even if the code does not use the new key any more. Then neither does
// repeating ask for it.
func TestRedoOfARenameRestoredWithoutItsKey(t *testing.T) {
	root := newProject(t, files{"a.go": source(calls(corrected)), "tr/en.json": `{"` + typo + `": "T"}`})
	w := openDraft(t, root, t.TempDir())
	must(t, w.ConfirmRename(typo, corrected, true))
	write(t, root, files{"a.go": source(calls("a"))})
	w = crash(t, w)
	must(t, w.RestoreDraft())
	walk(t, w, func(bool) {})
	requireTexts(t, w, corrected, "en=T fr=")

	// It does ask once the code uses the key as something else.
	for w.Undo() {
	}
	plural := fmt.Sprintf("lokyn.P(%q, 2)", corrected)
	for _, code := range []string{source(plural), source(calls(corrected), plural)} {
		write(t, root, files{"a.go": code})
		rescan(t, w)
		requireError(t, w.Redo(), ErrRenameOutdated)
		requireTexts(t, w, typo, "en=T fr=")
		if !w.CanRedo() {
			t.Error("the step is gone")
		}
	}
	for _, code := range []string{source(calls("a")), source(calls(corrected))} {
		write(t, root, files{"a.go": code})
		rescan(t, w)
		must(t, w.Redo())
		requireTexts(t, w, corrected, "en=T fr=")
		w.Undo()
	}
}

func TestRedoOfAPluralRenameRestoredWithoutItsKey(t *testing.T) {
	plural := fmt.Sprintf("lokyn.P(%q, 2)", corrected)
	root := newProject(t, files{"a.go": source(plural), "tr/en.json": `{"` + typo + `": {"One": "T", "Other": "Ts"}}`})
	w := openDraft(t, root, t.TempDir())
	must(t, w.ConfirmRename(typo, corrected, true))
	write(t, root, files{"a.go": source(calls("a"))})
	w = crash(t, w)
	must(t, w.RestoreDraft())
	w.Undo()
	write(t, root, files{"a.go": source(calls(corrected))})
	rescan(t, w)
	requireError(t, w.Redo(), ErrRenameOutdated)
	write(t, root, files{"a.go": source(plural)})
	rescan(t, w)
	must(t, w.Redo())
}

// If the types disagreed at the restore already, the user has the result on the page. Undoing
// it is no dead end either, as long as the code stays the same.
func TestRedoOfARenameRestoredWithAnotherType(t *testing.T) {
	plural := fmt.Sprintf("lokyn.P(%q, 2)", corrected)
	for name, code := range map[string]string{"plural": source(plural), "both": source(calls(corrected), plural)} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls(corrected)), "tr/en.json": `{"` + typo + `": "T"}`})
			w := openDraft(t, root, t.TempDir())
			must(t, w.ConfirmRename(typo, corrected, true))
			must(t, w.SetText(corrected, "fr", FormOne, "typed after it"))
			write(t, root, files{"a.go": code})
			w = crash(t, w)
			must(t, w.RestoreDraft())
			want := texts(t, w, corrected)
			walk(t, w, func(bool) {})
			requireTexts(t, w, corrected, want)

			for w.Undo() {
			}
			other := map[string]string{"plural": source(calls(corrected), plural), "both": source(plural)}[name]
			write(t, root, files{"a.go": other})
			rescan(t, w)
			requireError(t, w.Redo(), ErrRenameOutdated)
		})
	}
}
