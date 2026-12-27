package ui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/deepl"
	"github.com/halsten-dev/lokyn-app/internal/settings"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// ctrl is Command on macOS, as in the app.
var (
	mac       = runtime.GOOS == "darwin"
	ctrl      = fluidui.Modifiers{Control: !mac, Meta: mac}
	ctrlShift = fluidui.Modifiers{Control: !mac, Meta: mac, Shift: true}
	plain     = fluidui.Modifiers{}
)

// calls is a Go file with the given statements.
func calls(statements ...string) string {
	return "package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\nfunc f(x string) {\n\t" + strings.Join(statements, "\n\t") + "\n}\n"
}

// fakeTranslator stands for DeepL. It answers "fr(text)" unless on decides.
type fakeTranslator struct {
	mu   sync.Mutex
	sent []string
	on   func(ctx context.Context, text string) (string, error)
}

func (f *fakeTranslator) Translate(ctx context.Context, text string, _, target engine.Lang) (string, error) {
	f.mu.Lock()
	f.sent = append(f.sent, text)
	f.mu.Unlock()
	if f.on != nil {
		return f.on(ctx, text)
	}
	return fmt.Sprintf("%s(%s)", target, text), nil
}

func (f *fakeTranslator) use(a *App) {
	a.newTranslator = func(string) workspace.Translator { return f }
}

// project opens a project in English and French with the given files.
func project(t *testing.T, content files, prepare ...func(*App)) (*App, *harness) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "shop")
	write(t, root, content)
	p, err := engine.ProjectNew(root, "tr", []string{"en", "fr"})
	must(t, err)
	must(t, engine.ProjectSave(&p))
	c := testConfig(t)
	c.Path = root
	c.Settings.DeepLKey = settings.NewKey("key")
	a, x := start(t, c, append([]func(*App){(&fakeTranslator{}).use}, prepare...)...)
	x.waitOn("project-name")
	x.waitIdle(a)
	return a, x
}

// waitIdle waits until the list shows what the workspace has.
func (x *harness) waitIdle(a *App) {
	x.t.Helper()
	x.wait(func() bool {
		filter, ok := keyFilters[a.filter.Get()]
		return !ok || len(a.rows.Get()) >= len(a.current().ws.Keys(filter, a.search.Get()))
	})
}

// names returns the keys in the list as it shows them, from the top.
func (x *harness) names() []string {
	x.t.Helper()
	var shown []fluidui.WidgetInfo
	for _, w := range x.ui.Inspect() {
		if strings.HasPrefix(w.ID, "keys:row:") && strings.HasSuffix(w.ID, ":name") && !w.Hidden {
			shown = append(shown, w)
		}
	}
	slices.SortFunc(shown, func(a, b fluidui.WidgetInfo) int { return int(a.Bounds.Y - b.Bounds.Y) })
	var names []string
	for _, w := range shown {
		names = append(names, w.Text)
	}
	return names
}

func (x *harness) waitNames(want ...string) {
	x.t.Helper()
	for range 2000 {
		x.settle()
		if slices.Equal(x.names(), want) {
			return
		}
		x.pause()
	}
	x.t.Fatalf("the list shows %q, want %q", x.names(), want)
}

// pick clicks a key in the list.
func (x *harness) pick(key string) {
	x.t.Helper()
	x.wait(func() bool { return slices.Contains(x.names(), key) })
	x.click(x.findRow("keys", "name", key).ID)
	x.wait(func() bool { return x.on("key-title") && oneLine(x.find("key-title").Text) == key })
}

// count returns the number beside a filter, or "" if the filter is not there.
func (x *harness) count(label string) string {
	x.t.Helper()
	for _, w := range x.ui.Inspect() {
		if strings.HasPrefix(w.ID, "filters:row:") && strings.HasSuffix(w.ID, ":label") && w.Text == label && !w.Hidden {
			return x.find(strings.TrimSuffix(w.ID, "label") + "count").Text
		}
	}
	return ""
}

func (x *harness) filter(label string) {
	x.t.Helper()
	x.click(x.findRow("filters", "label", label).ID)
}

func (a *App) text(key engine.Key, lang engine.Lang) string {
	k, _ := a.current().ws.Key(key)
	for _, t := range k.Translations {
		if t.Lang == lang {
			if t.IsPlural {
				return t.OneValue + "|" + t.OtherValue
			}
			return t.OneValue
		}
	}
	return ""
}

var small = files{
	"a.go":       calls(`lokyn.L("apple")`, `lokyn.L("Berry")`, `lokyn.L("cherry")`, `lokyn.L(x)`),
	"tr/en.json": `{"apple": "Apple", "Berry": "Berry", "old": "Old"}`,
	"tr/fr.json": `{"apple": "Pomme", "old": "Vieux"}`,
}

func TestFilters(t *testing.T) {
	a, x := project(t, small)
	for label, want := range map[string]string{"All keys": "4", "Missing": "2", "New": "1", "Unused": "1", "Expressions": "1", "Problems": ""} {
		if got := x.count(label); got != want {
			t.Errorf("%s shows %q, want %q", label, got, want)
		}
	}
	x.waitNames("apple", "Berry", "cherry", "old")
	x.filter("Missing")
	x.waitNames("Berry", "cherry")
	x.filter("Unused")
	x.waitNames("old")
	x.filter("All keys")
	x.click(searchField)
	x.typeText("pomm")
	x.waitNames("apple")
	x.typeText("zzz")
	x.waitText("Nothing matches")

	// Counts follow edits, and Problems comes and goes.
	must(t, a.current().ws.SetText("Berry", "fr", workspace.FormOne, "Baie"))
	x.wait(func() bool { return x.count("Missing") == "1" })
	write(t, a.current().root, files{"b.go": "package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\nfunc g() { lokyn.P(\"apple\", 2) }\n"})
	x.wait(func() bool { return x.count("Problems") == "1" })
	x.filter("Problems")
	must(t, os.Remove(filepath.Join(a.current().root, "b.go")))
	x.wait(func() bool { return x.count("Problems") == "" })
	if a.filter.Get() != filterAll {
		t.Errorf("filter %q", a.filter.Get())
	}
}

func TestTyping(t *testing.T) {
	a, x := project(t, small)
	x.pick("Berry")
	if got := x.find("text:en:one").Text; got != "Berry" {
		t.Errorf("en shows %q", got)
	}
	x.click("text:fr:one")
	x.typeText("Baie")
	if got := a.text("Berry", "fr"); got != "Baie" {
		t.Errorf("fr = %q", got)
	}
	// A rescan that changes the list keeps the focus, the text and the selection.
	write(t, a.current().root, files{"b.go": "package a\n\nimport \"github.com/halsten-dev/lokyn\"\n\nfunc g() { lokyn.L(\"aaa\") }\n"})
	x.wait(func() bool { return x.count("All keys") == "5" })
	x.typeText("s")
	if x.ui.Focused() != "text:fr:one" || x.find("text:fr:one").Text != "Baies" || a.text("Berry", "fr") != "Baies" {
		t.Errorf("focus %q, field %q, text %q", x.ui.Focused(), x.find("text:fr:one").Text, a.text("Berry", "fr"))
	}
	if a.selected.Get().Key != "Berry" || x.find("key-title").Text != "Berry" {
		t.Errorf("selected %+v", a.selected.Get())
	}
	// Another key shows its own texts, also where they are empty.
	x.pick("cherry")
	if x.find("text:fr:one").Text != "" || x.find("text:en:one").Text != "" {
		t.Error("the fields show the texts of the key before")
	}
	if w, _ := x.ui.Lookup("text:en:one"); w.Placeholder != "cherry" {
		t.Errorf("placeholder %q", w.Placeholder)
	}
	if !x.sees("Missing: en, fr") {
		t.Error("the state is not told")
	}
}

// Completing a key does not take it away while the user is at it.
func TestCompletedKeyStays(t *testing.T) {
	_, x := project(t, small)
	x.filter("Missing")
	x.waitNames("Berry", "cherry")
	x.pick("Berry")
	x.click("text:fr:one")
	x.typeText("Baie")
	x.wait(func() bool { return x.count("Missing") == "1" })
	x.waitNames("Berry", "cherry")
	x.typeText("s")
	if x.ui.Focused() != "text:fr:one" || x.find("text:fr:one").Text != "Baies" {
		t.Errorf("focus %q", x.ui.Focused())
	}
	x.pick("cherry")
	x.waitNames("cherry")
}

func TestTextChangedOutside(t *testing.T) {
	open := func(t *testing.T) (*App, *harness) {
		a, x := project(t, small)
		x.pick("apple")
		x.click("text:fr:one")
		// Nothing is edited, so the app takes the files over by itself.
		write(t, a.current().root, files{"tr/fr.json": `{"apple": "Outside", "old": "Vieux"}`})
		x.wait(func() bool { return a.text("apple", "fr") == "Outside" && x.on("text:fr:one:other") })
		if got := x.find("text:fr:one").Text; got != "Pomme" {
			t.Fatalf("the field changed to %q under the user's hands", got)
		}
		if !x.sees("Outside") {
			t.Error("the new text is not told")
		}
		return a, x
	}
	t.Run("typing goes on", func(t *testing.T) {
		a, x := open(t)
		x.typeText("s")
		if a.text("apple", "fr") != "Pommes" || x.find("text:fr:one").Text != "Pommes" {
			t.Errorf("text %q, field %q", a.text("apple", "fr"), x.find("text:fr:one").Text)
		}
		x.settle()
		x.click("text:fr:one:use")
		if a.text("apple", "fr") != "Outside" || x.find("text:fr:one").Text != "Outside" || x.on("text:fr:one:other") {
			t.Errorf("text %q, field %q", a.text("apple", "fr"), x.find("text:fr:one").Text)
		}
	})
	t.Run("the user leaves", func(t *testing.T) {
		a, x := open(t)
		x.click("text:en:one")
		if a.text("apple", "fr") != "Outside" || x.find("text:fr:one").Text != "Outside" || x.on("text:fr:one:other") {
			t.Errorf("text %q, field %q", a.text("apple", "fr"), x.find("text:fr:one").Text)
		}
	})
	t.Run("another type", func(t *testing.T) {
		a, x := project(t, small)
		x.pick("apple")
		x.click("text:fr:one")
		must(t, a.current().ws.SetPlural("apple", true))
		x.wait(func() bool { return x.exists("text:fr:other") })
		x.typeText("s")
		if x.ui.Focused() != "text:fr:one" || a.text("apple", "fr") != "Pommes|Pomme" {
			t.Errorf("focus %q, text %q", x.ui.Focused(), a.text("apple", "fr"))
		}
	})
}

func (x *harness) exists(id string) bool { _, ok := x.ui.Lookup(id); return ok }

func TestKeyWithLineBreaks(t *testing.T) {
	_, x := project(t, files{"a.go": calls("lokyn.L(\"first\\nsecond\\n\\tthird\")", `lokyn.L("z")`)})
	x.waitNames("first second third", "z")
	one := x.findRow("keys", "name", "z").Bounds.H
	if h := x.findRow("keys", "name", "first second third").Bounds.H; h != one {
		t.Errorf("height %v, want %v", h, one)
	}
	x.pick("first second third")
	if got := x.find("key-title").Text; got != "first\nsecond\n\tthird" {
		t.Errorf("title %q", got)
	}
}

func TestEmptyKey(t *testing.T) {
	a, x := project(t, files{"a.go": calls(`lokyn.L("")`)})
	x.pick("(empty key)")
	x.click("text:fr:one")
	x.typeText("x")
	if a.text("", "fr") != "x" {
		t.Error("the text is lost")
	}
}

func TestPluralKey(t *testing.T) {
	a, x := project(t, files{
		"a.go":       calls(`lokyn.P("items", 2)`),
		"tr/en.json": `{"items": {"One": "item", "Other": "items", "few": "some items"}}`,
	})
	x.pick("items")
	for id, want := range map[string]string{"text:en:one": "item", "text:en:other": "items", "text:fr:one": "", "text:fr:other": ""} {
		if got := x.find(id).Text; got != want {
			t.Errorf("%s shows %q", id, got)
		}
	}
	if !x.sees("few: some items") {
		t.Error("the other form is not shown")
	}
	x.click("text:fr:other")
	x.typeText("articles")
	if got := a.text("items", "fr"); got != "|articles" {
		t.Errorf("fr = %q", got)
	}
	x.wait(func() bool { return x.sees("Missing: fr") })
}

func TestDetailTellsUses(t *testing.T) {
	a, x := project(t, files{
		"a.go":       calls(`lokyn.L("both")`, `lokyn.P("both", 2)`, `lokyn.L("fine")`),
		"tr/en.json": `{"both": {"One": "A", "Other": "B"}}`,
	})
	x.pick("fine")
	if !x.sees("a.go:8") || x.on("problem-key") {
		t.Error("the place is not told")
	}
	x.pick("both")
	x.waitOn("problem-key")
	if text := x.find("problem-uses").Text; !strings.Contains(text, "singular:\na.go:6") || !strings.Contains(text, "plural:\na.go:7") {
		t.Errorf("uses %q", text)
	}
	x.click("make-singular") // It would lose a text.
	x.waitOn("singular-cancel")
	if a.text("both", "en") != "A|B" {
		t.Fatal("changed before the answer")
	}
	x.click("singular-cancel")
	x.wait(func() bool { return !a.askSingular.Get() })
	x.click("make-singular")
	x.waitOn("singular-confirm")
	x.click("singular-confirm")
	x.wait(func() bool { return a.text("both", "en") == "A" && !x.exists("text:en:other") })
	x.click("make-plural")
	x.wait(func() bool { return a.text("both", "en") == "A|A" && x.exists("text:en:other") })
}

func TestUseKeyAsText(t *testing.T) {
	a, x := project(t, small)
	x.pick("cherry")
	x.click("use-key")
	x.wait(func() bool { return a.text("cherry", "en") == "cherry" && x.find("text:en:one").Text == "cherry" })
	x.wait(func() bool { return !x.on("use-key") })
}

func TestTranslateKey(t *testing.T) {
	a, x := project(t, small)
	x.pick("Berry")
	x.key("t", ctrl)
	x.wait(func() bool { return x.find("text:fr:one").Text == "fr(Berry)" })

	x.pick("apple") // This one has a text already.
	x.click("translate-key")
	x.waitOn("translate-replace")
	if x.on("translate-keep") {
		t.Error("keeping would do nothing")
	}
	x.click("translate-cancel")
	x.wait(func() bool { return !a.translation.ask.Get() })
	if a.text("apple", "fr") != "Pomme" {
		t.Error("replaced without an answer")
	}
	x.click("translate-key")
	x.waitOn("translate-replace")
	x.click("translate-replace")
	x.wait(func() bool { return x.find("text:fr:one").Text == "fr(Apple)" })
}

// The empty field that the user went to takes the translation at once. A field that they
// have typed in since does not.
func TestTranslateInEmptyField(t *testing.T) {
	a, x := project(t, small)
	x.pick("Berry")
	x.click("text:fr:one")
	x.key("t", ctrl)
	x.wait(func() bool { return x.find("text:fr:one").Text == "fr(Berry)" })
	if x.ui.Focused() != "text:fr:one" || x.on("text:fr:one:other") {
		t.Errorf("focus %q, note %v", x.ui.Focused(), x.on("text:fr:one:other"))
	}
	x.typeText("!")
	if text := a.text("Berry", "fr"); text != "fr(Berry)!" {
		t.Errorf("stored %q", text)
	}
	x.key("a", ctrl)
	x.key(fluidui.KeyBackspace, plain)
	x.wait(func() bool { return a.text("Berry", "fr") == "" })
	x.key("t", ctrl)
	x.waitOn("text:fr:one:other")
	if text := x.find("text:fr:one").Text; text != "" {
		t.Errorf("the field was filled with %q while the user was at it", text)
	}
}

func TestTranslateMissing(t *testing.T) {
	gate := make(chan struct{})
	f := &fakeTranslator{on: func(ctx context.Context, text string) (string, error) {
		if text == "cherry" {
			select {
			case <-gate:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return "T " + text, nil
	}}
	a, x := project(t, small, f.use)
	x.key("t", ctrlShift)
	x.waitOn("translate-keep")
	x.wait(func() bool { return x.ui.Focused() == "translate-keep" }) // Enter keeps.
	x.key(fluidui.KeyEnter, plain)
	x.waitText("1 of 2")
	if !x.on("translate-stop") || x.find("translate-key").Text == "" {
		t.Error("the job cannot be cancelled")
	}
	// The rest of the screen stays usable, but there is only one job.
	x.pick("apple")
	x.click("text:fr:one")
	x.typeText("s")
	if !x.find("translate-key").Disabled || !x.find("translate-missing").Disabled {
		t.Error("a second job can be started")
	}
	x.key("t", ctrl)
	x.waitText("A translation is running")

	x.click("translate-stop")
	x.waitText("cancelled")
	x.waitText("1 translated text")
	if a.text("Berry", "fr") != "T Berry" || a.text("cherry", "fr") != "" || a.text("apple", "fr") != "Pommes" {
		t.Errorf("Berry %q, cherry %q, apple %q", a.text("Berry", "fr"), a.text("cherry", "fr"), a.text("apple", "fr"))
	}
	close(gate)
	x.click("translate-missing")
	x.waitOn("translate-replace")
	x.click("translate-replace")
	x.wait(func() bool { return a.text("apple", "fr") == "T Apple" && !x.on("translate-stop") })
	if a.text("old", "fr") != "Vieux" {
		t.Error("an unused key was translated")
	}
}

// getsAhead has the next jobs of the project run until ahead is closed before those who
// started them go on.
func getsAhead(s *session, ahead <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.launch = func(job func()) {
		s.running.Go(job)
		<-ahead
	}
}

func TestTranslateProgressBeforeTheStart(t *testing.T) {
	f := &fakeTranslator{on: func(ctx context.Context, text string) (string, error) {
		if text == "cherry" {
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "T " + text, nil
	}}
	a, x := project(t, small, f.use)
	a.translateMissing()
	x.waitOn("translate-keep")
	ahead := make(chan struct{})
	defer a.translation.progress.Watch(func(p progress) {
		if p == (progress{1, 2}) {
			close(ahead)
		}
	})()
	getsAhead(a.current(), ahead)
	x.click("translate-keep")
	x.settle()
	if got := a.translation.progress.Get(); got != (progress{1, 2}) || !x.sees("1 of 2") || !x.on("translate-stop") {
		t.Errorf("the progress is %+v, shown as %q", got, x.find("translating").Text)
	}
	x.click("translate-stop")
	x.waitText("cancelled")
}

func TestTranslateResultBeforeTheStart(t *testing.T) {
	f := &fakeTranslator{on: func(_ context.Context, text string) (string, error) {
		if text == "cherry" {
			return "", fmt.Errorf("lost {{.N}}: %w", deepl.ErrPlaceholder)
		}
		return "T " + text, nil
	}}
	a, x := project(t, small, f.use)
	a.translateMissing()
	x.waitOn("translate-keep")
	const earlier = "what the last job did"
	a.translation.result.Set(earlier)
	ahead := make(chan struct{})
	defer a.translation.result.Watch(func(text string) {
		if text != "" { // The job tells its result after the rejected texts.
			close(ahead)
		}
	})()
	getsAhead(a.current(), ahead)
	x.click("translate-keep")
	x.wait(func() bool { return !a.translation.running.Get() })
	x.settle()
	if text := a.translation.result.Get(); !strings.Contains(text, "not translated") || !x.on("translated") {
		t.Errorf("the result is %q", text)
	}
	if all := a.translation.rejected.Get(); len(all) != 1 || all[0].Key != "cherry" || !x.on("rejected") {
		t.Errorf("rejected: %+v", all)
	}
}

// Without a job, the panel shows the result of the last one as before.
func TestTranslateRefused(t *testing.T) {
	f := &fakeTranslator{}
	a, x := project(t, small, f.use)
	v := &a.translation
	last := []rejectedKey{{Key: "cherry", Name: "cherry", Reason: "a reason"}}
	v.result.Set("what the last job did")
	v.rejected.Set(last)
	s := a.current()
	s.stop()
	a.translate(s, func(context.Context) (workspace.TranslateResult, error) {
		t.Error("the job runs")
		return workspace.TranslateResult{}, nil
	})
	x.settle()
	if v.running.Get() || v.result.Get() != "what the last job did" || !slices.Equal(v.rejected.Get(), last) || !x.on("rejected") {
		t.Errorf("running %v, result %q, rejected %+v", v.running.Get(), v.result.Get(), v.rejected.Get())
	}
	v.finish(t.Context()) // Nothing to wait for.

	a.begins(s)
	a.translate(s, func(context.Context) (workspace.TranslateResult, error) { return workspace.TranslateResult{}, nil })
	x.wait(func() bool { return !v.running.Get() && v.result.Get() != "what the last job did" })
}

func TestTranslateFails(t *testing.T) {
	f := &fakeTranslator{on: func(_ context.Context, text string) (string, error) {
		if text == "cherry" {
			return "", deepl.ErrQuota
		}
		return "T " + text, nil
	}}
	a, x := project(t, small, f.use)
	a.translateMissing()
	x.waitOn("translate-keep")
	x.click("translate-keep")
	x.waitText("usage limit")
	x.waitText("1 translated text")
	if a.text("Berry", "fr") != "T Berry" {
		t.Error("the result is lost")
	}
	x.click("translated-close")
	if x.on("translated") {
		t.Error("the message cannot be closed")
	}
}

func TestRejectedKeys(t *testing.T) {
	f := &fakeTranslator{on: func(_ context.Context, text string) (string, error) {
		if text == "cherry" {
			return "", fmt.Errorf("lost {{.N}}: %w", deepl.ErrPlaceholder)
		}
		return "T " + text, nil
	}}
	a, x := project(t, small, f.use)
	x.filter("Unused")
	x.waitNames("old")
	a.translateMissing()
	x.waitOn("translate-keep")
	x.click("translate-keep")
	x.waitOn("rejected")
	row := x.findRow("rejected", "name", "cherry")
	if reason := x.find(strings.TrimSuffix(row.ID, "name") + "reason").Text; !strings.HasPrefix(reason, "fr: The translation lost a placeholder") {
		t.Errorf("reason %q", reason)
	}
	x.click(row.ID)
	x.wait(func() bool { return x.on("key-title") && x.find("key-title").Text == "cherry" })
	x.waitNames("apple", "Berry", "cherry", "old")
}

func TestNoDeepLKey(t *testing.T) {
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	_, x := start(t, c)
	x.waitOn("translate-missing")
	x.click("translate-missing")
	x.waitOn("no-deepl-settings")
	x.click("no-deepl-settings")
	x.waitOn("settings-back")
	x.click("settings-back")
	x.waitOn("project-name")
}

func TestLeaveDuringTranslation(t *testing.T) {
	started := make(chan struct{})
	f := &fakeTranslator{on: func(ctx context.Context, text string) (string, error) {
		if text == "cherry" {
			close(started)
			<-ctx.Done()
			return "", ctx.Err()
		}
		return "T " + text, nil
	}}
	a, x := project(t, small, f.use)
	root := a.current().root
	a.translateMissing()
	x.waitOn("translate-keep")
	x.click("translate-keep")
	<-started
	must(t, a.Leave())
	w, err := workspace.Open(root, workspace.Options{DraftDir: a.config.StateDir})
	must(t, err)
	defer w.Close()
	must(t, w.RestoreDraft())
	if k, _ := w.Key("Berry"); k.Translations[1].OneValue != "T Berry" {
		t.Errorf("the draft has %+v", k.Translations)
	}
}

func TestNewKey(t *testing.T) {
	a, x := project(t, small)
	x.key("n", ctrl)
	x.waitOn("new-key-create")
	x.click("new-key-create")
	x.waitText("The key is empty")
	x.click("new-key-name")
	x.typeText("apple")
	x.click("new-key-create")
	x.waitText("This key exists already")
	x.typeText("s")
	x.key(fluidui.KeyEnter, plain)
	x.wait(func() bool { return !a.newKey.open.Get() && x.on("key-title") && x.find("key-title").Text == "apples" })
	x.wait(func() bool { return x.ui.Focused() == "text:en:one" })
	x.typeText("Apples")
	if a.text("apples", "en") != "Apples" {
		t.Error("the text is lost")
	}

	x.click("new-key")
	x.waitOn("new-key-create")
	if x.find("new-key-name").Text != "" {
		t.Error("the form still has the key before")
	}
	x.click("new-key-name")
	x.typeText("birds")
	x.click("new-key-kind::plural")
	x.click("new-key-create")
	x.wait(func() bool { return x.exists("text:en:other") })
	x.key("z", ctrl) // Inside a field, this is not about the key.
	if _, ok := a.current().ws.Key("birds"); !ok {
		t.Error("the key is gone")
	}
}

func TestUndo(t *testing.T) {
	a, x := project(t, small)
	x.pick("Berry")
	x.click("text:fr:one")
	x.typeText("Baie")
	x.wait(func() bool { return !x.find("undo").Disabled })
	x.pick("Berry") // Out of the field.
	x.key("z", ctrl)
	x.wait(func() bool { return x.find("text:fr:one").Text == "" })
	x.key("Z", ctrlShift)
	x.wait(func() bool { return x.find("text:fr:one").Text == "Baie" })
	x.click("undo")
	x.wait(func() bool { return a.text("Berry", "fr") == "" })
	x.click("redo")
	x.wait(func() bool { return a.text("Berry", "fr") == "Baie" })
}

func TestRefusedRedo(t *testing.T) {
	content := files{
		"a.go":       "package a\n",
		"tr/en.json": `{"old": "Old"}`,
	}
	a, x := project(t, content)
	w := a.current().ws
	must(t, w.RemoveUnused([]engine.Key{"old"}))
	w.Undo()
	write(t, a.current().root, files{"a.go": calls(`lokyn.L("old")`)})
	x.wait(func() bool { return x.count("Unused") == "0" })
	x.wait(func() bool { return !x.find("redo").Disabled })
	x.click("redo")
	x.waitText("so it was not removed")
}

func TestListByKeyboard(t *testing.T) {
	a, x := project(t, small)
	x.key("f", ctrl)
	if x.ui.Focused() != searchField {
		t.Fatalf("focus on %q", x.ui.Focused())
	}
	x.key(fluidui.KeyDown, plain)
	x.wait(func() bool { return a.selected.Get().Key == "apple" && strings.HasPrefix(x.ui.Focused(), "keys:row:") })
	x.key(fluidui.KeyDown, plain)
	x.wait(func() bool { return a.selected.Get().Key == "Berry" && x.find("key-title").Text == "Berry" })
	x.key(fluidui.KeyEnter, plain)
	x.wait(func() bool { return x.ui.Focused() == "text:en:one" })

	// The next missing key, in the same language.
	x.click("text:fr:one")
	x.typeText("Baie")
	x.key(fluidui.KeyEnter, ctrl)
	x.wait(func() bool { return a.selected.Get().Key == "cherry" && x.ui.Focused() == "text:fr:one" })
	if a.text("Berry", "fr") != "Baie" || x.find("text:fr:one").Text != "" {
		t.Errorf("Berry %q, field %q", a.text("Berry", "fr"), x.find("text:fr:one").Text)
	}
	x.typeText("Cerise")
	x.key(fluidui.KeyEnter, ctrl)
	x.waitText("No other key in this list lacks a text")
	if a.text("cherry", "fr") != "Cerise" {
		t.Errorf("cherry %q", a.text("cherry", "fr"))
	}
}

func TestBrokenFiles(t *testing.T) {
	a, x := project(t, small)
	if x.on("broken") {
		t.Error("a notice without a reason")
	}
	write(t, a.current().root, files{"sub/broken.go": "package sub\nfunc {"})
	x.waitOn("broken")
	x.waitText("sub/broken.go")
	write(t, a.current().root, files{"sub/broken.go": "package sub\n"})
	x.wait(func() bool { return !x.on("broken") })
}

// The shortcuts of the page do nothing elsewhere.
func TestShortcutsOnlyOnThePage(t *testing.T) {
	a, x := start(t, testConfig(t))
	for _, k := range []fluidui.Key{"f", "r", "t", "n", "e", "z", fluidui.KeyEnter} {
		x.key(k, ctrl)
	}
	if a.newKey.open.Get() || !x.on("open") {
		t.Error("a shortcut worked on the start page")
	}
	a, x = project(t, small)
	x.key("n", ctrl)
	x.waitOn("new-key-create")
	x.key("t", ctrlShift)
	if a.translation.ask.Get() {
		t.Error("a second dialog opened")
	}
}

func TestAnotherProjectStartsAfresh(t *testing.T) {
	a, x := project(t, small)
	x.pick("Berry")
	x.filter("Missing")
	x.click(searchField)
	x.typeText("berr")
	x.waitNames("Berry")
	a.OpenProject(newProject(t, "second"))
	x.waitProject("second")
	x.waitNames("one", "two")
	if x.on("key-title") || a.filter.Get() != filterAll || a.search.Get() != "" {
		t.Error("the page still shows the project before")
	}
}

func TestWorkspaceInASmallWindow(t *testing.T) {
	t.Parallel()
	c := testConfig(t)
	c.Path = newProject(t, "shop")
	a := New(c)
	x := mount(t, 480, 400, a.Content())
	t.Cleanup(func() { _ = a.Leave() })
	a.Attach(x.ui)
	x.waitOn("project-name")
	x.waitNames("one", "two")
	x.pick("one")
	for _, id := range []string{backButton, translateSmall, searchField, filterSelect, "text:en:one", "text:fr:one"} {
		x.reach(id)
	}
	for _, w := range x.ui.Inspect() {
		if !w.Hidden && w.Text != "" && w.Bounds.X+w.Bounds.W > 480 {
			t.Errorf("%q ends at %v", w.Text, w.Bounds.X+w.Bounds.W)
		}
	}
	a.fail(errors.New(strings.Repeat("some reason ", 30)))
	x.settle()
	x.reach("text:fr:one")
	x.reach(searchField)
}

// The list may not show the search yet when the user goes on.
func TestListRightAfterSearch(t *testing.T) {
	for name, press := range map[string]struct {
		key  fluidui.Key
		mods fluidui.Modifiers
	}{"down": {fluidui.KeyDown, plain}, "next missing": {fluidui.KeyEnter, ctrl}} {
		t.Run(name, func(t *testing.T) {
			a, x := project(t, small)
			x.click(searchField)
			a.refreshing.Lock() // As if it took long.
			x.ui.TextInput("cherr")
			x.key(press.key, press.mods)
			x.settle()
			chosen, focused, names := a.selected.Get().Key, x.ui.Focused(), x.names()
			a.refreshing.Unlock()
			if chosen != "cherry" || focused == searchField || focused == "" || !slices.Equal(names, []string{"cherry"}) {
				t.Errorf("selected %q, focus %q, list %q", chosen, focused, names)
			}
		})
	}
}

// Down goes to the selected key, also if the list was scrolled away from it.
func TestEnterListOutOfView(t *testing.T) {
	var statements []string
	for i := range 200 {
		statements = append(statements, fmt.Sprintf(`lokyn.L("key %03d")`, i))
	}
	for _, key := range []fluidui.Key{fluidui.KeyDown, fluidui.KeyEnter} {
		a, x := project(t, files{"a.go": calls(statements...)})
		x.pick("key 003")
		x.click(searchField)
		must(t, x.ui.ScrollTo(keyList, 0, 4000))
		x.settle()
		if slices.Contains(x.names(), "key 003") {
			t.Fatal("the selected key is still in view")
		}
		x.key(key, plain)
		x.wait(func() bool { return strings.HasPrefix(x.ui.Focused(), "keys:row:") })
		if name := x.find(x.ui.Focused() + ":name").Text; name != "key 003" || a.selected.Get().Key != "key 003" {
			t.Errorf("focus on %q, selected %q", name, a.selected.Get().Key)
		}
	}
}

// The list only scrolls to a key when it is asked to.
func TestRevealOnce(t *testing.T) {
	var statements []string
	for i := range 200 {
		statements = append(statements, fmt.Sprintf(`lokyn.L("key %03d")`, i))
	}
	for name, before := range map[string]func(a *App){
		"same list":      func(*App) {},
		"another filter": func(a *App) { a.filter.Set(filterUnused) },
		"another search": func(a *App) { a.search.Set("nothing like it") },
	} {
		t.Run(name, func(t *testing.T) {
			a, x := project(t, files{"a.go": calls(statements...)})
			// Without the loop there is one refresh at a time.
			s := a.current()
			s.stop()
			before(a)
			a.refresh(s)
			x.settle()
			a.reveal("key 150")
			a.refresh(s)
			x.settle()
			if !slices.Contains(x.names(), "key 150") {
				t.Fatalf("the list shows %q", x.names())
			}
			must(t, x.ui.ScrollTo(keyList, 0, 0))
			a.refresh(s)
			x.settle()
			if !slices.Contains(x.names(), "key 000") {
				t.Errorf("the list scrolled to %q", x.names())
			}
		})
	}
}

func TestInfoGoes(t *testing.T) {
	for name, do := range map[string]func(a *App, x *harness){
		"selection": func(_ *App, x *harness) { x.pick("apple") },
		"filter":    func(_ *App, x *harness) { x.filter("Missing") },
		"search":    func(_ *App, x *harness) { x.click(searchField); x.typeText("a") },
	} {
		t.Run(name, func(t *testing.T) {
			a, x := project(t, small)
			a.info.Set("a note")
			x.waitOn("info")
			do(a, x)
			if x.on("info") {
				t.Error("the note stays")
			}
		})
	}
}

// The question counts what the job will translate.
func TestQuestionLeavesUnusedOut(t *testing.T) {
	a, x := project(t, files{"a.go": calls(`lokyn.L("apple")`), "tr/en.json": `{"old": "Old"}`})
	if n := a.current().ws.Counts().Missing; n != 2 {
		t.Fatalf("%d missing", n)
	}
	x.key("t", ctrlShift)
	x.waitOn("translate-replace")
	if text := a.translation.text.Get(); !strings.HasPrefix(text, "1 keys lack a text.") {
		t.Errorf("the question is %q", text)
	}
	x.click("translate-cancel")
	x.wait(func() bool { return !a.translation.ask.Get() })
	for _, lang := range []engine.Lang{"en", "fr"} {
		must(t, a.current().ws.SetText("apple", lang, workspace.FormOne, "x"))
	}
	x.key("t", ctrlShift)
	x.waitOn("translate-replace")
	if text := a.translation.text.Get(); !strings.HasPrefix(text, "No key that the code uses lacks a text.") {
		t.Errorf("the question is %q", text)
	}
	if x.on("translate-keep") {
		t.Error("keeping would do nothing")
	}
}

// A narrow window can cut the name of a filter, but not its count.
func TestFilterCountComesFirst(t *testing.T) {
	for _, option := range filterOptions([]filterRow{{filterMissing, "Übersetzung fehlt", 36}}) {
		if option.Label != "36 · Übersetzung fehlt" || option.Value != filterMissing {
			t.Errorf("option %+v", option)
		}
	}
}
