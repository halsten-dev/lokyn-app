package engine

import (
	"slices"
	"testing"
)

// contextOf returns the context of the only use of the expression x.
func contextOf(t *testing.T, name, source string) []string {
	t.Helper()
	result := scanSources(t, map[string]string{name: source})
	var uses []Location
	for _, variable := range result.Vars {
		if variable.Expression == "x" {
			uses = append(uses, variable.Uses...)
		}
	}
	if len(uses) != 1 {
		t.Fatalf("uses of x = %+v in:\n%s", uses, source)
	}
	return uses[0].Context
}

func requireContext(t *testing.T, name, source string, want ...string) {
	t.Helper()
	if got := contextOf(t, name, source); !slices.Equal(got, want) {
		t.Errorf("context = %q, want %q in:\n%s", got, want, source)
	}
}

func requireSameContext(t *testing.T, name string, sources ...string) {
	t.Helper()
	first := contextOf(t, name, sources[0])
	for _, source := range sources[1:] {
		if got := contextOf(t, name, source); !slices.Equal(got, first) {
			t.Errorf("context = %q, want %q in:\n%s", got, first, source)
		}
	}
}

func TestGoContext(t *testing.T) {
	const use = "lokyn.L(x)"
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"var x string\nvar y = " + use, nil},
		{"func f(x string) { " + use + " }", []string{"f"}},
		{"func (t *T) Render(x string) { " + use + " }", []string{"(*T).Render"}},
		{"func (T) Render(x string) { " + use + " }", []string{"T.Render"}},
		{"func (t *T[K]) Render(x string) { " + use + " }", []string{"(*T[K]).Render"}},
		{"func f() { for _, x := range a { " + use + " } }", []string{"f", "for _, x := range a"}},
		{"func f() { for i := 0; i < n; i++ { " + use + " } }", []string{"f", "for i := 0; i < n; i++"}},
		{"func f() { for { " + use + " } }", []string{"f", "for"}},
		{"func f() { if ok { " + use + " } }", []string{"f", "if ok"}},
		{"func f() { if v := g(); v { " + use + " } }", []string{"f", "if v := g(); v"}},
		{"func f() { if ok { } else { " + use + " } }", []string{"f", "else of if ok"}},
		{"func f() { if ok { } else if no { " + use + " } }", []string{"f", "else of if ok", "if no"}},
		{"func f() { if ok { } else if no { } else { " + use + " } }", []string{"f", "else of if ok", "else of if no"}},
		{"func f() { if x := a[0]; " + use + " != \"\" { } }", []string{"f", "if x := a[0]; lokyn.L(x) != \"\""}},
		{"func f() { switch v { case \"x\", \"y\": " + use + " } }", []string{"f", "switch v", `case "x", "y"`}},
		{"func f() { switch v { default: " + use + " } }", []string{"f", "switch v", "default"}},
		{"func f() { switch v := v.(type) { case int: " + use + " } }", []string{"f", "switch v := v.(type)", "case int"}},
		{"func f() { select { case x := <-c: " + use + " } }", []string{"f", "select", "case x := <-c"}},
		{"func f() { go func() { " + use + " }() }", []string{"f", "func literal"}},
		{"func f() { go func(x string) { " + use + " }(a) }", []string{"f", "func literal in func(x string) { }(a)"}},
		{"func f() { each(a, func(x string) { " + use + " }) }", []string{"f", "func literal in each(a, func(x string) { })"}},
		{"func f() { run(&Task{Do: func() { " + use + " }}) }", []string{"f", "func literal for Do in run(&Task{Do: func() { }})"}},
		{"func f() { t.show = func() { " + use + " } }", []string{"f", "func literal assigned to t.show"}},
		{"func f() { a, b := g, func() { " + use + " } }", []string{"f", "func literal assigned to b"}},
		{"var show = func(x string) { " + use + " }", []string{"func literal assigned to show"}},
		{"func f() { { " + use + " } }", []string{"f", "block"}},
		{"func f() { for range []T{} { " + use + " } }", []string{"f", "for range []T{}"}},
	} {
		requireContext(t, "a.go", goHeader+tc.source+"\n", tc.want...)
	}
}

func TestGoContextIsStable(t *testing.T) {
	requireSameContext(t, "a.go",
		goHeader+"func f() { for _, x := range pick(a, func(v int) bool { return true }, []int{1, 2}) { if a && b { lokyn.L(x) } } }\n",
		goHeader+`
// A comment.
func f() {
	other()
	for _, x := range pick( // why
		a,
		func(v int) bool {
			log(v)
			return false
		},
		[]int{
			1,
			2,
		},
	) {
		before()
		if a &&
			b {
			/* here */
			lokyn.L(x)
			after()
		}
	}
}
`)
}

func TestGoContextTellsBlocksApart(t *testing.T) {
	for _, pair := range [][2]string{
		{"each(a, func(x string) { lokyn.L(x) })", "each(b, func(x string) { lokyn.L(x) })"},
		{"g := func(x string) { lokyn.L(x) }; g(\"\")", "h := func(x string) { lokyn.L(x) }; h(\"\")"},
		{"if a { } else { lokyn.L(x) }", "if b { } else { lokyn.L(x) }"},
		{"if a { } else if c { lokyn.L(x) }", "if b { } else if c { lokyn.L(x) }"},
	} {
		source := goHeader + "func f() { "
		if a, b := contextOf(t, "a.go", source+pair[0]+" }"), contextOf(t, "a.go", source+pair[1]+" }"); slices.Equal(a, b) {
			t.Errorf("same context %q for:\n%s\n%s", a, pair[0], pair[1])
		}
	}
}

func TestGoLiteralContextIsStable(t *testing.T) {
	requireSameContext(t, "a.go",
		goHeader+"func f() { each(a, func() { g() }, func(x string) { lokyn.L(x) }) }\n",
		goHeader+`func f() {
	each(
		a, // why
		func() {
			h()
		},
		func(x string) {
			if a {
				g()
			}
			lokyn.L(x)
		},
	)
}
`)
}

func TestTSContext(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   []string
	}{
		{"t(x);", nil},
		{"const y = 1; function f(x: string): string { return t(x); }", []string{"function f(x: string): string"}},
		{"function f() { for (const x of a) { t(x) } }", []string{"function f()", "for (const x of a)"}},
		{"if (ok) { a(); } else { t(x); }", []string{"if (ok) else"}},
		{"if (ok) { t(x); } else { a(); }", []string{"if (ok)"}},
		{"if (ok) { a(); } else if (no) { t(x); }", []string{"if (ok) else if (no)"}},
		{"if (a) { b(); } else if (c) { d(); } else { t(x); }", []string{"if (a) else if (c) else"}},
		{"if (a) b(); else { t(x); }", []string{"if (a) else"}},
		{"if (a) return\nelse { t(x); }", []string{"if (a) else"}},
		{"if (a) { if (b) { c(); } } else { t(x); }", []string{"if (a) else"}},
		{"if (a) { b(); } const o = { else: { c: t(x) } };", []string{"const o =", "else:"}},
		{"switch (v) { case \"a\": { t(x); } }", []string{"switch (v)", "case \"a\":", ""}},
		{"switch (v) { case 'a': case 'b': f(); t(x); }", []string{"switch (v)", "case \"a\": case \"b\":"}},
		{"switch (v) { case 'a': f(); default: t(x); } ", []string{"switch (v)", "default:"}},
		{"switch (v) { case a ? b : c: t(x); }", []string{"switch (v)", "case a?: c:"}},
		{"switch (v) { case 'a': f(); } if (c) { t(x); }", []string{"if (c)"}},
		{"for (const x of a) if (x) t(x);", []string{"for (const x of a) if (x)"}},
		{"if (a) b(); else t(x);", []string{"if (a) else"}},
		{"const y = f(a && b, t(x));", nil},
		{"const y = f(a && b) + t(x);", nil},
		{"const y = f(a && t(x));", []string{"const y = f(a &&"}},
		{"const y = a ? b : c ? d : t(x);", []string{"const y = a?: c?:"}},
		{"const y = a?.b[t(x)];", nil},
		{"function f() { return ({ a }, b) => { t(x); }; }", []string{"function f()", "return ({a}, b) =>"}},
		{"const f = (a) => (b): string => { t(x); };", []string{"const f = (a) => (b): (string) =>"}},
		{"a.forEach((x) => { t(x); });", []string{"a.forEach((x) =>"}},
		{"b(); { t(x); }", []string{""}},
		{"const y = a.map((x) => t(x));", []string{"const y = a.map((x) =>"}},
		{"a.map((x) => x); t(x);", nil},
		// Braces and semicolons that are not code.
		{"if (a === \"};{\") { t(x); }", []string{"if (a === \"};{\")"}},
		{"if (a === `};{${b}};{`) { t(x); }", []string{"if (a === `};{${b}};{`)"}},
		{"if (/[{};]/.test(a)) { t(x); }", []string{"if (/[{};]/.test(a))"}},
		{"if (a /* ;{ */) { // }\n t(x); }", []string{"if (a)"}},
		// Braces and semicolons inside a header do not start it over.
		{"function Row({ id }: Props) { t(x); }", []string{"function Row({id}: Props)"}},
		{"function f(): { a: string } { t(x); }", []string{"function f(): {a: string}"}},
		{"const v: readonly { a: string }[] = f((x) => { t(x); });", []string{"const v: readonly {a: string}[] = f((x) =>"}},
		{"const s = `${a.map((x) => { return t(x); })}`;", []string{"const s = `${a.map((x) =>"}},
	} {
		requireContext(t, "a.ts", tc.source, tc.want...)
	}
	requireContext(t, "a.tsx", "const v = <p>it's }; {t(x)}</p>;", "const v = <p>")
	requireContext(t, "a.tsx", "const v = <For each={a}>{(x) => <li>{t(x)}</li>}</For>;", "const v = <For each={a}>", "(x) => <li>")
}

func TestTSContextTellsBlocksApart(t *testing.T) {
	for _, pair := range [][2]string{
		{"for (const x of a) { t(x); }", "for (const x of b) { t(x); }"},
		{"for (let i = 0; i < a.length; i++) { t(x); }", "for (let i = 0; i < b.length; i++) { t(x); }"},
		{"for (const x of get({ k: a })) { t(x); }", "for (const x of get({ k: b })) { t(x); }"},
		{"switch (v) { case 'a': return t(x); case 'b': return 1; }", "switch (v) { case 'a': return 1; case 'b': return t(x); }"},
		{"switch (v) { case 'a': f(); if (c) { t(x); } }", "switch (v) { case 'b': f(); if (c) { t(x); } }"},
		{"switch (v) { case 'a': case 'b': t(x); }", "switch (v) { case 'b': t(x); }"},
		{"for (const x of a) t(x);", "for (const x of b) t(x);"},
		{"if (a) t(x);", "if (b) t(x);"},
		{"while (a) t(x);", "while (b) t(x);"},
		{"if (a) return t(x); else return 1;", "if (a) return 1; else return t(x);"},
		{"const v = <p>{a && t(x)}</p>;", "const v = <p>{b && t(x)}</p>;"},
		{"const v = a || t(x);", "const v = b || t(x);"},
		{"const v = a ?? t(x);", "const v = b ?? t(x);"},
		{"const v = a ? t(x) : 1;", "const v = b ? t(x) : 1;"},
		{"const v = a ? t(x) : 1;", "const v = a ? 1 : t(x);"},
		{"const v = <p>{a ? t(x) : 1}</p>;", "const v = <p>{a ? 1 : t(x)}</p>;"},
		{"const v = a ? () => { c(); } : () => { t(x); };", "const v = b ? () => { c(); } : () => { t(x); };"},
		{"[{ k: a }, { k: c }].map((x) => { t(x); });", "[{ k: b }, { k: c }].map((x) => { t(x); });"},
		{"(c ? a : d).map((x) => { t(x); });", "(c ? b : d).map((x) => { t(x); });"},
		{"if (a) { c(); } else { t(x); }", "if (b) { c(); } else { t(x); }"},
		{"if (a) { c(); } else if (d) { t(x); }", "if (b) { c(); } else if (d) { t(x); }"},
		{"a.forEach((x) => { t(x); });", "b.forEach((x) => { t(x); });"},
		{"const v = <ul>{a.map((x) => t(x))}</ul>;", "const v = <ul>{b.map((x) => t(x))}</ul>;"},
		{"const v = <ul>{a.map((x) => <li>{t(x)}</li>)}</ul>;", "const v = <ul>{b.map((x) => <li>{t(x)}</li>)}</ul>;"},
		{"const v = <For each={a}>{(x) => <li>{t(x)}</li>}</For>;", "const v = <For each={b}>{(x) => <li>{t(x)}</li>}</For>;"},
		{"const v = <Show when={a}><p>{t(x)}</p></Show>;", "const v = <Show when={b}><p>{t(x)}</p></Show>;"},
	} {
		if a, b := contextOf(t, "a.tsx", pair[0]), contextOf(t, "a.tsx", pair[1]); slices.Equal(a, b) {
			t.Errorf("same context %q for:\n%s\n%s", a, pair[0], pair[1])
		}
	}
}

func TestTSContextIsStable(t *testing.T) {
	// Formatting, comments and statements of the enclosing bodies.
	requireSameContext(t, "a.ts",
		"function f(a: string, b: string) { if (a === 'q' && !b) { t(x); } }",
		"\n\nfunction f(\n  a: string, // first\n  b: string,\n)\n{\n  g({ a: 1 });\n  if(a===\"q\"&&! b){\n    /* { */ h();\n    t(x);\n  }\n}\n")
	// Without semicolons, statements still end at the line's end.
	requireSameContext(t, "a.ts",
		"function f() {\n  if (a) {\n    t(x)\n  }\n}\n",
		"const z = { a: 1 }\nfunction f() {\n  const b = g()\n  const c = [1]\n  const d = 'e'\n  if (a) {\n    const h = b\n    t(x)\n  }\n}\n")
	requireSameContext(t, "a.ts", "if (a) { t(x); }", "f()!\nn++\nif (a) { t(x); }")
	// A line break inside a statement does not end it.
	requireSameContext(t, "a.ts",
		"class A extends B implements C { f() { if (a) return g(() => { t(x); }); } }",
		"class A\n  extends B\n  implements C {\n  f() {\n    if (a)\n      return g(() => {\n        t(x);\n      });\n  }\n}\n")
	// The other branches' bodies, with and without semicolons.
	requireSameContext(t, "a.ts",
		"if (a) { b(); } else if (c) { d(); } else { t(x); }",
		"if (a) {\n  if (e) { f() } else { g() }\n}\n// else\nelse if (c)\n  h()\nelse {\n  i()\n  t(x)\n}\n")
	// Statements of a case, with and without semicolons.
	requireSameContext(t, "a.ts",
		"switch (v) { case 'a': if (c) { t(x); } }",
		"switch (v) { case 'a': f(); if (c) { t(x); } }",
		"switch (v) {\n  case 'z':\n    return\n  case 'a':\n    f()\n    if (c) {\n      t(x)\n    }\n}")
	// The other branch of a condition.
	requireSameContext(t, "a.ts", "const v = a ? 1 : t(x);", "const v = a ? { b: f(2, () => { g(); }) } : t(x);")
	// What Prettier rewrites: parentheses, commas and quotes.
	requireSameContext(t, "a.tsx",
		"function f() { return <ul>{t(x)}</ul>; }",
		"function f() {\n  return (\n    <ul>\n      {t(x)}\n    </ul>\n  );\n}")
	requireSameContext(t, "a.tsx",
		"const v = <ul>{a.map((x) => <li>{t(x)}</li>)}</ul>;",
		"const v = (\n  <ul>\n    {a.map(x => (\n      <li>{t(x)}</li>\n    ))}\n  </ul>\n);")
	requireSameContext(t, "a.tsx",
		"const v = <p>{a && <b>{t(x)}</b>}{c ? <i /> : <u />}</p>;",
		"const v = <p>{a && (\n  <b>{t(x)}</b>\n)}{c ? (<i />) : (<u />)}</p>;")
	requireSameContext(t, "a.ts", "a.map(x => t(x));", "a.map((x) => t(x));", "a.map((x,) => t(x));")
	requireSameContext(t, "a.ts", "a.map(async x => { t(x); });", "a.map(async (x) => { t(x); });")
	requireSameContext(t, "a.ts",
		"if (f('it\\'s', 'say \"hi\"', { 'a': 1 }, [1, 2])) { t(x); }",
		"if (\n  f(\n    \"it's\",\n    \"say \\\"hi\\\"\",\n    {\n      a: 1,\n    },\n    [\n      1,\n      2,\n    ],\n  )\n) {\n  t(x);\n}")
	requireSameContext(t, "a.ts",
		"function f(v: A | B, o: { a: string, b: C }): Map<A, B> { t(x); }",
		"function f(\n  v:\n    | A\n    | B,\n  o: {\n    a: string;\n    b: C;\n  },\n): Map<\n  A,\n  B,\n> {\n  t(x);\n}")
	requireSameContext(t, "a.tsx", "const v = <p id={'a'}>{t(x)}</p>;", "const v = <p id=\"a\">{t(x)}</p>;")
	requireSameContext(t, "a.ts",
		"function f(p: { a: () => void; b: Map<C, D>; c: E }) { t(x); }",
		"function f(p: {\n  a: () => void\n  b: Map<C, D>\n  c: E\n}) {\n  t(x)\n}")
	requireSameContext(t, "a.ts",
		"const v: readonly { a: string; b: C }[] = f((x) => { t(x); });",
		"const v: readonly {\n  a: string\n  b: C\n}[] = f((x) => {\n  t(x)\n})")
	requireSameContext(t, "a.ts", "const f = () => a() ? t(x) : 1;", "const f = () => (a() ? t(x) : 1);")
	requireSameContext(t, "a.ts",
		"function f() { return a.find((v) => v.b) && c(() => { t(x); }); }",
		"function f() {\n  return (\n    a.find((v) => v.b) &&\n    c(() => {\n      t(x);\n    })\n  );\n}")
	requireSameContext(t, "a.tsx",
		"const v = <p id={i} b=\"c\">{t(x)}</p>;",
		"const v = <p\n  // An id.\n  id={i}\n  /* Its class. */\n  b=\"c\"\n>{t(x)}</p>;",
		"const v = <p // it's\n  id={i} /* it's > */ b=\"c\">{t(x)}</p>;")
	requireSameContext(t, "a.tsx",
		"const v = <p class={[a, { b: c }]}>{t(x)}</p>;",
		"const v = <p\n  class={[\n    a,\n    { b: c },\n  ]}\n>{t(x)}</p>;")
	requireSameContext(t, "a.ts", "const v = [a && t(x)];", "const v = [f(1), { b: 1 }, a && t(x)];")
	// Neighbouring callbacks' bodies, table rows and object members.
	requireSameContext(t, "a.ts",
		"p.then(() => { a(); }).then((x) => { t(x); });",
		"p.then(() => { b(); if (c) { d(); } }).then((x) => { t(x); });")
	requireSameContext(t, "a.ts",
		"const rows = [{ label: 1 }, { label: t(x) }];",
		"const rows = [{ label: 2, more: { a: 1 } }, { label: 3 }, { label: t(x) }];")
	requireSameContext(t, "a.ts",
		"const o = { a: 1, c: { d: t(x) } };",
		"const o = { a: 2, b: { e: 1 }, f() { g(); }, c: { d: t(x) } };")
	// JSX text, siblings and tag formatting.
	requireSameContext(t, "a.tsx",
		"const v = <ul class=\"l\" id={i}>One {t(x)}</ul>;",
		"const v = <ul\n  class='l'\n  id={i}\n>\n  Two; <b>{y}</b> {z} <Icon name={n} />\n  {/* { */}\n  {t(x)}\n</ul>;")
}

// Source is scanned while it is being edited, so any cut can appear.
func TestTSScanSurvivesIncompleteSource(t *testing.T) {
	const source = "const v = [{ a: `x${f({ b: [1, (2)] })}` }, <For each={a}>{(x) => <li id=\"i\">{t(x)}</li>}</For>];\n" +
		"switch (a) { case b ? c : d: case e: x => (<p/>); default: f && t(y) }\n" +
		"if (a) { for (;;) { g(() => { t('k'); }, /}/); } }\n"
	for i := range source {
		for _, broken := range []string{source[:i], source[i:], source[:i] + source[min(i+1, len(source)):], source[i:] + source[:i]} {
			var keys DiscoveredKeys
			var vars DiscoveredVars
			discoverTypeScript(&keys, &vars, "a.tsx", []byte(broken))
		}
	}
}
