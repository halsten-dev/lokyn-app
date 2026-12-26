package workspace

import (
	"context"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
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

	// What was beside the old key does not replace it, even if both were away.
	both, one := inBlock("Save the file", "Save all files"), inBlock("Save all files")
	for name, away := range map[string]func(root string){
		"file missing":  func(root string) { must(t, os.Remove(filepath.Join(root, "a.go"))) },
		"code disabled": func(root string) { write(t, root, files{"a.go": inBlock("Another key")}) },
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": both, "tr/en.json": stored})
			w := open(t, root)
			away(root)
			rescan(t, w)
			write(t, root, files{"a.go": one})
			rescan(t, w)
			requireRenames(t, w)
		})
	}
	t.Run("file unreadable without a good version", func(t *testing.T) {
		w := openFiles(t, files{"a.go": both, "tr/en.json": stored})
		good := w.scan
		w.scan = func(context.Context) (engine.ScanResult, error) {
			return engine.ScanResult{Broken: []engine.BrokenFile{{File: "a.go", Err: os.ErrPermission}}}, nil
		}
		rescan(t, w)
		w.scan = good
		write(t, w.project.LocationPath, files{"a.go": one})
		rescan(t, w)
		requireRenames(t, w)
	})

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

	must(t, w.ConfirmRename(old, renamed, true))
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
	requireError(t, w.ConfirmRename(typo, corrected, true), ErrRenameOutdated)
	requireTexts(t, w, corrected, "en= fr=Exporté")
	requireTexts(t, w, typo, "en=Exported fr=")

	// The key itself as text counts as none, but stays where the old key has none.
	must(t, w.SetText(corrected, "fr", FormOne, corrected))
	must(t, w.UseKeyAsText(corrected))
	requireRenames(t, w, typo+" > "+corrected)
	must(t, w.ConfirmRename(typo, corrected, true))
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
	must(t, w.ConfirmRename(typo, corrected, true))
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
	requireError(t, w.ConfirmRename(typo, corrected, true), ErrRenameOutdated)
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
	requireError(t, w.ConfirmRename(typo, corrected, true), ErrRenameOutdated)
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
			must(t, w.ConfirmRename(typo, corrected, true))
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
	must(t, w.ConfirmRename(typo, corrected, true))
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

// Comparing many keys takes long, so edits go on meanwhile. A result for keys, places or
// dismissals of before is not used.
func TestRenamesDuringAnEdit(t *testing.T) {
	const another = "Another long text of the app"
	for name, test := range map[string]struct {
		edit func(w *Workspace, root string)
		want []string
	}{
		"nothing":     {func(*Workspace, string) {}, []string{typo + " > " + corrected}},
		"an old text": {func(w *Workspace, _ string) { must(t, w.SetText(typo, "en", FormOne, "")) }, nil},
		"dismissed":   {func(w *Workspace, _ string) { w.DismissRename(typo, corrected) }, nil},
		"other code":  {func(w *Workspace, root string) { write(t, root, files{"a.go": source(calls(another))}); rescan(t, w) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			w, root := openTypo(t, source(calls(corrected, "other")))
			w.forgetRenames()
			times := 0
			w.matching = func() {
				if times++; times == 1 {
					test.edit(w, root)
				}
			}
			done := make(chan struct{})
			go func() { defer close(done); w.Renames() }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("the edit waits for the comparison")
			}
			requireRenames(t, w, test.want...)
		})
	}
}

func TestRenameSpeed(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2))
	words := strings.Fields("the file document could not be saved again check folder export because it was moved from with any key")
	sentence := func(int) []byte {
		text := ""
		for len(text) < 80 {
			text += words[random.IntN(len(words))] + " "
		}
		return []byte(text[:80])
	}
	alike := func(i int) []byte {
		return fmt.Appendf(nil, "%04d documents could not be saved, so check the folder and try it again, code %04d", i, i)[:80]
	}
	changed := func(old []byte) []byte {
		renamed := slices.Clone(old)
		renamed[40] = '_'
		return renamed
	}
	unrelated := func([]byte) []byte { return sentence(0) }
	for _, tc := range []struct {
		name      string
		count     int
		samePlace bool
		old       func(i int) []byte
		renamed   func(old []byte) []byte
	}{
		{"sentences", 300, false, sentence, changed},
		{"alike", 300, false, alike, changed},
		{"sentences at the same place", 300, true, sentence, changed},
		{"unrelated at the same place", 300, true, sentence, unrelated},
		{"many sentences at the same place", 1000, true, sentence, changed},
		{"many alike at the same place", 1000, true, alike, changed},
		{"many unrelated at the same place", 1000, true, sentence, unrelated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.count > 300 && raceEnabled {
				t.Skip("too slow to tell with the race detector")
			}
			var before, after, stored, want []string
			for i := range tc.count {
				old := tc.old(i)
				renamed := tc.renamed(old)
				before, after = append(before, string(old)), append(after, string(renamed))
				stored = append(stored, fmt.Sprintf(`%q: "x"`, old))
				want = append(want, string(old)+" > "+string(renamed))
			}
			root := newProject(t, files{"a.go": source(calls(after...)), "tr/en.json": "{" + strings.Join(stored, ",") + "}"})
			if tc.samePlace {
				write(t, root, files{"a.go": source(calls(before...))})
			}
			w := open(t, root)
			if tc.samePlace {
				write(t, root, files{"a.go": source(calls(after...))})
				rescan(t, w)
			}
			// Far more than it takes here, for slow machines.
			timed := func(call string, f func()) {
				start := time.Now()
				f()
				took := time.Since(start)
				t.Logf("%s took %v", call, took)
				if took > 2*time.Second {
					t.Errorf("%s took %v, want under 2 s", call, took)
				}
			}
			timed("Renames", func() { w.Renames() })
			if strings.Contains(tc.name, "unrelated") {
				return
			}
			slices.Sort(want)
			requireRenames(t, w, want...)
			first := w.Renames()[0]
			timed("ConfirmRename", func() { must(t, w.ConfirmRename(first.Old, first.New, true)) })
			timed("Renames after it", func() { requireRenames(t, w, want[1:]...) })
		})
	}
}

// The suggestions are those that comparing every pair in full gives.
func TestRenameMatches(t *testing.T) {
	random := rand.New(rand.NewPCG(3, 4))
	keys := func(known map[engine.Key]bool) (keys []renameKey) {
		for range random.IntN(12) {
			text := []rune([]string{"abcdefghij", "abcdefghijklmnopqrst", "éa日bcdéa日bcd", "short"}[random.IntN(4)])
			for range random.IntN(6) {
				text[random.IntN(len(text))] = []rune("abxé")[random.IntN(4)]
			}
			if key := engine.Key(text); !known[key] {
				known[key] = true
				keys = append(keys, renameKey{key, random.IntN(4) == 0})
			}
		}
		return keys
	}
	type partner struct {
		index int
		rank  float64
	}
	// only returns the index of the best partner, or -1 if there is none or several.
	only := func(partners []partner) int {
		best, index := 0.0, -1
		for _, p := range partners {
			switch {
			case p.rank > best:
				best, index = p.rank, p.index
			case p.rank == best:
				index = -1
			}
		}
		return index
	}
	total := 0
	for range 3000 {
		known := make(map[engine.Key]bool)
		old, new := keys(known), keys(known)
		w := &Workspace{dismissed: make(map[renamePair]bool)}
		w.places.now, w.places.left = make(map[place]*placeKeys), make(map[engine.Key]map[place]*placeKeys)
		replaced := make(map[renamePair]bool)
		for _, at := range []place{"a", "b"} {
			before, now := &placeKeys{make(map[engine.Key]bool)}, &placeKeys{make(map[engine.Key]bool)}
			w.places.now[at] = now
			for _, to := range new {
				now.keys[to.key], before.keys[to.key] = random.IntN(2) == 0, random.IntN(4) == 0
				if !now.keys[to.key] {
					delete(now.keys, to.key)
				}
			}
			for _, from := range old {
				if random.IntN(3) > 0 {
					continue
				}
				if w.places.left[from.key] == nil {
					w.places.left[from.key] = make(map[place]*placeKeys)
				}
				w.places.left[from.key][at] = before
				for key := range now.keys {
					if !before.keys[key] {
						replaced[renamePair{from.key, key}] = true
					}
				}
			}
		}
		ofOld, ofNew := make([][]partner, len(old)), make([][]partner, len(new))
		for i, from := range old {
			for j, to := range new {
				pair := renamePair{from.key, to.key}
				if w.dismissed[pair] = random.IntN(10) == 0; w.dismissed[pair] || from.plural != to.plural {
					continue
				}
				a, b := []rune(string(from.key)), []rune(string(to.key))
				score := 1 - float64(plainDistance(a, b))/float64(max(len(a), len(b)))
				if replaced[pair] && score >= 0.5 || score >= 0.85 && min(len(a), len(b)) >= 8 {
					if replaced[pair] {
						score += 1e-6 // Decides only between equal ones.
					}
					ofOld[i], ofNew[j] = append(ofOld[i], partner{j, score}), append(ofNew[j], partner{i, score})
				}
			}
		}
		var want []renamePair
		for i := range old {
			if j := only(ofOld[i]); j >= 0 && only(ofNew[j]) == i {
				want = append(want, renamePair{old[i].key, new[j].key})
			}
		}
		if got := w.renameSearch(old, new).match(); !slices.Equal(got, want) {
			t.Fatalf("matches = %q, want %q, for %v and %v", got, want, old, new)
		}
		total += len(want)
	}
	if total < 1000 {
		t.Errorf("only %d matches in all", total)
	}
}

// With thousands of keys on both sides, only what took the place of another counts,
// and nothing if that is as many.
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

	old := strings.ReplaceAll(source(calls(used...)), "The new", "The old")
	write(t, root, files{"a.go": old})
	rescan(t, w)
	write(t, root, files{"a.go": source(calls(used...))})
	rescan(t, w)
	requireRenames(t, w)
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("took %v", took)
	}
}

// An expression became undecided after the user was shown a rename without a warning.
func TestRenameNeedsTheWarning(t *testing.T) {
	w, _ := openTypo(t, source(calls(corrected), `lokyn.L(x)`))
	requireError(t, w.ConfirmRename(typo, corrected, false), ErrRenameOutdated)
	if w.Dirty() {
		t.Error("a refused rename changed something")
	}
	must(t, ignoreShown(w, expression(t, w, "x").Var))
	must(t, w.ConfirmRename(typo, corrected, false))
}
