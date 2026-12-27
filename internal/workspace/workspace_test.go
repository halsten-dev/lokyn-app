package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
)

const goHeader = "package example\n\nimport \"github.com/halsten-dev/lokyn\"\n\n"

// source is a Go file that runs the given statements.
func source(statements ...string) string {
	return goHeader + "func f(x, y string) {\n\t" + strings.Join(statements, "\n\t") + "\n}\n"
}

type files map[string]string

func write(t *testing.T, root string, content files) {
	t.Helper()
	for name, text := range content {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// newProject creates a project in English and French with the given files.
// Translations are in the folder tr.
func newProject(t *testing.T, content files) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, content)
	project, err := engine.ProjectNew(root, "tr", []string{"en", "fr"})
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	return root
}

// decide changes the stored link decisions. The expressions are given by text.
func decide(t *testing.T, root string, change func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars)) {
	t.Helper()
	project, err := engine.OpenProject(root)
	if err != nil {
		t.Fatal(err)
	}
	_, all, err := engine.DiscoverKeys(root)
	if err != nil {
		t.Fatal(err)
	}
	vars := make(map[string]engine.DiscoveredVar)
	for _, v := range all {
		vars[v.Expression] = v
	}
	change(&project, vars, all)
	if err := engine.ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, root, expression string, keys ...engine.Key) {
	t.Helper()
	decide(t, root, func(p *engine.Project, vars map[string]engine.DiscoveredVar, all engine.DiscoveredVars) {
		if err := p.LinkVariable(vars[expression], all, keys); err != nil {
			t.Fatal(err)
		}
	})
}

func open(t *testing.T, root string) *Workspace {
	t.Helper()
	w, err := Open(root, Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })
	return w
}

func openFiles(t *testing.T, content files) *Workspace {
	t.Helper()
	return open(t, newProject(t, content))
}

func rescan(t *testing.T, w *Workspace) {
	t.Helper()
	if err := w.Rescan(); err != nil {
		t.Fatal(err)
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func names(rows []KeyRow) string {
	var keys []string
	for _, row := range rows {
		keys = append(keys, string(row.Key))
	}
	return strings.Join(keys, " ")
}

func requireKeys(t *testing.T, w *Workspace, filter Filter, want string) {
	t.Helper()
	if got := names(w.Keys(filter, "")); got != want {
		t.Errorf("filter %d = %q, want %q", filter, got, want)
	}
}

func detail(t *testing.T, w *Workspace, key engine.Key) KeyDetail {
	t.Helper()
	d, ok := w.Key(key)
	if !ok {
		t.Fatalf("key %q is not known", key)
	}
	return d
}

// texts gives the translations of a key as "en=One/Other fr=One".
func texts(t *testing.T, w *Workspace, key engine.Key) string {
	t.Helper()
	var all []string
	for _, tr := range detail(t, w, key).Translations {
		text := string(tr.Lang) + "=" + tr.OneValue
		if tr.IsPlural {
			text += "/" + tr.OtherValue
		}
		for _, form := range slices.Sorted(maps.Keys(tr.Extra)) {
			text += "+" + form + ":" + tr.Extra[form]
		}
		all = append(all, text)
	}
	return strings.Join(all, " ")
}

func requireTexts(t *testing.T, w *Workspace, key engine.Key, want string) {
	t.Helper()
	if got := texts(t, w, key); got != want {
		t.Errorf("texts of %q = %q, want %q", key, got, want)
	}
}

// snapshot reads every file below root.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	found := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		name, _ := filepath.Rel(root, path)
		found[filepath.ToSlash(name)] = string(content)
		return err
	})
	must(t, err)
	return found
}

func TestOpenAndRescanWriteNothing(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L("a")`), "tr/en.json": `{"b": "B"}`})
	before := snapshot(t, root)
	w := open(t, root)
	rescan(t, w)
	must(t, w.SetText("a", "en", FormOne, "A"))
	if after := snapshot(t, root); !maps.Equal(after, before) {
		t.Errorf("files = %q, want %q", after, before)
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(t.TempDir(), Options{}); !errors.Is(err, engine.ErrNoProject) {
		t.Errorf("error = %v, want ErrNoProject", err)
	}
	root := newProject(t, files{"tr/en.json": `{"a": "A"}`, "tr/fr.json": `{"a": `})
	if _, err := Open(root, Options{}); err == nil || !strings.Contains(err.Error(), "fr.json") {
		t.Errorf("error = %v, want one that names fr.json", err)
	}
}

func TestCreate(t *testing.T) {
	root := t.TempDir()
	write(t, root, files{"a.go": source(`lokyn.L("a")`), "tr/en.json": `{"b": "B"}`})
	want := snapshot(t, root)
	if _, err := Create(root, "tr", nil, Options{}); err == nil {
		t.Error("created a project without languages")
	}
	if got := snapshot(t, root); !maps.Equal(got, want) {
		t.Errorf("a refused project left files: %q", got)
	}

	w, err := Create(root, "tr", []string{"en", "fr"}, Options{})
	must(t, err)
	requireKeys(t, w, FilterAll, "a b")
	got := snapshot(t, root)
	const projectFile = ".lokyn/lokynproj.json"
	if got[projectFile] == "" {
		t.Error("no project file")
	}
	want[projectFile] = got[projectFile]
	if !maps.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}

	if _, err := Create(root, "other", []string{"de"}, Options{}); err == nil || !strings.Contains(err.Error(), "lokynproj.json") {
		t.Errorf("error = %v, want one that names the existing project file", err)
	}
	if again := snapshot(t, root); !maps.Equal(again, got) {
		t.Error("creating a second project changed the first")
	}
	if _, err := Create(filepath.Join(root, "missing"), "tr", []string{"en"}, Options{}); err == nil {
		t.Error("created a project in a missing folder")
	}
}

func TestRescanKeepsEditsAndHistory(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L("a")`), "tr/en.json": `{"a": "A"}`})
	w := open(t, root)
	must(t, w.SetText("a", "en", FormOne, "Edited"))
	write(t, root, files{"a.go": source(`lokyn.L("a")`, `lokyn.L("b")`)})
	rescan(t, w)
	requireKeys(t, w, FilterAll, "a b")
	requireTexts(t, w, "a", "en=Edited fr=")
	if !w.Dirty() || !w.Undo() {
		t.Fatal("the edit is not in the history")
	}
	requireTexts(t, w, "a", "en=A fr=")
	must(t, w.Redo())
	requireTexts(t, w, "a", "en=Edited fr=")
}

func TestBrokenFiles(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L("a")`)})
	w := open(t, root)
	write(t, root, files{"a.go": "package"})
	rescan(t, w)
	broken := w.Broken()
	if len(broken) != 1 || broken[0].File != "a.go" || broken[0].Err == nil {
		t.Fatalf("broken = %+v", broken)
	}
	broken[0].File = "changed"
	if w.Broken()[0].File != "a.go" {
		t.Error("Broken does not return a copy")
	}
	requireKeys(t, w, FilterAll, "a")
	write(t, root, files{"a.go": source()})
	rescan(t, w)
	if broken := w.Broken(); len(broken) != 0 {
		t.Errorf("broken = %+v", broken)
	}
}

// What a failed scan left is out of date, so no key is known to be unused.
func TestFailedRescan(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`), "tr/en.json": `{"old": "Old"}`})
	good, failure := w.scan, errors.New("no access")
	w.scan = func(context.Context) (engine.ScanResult, error) { return engine.ScanResult{}, failure }
	must(t, w.SetText("a", "en", FormOne, "A"))
	if err := w.Rescan(); !errors.Is(err, failure) || !strings.Contains(err.Error(), w.Project().LocationPath) {
		t.Errorf("error = %v", err)
	}
	requireKeys(t, w, FilterAll, "a old")
	requireTexts(t, w, "a", "en=A fr=")
	if got := w.RemovalLock(); got != LockedByBrokenFiles {
		t.Errorf("lock = %d", got)
	}
	if err := w.RemoveUnused([]engine.Key{"old"}); !errors.Is(err, ErrLocked) || !strings.Contains(err.Error(), w.Project().LocationPath) {
		t.Errorf("error = %v, want one that names the project folder", err)
	}
	w.scan = good
	rescan(t, w)
	if got := w.RemovalLock(); got != Unlocked {
		t.Errorf("lock = %d", got)
	}
}

// Another expression that gets the ID of one that was gone is to review, even
// after an undo to a state from before.
func TestUndoKeepsStaleDecisionsToReview(t *testing.T) {
	used := source(`lokyn.L(x)`)
	root := newProject(t, files{"a.go": used, "tr/en.json": `{"a": "A"}`})
	link(t, root, "x", "a")
	w := open(t, root)
	if got := w.Counts().Expressions; got != 0 {
		t.Fatalf("expressions = %d", got)
	}
	must(t, w.SetText("a", "en", FormOne, "1"))
	// Link decisions are part of the state, so states can differ in them.
	w.mu.Lock()
	next := *w.current
	next.links = &links{keys: next.links.keys, ignored: next.links.ignored, fingerprints: maps.Clone(next.links.fingerprints)}
	w.commit(&next)
	w.mu.Unlock()
	must(t, w.SetText("a", "en", FormOne, "2"))
	w.Undo()

	write(t, root, files{"a.go": source()})
	rescan(t, w)
	write(t, root, files{"a.go": used})
	rescan(t, w)
	check := func(when string) {
		t.Helper()
		if got := w.Counts().Expressions; got != 1 {
			t.Errorf("%s: %d expressions to review, want 1", when, got)
		}
	}
	check("after the scan")
	for w.Undo() {
		check("after undo")
	}
	if w.Dirty() {
		t.Error("forgetting fingerprints made the workspace dirty")
	}
	for w.Redo() == nil {
		check("after redo")
	}
}

// The expressions of a broken file are not known to be gone.
func TestBrokenFilesKeepDecisions(t *testing.T) {
	used := source(`lokyn.L(x)`)
	root := newProject(t, files{"a.go": used})
	link(t, root, "x", "a")
	write(t, root, files{"a.go": "package"})
	w := open(t, root)
	rescan(t, w)
	requireKeys(t, w, FilterAll, "")
	write(t, root, files{"a.go": used})
	rescan(t, w)
	if got := w.Counts().Expressions; got != 0 {
		t.Errorf("%d expressions to review, want 0", got)
	}
	requireKeys(t, w, FilterAll, "a")
}

func TestStaleDecisionsAreNoEdit(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
	link(t, root, "x", "a")
	w := open(t, root)
	write(t, root, files{"a.go": source()})
	rescan(t, w)
	if w.Dirty() || w.CanUndo() || len(w.Project().VarsFingerprint) != 0 {
		t.Errorf("dirty %v, can undo %v, project %+v", w.Dirty(), w.CanUndo(), w.Project())
	}
}

func TestProjectIsACopy(t *testing.T) {
	root := newProject(t, files{"a.go": source(`lokyn.L(x)`)})
	link(t, root, "x", "a")
	w := open(t, root)
	project := w.Project()
	if len(project.VarsKeysLink) != 1 || len(project.VarsFingerprint) != 1 {
		t.Fatalf("project = %+v", project)
	}
	project.ManagedLanguages[0] = "xx"
	for v := range project.VarsKeysLink {
		project.VarsKeysLink[v][0] = "xx"
		project.ResetVariable(v)
	}
	project = w.Project()
	if project.ManagedLanguages[0] != "en" || len(project.VarsKeysLink) != 1 {
		t.Errorf("project = %+v", project)
	}
	requireKeys(t, w, FilterAll, "a")
}

func TestOnChange(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`), "tr/en.json": `{"a": "A", "b": "B", "c": "C"}`})
	count := 0
	cancel := w.OnChange(func() {
		count++
		w.Counts() // Would never return if the lock were held.
		if count == 1 {
			must(t, w.SetText("a", "fr", FormOne, "from the callback"))
		}
	})
	step := func(what string, want int, f func()) {
		t.Helper()
		count = 10
		f()
		if count-10 != want {
			t.Errorf("%s: %d notifications, want %d", what, count-10, want)
		}
	}
	step("SetText", 1, func() { must(t, w.SetText("a", "en", FormOne, "x")) })
	step("same text", 0, func() { must(t, w.SetText("a", "en", FormOne, "x")) })
	step("RemoveUnused", 1, func() { must(t, w.RemoveUnused([]engine.Key{"b", "c"})) })
	step("Undo", 1, func() { w.Undo() })
	step("Redo", 1, func() { must(t, w.Redo()) })
	step("nothing to redo", 0, func() { _ = w.Redo() })
	step("Rescan", 1, func() { rescan(t, w) })
	step("refused edit", 0, func() { _ = w.CreateKey("a", false) })

	count = 0
	must(t, w.SetText("a", "en", FormOne, "y"))
	if count != 2 {
		t.Errorf("%d notifications, want 2", count)
	}
	requireTexts(t, w, "a", "en=y fr=from the callback")
	cancel()
	cancel()
	step("cancelled", 0, func() { must(t, w.SetText("a", "en", FormOne, "z")) })
}

func TestOnChangeCanRescanAndCancel(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`)})
	count := 0
	var cancel func()
	cancel = w.OnChange(func() {
		count++
		cancel()
		rescan(t, w)
	})
	rescan(t, w)
	if count != 1 {
		t.Errorf("%d notifications, want 1", count)
	}
	w.OnChange(func() { count++ })
	must(t, w.Close())
	rescan(t, w)
	if count != 1 {
		t.Error("notified after Close")
	}
}

func TestEditsDuringAScan(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`)})
	started, finish := make(chan bool), make(chan string)
	var active atomic.Int32
	w.scan = func(context.Context) (engine.ScanResult, error) {
		if active.Add(1) > 1 {
			t.Error("two scans overlap")
		}
		defer active.Add(-1)
		started <- true
		key := engine.Key(<-finish)
		return engine.ScanResult{Keys: engine.DiscoveredKeys{{Key: key}}}, nil
	}
	var scans sync.WaitGroup
	for range 2 {
		scans.Go(func() { _ = w.Rescan() })
	}
	<-started
	must(t, w.SetText("a", "en", FormOne, "A")) // Not blocked by the scan.
	requireKeys(t, w, FilterAll, "a")
	finish <- "b"
	<-started // The second starts once the first is applied.
	requireKeys(t, w, FilterAll, "a b")
	requireKeys(t, w, FilterUnused, "a")
	finish <- "c"
	scans.Wait()
	requireKeys(t, w, FilterAll, "a c")
	requireTexts(t, w, "a", "en=A fr=")
}

func TestConcurrentUse(t *testing.T) {
	w := openFiles(t, files{"a.go": source(`lokyn.L("a")`, `lokyn.L(x)`, calls(corrected)), "tr/en.json": `{"a": "A", "b": "B", "Successfuly exported": "x"}`})
	var all sync.WaitGroup
	for i := range 4 {
		all.Go(func() {
			cancel := w.OnChange(func() { w.Counts() })
			defer cancel()
			for j := range 20 {
				_ = w.SetText("a", "en", FormOne, fmt.Sprint(i, j))
				_ = w.CreateKey(engine.Key(fmt.Sprint("k", i, j)), j%2 == 0)
				_ = w.SetPlural("b", j%2 == 0)
				w.Renames()
				_ = w.ConfirmRename(typo, corrected, true)
				w.Undo()
				_ = w.Redo()
				w.DismissRename("a", "b")
				w.Keys(FilterMissing, "a")
				w.Key("a")
				w.Project()
				w.Dirty()
				if j%10 == 0 {
					_ = w.Rescan()
				}
			}
		})
	}
	all.Wait()
	if rows, counts := w.Keys(FilterAll, ""), w.Counts(); len(rows) != counts.All {
		t.Errorf("%d rows, counts %+v", len(rows), counts)
	}
}

// A late edit would be in no file and in no draft, so it must not look as if it had worked.
func TestEditsAfterClosing(t *testing.T) {
	for name, end := range map[string]func(*Workspace) error{
		"closed":    (*Workspace).Close,
		"abandoned": func(w *Workspace) error { w.Abandon(); return nil },
		"discarded": func(w *Workspace) error { return w.CloseDiscarding(w.Unexported(), false) },
	} {
		t.Run(name, func(t *testing.T) {
			root := newProject(t, files{"a.go": source(calls("a"), `lokyn.L(x)`), "tr/en.json": `{"a": "A", "old": "O"}`})
			w := openDraft(t, root, t.TempDir())
			must(t, w.SetText("a", "en", FormOne, "1"))
			must(t, w.SetText("a", "fr", FormOne, "2"))
			w.Undo()
			x := expression(t, w, "x")
			must(t, end(w))
			for what, err := range map[string]error{
				"SetText": w.SetText("a", "en", FormOne, "late"), "UseKeyAsText": w.UseKeyAsText("a"), "CreateKey": w.CreateKey("late", false),
				"SetPlural": w.SetPlural("a", true), "RemoveUnused": w.RemoveUnused([]engine.Key{"old"}), "Redo": w.Redo(),
				"Link": w.Link(x.Var, x.Token, engine.Keys{"a"}), "Ignore": w.Ignore(x.Var, x.Token),
			} {
				if !errors.Is(err, ErrClosed) {
					t.Errorf("%s: %v", what, err)
				}
			}
			if w.Undo() {
				t.Error("undone")
			}
			requireTexts(t, w, "a", "en=1 fr=")
			must(t, w.Close()) // Again.
		})
	}
}
