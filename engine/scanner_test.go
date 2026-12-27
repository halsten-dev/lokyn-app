package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const goHeader = "package example\nimport \"github.com/halsten-dev/lokyn\"\n"

func writeSource(t *testing.T, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func scan(t *testing.T, s *Scanner) ScanResult {
	t.Helper()
	result, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func scanSources(t *testing.T, sources map[string]string) ScanResult {
	t.Helper()
	root := t.TempDir()
	for name, content := range sources {
		writeSource(t, root, name, content)
	}
	result := scan(t, NewScanner(root))
	requireBroken(t, result)
	return result
}

func requireBroken(t *testing.T, result ScanResult, want ...string) {
	t.Helper()
	var got []string
	for _, broken := range result.Broken {
		if broken.Err == nil {
			t.Fatalf("%s is broken without an error", broken.File)
		}
		got = append(got, broken.File)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("broken = %q, want %q", got, want)
	}
}

func requireKeys(t *testing.T, result ScanResult, want ...Key) {
	t.Helper()
	var got []Key
	for _, key := range result.Keys {
		got = append(got, key.Key)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("keys = %q, want %q", got, want)
	}
}

type place struct {
	File         string
	Line, Column int
}

func places(uses []Location) []place {
	var result []place
	for _, use := range uses {
		result = append(result, place{use.File, use.Line, use.Column})
	}
	return result
}

func TestScanKeepsLastGoodSource(t *testing.T) {
	root := t.TempDir()
	good := goHeader + "var a = lokyn.L(\"Hello\")\n"
	writeSource(t, root, "a.go", good)
	s := NewScanner(root)
	result := scan(t, s)
	requireKeys(t, result, "Hello")
	requireBroken(t, result)

	requireSource := func(want string) {
		t.Helper()
		if got, ok := s.Source("a.go"); !ok || string(got) != want {
			t.Fatalf("source = %q, %v, want %q", got, ok, want)
		}
	}
	requireSource(good)
	if _, ok := s.Source("missing.go"); ok {
		t.Fatal("found the source of a missing file")
	}

	// Twice: using the last good version must not replace or forget it.
	for range 2 {
		writeSource(t, root, "a.go", "package example\nfunc {")
		result = scan(t, s)
		requireKeys(t, result, "Hello")
		requireBroken(t, result, "a.go")
		requireSource(good)
	}

	writeSource(t, root, "a.go", strings.Replace(good, "Hello", "Repaired", 1))
	result = scan(t, s)
	requireKeys(t, result, "Repaired")
	requireBroken(t, result)
}

func TestScanBrokenFromStart(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "sub/broken.go", "package example\nvar a = lokyn.L(\"Broken\"")
	writeSource(t, root, "valid.go", goHeader+"var a = lokyn.L(\"Valid\")\n")
	result := scan(t, NewScanner(root))
	requireKeys(t, result, "Valid")
	requireBroken(t, result, "sub/broken.go")
	// The user sees this next to the file, and the whole path takes much room.
	if text := result.Broken[0].Err.Error(); !strings.HasPrefix(text, "sub/broken.go:") || strings.Contains(text, filepath.Base(root)) {
		t.Errorf("the error is %q", text)
	}

	keys, _, err := DiscoverKeys(root)
	if err == nil || !strings.Contains(err.Error(), "broken.go") || !keys.ContainsKey("Valid") {
		t.Fatalf("DiscoverKeys: keys=%+v err=%v", keys, err)
	}
}

func TestScanDeletedFileIsForgotten(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "a.go", goHeader+"var a = lokyn.L(\"Deleted\")\n")
	writeSource(t, root, "b.ts", "t(\"Deleted too\");\n")
	writeSource(t, root, "c.ts", "t(\"Kept\");\n")
	s := NewScanner(root)
	requireKeys(t, scan(t, s), "Deleted", "Deleted too", "Kept")
	for _, name := range []string{"a.go", "b.ts"} {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	result := scan(t, s)
	requireKeys(t, result, "Kept")
	requireBroken(t, result)

	// A new broken file with the old name must not revive the old content.
	writeSource(t, root, "a.go", "nonsense")
	result = scan(t, s)
	requireKeys(t, result, "Kept")
	requireBroken(t, result, "a.go")
}

func TestScanUnreadableFolder(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("folder permissions are not enforced")
	}
	root := t.TempDir()
	writeSource(t, root, "locked/a.ts", "t(\"Locked\");\n")
	writeSource(t, root, "z.ts", "t(\"Rest\");\n")
	locked := filepath.Join(root, "locked")
	known := NewScanner(root)
	requireKeys(t, scan(t, known), "Locked", "Rest")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0755) })

	result := scan(t, NewScanner(root))
	requireKeys(t, result, "Rest")
	requireBroken(t, result, "locked")

	for range 2 {
		result = scan(t, known)
		requireKeys(t, result, "Locked", "Rest")
		requireBroken(t, result, "locked")
	}
}

func TestScanUnreadableFile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("file permissions are not enforced")
	}
	root := t.TempDir()
	writeSource(t, root, "a.ts", "t(\"Hello\");\n")
	s := NewScanner(root)
	scan(t, s)
	if err := os.Chmod(filepath.Join(root, "a.ts"), 0); err != nil {
		t.Fatal(err)
	}
	result := scan(t, s)
	requireKeys(t, result, "Hello")
	requireBroken(t, result, "a.ts")
}

func TestScanThroughSymbolicLink(t *testing.T) {
	parent := t.TempDir()
	root, link := filepath.Join(parent, "module", "sub", "app"), filepath.Join(parent, "link")
	// The module file is above the project, so only the real path leads to it.
	writeSource(t, parent, "module/go.mod", "module example.org/m\n")
	writeSource(t, root, "text/tr.go", "package text\nimport \"github.com/halsten-dev/lokyn\"\nfunc Tr(key string) string { return lokyn.L(key) }\n")
	writeSource(t, root, "a.go", "package app\nimport \"example.org/m/sub/app/text\"\nfunc f(s string) { text.Tr(\"Go\"); text.Tr(s) }\n")
	writeSource(t, root, "web/b.ts", "t(\"TS\"); t(name);\n")
	project := newTestProject(t, root, "translations", "en")
	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("links cannot be created: %v", err)
	}

	// The same, with the link above the project.
	parentLink := filepath.Join(parent, "parent-link")
	if err := os.Symlink(filepath.Join(parent, "module", "sub"), parentLink); err != nil {
		t.Fatal(err)
	}

	direct, linked := scan(t, NewScanner(root)), scan(t, NewScanner(link))
	if below := scan(t, NewScanner(filepath.Join(parentLink, "app"))); !reflect.DeepEqual(below, direct) {
		t.Errorf("below a linked folder:\n%+v\ndirectly:\n%+v", below, direct)
	}
	requireKeys(t, direct, "Go", "TS")
	if len(direct.Vars) != 2 || !reflect.DeepEqual(linked, direct) {
		t.Fatalf("through the link:\n%+v\ndirectly:\n%+v", linked, direct)
	}
	opened, err := OpenProject(link)
	if err != nil {
		t.Fatal(err)
	}
	if opened.LocationPath != link {
		t.Fatalf("LocationPath = %q, want %q", opened.LocationPath, link)
	}
}

func TestScanMissingRoot(t *testing.T) {
	if _, err := NewScanner(filepath.Join(t.TempDir(), "missing")).Scan(); err == nil {
		t.Fatal("scanning a missing folder succeeded")
	}
}

func TestKeyUsesListsEveryUse(t *testing.T) {
	result := scanSources(t, map[string]string{
		"a.go":       goHeader + "var a = lokyn.L(\"Hello\")\n",
		"sub/b.go":   goHeader + "\nfunc b() {\n\tlokyn.L(\"Hello\")\n}\n",
		"web/c.ts":   "const x = 1;\nconst c = x + t(\"Hello\");\n",
		"web/d.html": "t(\"Hello\")",
	})
	want := []place{{"a.go", 3, 17}, {"sub/b.go", 5, 10}, {"web/c.ts", 2, 17}}
	if len(result.Keys) != 1 || !reflect.DeepEqual(places(result.Keys[0].Uses), want) {
		t.Fatalf("keys = %+v, want uses %+v", result.Keys, want)
	}
}

func TestVarUsesListsEveryUse(t *testing.T) {
	result := scanSources(t, map[string]string{
		"a.ts": "function a(status){ t(status) }\nfunction b(status){ t(status) }\n",
	})
	want := []Location{
		{"a.ts", 1, 23, []string{"function a(status)"}, nil, false},
		{"a.ts", 2, 23, []string{"function b(status)"}, nil, false},
	}
	if len(result.Vars) != 1 || !reflect.DeepEqual(result.Vars[0].Uses, want) {
		t.Fatalf("vars = %+v, want uses %+v", result.Vars, want)
	}
}

func TestUsesTellTheirType(t *testing.T) {
	result := scanSources(t, map[string]string{
		"a.go": goHeader + "func f(x string) {\n\tlokyn.P(\"key\", 2)\n\tlokyn.L(\"key\")\n\tlokyn.P(x, 2)\n\tlokyn.L(x)\n}\n",
		"b.ts": "tp(\"key\", 2); t(\"key\"); function f(x) { tp(x, 2); t(x) }\n",
	})
	types := func(uses []Location) (all []bool) {
		for _, use := range uses {
			all = append(all, use.Plural)
		}
		return all
	}
	requireKeys(t, result, "key")
	if got := types(result.Keys[0].Uses); !slices.Equal(got, []bool{true, false, true, false}) {
		t.Errorf("key: plural = %v", got)
	}
	for _, v := range result.Vars {
		if got := types(v.Uses); !slices.Equal(got, []bool{true, false}) {
			t.Errorf("%s in %s: plural = %v", v.Expression, v.File, got)
		}
	}
}

// The use is where the key is written, once, however many calls it reaches.
func TestUsesThroughWrappers(t *testing.T) {
	result := scanSources(t, map[string]string{
		"a.go": goHeader + `const name = "Constant"
func tr(key string) string { return lokyn.L(key) + lokyn.L(key) }
func outer(key string) string { return tr(key) }
func use(dynamic string) {
	outer("Wrapped")
	tr(dynamic)
	lokyn.L(name)
}
`,
	})
	requireKeys(t, result, "Wrapped", "Constant")
	for key, want := range map[Key]place{"Wrapped": {"a.go", 7, 8}, "Constant": {"a.go", 9, 10}} {
		uses := result.Keys[result.Keys.KeyIndex(key)].Uses
		if !reflect.DeepEqual(places(uses), []place{want}) || !slices.Equal(uses[0].Context, []string{"use"}) {
			t.Fatalf("%s uses = %+v, want %+v", key, uses, want)
		}
	}
	if len(result.Vars) != 1 || !reflect.DeepEqual(places(result.Vars[0].Uses), []place{{"a.go", 8, 5}}) {
		t.Fatalf("vars = %+v", result.Vars)
	}
}

// countdown is a context that ends after it was asked some times.
type countdown struct {
	context.Context
	left int
}

func (c *countdown) Err() error {
	if c.left--; c.left < 0 {
		return context.Canceled
	}
	return nil
}

func TestScanCancelled(t *testing.T) {
	root := t.TempDir()
	writeSource(t, root, "a/a.go", goHeader+"var x = lokyn.L(\"a\")\n")
	writeSource(t, root, "b/b.go", goHeader+"var x = lokyn.L(\"b\")\n")
	s := NewScanner(root)
	scan(t, s)
	writeSource(t, root, "a/a.go", "package") // Only the last good version has the key.
	cancelled := 0
	for asked := 0; ; asked++ { // At every place where it can happen.
		result, err := s.ScanContext(&countdown{t.Context(), asked})
		if err == nil {
			requireKeys(t, result, "a", "b")
			break
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		cancelled++
	}
	if cancelled < 5 {
		t.Errorf("asked only %d times", cancelled)
	}
}
