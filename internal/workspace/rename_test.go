package workspace

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/halsten-dev/lokyn-app/engine"
)

const (
	typo      = "Successfuly exported"
	corrected = "Successfully exported"
)

// requireRenames compares with texts such as "old > new".
func requireRenames(t *testing.T, w *Workspace, want ...string) {
	t.Helper()
	var got []string
	for _, r := range w.Renames() {
		got = append(got, string(r.Old+" > "+r.New))
	}
	if !slices.Equal(got, want) {
		t.Errorf("renames = %q, want %q", got, want)
	}
}

// calls gives a call of L for each key.
func calls(keys ...string) string {
	var all []string
	for _, key := range keys {
		all = append(all, fmt.Sprintf("lokyn.L(%q)", key))
	}
	return strings.Join(all, "; ")
}

func openTypo(t *testing.T, code string) (*Workspace, string) {
	t.Helper()
	root := newProject(t, files{"a.go": code, "tr/en.json": fmt.Sprintf(`{%q: "Exported"}`, typo)})
	return open(t, root), root
}

func TestRenameSuggestions(t *testing.T) {
	for name, tc := range map[string]struct {
		code, stored string
		want         []string
	}{
		"typo":               {`lokyn.L("Successfully exported")`, `"Successfuly exported": "x"`, []string{typo + " > " + corrected}},
		"exactly 0.85":       {`lokyn.L("abcdefghijklmnopqxyz")`, `"abcdefghijklmnopqrst": "x"`, []string{"abcdefghijklmnopqrst > abcdefghijklmnopqxyz"}},
		"under 0.85":         {`lokyn.L("abcdefghijklmnopwxyz")`, `"abcdefghijklmnopqrst": "x"`, nil},
		"short":              {calls("Safe", "No", "Settinks"), `"Save": "x", "Yes": "x", "Setting": "x"`, nil},
		"singular to plural": {`lokyn.P("Successfully exported", 2)`, `"Successfuly exported": "x"`, nil},
		"plural to singular": {`lokyn.L("Successfully exported")`, `"Successfuly exported": {"One": "x", "Other": "y"}`, nil},
		"plural":             {`lokyn.P("Successfully exported", 2)`, `"Successfuly exported": {"Other": "y"}`, []string{typo + " > " + corrected}},
		"used as both": {`lokyn.L("Successfully exported"); lokyn.P("Successfully exported", 2)`,
			`"Successfuly exported": "x"`, nil},
		"old one in use": {calls(typo, corrected), `"Successfuly exported": "x"`, nil},
		"new one stored": {calls(corrected), `"Successfuly exported": "x", "Successfully exported": "y"`, nil},
		"no text":        {calls(corrected), `"Successfuly exported": ""`, nil},
		"best of three": {calls("Successfully exported", "Successfuly exported!!"), `"Successfuly exported": "x"`,
			[]string{typo + " > " + corrected}},
		"better one elsewhere": {calls(corrected), `"Successfuly exported": "x", "Successfuly exportd": "x"`,
			[]string{typo + " > " + corrected}},
		// Nothing tells which one it is.
		"equally similar": {calls("Document A saved", "Document B saved"), `"Document C saved": "x"`, nil},
		"each its own": {calls("The first document", "The second message"), `"The frst document": "x", "The secnd message": "x"`,
			[]string{"The frst document > The first document", "The secnd message > The second message"}},
	} {
		t.Run(name, func(t *testing.T) {
			w := openFiles(t, files{"a.go": source(tc.code), "tr/en.json": "{" + tc.stored + "}"})
			requireRenames(t, w, tc.want...)
		})
	}
}

// A key that only a link names is not in the code.
func TestRenameNeedsKeyInTheCode(t *testing.T) {
	w, _ := openTypo(t, source(`lokyn.L(x)`))
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{corrected}))
	requireKeys(t, w, FilterNew, corrected)
	requireRenames(t, w)
	must(t, w.CreateKey("Successfuly exported.", false))
	requireRenames(t, w)
}

func TestRenameAtTheSamePlace(t *testing.T) {
	const stored = `{"Save the file": "x"}`
	inBlock := func(keys ...string) string { return source("if x == y { " + calls(keys...) + " }") }
	for name, tc := range map[string]struct {
		scans []string // The first one is made on opening.
		want  []string
	}{
		"replaced":                {[]string{inBlock("Save the file"), inBlock("Save all files")}, []string{"Save the file > Save all files"}},
		"replaced before opening": {[]string{inBlock("Save all files")}, nil},
		"too different":           {[]string{inBlock("Save the file"), inBlock("Cancel")}, nil},
		"in another block":        {[]string{inBlock("Save the file"), source(calls("Save all files"))}, nil},
		"was there as well":       {[]string{inBlock("Save the file", "Save all files"), inBlock("Save all files")}, nil},
		"added before":            {[]string{inBlock("Save the file"), inBlock("Save the file", "Save all files"), inBlock("Save all files")}, nil},
		"in two scans":            {[]string{inBlock("Save the file"), inBlock(), inBlock("Save all files")}, []string{"Save the file > Save all files"}},
		"by way of another": {[]string{inBlock("Save the file"), inBlock("Save a"), inBlock("Save all files")},
			[]string{"Save the file > Save all files"}},
		"back and forth": {[]string{inBlock("Save all files"), inBlock("Save the file"), inBlock("Save all files")},
			[]string{"Save the file > Save all files"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": tc.scans[0], "tr/en.json": stored})
			w := open(t, root)
			for _, code := range tc.scans[1:] {
				write(t, root, files{"a.go": code})
				rescan(t, w)
			}
			requireRenames(t, w, tc.want...)
		})
	}

	t.Run("one place after the other", func(t *testing.T) {
		root := newProject(t, files{"a.go": inBlock("Save the file"), "b.ts": `t("Save the file")`, "tr/en.json": stored})
		w := open(t, root)
		write(t, root, files{"a.go": inBlock("Save all files")})
		rescan(t, w)
		requireRenames(t, w)
		write(t, root, files{"b.ts": ``})
		rescan(t, w)
		requireRenames(t, w, "Save the file > Save all files")
	})
}

func TestRenameConfirm(t *testing.T) {
	root := newProject(t, files{
		"a.go": source(`lokyn.P("Several documnts", 2)`, `lokyn.L(x)`, `lokyn.L(y)`),
		"tr/en.json": `{"Several documnts": {"One": "Several documnts", "Other": "Many", "few": "Several documnts", "two": "Two"},
			"other": "Several documnts"}`,
		"tr/fr.json": `{"Several documnts": {"One": "Several documnts", "Other": "Plusieurs", "many": "Beaucoup"}}`,
	})
	const old, renamed = "Several documnts", "Several documents"
	decide(t, root, func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
		must(t, p.LinkVariable(vars["x"], all, engine.Keys{"first", old, "last"}))
		p.IgnoreVariable(vars["x"], all)
		must(t, p.LinkVariable(vars["y"], all, engine.Keys{"other"}))
		p.VarsKeysLink["gone"] = engine.Keys{old}
		p.VarsKeysLink["both"] = engine.Keys{old, "a", renamed}
	})
	w := open(t, root)
	write(t, root, files{"a.go": source(`lokyn.P("Several documents", 2)`, `lokyn.L(x)`, `lokyn.L(y)`)})
	rescan(t, w)
	requireRenames(t, w, old+" > "+renamed)
	before := w.Project()

	must(t, w.ConfirmRename(old, renamed))
	check := func() {
		t.Helper()
		requireTexts(t, w, renamed, "en=Several documents/Many+few:Several documents+two:Two fr=Several documnts/Plusieurs+many:Beaucoup")
		for _, tr := range detail(t, w, renamed).Translations {
			if tr.Key != renamed {
				t.Errorf("translation of %q in %s has the key %q", renamed, tr.Lang, tr.Key)
			}
		}
		requireTexts(t, w, "other", "en=Several documnts fr=")
		if _, ok := w.Key(old); ok {
			t.Error("the old key is still there")
		}
		requireRenames(t, w)
		requireLink(t, w, "x", engine.VariableIgnored, "first", renamed, "last")
		requireLink(t, w, "y", engine.VariableLinked, "other")
		project := w.Project()
		if got := project.VarsKeysLink; !slices.Equal(got["gone"], engine.Keys{renamed}) || !slices.Equal(got["both"], engine.Keys{"a", renamed}) {
			t.Errorf("links = %q", got)
		}
		if !maps.Equal(project.VarsFingerprint, before.VarsFingerprint) || !maps.Equal(project.VarsIgnored, before.VarsIgnored) {
			t.Error("the decisions changed")
		}
	}
	check()

	w.Undo()
	if w.Dirty() || w.CanUndo() {
		t.Error("one undo does not restore everything")
	}
	requireTexts(t, w, old, "en=Several documnts/Many+few:Several documnts+two:Two fr=Several documnts/Plusieurs+many:Beaucoup")
	requireTexts(t, w, renamed, "en=/ fr=/")
	if got := w.Project().VarsKeysLink; !maps.EqualFunc(got, before.VarsKeysLink, slices.Equal) {
		t.Errorf("links = %q, want %q", got, before.VarsKeysLink)
	}
	requireRenames(t, w, old+" > "+renamed)
	must(t, w.Redo())
	check()
}

func TestRenameKeepsTextOfTheNewKey(t *testing.T) {
	w, _ := openTypo(t, source(calls(corrected)))
	must(t, w.SetText(corrected, "fr", FormOne, "Exporté"))
	requireRenames(t, w)
	requireError(t, w.ConfirmRename(typo, corrected), ErrRenameOutdated)
	requireTexts(t, w, corrected, "en= fr=Exporté")
	requireTexts(t, w, typo, "en=Exported fr=")

	// The key itself as text counts as none, but stays where the old key has none.
	must(t, w.SetText(corrected, "fr", FormOne, corrected))
	must(t, w.UseKeyAsText(corrected))
	requireRenames(t, w, typo+" > "+corrected)
	must(t, w.ConfirmRename(typo, corrected))
	requireTexts(t, w, corrected, "en=Exported fr="+corrected)
}

func TestRenameWhileRemovalIsLocked(t *testing.T) {
	uncertain := func(w *Workspace, want bool) {
		t.Helper()
		if got := w.Renames(); len(got) != 1 || got[0].Uncertain != want {
			t.Errorf("renames = %+v, want one with uncertain %v", got, want)
		}
	}
	w, root := openTypo(t, source(calls(corrected), `lokyn.L(x)`))
	uncertain(w, true)
	must(t, w.ConfirmRename(typo, corrected))
	requireTexts(t, w, corrected, "en=Exported fr=")
	w.Undo()
	must(t, w.Redo())
	w.Undo()
	must(t, ignoreShown(w, expression(t, w, "x").Var))
	uncertain(w, false)
	write(t, root, files{"a.go": source(calls(corrected), `if x == y { lokyn.L(x) }`)})
	rescan(t, w)
	requireLink(t, w, "x", engine.VariableReview)
	uncertain(w, true)
}

func TestRenameAfterAnIncompleteScan(t *testing.T) {
	w, root := openTypo(t, source(calls(corrected)))
	write(t, root, files{"broken.go": "package"})
	rescan(t, w)
	requireRenames(t, w)
	requireError(t, w.ConfirmRename(typo, corrected), ErrRenameOutdated)
	if w.Dirty() {
		t.Error("a refused rename changed something")
	}
	write(t, root, files{"broken.go": "package example\n"})
	rescan(t, w)
	requireRenames(t, w, typo+" > "+corrected)
}

func TestRenameDismiss(t *testing.T) {
	w, root := openTypo(t, source(calls(corrected, "Successfuly exported!!")))
	notified := 0
	defer w.OnChange(func() { notified++ })()
	w.DismissRename(typo, corrected)
	w.DismissRename(typo, corrected)
	if notified != 1 || w.Dirty() || w.CanUndo() {
		t.Errorf("notified %d times, dirty %v, can undo %v", notified, w.Dirty(), w.CanUndo())
	}
	requireError(t, w.ConfirmRename(typo, corrected), ErrRenameOutdated)
	// The next best one can be meant instead.
	requireRenames(t, w, typo+" > Successfuly exported!!")
	w.DismissRename(typo, "Successfuly exported!!")
	write(t, root, files{"a.go": source()})
	rescan(t, w)
	write(t, root, files{"a.go": source(calls(corrected, "Successfuly exported!!"))})
	rescan(t, w)
	requireRenames(t, w)
	requireRenames(t, open(t, root), typo+" > "+corrected)
}

// The code can change between a rename and its repetition.
func TestRenameRedoChecksAgain(t *testing.T) {
	for name, code := range map[string]string{
		"old key in use":    source(calls(typo, corrected)),
		"new key gone":      source(),
		"new key is plural": source(`lokyn.P("Successfully exported", 2)`),
		"broken file":       "package",
	} {
		t.Run(name, func(t *testing.T) {
			w, root := openTypo(t, source(calls(corrected)))
			must(t, w.ConfirmRename(typo, corrected))
			must(t, w.CreateKey("c", false))
			w.Undo()
			w.Undo()
			// Twice, as undoing the repeated step must keep its mark.
			for range 2 {
				write(t, root, files{"a.go": code})
				if name == "broken file" { // Without a last good version.
					write(t, root, files{"a.go": source(calls(corrected)), "b.go": code})
				}
				rescan(t, w)
				requireError(t, w.Redo(), ErrRenameOutdated)
				requireTexts(t, w, typo, "en=Exported fr=")
				if w.Dirty() || !w.CanRedo() {
					t.Errorf("dirty %v, can redo %v", w.Dirty(), w.CanRedo())
				}
				write(t, root, files{"a.go": source(calls(corrected)), "b.go": "package example\n"})
				rescan(t, w)
				must(t, w.Redo())
				requireTexts(t, w, corrected, "en=Exported fr=")
				w.Undo()
			}
			must(t, w.Redo())
			must(t, w.Redo())
			requireKeys(t, w, FilterAll, "c "+corrected)
		})
	}
}

// A decision that comes back on redo gets the new key in the steps after a rename.
func TestRenameRedoKeepsEntries(t *testing.T) {
	root := newProject(t, files{
		"a.go":       source(calls(corrected), `lokyn.L(x)`),
		"tr/en.json": fmt.Sprintf(`{%q: "Exported", "a": "A"}`, typo),
	})
	store(t, root, map[engine.Var]engine.Keys{"x": {typo}})
	w := open(t, root)
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"a"}))
	must(t, w.ConfirmRename(typo, corrected))
	must(t, w.CreateKey("c", false))
	for range 3 {
		w.Undo()
	}
	// Another expression with that text needs the old-format decision again.
	write(t, root, files{"b.go": inFunc("g", `lokyn.L(x)`)})
	rescan(t, w)
	want := func(key engine.Key) {
		t.Helper()
		if got := w.Project().VarsKeysLink["x"]; !slices.Equal(got, engine.Keys{key}) {
			t.Errorf("keys = %q, want %q", got, key)
		}
	}
	must(t, w.Redo())
	want(typo)
	must(t, w.Redo())
	want(corrected)
	must(t, w.Redo())
	want(corrected)
	w.Undo()
	w.Undo()
	want(typo)
}

// The user interface asks for the renames on every refresh.
func TestRenamesAreNotComputedAgain(t *testing.T) {
	w, root := openTypo(t, source(calls(corrected, "other")))
	must(t, w.SetText("other", "en", FormOne, "Other"))
	requireRenames(t, w, typo+" > "+corrected)
	pairs := &w.renames.pairs[0]
	for name, refresh := range map[string]func(){
		"nothing":      func() {},
		"typing":       func() { must(t, w.SetText("other", "en", FormOne, "x")) },
		"an old text":  func() { must(t, w.SetText(typo, "en", FormOne, "Done")) },
		"same code":    func() { rescan(t, w) },
		"an unrelated": func() { write(t, root, files{"b.ts": "t(x)"}); rescan(t, w) },
	} {
		refresh()
		requireRenames(t, w, typo+" > "+corrected)
		if pairs != &w.renames.pairs[0] {
			t.Errorf("%s: computed again", name)
			pairs = &w.renames.pairs[0]
		}
	}
	must(t, w.SetText(typo, "en", FormOne, ""))
	requireRenames(t, w)
}

func TestRenameSpeed(t *testing.T) {
	const count = 300
	random := rand.New(rand.NewPCG(1, 2))
	words := strings.Fields("the file document could not be saved again check folder export because it was moved from with any key")
	sentence := func() []byte {
		text := ""
		for len(text) < 80 {
			text += words[random.IntN(len(words))] + " "
		}
		return []byte(text[:80])
	}
	for name, key := range map[string]func(i int) []byte{
		"sentences": func(int) []byte { return sentence() },
		"alike": func(i int) []byte {
			return fmt.Appendf(nil, "%03d documents could not be saved, so check the folder and try it again, code %03d", i, i)[:80]
		},
	} {
		t.Run(name, func(t *testing.T) {
			var used, stored, want []string
			for i := range count {
				old := key(i)
				renamed := slices.Clone(old)
				renamed[40] = '_'
				used = append(used, string(renamed))
				stored = append(stored, fmt.Sprintf(`%q: "x"`, old))
				want = append(want, string(old)+" > "+string(renamed))
			}
			w := openFiles(t, files{"a.go": source(calls(used...)), "tr/en.json": "{" + strings.Join(stored, ",") + "}"})
			slices.Sort(want)
			start := time.Now()
			w.Renames()
			took := time.Since(start)
			requireRenames(t, w, want...)
			t.Logf("took %v", took)
			if took > 2*time.Second {
				t.Errorf("took %v, want under 2 s", took)
			}
		})
	}
}

// With thousands of keys on both sides, only what took the place of another counts.
func TestRenameOfTooMany(t *testing.T) {
	var used, stored []string
	for i := range 3000 {
		used = append(used, fmt.Sprintf("The new document number %d", i))
		stored = append(stored, fmt.Sprintf(`"The old document number %d": "x"`, i))
	}
	stored = append(stored, fmt.Sprintf(`%q: "x"`, typo))
	root := newProject(t, files{"a.go": source(calls(used...)), "b.ts": fmt.Sprintf("t(%q)", typo),
		"tr/en.json": "{" + strings.Join(stored, ",") + "}"})
	w := open(t, root)
	requireRenames(t, w)
	write(t, root, files{"b.ts": fmt.Sprintf("t(%q)", corrected)})
	rescan(t, w)
	start := time.Now()
	requireRenames(t, w, typo+" > "+corrected)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %v", took)
	}
}
