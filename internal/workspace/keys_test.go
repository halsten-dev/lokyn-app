package workspace

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/halsten-dev/lokyn-app/engine"
)

func requireCountsMatch(t *testing.T, w *Workspace) {
	t.Helper()
	got := w.Counts()
	want := Counts{
		All:         len(w.Keys(FilterAll, "")),
		Missing:     len(w.Keys(FilterMissing, "")),
		New:         len(w.Keys(FilterNew, "")),
		Unused:      len(w.Keys(FilterUnused, "")),
		Problems:    len(w.Keys(FilterProblems, "")),
		Expressions: got.Expressions,
		Ignored:     got.Ignored,
	}
	if got != want {
		t.Errorf("counts = %+v, want %+v", got, want)
	}
}

func TestKeyStates(t *testing.T) {
	root := newProject(t, files{
		"a.go": source(`lokyn.L("done")`, `lokyn.L("missing")`, `lokyn.L("new")`, `lokyn.P("Items", 2)`, `lokyn.P("half", 2)`,
			`lokyn.L("conflict")`, `lokyn.P("conflict2", 2)`, `lokyn.L("both")`, `lokyn.P("both", 2)`, `lokyn.L("few")`, `lokyn.L("empty")`,
			`lokyn.L(x)`, `lokyn.L(y)`),
		"tr/en.json": `{"done": "D", "missing": "M", "Items": {"One": "I", "Other": "Is"}, "half": {"One": "H", "Other": "Hs"},
			"conflict": {"One": "C", "Other": "Cs"}, "conflict2": "C", "both": "B", "unused": "U", "few": {"few": "F"}, "empty": {"One": ""},
			"linked": "L", "ignored": "G"}`,
		"tr/fr.json": `{"done": "D", "Items": {"One": "I", "Other": "Is"}, "half": {"few": "H", "Other": "Hs"},
			"conflict": {"One": "C", "Other": "Cs"}, "conflict2": "C", "both": "B", "unused": "U",
			"linked": "L", "ignored": "G"}`,
	})
	link(t, root, "x", "linked", "newlink")
	decide(t, root, func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
		must(t, p.LinkVariable(vars["y"], all, engine.Keys{"ignored"}))
		p.IgnoreVariable(vars["y"], all)
	})
	w := open(t, root)
	requireKeys(t, w, FilterAll, "both conflict conflict2 done empty few half ignored Items linked missing new newlink unused")
	requireKeys(t, w, FilterMissing, "empty few half missing new newlink")
	requireKeys(t, w, FilterNew, "new newlink")
	requireKeys(t, w, FilterUnused, "ignored unused")
	requireKeys(t, w, FilterProblems, "both conflict conflict2 few")
	requireCountsMatch(t, w)
	if got := w.Counts(); got.Expressions != 0 || got.Ignored != 1 {
		t.Errorf("expressions = %d, ignored = %d", got.Expressions, got.Ignored)
	}
	for key, plural := range map[engine.Key]bool{"done": false, "Items": true, "conflict": true, "conflict2": false, "few": true, "new": false} {
		d := detail(t, w, key)
		if d.Plural != plural {
			t.Errorf("%q: plural = %v", key, d.Plural)
		}
		if d.Problem != (d.ProblemText != "") {
			t.Errorf("%q: problem = %v, text %q", key, d.Problem, d.ProblemText)
		}
	}
	if a, b := detail(t, w, "conflict").ProblemText, detail(t, w, "both").ProblemText; a == b {
		t.Errorf("different problems have the same text %q", a)
	}
}

// A language whose text is singular lacks a form of a plural key.
func TestMissingFormOfAMixedKey(t *testing.T) {
	w := openFiles(t, files{
		"a.go":       source(`lokyn.P("a", 2)`),
		"tr/en.json": `{"a": {"One": "1", "Other": "2"}}`,
		"tr/fr.json": `{"a": "M"}`,
	})
	if row := detail(t, w, "a").KeyRow; !row.Plural || !row.Missing || !row.Problem {
		t.Errorf("row = %+v", row)
	}
}

func TestExpressionsCountUnresolvedAndToReview(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`, `lokyn.L(y)`), "tr/en.json": `{"a": "A", "b": "B"}`})
	decide(t, root, func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
		// As the CLI stores them: without the code they were made for.
		must(t, p.LinkVariable(vars["x"], all, engine.Keys{"a"}))
		p.VarsFingerprint = nil
	})
	w := open(t, root)
	if got := w.Counts().Expressions; got != 2 {
		t.Errorf("expressions = %d, want 2", got)
	}
	requireKeys(t, w, FilterUnused, "b") // A link to review keeps its keys alive.
}

// A key that a singular call and a linked plural expression share.
func TestLinkedKeyWithBothTypes(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L("a")`, `lokyn.P(x, 2)`)})
	link(t, root, "x", "a", "b")
	w := open(t, root)
	requireKeys(t, w, FilterProblems, "a")
	if d := detail(t, w, "a"); len(d.Uses) != 2 {
		t.Errorf("uses = %+v, want the call and the expression", d.Uses)
	}
	if d := detail(t, w, "b"); !d.Plural || len(d.Uses) != 1 {
		t.Errorf("detail = %+v", d)
	}
}

func TestKeyDetail(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`, `lokyn.L("a")`), "tr/fr.json": `{"a": "A", "p": {"One": "1", "few": "3"}}`})
	d := detail(t, w, "a")
	if len(d.Uses) != 2 || d.Uses[0].File != "a.go" || d.Uses[0].Line != 6 || d.Uses[1].Line != 7 {
		t.Errorf("uses = %+v", d.Uses)
	}
	if len(d.Translations) != 2 || d.Translations[0].Lang != "en" || d.Translations[0].Key != "a" {
		t.Errorf("translations = %+v", d.Translations)
	}
	requireTexts(t, w, "a", "en= fr=A")
	requireTexts(t, w, "p", "en=/ fr=1/+few:3")

	d.Translations[1].OneValue, d.Uses[0].Context[0] = "changed", "changed"
	detail(t, w, "p").Translations[1].Extra["few"] = "changed"
	w.Keys(FilterAll, "")[0].Key = "changed"
	requireTexts(t, w, "a", "en= fr=A")
	requireTexts(t, w, "p", "en=/ fr=1/+few:3")
	requireKeys(t, w, FilterAll, "a p")
	if detail(t, w, "a").Uses[0].Context[0] == "changed" {
		t.Error("the uses are not a copy")
	}
	if _, ok := w.Key("missing"); ok {
		t.Error("found a key that does not exist")
	}
}

func TestSearch(t *testing.T) {
	w := openFiles(t, files{
		"tr/en.json": `{"Save_File": "Store", "quit": "Leave", "n": {"One": "x", "Other": "Many ÉLÉPHANTS", "few": "Some"}}`,
		"tr/fr.json": `{"quit": "Quitter le FICHIER"}`,
	})
	for search, want := range map[string]string{
		"": "n quit Save_File", "file": "Save_File", "SAVE": "Save_File", "fichier": "quit", "leave": "quit",
		"éléphants": "n", "some": "n", "nothing": "",
	} {
		if got := names(w.Keys(FilterAll, search)); got != want {
			t.Errorf("search %q = %q, want %q", search, got, want)
		}
	}
	must(t, w.SetText("quit", "en", FormOne, "Exit"))
	if got := names(w.Keys(FilterUnused, "exit")); got != "quit" {
		t.Errorf("search after an edit = %q", got)
	}
}

func TestNewKeyWithoutItsCode(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L("empty")`, `lokyn.L("cleared")`, `lokyn.L("text")`)})
	w := open(t, root)
	must(t, w.SetText("cleared", "en", FormOne, "C"))
	must(t, w.SetText("text", "en", FormOne, "T"))
	must(t, w.SetText("cleared", "en", FormOne, ""))
	requireKeys(t, w, FilterNew, "cleared empty text")
	write(t, root, files{"a.go": source()})
	rescan(t, w)
	requireKeys(t, w, FilterAll, "text")
	requireKeys(t, w, FilterUnused, "text")
	requireKeys(t, w, FilterNew, "")
}

// Typing in a field works on 10,000 keys in 5 languages.
func TestSpeed(t *testing.T) {
	const count = 10_000
	langs := []string{"en", "fr", "de", "it", "es"}
	content := files{}
	for _, lang := range langs {
		var entries []string
		for i := range count {
			entries = append(entries, fmt.Sprintf(`"Key number %d": "Text %d in %s"`, i, i, lang))
		}
		content["tr/"+lang+".json"] = "{" + strings.Join(entries, ",") + "}"
	}
	root := t.TempDir()
	write(t, root, content)
	w, err := Create(root, "tr", langs, Options{})
	must(t, err)
	defer w.Close()

	best := time.Hour
	for i := range 5 { // The best of a few, so that a busy machine does not count.
		start := time.Now()
		must(t, w.SetText("Key number 500", "fr", FormOne, fmt.Sprint("edit ", i)))
		rows, counts := w.Keys(FilterAll, ""), w.Counts()
		best = min(best, time.Since(start))
		if len(rows) != count || counts.Unused != count {
			t.Fatalf("%d rows, counts %+v", len(rows), counts)
		}
	}
	t.Logf("SetText, Keys and Counts took %v", best)
	limit := 100 * time.Millisecond
	if raceEnabled {
		limit *= 20
	}
	if best > limit {
		t.Errorf("took %v, want under %v", best, limit)
	}
}
