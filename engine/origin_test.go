package engine

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// originOf returns the origin of the last expression in source.
func originOf(t *testing.T, name, source string) []string {
	t.Helper()
	var last Location
	for _, variable := range scanVars(t, name, source) {
		for _, use := range variable.Uses {
			if use.Line > last.Line || use.Line == last.Line && use.Column > last.Column {
				last = use
			}
		}
	}
	if last.Line == 0 {
		t.Fatalf("no expression in:\n%s", source)
	}
	return last.Origin
}

func requireOrigin(t *testing.T, name, source string, want ...string) {
	t.Helper()
	if got := originOf(t, name, source); !slices.Equal(got, want) {
		t.Errorf("origin = %q, want %q in:\n%s", got, want, source)
	}
}

func requireSameOrigin(t *testing.T, name string, sources ...string) {
	t.Helper()
	first := originOf(t, name, sources[0])
	if len(first) == 0 {
		t.Errorf("no origin in:\n%s", sources[0])
	}
	for _, source := range sources[1:] {
		if got := originOf(t, name, source); !slices.Equal(got, first) {
			t.Errorf("origin = %q, want %q in:\n%s", got, first, source)
		}
	}
}

func TestGoOrigin(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"func f() { s := x(); lokyn.L(s) }", []string{"s := x()"}},
		{"func f() { var s string; if a { s = x() } else { s += y() }; lokyn.L(s) }", []string{"s string; s = x(); s += y()"}},
		{"func f() { s, err := x(); g(err); lokyn.L(s) }", []string{"s, err := x()"}},
		{"func f() { s := x(); { s := y(); g(s) }; lokyn.L(s) }", []string{"s := x()"}},
		{"func f() { s := x(func() int { return 1 }); lokyn.L(s) }", []string{"s := x(func() int { })"}},
		{"func f() { for _, s := range a { g(); lokyn.L(s) } }", []string{"for _, s := range a"}},
		{"func f(a, s string) { lokyn.L(s) }", []string{"s string"}},
		{"func f() { id := x(); user := y(); lokyn.L(labels[id] + user.Status) }\nvar labels = map[int]string{1: \"a\"}\ntype u struct { Status string }",
			[]string{`labels = map[int]string{1: "a"}`, "id := x()", "user := y()"}},
		{"var s = x()\nfunc g() { s = y() }\nfunc f() { lokyn.L(s) }", []string{"s = x()"}},
		{"func f() { lokyn.L(x()) }", nil},
		// The variables that the value is made from, each once.
		{"func f(p int) { r := a(p); m := b(r, p); lokyn.L(m) }", []string{"m := b(r, p)", "r := a(p)", "p int"}},
		{"func f() { for _, r := range c(q) { m := b(r); lokyn.L(m) } }", []string{"m := b(r)", "for _, r := range c(q)"}},
		{"func f() { q := x(); r := a(q); q = r; m := b(q); lokyn.L(m) }", []string{"m := b(q)", "q := x(); q = r", "r := a(q)"}},
		{"var g = h(k)\nvar k = 1\nfunc f() { m := b(g); lokyn.L(m) }", []string{"m := b(g)", "g = h(k)"}},
		{"func f() { x, y := a(), b(); s := \"\"; s = s + x; s += y; lokyn.L(s) }",
			[]string{`s := ""; s = s + x; s += y`, "x, y := a(), b()", "x, y := a(), b()"}},
		{"func f() { x, y := a(), b(q); m := x; lokyn.L(m) }", []string{"m := x", "x, y := a(), b(q)"}},
		{"func f() { r := a(); m := func() string { return r }(); lokyn.L(m) }", []string{"m := func() string { }()"}},
		// Of a variable on the way, only what it can hold there.
		{"func f() { a, err := x(); err = y(); m := g(err); lokyn.L(m); err = z() }", []string{"m := g(err)", "err = y()"}},
		{"func f() { r := a(); if c { r = b() } else { r = d() }; m := g(r); lokyn.L(m) }",
			[]string{"m := g(r)", "r := a(); r = b(); r = d()"}},
		{"func f() { r := a(); if c { r = b() } else { m := g(r); lokyn.L(m) } }", []string{"m := g(r)", "r := a(); r = b()"}},
		// The first round of a loop comes before its post statement.
		{"func f() { r := a(); for ; c; r = b() { m := g(r); lokyn.L(m) } }", []string{"m := g(r)", "r := a(); r = b()"}},
		{"func f() { err := x(); if err = y(); err != nil { }; m := g(err); lokyn.L(m) }", []string{"m := g(err)", "err = y()"}},
	} {
		requireOrigin(t, "a.go", goHeader+tc.source+"\n", tc.want...)
	}
	requireSameOrigin(t, "a.go",
		goHeader+"func f() { s := x(1, func() { g() }); lokyn.L(s) }\n",
		goHeader+"\n// Why.\nfunc f() {\n\tother := 1\n\ts := x( // here\n\t\t1,\n\t\tfunc() {\n\t\t\th()\n\t\t},\n\t)\n\tg(other)\n\tlokyn.L(s)\n}\n")
}

func TestTSOrigin(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"const s = x(); t(s);", []string{"const s = x()"}},
		{"export const s: string = x(); t(s);", []string{"const s: string = x()"}},
		{"function f() { t(s); }\nconst s = x();", []string{"const s = x()"}},
		{"let s; if (a) { s = x(); } else { s ??= y(); } t(s);", []string{"let s; s = x(); s?? = y()"}},
		{"let s; if (a) s = x(); t(s === y ? s : z);", []string{"let s; s = x()"}},
		{"const s = x(); { const s = y(); g(s); } t(s);", []string{"const s = x()"}},
		{"const s = x(); { const s = y(); t(s); }", []string{"const s = y()"}},
		{"const a = 1, s = x(a, 2), b = 3; t(s);", []string{"const s = x(a, 2)", "const a = 1"}},
		{"const s = new Map<A, B, C>(x); t(s);", []string{"const s = new Map<A, B, C> (x)"}},
		{"const { a, b: s = { c: 1 }, ...d } = x(); t(s);", []string{"const {a, b: s = {c: 1},...d} = x()"}},
		{"const [a, [s]] = x(); t(s);", []string{"const [a, [s]] = x()"}},
		{"const { s: a } = x(); t(s);", nil},
		{"const p: readonly { a: string }[] = x(); t(p);", []string{"const p: readonly {a: string}[] = x()"}},
		{"for (const s of a) { g(); t(s); }", []string{"const s of a"}},
		{"for (const s of a) t(s);", []string{"const s of a"}},
		{"const s = x(); for (const s of a) g(s); t(s);", []string{"const s = x()"}},
		{"const s = x(() => { const s = 1; return s; }); t(s);", []string{"const s = x(() => {})"}},
		// Parameters hide outer declarations; the context shows them.
		{"const s = x(); a.map((s) => t(s));", nil},
		{"const s = x(); a.map(s => { t(s); });", nil},
		{"const s = x(); function f({ s }: P): string { t(s); }", nil},
		{"const s = x(); try { g(); } catch (s) { t(s); }", nil},
		{"const s = x(); a.map((s) => g(s), t(s));", []string{"const s = x()"}},
		{"const s = x(); if (s) { t(s); }", []string{"const s = x()"}},
		{"const s = x(); switch (s) { case 'a': t(s); }", []string{"const s = x()"}},
		{"const s = x(); f(g(s), e => { t(s); });", []string{"const s = x()"}},
		{"switch (v) { case 'a': { const s = x(); g(s); } case 'b': const s = y(); t(s); }", []string{"const s = y()"}},
		{"function f(s) { s = x(); t(s); }", []string{"s = x()"}},
		// Every identifier counts, but not the names of properties.
		{"const id = x(); const labels = { a: 'b' }; const user = y(); const Status = 1; t(labels[id] + user.Status);",
			[]string{`const labels = {a: "b"}`, "const id = x()", "const user = y()"}},
		{"const s = x(); const n = 's'; t(`n.${s}.n`);", []string{"const s = x()"}},
		{"t(s);", nil},
		{"const r = a(); const s = b(r, r); t(s);", []string{"const s = b(r, r)", "const r = a()"}},
		{"function f(p) { const r = a(p); const s = b(r); t(s); }", []string{"const s = b(r)", "const r = a(p)"}},
		{"const q = x(); for (const r of q) { const s = b(r); t(s); }", []string{"const s = b(r)", "const r of q"}},
		{"function f() { const s = b(r); t(s); }\nconst r = a();", []string{"const s = b(r)", "const r = a()"}},
		{"const x = a(); let s = ''; s = s + x; s += y; t(s);", []string{`let s = ""; s = s + x; s += y`, "const x = a()"}},
		{"let r = a(); r = b(); const s = c(r); t(s); r = d();", []string{"const s = c(r)", "r = b()"}},
		{"let r = a(); if (x) r = b(); const s = c(r); t(s);", []string{"const s = c(r)", "let r = a(); r = b()"}},
		{"let r = a(); if (x) { r = b(); } else { const s = c(r); t(s); }", []string{"const s = c(r)", "let r = a(); r = b()"}},
		{"const r = a(); const s = { r: 1, u: v ? r : 2 }; t(s);", []string{"const s = {r: 1, u: v? r: 2}", "const r = a()"}},
		{"const r = a(); const s = { r: 1 }; t(s.x);", []string{"const s = {r: 1}"}},
	} {
		requireOrigin(t, "a.ts", tc.source, tc.want...)
	}
	requireOrigin(t, "a.tsx", "const s = x(); const v = <p id={g(s)}>it's {a.map((b) => <b>{t(s)}</b>)}</p>;", "const s = x()")
	requireSameOrigin(t, "a.ts",
		"function f() { const s = x('a', 1); t(s); }",
		"// Why.\nfunction f() {\n  const other = 1\n  const s = x( // here\n    \"a\",\n    1,\n  )\n  if (other) { g() }\n  t(s)\n}\n")
}

// A long value, such as a table of labels, is cut but every change counts.
func TestLongOrigin(t *testing.T) {
	long := strings.Repeat("a, ", 2000)
	for name, source := range map[string]string{
		"a.go": goHeader + "func f() { s := x(" + long + "1); lokyn.L(s) }\n",
		"a.ts": "const s = x(" + long + "1); t(s);",
	} {
		a, b := originOf(t, name, source), originOf(t, name, strings.Replace(source, "1);", "2);", 1))
		if len(a) != 1 || len(a[0]) > 1000 || slices.Equal(a, b) {
			t.Errorf("%s: origins %q and %q", name, a, b)
		}
	}
}

func TestTSOriginTimeIsNotQuadratic(t *testing.T) {
	const count = 5_000
	for _, fragment := range []string{
		"let s = 1; ", "s = 1; ", "f(() => {}, ", "(a) => ", "for (const a of b) ",
		"const {a: [", "const a = b < c, ", "{ let s; ", "case a: let s; ", "a = ", "let a = f(a); t(a); ", "a = f(a); if (b) a = c; ", "{ let a = f(a, b); let b = a; ",
	} {
		source := []byte("let s; " + strings.Repeat(fragment, count) + "; t(s);")
		var keys DiscoveredKeys
		var vars DiscoveredVars
		start := time.Now()
		discoverTypeScript(&keys, &vars, "a.tsx", source)
		// Linear work takes milliseconds, quadratic work many seconds.
		if took := time.Since(start); took > 3*time.Second {
			t.Errorf("%q repeated took %v", fragment, took)
		}
	}
}
