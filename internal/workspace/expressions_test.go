package workspace

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

// expression returns the detail of the only expression with this text.
func expression(t *testing.T, w *Workspace, text string) ExpressionDetail {
	t.Helper()
	var found []engine.Var
	for _, row := range w.Expressions("") {
		if row.Expression == text {
			found = append(found, row.Var)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d expressions %q, want 1", len(found), text)
	}
	d, ok := w.Expression(found[0])
	if !ok {
		t.Fatalf("no detail of %q", text)
	}
	return d
}

func requireLink(t *testing.T, w *Workspace, text string, status engine.VariableStatus, keys ...engine.Key) {
	t.Helper()
	if d := expression(t, w, text); d.Status != status || !slices.Equal(d.Keys, keys) {
		t.Errorf("%s is %s with keys %q, want %s with %q", text, d.Status, d.Keys, status, keys)
	}
}

// requireSuggestions compares with texts such as "moved a b" and "old format ignored".
func requireSuggestions(t *testing.T, d ExpressionDetail, want ...string) {
	t.Helper()
	var got []string
	for _, s := range d.Suggestions {
		text := map[SuggestionReason]string{SuggestedOldFormat: "old format", SuggestedMoved: "moved"}[s.Reason]
		if s.Ignored {
			text += " ignored"
		}
		for _, key := range s.Keys {
			text += " " + string(key)
		}
		got = append(got, text)
	}
	if !slices.Equal(got, want) {
		t.Errorf("suggestions of %s = %q, want %q", d.Var, got, want)
	}
}

// requireInactive compares with the keys of each inactive link.
func requireInactive(t *testing.T, w *Workspace, want ...string) {
	t.Helper()
	var got []string
	for _, l := range w.InactiveLinks() {
		text := fmt.Sprint(l.Keys)
		if l.Ignored {
			text += " ignored"
		}
		got = append(got, text)
	}
	if !slices.Equal(got, want) {
		t.Errorf("inactive links = %q, want %q", got, want)
	}
}

// store writes decisions as they are, without the code they were made for.
func store(t *testing.T, root string, keys map[engine.Var]engine.Keys, ignored ...engine.Var) {
	t.Helper()
	decide(t, root, func(p *engine.Project, _ map[string]engine.DiscoveredVar, _ engine.DiscoveredVars) {
		maps.Copy(p.VarsKeysLink, keys)
		for _, v := range ignored {
			p.VarsIgnored[v] = true
		}
	})
}

func inFunc(name, statements string) string {
	return strings.Replace(source(statements), "func f(", "func "+name+"(", 1)
}

func TestExpressionOldFormat(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`), "tr/en.json": `{"a": "A", "b": "B"}`})
	store(t, root, map[engine.Var]engine.Keys{"x": {"a", "b"}})
	w := open(t, root)
	requireLink(t, w, "x", engine.VariableUnresolved)
	requireSuggestions(t, expression(t, w, "x"), "old format a b")
	requireInactive(t, w, "[a b]")
	requireKeys(t, w, FilterUnused, "a b")

	must(t, w.Link(expression(t, w, "x").Var, engine.Keys{"a", "b"}))
	requireLink(t, w, "x", engine.VariableLinked, "a", "b")
	requireSuggestions(t, expression(t, w, "x"))
	requireInactive(t, w)
	requireKeys(t, w, FilterUnused, "")
	w.Undo()
	requireLink(t, w, "x", engine.VariableUnresolved)
	requireSuggestions(t, expression(t, w, "x"), "old format a b")
	if w.Dirty() {
		t.Error("dirty after undoing the only edit")
	}
}

// The old format does not tell which expression the keys were for.
func TestExpressionOldFormatOfSeveral(t *testing.T) {
	root := newProject(t, files{"a.go": inFunc("one", `lokyn.L(x)`), "b.go": inFunc("two", `lokyn.L(x)`)})
	store(t, root, map[engine.Var]engine.Keys{"x": {"a"}}, "x")
	w := open(t, root)
	rows := w.Expressions("")
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	suggestions := func(row ExpressionRow, want ...string) {
		t.Helper()
		d, _ := w.Expression(row.Var)
		requireSuggestions(t, d, want...)
	}
	suggestions(rows[0], "old format ignored a")
	suggestions(rows[1], "old format ignored a")
	must(t, w.Link(rows[0].Var, engine.Keys{"a"}))
	suggestions(rows[0])
	suggestions(rows[1], "old format ignored a")

	// It may also be for an expression that a broken file hides.
	write(t, root, files{"c.go": "package"})
	rescan(t, w)
	must(t, w.Ignore(rows[1].Var))
	if len(w.Project().VarsKeysLink["x"]) != 1 {
		t.Error("dropped the old entry after an incomplete scan")
	}
	w.Undo()
	must(t, os.Remove(filepath.Join(root, "c.go")))
	rescan(t, w)
	must(t, w.Ignore(rows[1].Var))
	if p := w.Project(); len(p.VarsKeysLink["x"]) != 0 || p.VarsIgnored["x"] {
		t.Errorf("the old entry is still there: %+v", p)
	}
	w.Undo()
	suggestions(rows[1], "old format ignored a")
}

func TestExpressionMoved(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`), "tr/en.json": `{"a": "A", "b": "B"}`})
	link(t, root, "x", "a", "b")
	w := open(t, root)
	requireLink(t, w, "x", engine.VariableLinked, "a", "b")
	old := expression(t, w, "x").Var
	write(t, root, files{"a.go": inFunc("g", `lokyn.L(x)`)})
	rescan(t, w)

	check := func() {
		t.Helper()
		requireLink(t, w, "x", engine.VariableUnresolved)
		requireSuggestions(t, expression(t, w, "x"), "moved a b")
		requireInactive(t, w, "[a b]")
		requireKeys(t, w, FilterUnused, "a b")
	}
	check()
	v := expression(t, w, "x")
	if v.Suggestions[0].From != old {
		t.Errorf("from = %s, want %s", v.Suggestions[0].From, old)
	}
	must(t, w.Link(v.Var, engine.Keys{"b", "a"})) // The order does not matter.
	requireLink(t, w, "x", engine.VariableLinked, "b", "a")
	requireInactive(t, w)
	w.Undo()
	check()
	if w.CanUndo() {
		t.Error("linking took more than one step")
	}

	must(t, w.Link(v.Var, engine.Keys{"a"})) // Not the suggestion.
	requireInactive(t, w, "[a b]")
}

func TestExpressionMovedRules(t *testing.T) {
	plain := inFunc("f", `lokyn.L(x)`)
	for name, test := range map[string]struct {
		before, after files
		want          []string
	}{
		"other file, same function": {files{"a.go": plain}, files{"b.go": plain}, []string{"moved a"}},
		"other file and function":   {files{"a.go": plain}, files{"b.go": inFunc("g", `lokyn.L(x)`)}, nil},
		"other type":                {files{"a.go": plain}, files{"a.go": inFunc("g", `lokyn.P(x, 2)`)}, nil},
		"other expression":          {files{"a.go": plain}, files{"a.go": inFunc("g", `lokyn.L(x + "")`)}, nil},
		"no context": {files{"a.go": goHeader + "var v = lokyn.L(z)\n"},
			files{"b/b.go": goHeader + "var w = lokyn.L(z)\n"}, nil},
		"TypeScript, other file": {files{"a.ts": "function f(x) { t(x) }"}, files{"b.ts": "function f(x) { t(x) }"}, []string{"moved a"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, test.before)
			w := open(t, root)
			rows := w.Expressions("")
			if len(rows) != 1 {
				t.Fatalf("rows = %+v", rows)
			}
			must(t, w.Link(rows[0].Var, engine.Keys{"a"}))
			for file := range test.before {
				must(t, os.Remove(filepath.Join(root, file)))
			}
			write(t, root, test.after)
			rescan(t, w)
			d, ok := w.Expression(w.Expressions("")[0].Var)
			if !ok || d.Status != engine.VariableUnresolved {
				t.Fatalf("detail = %+v", d)
			}
			requireSuggestions(t, d, test.want...)
			requireInactive(t, w, "[a]")
		})
	}
}

// The code changed while the project was closed. The project file tells neither the
// type nor the blocks of an expression that is gone.
func TestExpressionMovedWhileClosed(t *testing.T) {
	script := "function f(x) { t(x) }"
	for name, test := range map[string]struct {
		before, after files
		linked        map[string]engine.Key // By file.
		want          []string
	}{
		"file renamed": {
			files{"a.go": source(`lokyn.L(x)`)}, files{"b.go": source(`lokyn.L(x)`)},
			map[string]engine.Key{"a.go": "a"}, []string{"moved a"},
		},
		"TypeScript file renamed": {
			files{"a.ts": script}, files{"b.ts": script},
			map[string]engine.Key{"a.ts": "a"}, []string{"moved a"},
		},
		"function renamed": {
			files{"a.go": source(`lokyn.L(x)`)}, files{"a.go": inFunc("g", `lokyn.L(x)`)},
			map[string]engine.Key{"a.go": "a"}, []string{"moved a"},
		},
		"file and function renamed": {
			files{"a.go": source(`lokyn.L(x)`)}, files{"b.go": inFunc("g", `lokyn.L(x)`)},
			map[string]engine.Key{"a.go": "a"}, []string{"moved a"},
		},
		"two candidates, one with the scope": {
			files{"a.go": inFunc("one", `lokyn.L(x)`), "b.go": inFunc("two", `lokyn.L(x)`)},
			files{"c.go": inFunc("two", `lokyn.L(x)`)},
			map[string]engine.Key{"a.go": "a", "b.go": "b"}, []string{"moved b"},
		},
		"two candidates, none with the scope": {
			files{"a.go": inFunc("one", `lokyn.L(x)`), "b.go": inFunc("two", `lokyn.L(x)`)},
			files{"c.go": inFunc("three", `lokyn.L(x)`)},
			map[string]engine.Key{"a.go": "a", "b.go": "b"}, nil,
		},
		"two candidates, the same file first": {
			files{"a.go": inFunc("one", `lokyn.L(x)`), "b.go": inFunc("two", `lokyn.L(x)`)},
			files{"b.go": inFunc("one", `lokyn.L(x)`)},
			map[string]engine.Key{"a.go": "a", "b.go": "b"}, []string{"moved b", "moved a"},
		},
		"another text": {
			files{"a.go": source(`lokyn.L(x)`)}, files{"b.go": source(`lokyn.L(y)`)},
			map[string]engine.Key{"a.go": "a"}, nil,
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, test.before)
			decide(t, root, func(p *engine.Project, _ map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
				for _, v := range all {
					must(t, p.LinkVariable(v, all, engine.Keys{test.linked[v.File]}))
				}
			})
			for file := range test.before {
				must(t, os.Remove(filepath.Join(root, file)))
			}
			write(t, root, test.after)
			w := open(t, root)
			rows := w.Expressions("")
			if len(rows) != 1 || rows[0].Status != engine.VariableUnresolved {
				t.Fatalf("rows = %+v", rows)
			}
			d, _ := w.Expression(rows[0].Var)
			requireSuggestions(t, d, test.want...)
			if len(test.want) == 0 || t.Failed() {
				return
			}
			left := len(w.InactiveLinks())
			must(t, w.Link(d.Var, d.Suggestions[0].Keys))
			if got := len(w.InactiveLinks()); got != left-1 {
				t.Errorf("%d inactive links after linking, want %d", got, left-1)
			}
		})
	}
}

// An entry in the old format is not one of the expressions that moved.
func TestExpressionMovedWhileClosedWithOldFormat(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
	link(t, root, "x", "a")
	store(t, root, map[engine.Var]engine.Keys{"x": {"old"}})
	must(t, os.Remove(filepath.Join(root, "a.go")))
	write(t, root, files{"b.go": inFunc("g", `lokyn.L(x)`)})
	requireSuggestions(t, expression(t, open(t, root), "x"), "moved a", "old format old")
}

// The type is not known, so only the keys tell that it changed.
func TestExpressionTypeChangedWhileClosed(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.P(x, 2)`), "tr/en.json": `{"p": {"One": "1", "Other": "2"}}`})
	link(t, root, "x", "p")
	write(t, root, files{"a.go": inFunc("g", `lokyn.L(x)`)})
	w := open(t, root)
	d := expression(t, w, "x")
	requireSuggestions(t, d, "moved p")
	if checks := w.CheckLinks(d.Var, d.Suggestions[0].Keys); checks[0].Conflict == "" {
		t.Errorf("checks = %+v, want a conflict", checks)
	}
	requireError(t, w.Link(d.Var, d.Suggestions[0].Keys), ErrKeyType)
	requireInactive(t, w, "[p]")
}

func TestExpressionLinksAreReadable(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
	store(t, root, map[engine.Var]engine.Keys{
		`["b.go","f","x"]`: {"a"}, "c.ts:x ? y : z": {"b"}, "x": {"c"},
	})
	w := open(t, root)
	type parts struct{ file, scope, expression string }
	want := map[engine.Var]parts{
		`["b.go","f","x"]`: {"b.go", "f", "x"}, "c.ts:x ? y : z": {"c.ts", "", "x ? y : z"}, "x": {"", "", "x"},
	}
	links := w.InactiveLinks()
	if len(links) != 3 {
		t.Errorf("inactive links = %+v", links)
	}
	for _, l := range links {
		if got := (parts{l.File, l.Scope, l.Expression}); got != want[l.Var] {
			t.Errorf("%s: %+v, want %+v", l.Var, got, want[l.Var])
		}
	}
	suggestions := expression(t, w, "x").Suggestions
	if len(suggestions) != 2 {
		t.Errorf("suggestions = %+v", suggestions)
	}
	for _, s := range suggestions {
		if got := (parts{s.File, s.Scope, s.Expression}); got != want[s.From] {
			t.Errorf("%s: %+v, want %+v", s.From, got, want[s.From])
		}
	}
}

// Each of two equal lists is for one expression.
func TestExpressionMovedTwins(t *testing.T) {
	code := func(name string) files {
		return files{"a.go": inFunc(name, "{\n\tz := x\n\tlokyn.L(z)\n\t}\n\t{\n\tz := y\n\tlokyn.L(z)\n\t}")}
	}
	root := newProject(t, code("f"))
	w := open(t, root)
	rows := w.Expressions("")
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	for _, row := range rows {
		must(t, w.Link(row.Var, engine.Keys{"a"}))
	}
	write(t, root, code("g"))
	rescan(t, w)
	rows = w.Expressions("")
	must(t, w.Link(rows[0].Var, engine.Keys{"a"}))
	requireInactive(t, w, "[a]")
	must(t, w.Link(rows[1].Var, engine.Keys{"a"}))
	requireInactive(t, w)
}

func TestExpressionMovedIgnored(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`, `lokyn.L(y)`)})
	w := open(t, root)
	must(t, w.Ignore(expression(t, w, "x").Var))
	must(t, w.Link(expression(t, w, "y").Var, engine.Keys{"b"}))
	must(t, w.Ignore(expression(t, w, "y").Var))
	requireLink(t, w, "y", engine.VariableIgnored, "b")
	write(t, root, files{"a.go": inFunc("g", "lokyn.L(x)\n\tlokyn.L(y)")})
	rescan(t, w)
	requireSuggestions(t, expression(t, w, "x"), "moved ignored")
	requireSuggestions(t, expression(t, w, "y"), "moved ignored b")

	must(t, w.Ignore(expression(t, w, "x").Var))
	requireInactive(t, w, "[b] ignored")
	must(t, w.Ignore(expression(t, w, "y").Var)) // The keys would be lost.
	requireInactive(t, w, "[b] ignored")
	requireLink(t, w, "y", engine.VariableIgnored)
}

func TestExpressionsAfterAnIncompleteScan(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
	link(t, root, "x", "a")
	w := open(t, root)
	old := expression(t, w, "x").Var
	write(t, root, files{"a.go": inFunc("g", `lokyn.L(x)`), "b.go": "package"})
	rescan(t, w)
	requireSuggestions(t, expression(t, w, "x"))
	requireInactive(t, w)
	requireError(t, w.DeleteInactiveLink(old), ErrNotInactive)
	must(t, w.Link(expression(t, w, "x").Var, engine.Keys{"a"}))
	must(t, os.Remove(filepath.Join(root, "b.go")))
	rescan(t, w)
	requireInactive(t, w, "[a]")

	// The last good version of a broken file still counts.
	write(t, root, files{"a.go": "package"})
	rescan(t, w)
	d := expression(t, w, "x")
	must(t, w.Link(d.Var, engine.Keys{"b"}))
	requireLink(t, w, "x", engine.VariableLinked, "b")
	if len(d.Snippets) != 1 || !strings.Contains(d.Snippets[0].Text, "lokyn.L(x)") {
		t.Errorf("snippets = %+v, want the code that was scanned", d.Snippets)
	}
}

func TestExpressionLinkChecks(t *testing.T) {
	w := openFiles(t, files{
		"a.go":       source(`lokyn.L(x)`, `lokyn.P(y, 2)`, `lokyn.P("used", 2)`),
		"tr/en.json": `{"welcome": "W", "items": {"One": "1", "Other": "2"}}`,
	})
	x, y := expression(t, w, "x").Var, expression(t, w, "y").Var
	checks := w.CheckLinks(x, engine.Keys{"welcome", "items", "wellcome", "used", "welcome", " "})
	if len(checks) != 6 {
		t.Fatalf("checks = %+v", checks)
	}
	for i, want := range []struct{ created, conflict bool }{{}, {conflict: true}, {created: true}, {conflict: true}, {conflict: true}, {conflict: true}} {
		if got := checks[i]; got.WillBeCreated != want.created || (got.Conflict != "") != want.conflict {
			t.Errorf("check = %+v, want %+v", got, want)
		}
	}
	if !slices.Equal(checks[2].Similar, []engine.Key{"welcome"}) || checks[2].Key != "wellcome" {
		t.Errorf("check = %+v", checks[2])
	}
	if a, b := checks[1].Conflict, w.CheckLinks(y, engine.Keys{"welcome"})[0].Conflict; a == b || b == "" {
		t.Errorf("conflicts = %q and %q", a, b)
	}
	if got := w.CheckLinks("gone", engine.Keys{"a"}); got != nil {
		t.Errorf("checks of an unknown expression = %+v", got)
	}

	before := w.Project()
	requireError(t, w.Link(x, engine.Keys{"welcome", "items"}), ErrKeyType)
	requireError(t, w.Link(y, engine.Keys{"welcome"}), ErrKeyType)
	requireError(t, w.Link("gone", engine.Keys{"welcome"}), ErrUnknownExpression)
	requireError(t, w.Ignore("gone"), ErrUnknownExpression)
	requireError(t, w.Reset("gone"), ErrUnknownExpression)
	for _, keys := range []engine.Keys{nil, {""}, {"welcome", "welcome"}} {
		if w.Link(x, keys) == nil {
			t.Errorf("linked %q", keys)
		}
	}
	if w.CanUndo() || w.Dirty() || len(before.VarsKeysLink)+len(w.Project().VarsKeysLink) != 0 {
		t.Error("a refused link changed something")
	}

	must(t, w.Link(x, engine.Keys{"welcome", "wellcome"}))
	requireKeys(t, w, FilterNew, "used wellcome")
	must(t, w.Link(y, engine.Keys{"many"}))
	if !detail(t, w, "many").Plural {
		t.Error("a new key does not get the type of its expression")
	}
	requireError(t, w.Link(x, engine.Keys{"many"}), ErrKeyType)
}

func TestExpressionUsedAsBoth(t *testing.T) {
	w := openFiles(t, files{
		"a.go":       source(`lokyn.L(x)`, `lokyn.P(x, 2)`),
		"tr/en.json": `{"s": "S", "p": {"One": "1", "Other": "2"}}`,
	})
	d := expression(t, w, "x")
	if !d.Problem || len(d.Snippets) != 2 {
		t.Errorf("detail = %+v", d)
	}
	must(t, w.Link(d.Var, engine.Keys{"s", "p"}))
	requireLink(t, w, "x", engine.VariableLinked, "s", "p")
	if !expression(t, w, "x").Problem {
		t.Error("no problem once linked")
	}
	requireKeys(t, w, FilterUnused, "")
}

func TestExpressionProblemAfterATypeChange(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L(x)`), "tr/en.json": `{"a": "A"}`})
	v := expression(t, w, "x").Var
	must(t, w.Link(v, engine.Keys{"a"}))
	if expression(t, w, "x").Problem {
		t.Error("a problem without a conflict")
	}
	must(t, w.SetPlural("a", true))
	requireLink(t, w, "x", engine.VariableLinked, "a")
	if !expression(t, w, "x").Problem || !w.Expressions("")[0].Problem {
		t.Error("no problem after the key became plural")
	}
	must(t, w.Ignore(v))
	if expression(t, w, "x").Problem {
		t.Error("the keys of an ignored expression are a problem")
	}
}

func TestExpressionSnippets(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`, `// 7`, `// 8`, `// 9`, `// 10`, `lokyn.L(x)`)})
	write(t, root, files{"b.ts": "t(z)\r\n// 2\r\n// 3\r\n// 4\r\n// 5\r\n"})
	w := open(t, root)
	write(t, root, files{"a.go": "changed since the scan"})
	d := expression(t, w, "x")
	if d.Expression != "x" || d.File != "a.go" || d.Line != 6 || d.Scope != "f" || d.Plural {
		t.Errorf("detail = %+v", d)
	}
	want := []struct {
		line, first int
		text        string
	}{
		{6, 3, "import \"github.com/halsten-dev/lokyn\"\n\nfunc f(x, y string) {\n\tlokyn.L(x)\n\t// 7\n\t// 8\n\t// 9"},
		{11, 8, "\t// 8\n\t// 9\n\t// 10\n\tlokyn.L(x)\n}"},
	}
	if len(d.Snippets) != len(want) {
		t.Fatalf("snippets = %+v", d.Snippets)
	}
	for i, s := range d.Snippets {
		if s.Location.Line != want[i].line || s.FirstLine != want[i].first || s.Text != want[i].text {
			t.Errorf("snippet = %+v, want %+v", s, want[i])
		}
	}
	if s := expression(t, w, "z").Snippets; len(s) != 1 || s[0].FirstLine != 1 || s[0].Text != "t(z)\n// 2\n// 3\n// 4" {
		t.Errorf("snippets = %+v", s)
	}
	w2 := openFiles(t, files{"a.go": source("lokyn.L(x +", "y)", "// 8", "// 9", "// 10", "// 11")})
	if s := w2.Expressions(""); len(s) != 1 {
		t.Errorf("rows = %+v", s)
	} else if d, _ := w2.Expression(s[0].Var); !strings.HasSuffix(d.Snippets[0].Text, "// 10") {
		t.Errorf("snippet = %q, want three lines after the whole expression", d.Snippets[0].Text)
	}
	d.Snippets[0].Location.Context[0] = "changed"
	if expression(t, w, "x").Snippets[0].Location.Context[0] == "changed" {
		t.Error("the locations are not a copy")
	}
}

func TestExpressionsOrderAndSearch(t *testing.T) {
	root := newProject(t, files{
		"a.go": source(`lokyn.L(x + "ignored")`, `lokyn.L(x + "Linked")`, `lokyn.L(x + "review")`, `lokyn.L(x + "open2")`, `lokyn.L(x + "open1")`),
		"b.go": inFunc("g", `lokyn.L(x + "open0")`),
	})
	store(t, root, map[engine.Var]engine.Keys{`["a.go","f","x + \"review\""]`: {"r"}})
	w := open(t, root)
	must(t, w.Ignore(expression(t, w, `x + "ignored"`).Var))
	must(t, w.Link(expression(t, w, `x + "Linked"`).Var, engine.Keys{"Some_Key"}))
	list := func(search string) string {
		var all []string
		for _, row := range w.Expressions(search) {
			all = append(all, strings.Trim(row.Expression, `x +"`))
		}
		return strings.Join(all, " ")
	}
	for search, want := range map[string]string{
		"":     "open2 open1 open0 review Linked ignored",
		"OPEN": "open2 open1 open0", "linked": "Linked", "some_key": "Linked", "B.go": "open0", "nothing": "",
	} {
		if got := list(search); got != want {
			t.Errorf("search %q = %q, want %q", search, got, want)
		}
	}
	if got := w.Counts().Expressions; got != 4 {
		t.Errorf("%d undecided, want 4", got)
	}
	// Confirming the same keys settles a review.
	must(t, w.Link(expression(t, w, `x + "review"`).Var, engine.Keys{"r"}))
	requireLink(t, w, `x + "review"`, engine.VariableLinked, "r")
}

func TestExpressionEditsAreSteps(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
	w := open(t, root)
	before := snapshot(t, root)
	v := expression(t, w, "x").Var
	must(t, w.Reset(v)) // Nothing to reset.
	if w.CanUndo() {
		t.Error("an edit without effect is a step")
	}
	keys := engine.Keys{"a"}
	for range 2 { // The second time has no effect.
		must(t, w.Link(v, keys))
	}
	keys[0] = "changed"
	for range 2 {
		must(t, w.Ignore(v))
	}
	must(t, w.Reset(v))
	if p := w.Project(); len(p.VarsKeysLink)+len(p.VarsIgnored)+len(p.VarsFingerprint) != 0 {
		t.Errorf("after Reset: %+v", p)
	}
	states := []func(){
		func() { requireLink(t, w, "x", engine.VariableUnresolved) },
		func() { requireLink(t, w, "x", engine.VariableLinked, "a") },
		func() { requireLink(t, w, "x", engine.VariableIgnored, "a") },
		func() { requireLink(t, w, "x", engine.VariableUnresolved) },
	}
	for i := len(states) - 1; i >= 0; i-- {
		states[i]()
		if w.Undo() != (i > 0) {
			t.Errorf("wrong number of steps at %d", i)
		}
	}
	for _, state := range states[1:] {
		must(t, w.Redo())
		state()
	}
	w.Undo()
	expression(t, w, "x").Keys[0] = "changed"
	requireLink(t, w, "x", engine.VariableIgnored, "a")
	if after := snapshot(t, root); !maps.Equal(after, before) {
		t.Errorf("files = %q, want %q", after, before)
	}
}

func TestExpressionInactiveLinks(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
	link(t, root, "x", "a")
	store(t, root, map[engine.Var]engine.Keys{"old": {"b"}, "empty": {}}, "old2")
	w := open(t, root)
	requireInactive(t, w, "[b]", "[] ignored")
	requireError(t, w.DeleteInactiveLink(expression(t, w, "x").Var), ErrNotInactive)
	requireError(t, w.DeleteInactiveLink("unknown"), ErrNotInactive)
	w.InactiveLinks()[0].Keys[0] = "changed"
	must(t, w.DeleteInactiveLink("old"))
	requireInactive(t, w, "[] ignored")
	w.Undo()
	requireInactive(t, w, "[b]", "[] ignored")

	good := w.scan
	w.scan = func() (engine.ScanResult, error) { return engine.ScanResult{}, errors.New("no access") }
	_ = w.Rescan()
	requireInactive(t, w)
	w.scan = good
}

func TestExpressionConcurrentUse(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L(x)`)})
	v := expression(t, w, "x").Var
	var all sync.WaitGroup
	for range 4 {
		all.Go(func() {
			for i := range 20 {
				_ = w.Link(v, engine.Keys{engine.Key(fmt.Sprint(i))})
				_ = w.Ignore(v)
				w.Undo()
				_ = w.Reset(v)
				w.CheckLinks(v, engine.Keys{"a"})
				w.InactiveLinks()
				w.Expressions("x")
				if d, ok := w.Expression(v); !ok || len(d.Snippets) != 1 {
					t.Errorf("detail = %+v", d)
				}
				if i%5 == 0 {
					_ = w.Rescan()
				}
			}
		})
	}
	all.Wait()
}
