package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDynamicExpressionIdentityAndPluralUsage(t *testing.T) {
	source := `package example
import "github.com/halsten-dev/lokyn"
func first(key string) {
 lokyn.L(key)
 if true { lokyn.L(key) }
 { key := "shadowed"; lokyn.L(key) }
}
func second(key string) { lokyn.P(key, 2) }
`
	keys, vars := discoverTestSourcesWithVars(t, map[string]string{"nested/main.go": source})
	if len(keys) != 0 || len(vars) != 3 {
		t.Fatalf("keys=%+v vars=%+v", keys, vars)
	}
	ids := make(map[Var]bool)
	plural := 0
	for _, variable := range vars {
		if variable.File != "nested/main.go" || variable.Expression != "key" || variable.Line == 0 || variable.Scope == "" {
			t.Fatalf("missing source context: %+v", variable)
		}
		if ids[variable.Var] {
			t.Fatalf("scope collision: %+v", vars)
		}
		ids[variable.Var] = true
		if variable.IsPlural {
			plural++
		}
	}
	if plural != 1 {
		t.Fatalf("plural count=%d", plural)
	}
	_, moved := discoverTestSourcesWithVars(t, map[string]string{"nested/main.go": "\n\n" + source})
	for _, variable := range moved {
		if !ids[variable.Var] {
			t.Fatalf("identity changed with whitespace/root: %+v", variable)
		}
	}
}

func TestDiscoveryReportsSingularPluralConflicts(t *testing.T) {
	keys, vars := discoverTestSourcesWithVars(t, map[string]string{"main.go": `package example
import "github.com/halsten-dev/lokyn"
func render(key string) { lokyn.L(key); lokyn.P(key, 2) }
var a = lokyn.L("Same")
var b = lokyn.P("Same", 2)
`})
	if len(keys) != 1 || keys[0].Err == nil || len(vars) != 1 || vars[0].Err == nil {
		t.Fatalf("missing conflicts: keys=%+v vars=%+v", keys, vars)
	}
}

func TestLinkVariableValidatesKeys(t *testing.T) {
	vars := DiscoveredVars{{Var: "id", Expression: "key"}}
	project := newTestProject(t, t.TempDir(), ".", "en")
	project.IgnoreVariable(vars[0], vars)
	for _, keys := range []Keys{nil, {}, {" "}, {"value", "value"}} {
		if err := project.LinkVariable(vars[0], vars, keys); err == nil {
			t.Errorf("linked %q", keys)
		}
	}
	if len(project.VarsKeysLink) != 0 || project.Status(vars[0], vars) != VariableIgnored {
		t.Fatal("a refused link changed the project")
	}
}

func TestIgnoreResetAndSharedLinkedKeys(t *testing.T) {
	project := newTestProject(t, t.TempDir(), ".", "en")
	vars := DiscoveredVars{{Var: "a", Expression: "a"}, {Var: "b", Expression: "b"}}
	for _, v := range vars {
		if err := project.LinkVariable(v, vars, Keys{"shared"}); err != nil {
			t.Fatal(err)
		}
	}
	if keys := project.ActiveLinks(vars); len(keys) != 1 || keys[0].Key != "shared" {
		t.Fatalf("shared link keys=%+v", keys)
	}
	project.IgnoreVariable(vars[0], vars)
	project.IgnoreVariable(vars[1], vars)
	if len(project.ActiveLinks(vars)) != 0 || project.Status(vars[0], vars) != VariableIgnored {
		t.Fatal("ignored links must not activate keys")
	}
	if !reflect.DeepEqual(project.VarsKeysLink["a"], Keys{"shared"}) {
		t.Fatal("ignoring must keep the links")
	}
	if err := project.LinkVariable(vars[0], vars, Keys{"shared"}); err != nil {
		t.Fatal(err)
	}
	if project.Status(vars[0], vars) != VariableLinked {
		t.Fatal("linking must clear the ignore decision")
	}
	project.ResetVariable("b")
	if _, stored := project.VarsFingerprint["b"]; stored || project.Status(vars[1], vars) != VariableUnresolved {
		t.Fatal("reset must require a new decision")
	}
}

func TestVariableMappingsPersistAndLegacyProjectsLoad(t *testing.T) {
	root := t.TempDir()
	project := newTestProject(t, root, ".", "en")
	vars := DiscoveredVars{{Var: "id", Expression: "a"}, {Var: "ignored", Expression: "b"}, {Var: "new", Expression: "c"}}
	if err := project.LinkVariable(vars[0], vars, Keys{"one", "two"}); err != nil {
		t.Fatal(err)
	}
	project.IgnoreVariable(vars[1], vars)
	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	loaded, err := OpenProject(root)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded.VarsKeysLink, project.VarsKeysLink) || !loaded.VarsIgnored["ignored"] ||
		!reflect.DeepEqual(loaded.VarsFingerprint, project.VarsFingerprint) {
		t.Fatalf("lost links: %+v", loaded)
	}
	copy := loaded.CloneVariableLinks()
	copy.VarsKeysLink["id"][0] = "changed"
	copy.IgnoreVariable(vars[2], vars)
	if loaded.VarsKeysLink["id"][0] != "one" || loaded.VarsIgnored["new"] || loaded.VarsFingerprint["new"] != "" {
		t.Fatal("draft changes leaked")
	}
	legacy := filepath.Join(root, "legacy.json")
	if err := os.WriteFile(legacy, []byte(`{"ManagedLanguages":["en"]}`), 0644); err != nil {
		t.Fatal(err)
	}
	var old Project
	if err := projectLoad(&old, legacy); err != nil {
		t.Fatal(err)
	}
	if old.VarsKeysLink == nil || old.VarsIgnored == nil || old.VarsFingerprint == nil {
		t.Fatal("legacy maps not initialized")
	}
}

func TestProjectSaveFailureCleansTemporaryFile(t *testing.T) {
	root := t.TempDir()
	project := newTestProject(t, root, ".", "en")
	// A directory cannot be replaced by the temporary project file.
	target := filepath.Join(root, "existing")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(target, "sentinel")
	if err := os.WriteFile(sentinel, []byte("unchanged"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := projectSave(&project, target); err == nil {
		t.Fatal("expected failed replacement")
	}
	content, err := os.ReadFile(sentinel)
	if err != nil || string(content) != "unchanged" {
		t.Fatalf("previous file damaged: %q err=%v", content, err)
	}
	leftovers, err := filepath.Glob(filepath.Join(root, ".lokyn-tmp-*"))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v err=%v", leftovers, err)
	}
}
