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
