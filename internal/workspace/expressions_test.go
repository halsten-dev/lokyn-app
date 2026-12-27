package workspace

import (
	"context"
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

// linkShown links an expression as it is now shown.
func linkShown(w *Workspace, v engine.Var, keys engine.Keys) error {
	d, _ := w.Expression(v)
	return w.Link(v, d.Token, keys)
}

func ignoreShown(w *Workspace, v engine.Var) error {
	d, _ := w.Expression(v)
	return w.Ignore(v, d.Token)
}

func resetShown(w *Workspace, v engine.Var) error {
	d, _ := w.Expression(v)
	return w.Reset(v, d.Token)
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

	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"a", "b"}))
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
	must(t, linkShown(w, rows[0].Var, engine.Keys{"a"}))
	suggestions(rows[0])
	suggestions(rows[1], "old format ignored a")

	// It may also be for an expression that a broken file hides.
	write(t, root, files{"c.go": "package"})
	rescan(t, w)
	must(t, ignoreShown(w, rows[1].Var))
	if len(w.Project().VarsKeysLink["x"]) != 1 {
		t.Error("dropped the old entry after an incomplete scan")
	}
	w.Undo()
	must(t, os.Remove(filepath.Join(root, "c.go")))
	rescan(t, w)
	must(t, ignoreShown(w, rows[1].Var))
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
	must(t, linkShown(w, v.Var, engine.Keys{"b", "a"})) // The order does not matter.
	requireLink(t, w, "x", engine.VariableLinked, "b", "a")
	requireInactive(t, w)
	w.Undo()
	check()
	if w.CanUndo() {
		t.Error("linking took more than one step")
	}

	must(t, linkShown(w, v.Var, engine.Keys{"a"})) // Not the suggestion.
	requireInactive(t, w, "[a b]")
}

func TestExpressionMovedRules(t *testing.T) {
	plain := inFunc("f", `lokyn.L(x)`)
	for name, test := range map[string]struct {
		before, after files
		want          []string
	}{
		"other file, same function":                {files{"a.go": plain}, files{"b.go": plain}, []string{"moved a"}},
		"other file and function":                  {files{"a.go": plain}, files{"b.go": inFunc("g", `lokyn.L(x)`)}, []string{"moved a"}},
		"other type":                               {files{"a.go": plain}, files{"a.go": inFunc("g", `lokyn.P(x, 2)`)}, nil},
		"other expression, nothing else to decide": {files{"a.go": plain}, files{"a.go": inFunc("g", `lokyn.L(x + "")`)}, []string{"moved a"}},
		"variable renamed":                         {files{"a.go": plain}, files{"a.go": inFunc("f", `lokyn.L(y)`)}, []string{"moved a"}},
		"wrapped":                                  {files{"a.go": plain}, files{"a.go": inFunc("f", `lokyn.L(string(x))`)}, []string{"moved a"}},
		"other expression and type":                {files{"a.go": plain}, files{"a.go": inFunc("f", `lokyn.P(y, 2)`)}, nil},
		"other expression and file":                {files{"a.go": plain}, files{"b.go": inFunc("f", `lokyn.L(y)`)}, nil},
		"TypeScript, other expression":             {files{"a.ts": "function f(x) { t(x) }"}, files{"a.ts": "function g(y) { t(y) }"}, []string{"moved a"}},
		"TypeScript, other expression and file":    {files{"a.ts": "function f(x) { t(x) }"}, files{"b.ts": "function f(y) { t(y) }"}, nil},
		"package variable, other expression": {files{"a.go": goHeader + "var v = lokyn.L(z)\n"},
			files{"a.go": goHeader + "var v = lokyn.L(q)\n"}, []string{"moved a"}},
		"other file, no function": {files{"a.go": goHeader + "var v = lokyn.L(z)\n"},
			files{"b/b.go": goHeader + "var w = lokyn.L(z)\n"}, []string{"moved a"}},
		"TypeScript, other file and function": {files{"a.ts": "function f(x) { t(x) }"},
			files{"b.ts": "function g(x) { t(x) }"}, []string{"moved a"}},
		"TypeScript, other file": {files{"a.ts": "function f(x) { t(x) }"}, files{"b.ts": "function f(x) { t(x) }"}, []string{"moved a"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, test.before)
			w := open(t, root)
			rows := w.Expressions("")
			if len(rows) != 1 {
				t.Fatalf("rows = %+v", rows)
			}
			must(t, linkShown(w, rows[0].Var, engine.Keys{"a"}))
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

// An expression with another text can be the same one after a change, or not. It is offered
// only if the place speaks for it, and after all that have the same text.
func TestExpressionWithAnotherText(t *testing.T) {
	funcs := func(all ...string) string { // Pairs of a name and its statements.
		code := goHeader
		for i := 0; i < len(all); i += 2 {
			code += "func " + all[i] + "(x, y, z string) {\n\t" + all[i+1] + "\n}\n"
		}
		return code
	}
	for name, test := range map[string]struct {
		before, after string
		want          map[string][]string // By expression. The key that it had is its name.
	}{
		"each in its function": {
			funcs("f", `lokyn.L(x)`, "g", `lokyn.L(y)`), funcs("f", `lokyn.L(x + "1")`, "g", `lokyn.L(y + "1")`),
			map[string][]string{`x + "1"`: {"moved x"}, `y + "1"`: {"moved y"}},
		},
		"two in the function": {
			funcs("f", "lokyn.L(x)\n\tlokyn.L(y)"), funcs("f", `lokyn.L(z)`), map[string][]string{"z": {"moved x", "moved y"}},
		},
		"same text first, from another function": {
			funcs("f", `lokyn.L(x)`, "g", `lokyn.L(y)`), funcs("f", `lokyn.L(y)`), map[string][]string{"y": {"moved y", "moved x"}},
		},
		"another one to decide, other function": {
			funcs("f", `lokyn.L(x)`), funcs("g", `lokyn.L(y)`, "h", `lokyn.L(z)`), map[string][]string{"y": nil, "z": nil},
		},
		"another one gone, other function": {
			funcs("f", `lokyn.L(x)`, "g", `lokyn.L(y)`), funcs("h", `lokyn.L(z)`), map[string][]string{"z": nil},
		},
		"another one that is linked, other function": {
			funcs("f", `lokyn.L(x)`, "g", `lokyn.L(y)`), funcs("h", `lokyn.L(z)`, "g", `lokyn.L(y)`), map[string][]string{"z": {"moved x"}},
		},
		"the old one is still there": {
			funcs("f", `lokyn.L(x)`), funcs("f", "lokyn.L(x)\n\tlokyn.L(y)"), map[string][]string{"y": nil},
		},
	} {
		for _, closed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, closed: %v", name, closed), func(t *testing.T) {
				root := newProject(t, files{"a.go": test.before})
				decide(t, root, func(p *engine.Project, _ map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
					for _, v := range all {
						must(t, p.LinkVariable(v, all, engine.Keys{engine.Key(v.Expression)}))
					}
				})
				w := open(t, root)
				write(t, root, files{"a.go": test.after})
				if closed {
					w = open(t, root)
				} else {
					rescan(t, w)
				}
				inactive := len(w.InactiveLinks())
				for text, want := range test.want {
					d := expression(t, w, text)
					if d.Status != engine.VariableUnresolved || len(d.Keys) > 0 {
						t.Errorf("%s is %s with %q", text, d.Status, d.Keys)
					}
					requireSuggestions(t, d, want...)
				}
				if w.Dirty() || len(w.InactiveLinks()) != inactive {
					t.Error("something was decided")
				}
				for text, want := range test.want {
					d := expression(t, w, text)
					if len(want) != 1 || len(d.Suggestions) != 1 {
						continue
					}
					must(t, linkShown(w, d.Var, d.Suggestions[0].Keys))
					if inactive--; len(w.InactiveLinks()) != inactive {
						t.Errorf("the old list of %s is still there", text)
					}
				}
			})
		}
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
			must(t, linkShown(w, d.Var, d.Suggestions[0].Keys))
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

// Its text is the same, though. So it comes before those with another text, and after those
// that moved with this one.
func TestExpressionWithAnotherTextAndOldFormat(t *testing.T) {
	for name, test := range map[string]struct {
		before string
		want   []string
	}{
		"other text":      {source(`lokyn.L(x)`), []string{"old format old", "moved x"}},
		"both":            {goHeader + "func f(x, y string) {\n\tlokyn.L(x)\n}\nfunc g(y string) {\n\tlokyn.L(y)\n}\n", []string{"moved y", "old format old", "moved x"}},
		"no other at all": {source(calls("a")), []string{"old format old"}},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": test.before})
			decide(t, root, func(p *engine.Project, _ map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
				for _, v := range all {
					must(t, p.LinkVariable(v, all, engine.Keys{engine.Key(v.Expression)}))
				}
			})
			store(t, root, map[engine.Var]engine.Keys{"y": {"old"}})
			write(t, root, files{"a.go": source(`lokyn.L(y)`)})
			requireSuggestions(t, expression(t, open(t, root), "y"), test.want...)
		})
	}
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
	requireError(t, linkShown(w, d.Var, d.Suggestions[0].Keys), ErrKeyType)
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
		must(t, linkShown(w, row.Var, engine.Keys{"a"}))
	}
	write(t, root, code("g"))
	rescan(t, w)
	rows = w.Expressions("")
	must(t, linkShown(w, rows[0].Var, engine.Keys{"a"}))
	requireInactive(t, w, "[a]")
	must(t, linkShown(w, rows[1].Var, engine.Keys{"a"}))
	requireInactive(t, w)
}

func TestExpressionMovedIgnored(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`, `lokyn.L(y)`)})
	w := open(t, root)
	must(t, ignoreShown(w, expression(t, w, "x").Var))
	must(t, linkShown(w, expression(t, w, "y").Var, engine.Keys{"b"}))
	must(t, ignoreShown(w, expression(t, w, "y").Var))
	requireLink(t, w, "y", engine.VariableIgnored, "b")
	write(t, root, files{"a.go": inFunc("g", "lokyn.L(x)\n\tlokyn.L(y)")})
	rescan(t, w)
	requireSuggestions(t, expression(t, w, "x"), "moved ignored")
	requireSuggestions(t, expression(t, w, "y"), "moved ignored b")

	must(t, ignoreShown(w, expression(t, w, "x").Var))
	requireInactive(t, w, "[b] ignored")
	must(t, ignoreShown(w, expression(t, w, "y").Var)) // The keys would be lost.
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
	must(t, linkShown(w, expression(t, w, "x").Var, engine.Keys{"a"}))
	must(t, os.Remove(filepath.Join(root, "b.go")))
	rescan(t, w)
	requireInactive(t, w, "[a]")

	// The last good version of a broken file still counts.
	write(t, root, files{"a.go": "package"})
	rescan(t, w)
	d := expression(t, w, "x")
	must(t, linkShown(w, d.Var, engine.Keys{"b"}))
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
	requireError(t, linkShown(w, x, engine.Keys{"welcome", "items"}), ErrKeyType)
	requireError(t, linkShown(w, y, engine.Keys{"welcome"}), ErrKeyType)
	requireError(t, linkShown(w, "gone", engine.Keys{"welcome"}), ErrUnknownExpression)
	requireError(t, ignoreShown(w, "gone"), ErrUnknownExpression)
	requireError(t, resetShown(w, "gone"), ErrUnknownExpression)
	for _, keys := range []engine.Keys{nil, {""}, {"welcome", "welcome"}} {
		if linkShown(w, x, keys) == nil {
			t.Errorf("linked %q", keys)
		}
	}
	if w.CanUndo() || w.Dirty() || len(before.VarsKeysLink)+len(w.Project().VarsKeysLink) != 0 {
		t.Error("a refused link changed something")
	}

	must(t, linkShown(w, x, engine.Keys{"welcome", "wellcome"}))
	requireKeys(t, w, FilterNew, "used wellcome")
	must(t, linkShown(w, y, engine.Keys{"many"}))
	if !detail(t, w, "many").Plural {
		t.Error("a new key does not get the type of its expression")
	}
	requireError(t, linkShown(w, x, engine.Keys{"many"}), ErrKeyType)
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
	must(t, linkShown(w, d.Var, engine.Keys{"s", "p"}))
	requireLink(t, w, "x", engine.VariableLinked, "s", "p")
	if !expression(t, w, "x").Problem {
		t.Error("no problem once linked")
	}
	requireKeys(t, w, FilterUnused, "")
}

func TestExpressionProblemAfterATypeChange(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L(x)`), "tr/en.json": `{"a": "A"}`})
	v := expression(t, w, "x").Var
	must(t, linkShown(w, v, engine.Keys{"a"}))
	if expression(t, w, "x").Problem {
		t.Error("a problem without a conflict")
	}
	must(t, w.SetPlural("a", true))
	requireLink(t, w, "x", engine.VariableLinked, "a")
	if !expression(t, w, "x").Problem || !w.Expressions("")[0].Problem {
		t.Error("no problem after the key became plural")
	}
	must(t, ignoreShown(w, v))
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
	must(t, ignoreShown(w, expression(t, w, `x + "ignored"`).Var))
	must(t, linkShown(w, expression(t, w, `x + "Linked"`).Var, engine.Keys{"Some_Key"}))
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
	must(t, linkShown(w, expression(t, w, `x + "review"`).Var, engine.Keys{"r"}))
	requireLink(t, w, `x + "review"`, engine.VariableLinked, "r")
}

func TestExpressionEditsAreSteps(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
	w := open(t, root)
	before := snapshot(t, root)
	v := expression(t, w, "x").Var
	must(t, resetShown(w, v)) // Nothing to reset.
	if w.CanUndo() {
		t.Error("an edit without effect is a step")
	}
	keys := engine.Keys{"a"}
	for range 2 { // The second time has no effect.
		must(t, linkShown(w, v, keys))
	}
	keys[0] = "changed"
	for range 2 {
		must(t, ignoreShown(w, v))
	}
	must(t, resetShown(w, v))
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
	w.scan = func(context.Context) (engine.ScanResult, error) { return engine.ScanResult{}, errors.New("no access") }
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
				_ = linkShown(w, v, engine.Keys{engine.Key(fmt.Sprint(i))})
				_ = ignoreShown(w, v)
				w.Undo()
				_ = resetShown(w, v)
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

// With several candidates, one that has nothing but the text in common is not offered.
func TestExpressionMovedCandidates(t *testing.T) {
	for name, want := range map[string][]string{"two": {"moved b"}, "three": nil} {
		root := newProject(t, files{"a.go": inFunc("one", `lokyn.L(x)`), "b.go": inFunc("two", `lokyn.L(x)`)})
		w := open(t, root)
		for i, row := range w.Expressions("") {
			must(t, linkShown(w, row.Var, engine.Keys{engine.Key("ab"[i : i+1])}))
		}
		must(t, os.Remove(filepath.Join(root, "a.go")))
		must(t, os.Remove(filepath.Join(root, "b.go")))
		write(t, root, files{"c.go": inFunc(name, `lokyn.L(x)`)})
		rescan(t, w)
		requireSuggestions(t, expression(t, w, "x"), want...)
	}
}

// Code added above gives the ID of an expression to another one.
func TestExpressionChangedSinceShown(t *testing.T) {
	block := func(from string) string { return "{\n\tz := " + from + "\n\tlokyn.L(z)\n\t}" }
	root := newProject(t, files{"a.go": source(block("x"))})
	w := open(t, root)
	d := expression(t, w, "z")
	if d.Token == "" {
		t.Error("no token")
	}
	refused := func() {
		t.Helper()
		requireError(t, w.Link(d.Var, d.Token, engine.Keys{"a"}), ErrExpressionChanged)
		requireError(t, w.Ignore(d.Var, d.Token), ErrExpressionChanged)
		requireError(t, w.Reset(d.Var, d.Token), ErrExpressionChanged)
	}
	write(t, root, files{"a.go": source(block("y"), block("x"))})
	rescan(t, w)
	refused()
	if w.CanUndo() || w.Dirty() {
		t.Error("a refused decision changed something")
	}
	must(t, linkShown(w, d.Var, engine.Keys{"b"}))
	refused()
	if now, _ := w.Expression(d.Var); now.Status != engine.VariableLinked || !slices.Equal(now.Keys, engine.Keys{"b"}) {
		t.Errorf("detail = %+v", now)
	}

	// Code out of view, and moves by line only, change nothing for the user.
	d, _ = w.Expression(d.Var)
	write(t, root, files{"a.go": "// More.\n" + source(block("y"), block("x"))})
	rescan(t, w)
	must(t, w.Ignore(d.Var, d.Token))
	write(t, root, files{"a.go": source()})
	rescan(t, w)
	requireError(t, w.Link(d.Var, d.Token, engine.Keys{"a"}), ErrUnknownExpression)
	requireError(t, w.Reset(d.Var, d.Token), ErrUnknownExpression)
}

// While an expression is to review, its detail tells what was decided before.
func TestExpressionEarlierDecision(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`, `lokyn.L(y)`, `lokyn.L(z)`)})
	link(t, root, "x", "a")
	ignored := expression(t, open(t, root), "y").Var
	store(t, root, map[engine.Var]engine.Keys{ignored: {"b"}}, ignored)
	w := open(t, root)
	requireLink(t, w, "y", engine.VariableReview, "b")
	if d := expression(t, w, "y"); !d.Ignored || d.Recorded {
		t.Errorf("y: ignored %v, recorded %v", d.Ignored, d.Recorded)
	}
	if d := expression(t, w, "x"); d.Ignored || !d.Recorded {
		t.Errorf("x: ignored %v, recorded %v", d.Ignored, d.Recorded)
	}
	if d := expression(t, w, "z"); d.Ignored || d.Recorded {
		t.Errorf("z: ignored %v, recorded %v", d.Ignored, d.Recorded)
	}
	must(t, ignoreShown(w, ignored))
	write(t, root, files{"a.go": source(`if len(y) > 0 { lokyn.L(y) }`, `lokyn.L(y)`)})
	rescan(t, w)
	if d := expression(t, w, "y"); d.Status != engine.VariableReview || !d.Ignored || !d.Recorded {
		t.Errorf("y: %s, ignored %v, recorded %v", d.Status, d.Ignored, d.Recorded)
	}
}

func TestExpressionKeysThatOnlyLinksName(t *testing.T) {
	w := openFiles(t, files{
		"a.go":       source(`lokyn.L(x)`, `lokyn.L(y)`, `lokyn.L("literal")`, `lokyn.P(x+y, 2)`),
		"tr/en.json": `{"welcome": "W"}`,
	})
	x, y := expression(t, w, "x").Var, expression(t, w, "y").Var
	must(t, w.CreateKey("manual", false))
	must(t, linkShown(w, x, engine.Keys{"wellcome", "typed"}))
	must(t, w.SetText("typed", "en", FormOne, "T"))
	for _, v := range []engine.Var{x, y} {
		checks := w.CheckLinks(v, engine.Keys{"wellcome", "typed", "manual", "literal", "welcome"})
		if got := checks[0]; !got.WillBeCreated || !slices.Equal(got.Similar, []engine.Key{"welcome"}) || got.Conflict != "" {
			t.Errorf("check = %+v", got)
		}
		for _, got := range checks[1:] {
			if got.WillBeCreated || len(got.Similar) != 0 {
				t.Errorf("check = %+v", got)
			}
		}
	}
	if got := w.CheckLinks(y, engine.Keys{"wellcomes"})[0].Similar; !slices.Equal(got, []engine.Key{"welcome"}) {
		t.Errorf("similar = %q, want no key that only a link names", got)
	}
	sum := expression(t, w, "x + y").Var
	if got := w.CheckLinks(sum, engine.Keys{"wellcome"})[0]; !got.WillBeCreated || got.Conflict == "" {
		t.Errorf("check = %+v, want a conflict with the other expression", got)
	}
	// One that was removed will be created again.
	must(t, ignoreShown(w, sum))
	must(t, linkShown(w, y, engine.Keys{"literal"}))
	must(t, w.RemoveUnused([]engine.Key{"welcome"}))
	if got := w.CheckLinks(y, engine.Keys{"welcome"})[0]; !got.WillBeCreated {
		t.Errorf("check = %+v", got)
	}
}

// The order of the uses does not decide which expression has the wrong type.
func TestExpressionsThatDisagreeOnAKey(t *testing.T) {
	for _, code := range []string{source(`lokyn.P(x, 2)`, `lokyn.L(y)`), source(`lokyn.L(y)`, `lokyn.P(x, 2)`)} {
		root := newProject(t, files{"a.go": source(`lokyn.L(x)`, `lokyn.L(y)`)})
		link(t, root, "x", "k")
		link(t, root, "y", "k")
		w := open(t, root)
		write(t, root, files{"a.go": code})
		rescan(t, w)
		for _, text := range []string{"x", "y"} {
			d := expression(t, w, text)
			if !d.Problem || len(d.Keys) != 1 {
				t.Errorf("%s = %+v, want a problem", text, d)
			}
			if got := w.CheckLinks(d.Var, d.Keys)[0]; got.Conflict == "" {
				t.Errorf("%s: check = %+v, want a conflict", text, got)
			}
			requireError(t, linkShown(w, d.Var, d.Keys), ErrKeyType)
		}
		// Picking a type settles it, even the one that the key seems to have.
		for _, isPlural := range []bool{detail(t, w, "k").Plural, !detail(t, w, "k").Plural} {
			must(t, w.SetPlural("k", isPlural))
			if x, y := expression(t, w, "x").Problem, expression(t, w, "y").Problem; x == isPlural || y != isPlural {
				t.Errorf("plural %v: problem of x %v, of y %v", isPlural, x, y)
			}
		}
	}
}

// Redo does not drop an entry that may be for other expressions by now.
func TestExpressionRedoKeepsEntries(t *testing.T) {
	const old, gone = engine.Var("x"), engine.Var(`["b.go","h","x"]`)
	for name, test := range map[string]struct {
		change files
		kept   []engine.Var
	}{
		"nothing new":              {files{}, nil},
		"another expression":       {files{"c.go": inFunc("g", `lokyn.L(x)`)}, []engine.Var{old}},
		"incomplete scan":          {files{"c.go": "package"}, []engine.Var{old, gone}},
		"moved expression is back": {files{"b.go": inFunc("h", `lokyn.L(x)`)}, []engine.Var{old, gone}},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
			store(t, root, map[engine.Var]engine.Keys{old: {"o"}, gone: {"a"}})
			w := open(t, root)
			v := expression(t, w, "x").Var
			must(t, linkShown(w, v, engine.Keys{"a"}))
			must(t, w.CreateKey("later", false))
			if p := w.Project(); len(p.VarsKeysLink) != 1 {
				t.Fatalf("links = %v", p.VarsKeysLink)
			}
			w.Undo()
			w.Undo()
			write(t, root, test.change)
			rescan(t, w)
			check := func() {
				t.Helper()
				want := map[engine.Var]engine.Keys{v: {"a"}}
				for _, kept := range test.kept {
					want[kept] = map[engine.Var]engine.Keys{old: {"o"}, gone: {"a"}}[kept]
				}
				if got := w.Project().VarsKeysLink; !maps.EqualFunc(got, want, slices.Equal) {
					t.Errorf("links = %v, want %v", got, want)
				}
			}
			must(t, w.Redo())
			check()
			must(t, w.Redo()) // The steps after it do not drop them either.
			check()
			w.Undo()
			check()
			w.Undo()
			if got := w.Project().VarsKeysLink; len(got) != 2 || w.Dirty() {
				t.Errorf("links = %v, dirty %v after undoing everything", got, w.Dirty())
			}
		})
	}
}

// The fingerprint does not tell everything apart that the user sees (TestStatusKnownLimits
// in engine). A decision is about what they saw.
func TestExpressionTokenCoversWhatIsShown(t *testing.T) {
	loop := func(call string) string { return "for _, s := range a {\n\t\t" + call + "()\n\t\tlokyn.L(s)\n\t}" }
	field := func(more string) string {
		return "if x != \"\" {\n\t\tvar m T\n\t\tm.text = \"first\"\n" + more + "\t\tlokyn.L(m.text)\n\t}"
	}
	for name, c := range map[string]struct {
		before, after string
		same          bool
	}{
		"twins change places": {source(loop("alpha"), "x()", "x()", "x()", loop("beta")), source(loop("beta"), "x()", "x()", "x()", loop("alpha")), false},
		"another value":       {source(field("")), source(field("\t\tif y { m.text = \"third\" }\n")), false},
		"another line nearby": {source(loop("alpha")), source(loop("gamma")), false},
		"only moved":          {source(loop("alpha")), "// More.\n\n" + source(loop("alpha")), true},
		"change further away": {source(loop("alpha"), "x()", "x()", "x()", "x()"), source(loop("alpha"), "x()", "x()", "x()", "y()"), true},
		"singular to plural":  {source("lokyn.L(x)"), source("lokyn.P(x, 2)"), false},
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": c.before})
			w := open(t, root)
			v := w.Expressions("")[0].Var
			d, _ := w.Expression(v)
			write(t, root, files{"a.go": c.after})
			rescan(t, w)
			decisions := map[string]func() error{
				"link":   func() error { return w.Link(v, d.Token, engine.Keys{"a"}) },
				"ignore": func() error { return w.Ignore(v, d.Token) },
				"reset":  func() error { return w.Reset(v, d.Token) },
			}
			if c.same {
				must(t, decisions["link"]())
				return
			}
			for name, decide := range decisions {
				if err := decide(); !errors.Is(err, ErrExpressionChanged) {
					t.Errorf("%s: %v", name, err)
				}
			}
			if w.CanUndo() || w.Dirty() {
				t.Error("a refused decision changed something")
			}
			if now, _ := w.Expression(v); now.Code == d.Code {
				t.Error("the code counts as the same")
			}
		})
	}
}

// The stored list and the status are on screen too.
func TestExpressionTokenCoversTheDecision(t *testing.T) {
	w := open(t, newProject(t, files{"a.go": source("lokyn.L(x)")}))
	first := expression(t, w, "x")
	must(t, w.Link(first.Var, first.Token, engine.Keys{"a"}))
	linked := expression(t, w, "x")
	requireError(t, w.Ignore(first.Var, first.Token), ErrExpressionChanged)
	must(t, w.Ignore(first.Var, linked.Token))
	requireError(t, w.Reset(first.Var, linked.Token), ErrExpressionChanged)
	requireLink(t, w, "x", engine.VariableIgnored, "a")
	if now := expression(t, w, "x"); now.Code != first.Code {
		t.Error("the code counts as changed")
	}
	w.Undo()
	must(t, w.Reset(first.Var, linked.Token)) // It is on screen as it was then.

	// The project file still gets the plain fingerprint, which the CLI knows.
	must(t, linkShown(w, first.Var, engine.Keys{"a"}))
	found, _ := w.expression(first.Var)
	if got, want := w.current.links.fingerprints[first.Var], engine.Fingerprint(found, w.found.Vars); got != want {
		t.Errorf("stored %q, want %q", got, want)
	}
}
