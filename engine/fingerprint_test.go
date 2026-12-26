package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	loopA = "for _, s := range a { lokyn.L(s) }\n"
	loopB = "for _, s := range b { lokyn.L(s) }\n"
	loopC = "for _, s := range c { lokyn.L(s) }\n"
)

func goLoops(loops ...string) string {
	return goHeader + "func f(a, b, c []string) {\n" + strings.Join(loops, "") + "}\n"
}

func scanVars(t *testing.T, name, source string) DiscoveredVars {
	t.Helper()
	return scanSources(t, map[string]string{name: source}).Vars
}

// linkEach links every expression to a key of its own: k0, k1, … in source order.
func linkEach(t *testing.T, vars DiscoveredVars) Project {
	t.Helper()
	var project Project
	for i, v := range vars {
		if err := project.LinkVariable(v, vars, Keys{Key(fmt.Sprintf("k%d", i))}); err != nil {
			t.Fatal(err)
		}
	}
	requireStatuses(t, project, vars, slices.Repeat([]VariableStatus{VariableLinked}, len(vars))...)
	return project
}

// requireStatuses compares the statuses of vars, in source order.
func requireStatuses(t *testing.T, project Project, vars DiscoveredVars, want ...VariableStatus) {
	t.Helper()
	all := project.Statuses(vars)
	var got []VariableStatus
	for _, v := range vars {
		status := project.Status(v, vars)
		if all[v.Var] != status {
			t.Errorf("Statuses gives %q for %s, Status gives %q", all[v.Var], v.Var, status)
		}
		got = append(got, status)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("statuses = %q, want %q", got, want)
	}
}

func TestStatusAfterGoChanges(t *testing.T) {
	const linked, review, unresolved = VariableLinked, VariableReview, VariableUnresolved
	for _, tc := range []struct {
		name          string
		before, after string
		want          []VariableStatus
	}{
		{"lines and a function above", goLoops(loopA, loopB),
			strings.Replace(goLoops(loopA, loopB), "func f", "\n\n// Unrelated.\nfunc g() { for { } }\n\nfunc f", 1),
			[]VariableStatus{linked, linked}},
		{"statement in a body", goLoops(loopA, loopB),
			goLoops("for _, s := range a {\n g()\n lokyn.L(s)\n h()\n}\n", loopB),
			[]VariableStatus{linked, linked}},
		{"loop above", goLoops(loopA, loopB), goLoops(loopC, loopA, loopB),
			[]VariableStatus{review, review, unresolved}},
		{"block without expression above", goLoops(loopA, loopB), goLoops("if true { }\n", loopA, loopB),
			[]VariableStatus{review, unresolved}},
		{"loops swapped", goLoops(loopA, loopB), goLoops(loopB, loopA),
			[]VariableStatus{review, review}},
		{"twin beside the first", goLoops(loopA, loopB), goLoops(loopA, loopA, loopB),
			[]VariableStatus{review, review, unresolved}},
		{"twin at the end", goLoops(loopA, loopB), goLoops(loopA, loopB, loopA),
			[]VariableStatus{review, linked, unresolved}},
		{"twin removed", goLoops(loopA, loopA), goLoops(loopA),
			[]VariableStatus{review}},
		{"second use in the same block", goLoops(loopA, loopB),
			goLoops("for _, s := range a { lokyn.L(s); lokyn.L(s) }\n", loopB),
			[]VariableStatus{review, linked}},
		// The ID of the second twin now belongs to the first one.
		{"loop above twins", goLoops(loopA, loopA), goLoops(loopC, loopA, loopA),
			[]VariableStatus{review, review, unresolved}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := linkEach(t, scanVars(t, "a.go", tc.before))
			requireStatuses(t, project, scanVars(t, "a.go", tc.after), tc.want...)
		})
	}
}

func TestStatusAfterTypeScriptChanges(t *testing.T) {
	const f = "function f(status: string) { return t(status); }\n"
	project := linkEach(t, scanVars(t, "a.ts", f))
	for _, tc := range []struct {
		name, after string
		want        VariableStatus
	}{
		{"use in another function", f + "function g(status: string) { return t(status); }\n", VariableReview},
		{"use in the same function", "function f(status: string) { t(status); return t(status); }\n", VariableReview},
		{"moved to another function", "function g(status: string) { return t(status); }\n", VariableReview},
		{"unrelated code in the function", "\nfunction f(status: string) {\n  if (a) { b(); }\n  return t(status);\n}\n", VariableLinked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireStatuses(t, project, scanVars(t, "a.ts", tc.after), tc.want)
		})
	}
}

// Singular and plural keys differ, so the list was made for one type.
func TestStatusAfterATypeChange(t *testing.T) {
	kinds := func(before, singular, plural, after string) []string {
		return []string{before + singular + after, before + plural + after, before + singular + "; " + plural + after}
	}
	for name, sources := range map[string][]string{
		"a.go": kinds(goHeader+"func f(x string, n int) { ", "lokyn.L(x)", "lokyn.P(x, n)", " }\n"),
		"a.ts": kinds("function f(x, n) { ", "t(x)", "tp(x, n)", "; }\n"),
	} {
		for i, before := range sources {
			project := linkEach(t, scanVars(t, name, before))
			for j, after := range sources {
				want := VariableReview
				if i == j {
					want = VariableLinked
				}
				vars := scanVars(t, name, after)
				if got := project.Status(vars[0], vars); len(vars) != 1 || got != want {
					t.Errorf("%s: %d expressions, status %q, want %q, from\n%s\nto\n%s", name, len(vars), got, want, before, after)
				}
			}
		}
	}

	// Used as both, which use comes first does not matter.
	both := scanVars(t, "a.ts", "function f(x, n) { t(x); tp(x, n); }\n")
	project := linkEach(t, both)
	requireStatuses(t, project, scanVars(t, "a.ts", "function f(x, n) { tp(x, n); t(x); }\n"), VariableLinked)
}

// errBlocks gives blocks with the same header, one for each value of msg.
func errBlocks(values ...string) string {
	var blocks []string
	for _, value := range values {
		blocks = append(blocks, "if err != nil { msg := "+value+"; lokyn.L(msg) }\n")
	}
	return goLoops(blocks...)
}

func viaVariable(value string) string {
	return "if err != nil { r := " + value + "; m := f(r); lokyn.L(m) }\n"
}

func TestStatusOfBlocksWithTheSameHeader(t *testing.T) {
	const linked, review, unresolved = VariableLinked, VariableReview, VariableUnresolved
	inBlocks := func(header, end string, values ...string) string {
		var blocks []string
		for _, value := range values {
			blocks = append(blocks, header+" { msg := "+value+"; lokyn.L(msg) }"+end+"\n")
		}
		return goLoops(blocks...)
	}
	for _, tc := range []struct {
		name          string
		before, after string
		want          []VariableStatus
	}{
		{"swapped", errBlocks("a(err)", "b(err)"), errBlocks("b(err)", "a(err)"), []VariableStatus{review, review}},
		{"first deleted, another added last", errBlocks("a(err)", "b(err)"), errBlocks("b(err)", "c(err)"),
			[]VariableStatus{review, review}},
		{"new one above, old one silent", errBlocks("a(err)"),
			strings.Replace(errBlocks("c(err)", "a(err)"), "a(err); lokyn.L(msg)", "a(err); g(msg)", 1),
			[]VariableStatus{review}},
		{"another one below", errBlocks("a(err)", "b(err)"), errBlocks("a(err)", "b(err)", "c(err)"),
			[]VariableStatus{linked, linked, unresolved}},
		{"swapped, with a value on the way", errBlocks("\"\"; r := a(err); msg = f(r)", "\"\"; r := b(err); msg = f(r)"),
			errBlocks("\"\"; r := b(err); msg = f(r)", "\"\"; r := a(err); msg = f(r)"), []VariableStatus{review, review}},
		{"swapped, with a variable on the way", goLoops(viaVariable("a(err)"), viaVariable("b(err)")),
			goLoops(viaVariable("b(err)"), viaVariable("a(err)")), []VariableStatus{review, review}},
		{"another call with err above", goLoops("err := x()\n", viaVariable("g(err)")),
			goLoops("err := x()\n err = y()\n", viaVariable("g(err)")), []VariableStatus{review}},
		{"another call with err further above", goLoops("err := x()\n err = y()\n", viaVariable("g(err)")),
			goLoops("err := x()\n err = z()\n err = y()\n", viaVariable("g(err)")), []VariableStatus{linked}},
		{"another value", errBlocks("a(err)"), errBlocks("b(err)"), []VariableStatus{review}},
		{"deferred functions swapped", inBlocks("defer func()", "()", "a()", "b()"), inBlocks("defer func()", "()", "b()", "a()"),
			[]VariableStatus{review, review}},
		{"bare blocks swapped", inBlocks("", "", "a()", "b()"), inBlocks("", "", "b()", "a()"),
			[]VariableStatus{review, review}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := linkEach(t, scanVars(t, "a.go", tc.before))
			requireStatuses(t, project, scanVars(t, "a.go", tc.after), tc.want...)
		})
	}

	// In TypeScript all these blocks share one expression.
	ts := func(values ...string) string {
		source := "function f(err) {\n"
		for _, value := range values {
			source += "  if (err) { const msg = " + value + "; t(msg); }\n"
		}
		return source + "}\n"
	}
	project := linkEach(t, scanVars(t, "a.ts", ts("a(err)")))
	requireStatuses(t, project, scanVars(t, "a.ts", ts("b(err)")), VariableReview)
	requireStatuses(t, project, scanVars(t, "a.ts", strings.Replace(ts("c(err)", "a(err)"), "a(err); t(msg)", "a(err); g(msg)", 1)), VariableReview)
	project = linkEach(t, scanVars(t, "a.ts", ts("a(err)", "b(err)")))
	requireStatuses(t, project, scanVars(t, "a.ts", ts("b(err)", "c(err)")), VariableReview)
	via := "function f() { const r = a(); const s = g(r); t(s); }\n"
	project = linkEach(t, scanVars(t, "a.ts", via))
	requireStatuses(t, project, scanVars(t, "a.ts", strings.Replace(via, "a()", "b()", 1)), VariableReview)
	project = linkEach(t, scanVars(t, "a.ts", ts("a(err)", "b(err)")))
	// Swapped, they are still the same uses of the one expression.
	requireStatuses(t, project, scanVars(t, "a.ts", ts("b(err)", "a(err)")), VariableLinked)
}

func TestDropStaleFingerprints(t *testing.T) {
	const loop = "for _, s := range a { lokyn.L(s) }\n"
	const block = "if err != nil { msg := a(err); lokyn.L(msg) }\n"
	for _, twin := range []string{loop, block} {
		project := linkEach(t, scanVars(t, "a.go", goLoops(twin, twin)))
		one := scanVars(t, "a.go", goLoops(twin))
		project.DropStaleFingerprints(one)
		requireStatuses(t, project, one, VariableReview)
		if err := project.LinkVariable(one[0], one, Keys{"k1"}); err != nil {
			t.Fatal(err)
		}
		requireStatuses(t, project, scanVars(t, "a.go", goLoops(twin, twin)), VariableReview, VariableReview)
	}

	// The only block is deleted, and later written again.
	vars := scanVars(t, "a.go", goLoops(block, loop))
	project := linkEach(t, vars)
	project.IgnoreVariable(vars[1], vars)
	project.DropStaleFingerprints(vars)
	requireStatuses(t, project, vars, VariableLinked, VariableIgnored)
	project.DropStaleFingerprints(nil)
	if len(project.VarsKeysLink) != 2 || !project.VarsIgnored[vars[1].Var] {
		t.Fatalf("decisions were dropped: %+v", project)
	}
	requireStatuses(t, project, vars, VariableReview, VariableReview)
}

// These edits exchange or replace code without a trace that the fingerprint has.
// The test only records them: detecting one would be an improvement.
func TestStatusKnownLimits(t *testing.T) {
	field := func(value string) string {
		return "if err != nil { var m T; m.text = " + value + "; lokyn.L(m.text) }\n"
	}
	pointer := func(value string) string {
		return "if err != nil { var s string; read(" + value + ", &s); lokyn.L(s) }\n"
	}
	inner := func(value string) string {
		return "if err != nil { s := func() string { return " + value + " }(); lokyn.L(s) }\n"
	}
	for name, pair := range map[string][2]string{
		"twins whose other code differs": {
			goLoops("for _, s := range a { g(); lokyn.L(s) }\n", "for _, s := range a { h(); lokyn.L(s) }\n"),
			goLoops("for _, s := range a { h(); lokyn.L(s) }\n", "for _, s := range a { g(); lokyn.L(s) }\n")},
		"value set through a field":    {goLoops(field("a"), field("b")), goLoops(field("b"), field("a"))},
		"value set through a pointer":  {goLoops(pointer("a"), pointer("b")), goLoops(pointer("b"), pointer("a"))},
		"value from a function's body": {goLoops(inner("a"), inner("b")), goLoops(inner("b"), inner("a"))},
		"use moved past an assignment": {
			goLoops("s := x(); lokyn.L(s); s = y()\n"), goLoops("s := x(); s = y(); lokyn.L(s)\n")},
	} {
		t.Run(name, func(t *testing.T) {
			project := linkEach(t, scanVars(t, "a.go", pair[0]))
			vars := scanVars(t, "a.go", pair[1])
			requireStatuses(t, project, vars, slices.Repeat([]VariableStatus{VariableLinked}, len(vars))...)
		})
	}
}

func TestStatusOfOtherFilesIsIndependent(t *testing.T) {
	before := scanSources(t, map[string]string{"a.go": goLoops(loopA)}).Vars
	project := linkEach(t, before)
	after := scanSources(t, map[string]string{
		"a.go": goLoops(loopA), "b/b.go": goLoops(loopA),
	}).Vars
	requireStatuses(t, project, after, VariableLinked, VariableUnresolved)
}

func TestStatusOfCLIProject(t *testing.T) {
	vars := scanVars(t, "a.go", goLoops(loopA, loopB, loopC))
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, PROJECT_DIR_NAME), 0755); err != nil {
		t.Fatal(err)
	}
	content := fmt.Sprintf(`{"ManagedLanguages":["en"],"VarsKeysLink":{%q:["one"],%q:["two"]},"VarsIgnored":{%q:true}}`,
		vars[0].Var, vars[1].Var, vars[1].Var)
	if err := os.WriteFile(filepath.Join(root, PROJECT_DIR_NAME, PROJECT_FILE_NAME), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	project, err := OpenProject(root)
	if err != nil {
		t.Fatal(err)
	}
	requireStatuses(t, project, vars, VariableReview, VariableReview, VariableUnresolved)
	requireActive(t, project, vars, "one", "two")

	// Confirming the same decisions settles them, also once saved.
	if err := project.LinkVariable(vars[0], vars, Keys{"one"}); err != nil {
		t.Fatal(err)
	}
	project.IgnoreVariable(vars[1], vars)
	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	if project, err = OpenProject(root); err != nil {
		t.Fatal(err)
	}
	requireStatuses(t, project, vars, VariableLinked, VariableIgnored, VariableUnresolved)
	requireActive(t, project, vars, "one")
}

func TestStatusWithUnknownFingerprintVersion(t *testing.T) {
	vars := scanVars(t, "a.go", goLoops(loopA))
	project := linkEach(t, vars)
	hash, ok := strings.CutPrefix(project.VarsFingerprint[vars[0].Var], "v1:")
	if !ok || len(hash) != 64 {
		t.Fatalf("fingerprint = %q", project.VarsFingerprint[vars[0].Var])
	}
	for _, stored := range []string{"v2:" + hash, hash, ""} {
		project.VarsFingerprint[vars[0].Var] = stored
		requireStatuses(t, project, vars, VariableReview)
	}
}

func TestStatusUnresolvedWhateverTheFingerprint(t *testing.T) {
	vars := scanVars(t, "a.go", goLoops(loopA))
	project := linkEach(t, vars)
	project.VarsKeysLink[vars[0].Var] = Keys{}
	requireStatuses(t, project, vars, VariableUnresolved)
	project.VarsFingerprint[vars[0].Var] = "other"
	requireStatuses(t, project, vars, VariableUnresolved)
}

func requireActive(t *testing.T, project Project, vars DiscoveredVars, want ...Key) {
	t.Helper()
	var got []Key
	for _, key := range project.ActiveLinks(vars) {
		got = append(got, key.Key)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("active links = %q, want %q", got, want)
	}
}

func TestActiveLinks(t *testing.T) {
	loopD := "for _, s := range d { lokyn.P(s, 2) }\n"
	vars := scanVars(t, "a.go", goLoops(loopA, loopB, loopC, loopD))
	project := linkEach(t, vars)
	project.VarsKeysLink["gone"] = Keys{"gone"}
	project.IgnoreVariable(vars[1], vars)
	project.ResetVariable(vars[2].Var)
	requireStatuses(t, project, vars, VariableLinked, VariableIgnored, VariableUnresolved, VariableLinked)
	requireActive(t, project, vars, "k0", "k3")
	if active := project.ActiveLinks(vars); active[0].IsPlural || !active[1].IsPlural {
		t.Fatalf("wrong kinds: %+v", active)
	}

	// The ignored expression gains a use, so its links protect their keys again.
	changed := scanVars(t, "a.go", goLoops(loopA, "for _, s := range b { lokyn.L(s); lokyn.L(s) }\n", loopC, loopD))
	requireStatuses(t, project, changed, VariableLinked, VariableReview, VariableUnresolved, VariableLinked)
	requireActive(t, project, changed, "k0", "k1", "k3")

	if err := project.LinkVariable(changed[1], changed, Keys{"k1"}); err != nil {
		t.Fatal(err)
	}
	requireStatuses(t, project, changed, VariableLinked, VariableLinked, VariableUnresolved, VariableLinked)
}

// The worst case: every expression could be a twin of every other one.
func BenchmarkStatuses(b *testing.B) {
	var project Project
	vars := make(DiscoveredVars, 2000)
	for i := range vars {
		vars[i] = DiscoveredVar{
			Var: Var(fmt.Sprintf("a.go/block%d", i)), Expression: "s", File: "a.go",
			Uses: []Location{{File: "a.go", Line: i + 1, Context: []string{"f", "for _, s := range a"}}},
		}
	}
	project.InitVariableLinks()
	for _, v := range vars {
		project.VarsKeysLink[v.Var] = Keys{"key"}
	}
	for b.Loop() {
		project.Statuses(vars)
	}
}
