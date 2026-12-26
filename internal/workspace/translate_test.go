package workspace

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/deepl"
)

var _ Translator = (*deepl.Client)(nil)

// fake is a translator that answers "fr(text)" and notes the texts. If on is set,
// it decides the answer.
type fake struct {
	mu    sync.Mutex
	texts []string
	on    func(ctx context.Context, text string) (string, error)
	// refused is a target language that the service does not know.
	refused engine.Lang
}

func (f *fake) Translate(ctx context.Context, text string, source, target engine.Lang) (string, error) {
	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.mu.Unlock()
	if source != "en" {
		return "", fmt.Errorf("source %s", source)
	}
	if target == f.refused {
		return "", fmt.Errorf("wrapped: %w", deepl.ErrLanguages)
	}
	if f.on != nil {
		return f.on(ctx, text)
	}
	return fmt.Sprintf("%s(%s)", target, text), nil
}

func (f *fake) requireSent(t *testing.T, want ...string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !slices.Equal(f.texts, want) {
		t.Errorf("sent %q, want %q", f.texts, want)
	}
	f.texts = nil
}

func openFake(t *testing.T, content files) (*Workspace, *fake, string) {
	t.Helper()
	root := newProject(t, content)
	w, f := open(t, root), &fake{}
	w.SetTranslator(f)
	return w, f, root
}

func requireResult(t *testing.T, got TranslateResult, translated int, rejected ...engine.Key) {
	t.Helper()
	var keys []engine.Key
	for _, r := range got.Rejected {
		keys = append(keys, r.Key)
		if r.Err == nil {
			t.Errorf("key %q was rejected without a reason", r.Key)
		}
	}
	if got.Translated != translated || !slices.Equal(keys, rejected) {
		t.Errorf("result = %+v, want %d and %q", got, translated, rejected)
	}
}

func TestTranslateKey(t *testing.T) {
	w, f, root := openFake(t, files{
		"a.go":       source(calls("a", "b", "c")),
		"tr/en.json": `{"a": "A", "b": "B", "u": "U", "s": " "}`,
		"tr/fr.json": `{"b": "old"}`,
	})
	before := snapshot(t, root)
	for k, want := range map[engine.Key]bool{"a": false, "b": true, "c": false, "unknown": false} {
		if got := w.WouldReplace(k); got != want {
			t.Errorf("WouldReplace(%q) = %v", k, got)
		}
	}
	run := func(k engine.Key, replace bool, translated int, texts string, sent ...string) {
		t.Helper()
		result, err := w.TranslateKey(t.Context(), k, replace)
		must(t, err)
		requireResult(t, result, translated)
		requireTexts(t, w, k, texts)
		f.requireSent(t, sent...)
	}
	run("b", false, 0, "en=B fr=old")
	if w.Dirty() {
		t.Error("dirty without a change")
	}
	run("a", false, 1, "en=A fr=fr(A)", "A")
	run("b", true, 1, "en=B fr=fr(B)", "B")
	run("c", false, 1, "en=c fr=fr(c)", "c")
	run("u", false, 1, "en=U fr=fr(U)", "U")
	run("s", false, 0, "en=  fr=")
	w.Undo() // u
	w.Undo() // The main text of c is part of the step.
	requireTexts(t, w, "c", "en= fr=")
	w.Undo()
	requireTexts(t, w, "b", "en=B fr=old")
	_, err := w.TranslateKey(t.Context(), "unknown", true)
	requireError(t, err, ErrUnknownKey)
	if after := snapshot(t, root); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Error("translating wrote to the project")
	}
}

func TestTranslatePlural(t *testing.T) {
	w, f, _ := openFake(t, files{
		"a.go":       source(`lokyn.P("p", 2)`, `lokyn.P("q", 2)`),
		"tr/en.json": `{"p": {"One": "1", "Other": "2"}, "q": {"Other": "many"}}`,
		"tr/fr.json": `{"p": {"Other": "deux", "many": "x"}}`,
	})
	if !w.WouldReplace("p") || w.WouldReplace("q") {
		t.Error("WouldReplace is wrong")
	}
	_, err := w.TranslateKey(t.Context(), "p", false)
	must(t, err)
	f.requireSent(t, "1")
	requireTexts(t, w, "p", "en=1/2 fr=fr(1)/deux+many:x")
	_, err = w.TranslateKey(t.Context(), "p", true)
	must(t, err)
	f.requireSent(t, "1", "2")
	requireTexts(t, w, "p", "en=1/2 fr=fr(1)/fr(2)+many:x")
	_, err = w.TranslateKey(t.Context(), "q", false)
	must(t, err)
	f.requireSent(t, "q", "many")
	requireTexts(t, w, "q", "en=q/many fr=fr(q)/fr(many)")
}

// The languages of a key can disagree on its type.
func TestTranslateBetweenTypes(t *testing.T) {
	w, _, _ := openFake(t, files{
		"a.go":       source(calls("a", "b")),
		"tr/en.json": `{"a": "A", "b": {"One": "1", "Other": "2"}}`,
		"tr/fr.json": `{"a": {"One": "", "Other": "x"}, "b": "y"}`,
	})
	_, err := w.TranslateMissing(t.Context(), true, nil)
	must(t, err)
	requireTexts(t, w, "a", "en=A fr=fr(A)/fr(A)")
	requireTexts(t, w, "b", "en=1/2 fr=fr(1)")
}

func TestTranslateMissing(t *testing.T) {
	w, f, _ := openFake(t, files{
		"a.go":       source(calls("a", "b", "c")),
		"tr/en.json": `{"a": "A", "b": "B", "unused": "U"}`,
		"tr/fr.json": `{"b": "old"}`,
	})
	must(t, w.CreateKey("manual", false))
	var steps []string
	progress := func(done, total int) {
		w.Counts() // No lock is held.
		steps = append(steps, fmt.Sprint(done, "/", total))
	}
	result, err := w.TranslateMissing(t.Context(), false, progress)
	must(t, err)
	requireResult(t, result, 3)
	f.requireSent(t, "A", "c", "manual")
	if got := strings.Join(steps, " "); got != "0/3 1/3 2/3 3/3" {
		t.Errorf("progress = %s", got)
	}
	requireTexts(t, w, "b", "en=B fr=old")
	requireTexts(t, w, "unused", "en=U fr=")
	check := func(a, c, manual string) {
		t.Helper()
		requireTexts(t, w, "a", a)
		requireTexts(t, w, "c", c)
		requireTexts(t, w, "manual", manual)
	}
	check("en=A fr=fr(A)", "en=c fr=fr(c)", "en=manual fr=fr(manual)")
	w.Undo()
	check("en=A fr=", "en= fr=", "en= fr=")
	must(t, w.Redo())
	check("en=A fr=fr(A)", "en=c fr=fr(c)", "en=manual fr=fr(manual)")

	_, err = w.TranslateMissing(t.Context(), true, nil)
	must(t, err)
	f.requireSent(t, "A", "B", "c", "manual")
	requireTexts(t, w, "b", "en=B fr=fr(B)")
}

func TestTranslateFailures(t *testing.T) {
	failure := errors.New("no network")
	w, f, _ := openFake(t, files{"a.go": source(calls("a", "b", "c", "d"))})
	f.on = func(_ context.Context, text string) (string, error) {
		if text == "c" {
			return "", failure
		}
		return "x" + text, nil
	}
	result, err := w.TranslateMissing(t.Context(), false, nil)
	requireError(t, err, failure)
	if !strings.Contains(fmt.Sprint(err), `"c"`) {
		t.Errorf("error %q does not name the key", err)
	}
	requireResult(t, result, 2)
	requireTexts(t, w, "a", "en=a fr=xa")
	requireTexts(t, w, "b", "en=b fr=xb")
	requireTexts(t, w, "d", "en= fr=")
	w.Undo()
	if w.CanUndo() || w.Dirty() {
		t.Error("a failed batch is not one step")
	}

	f.on = func(_ context.Context, text string) (string, error) {
		switch text {
		case "b":
			return "", fmt.Errorf("wrapped: %w", deepl.ErrPlaceholder)
		case "c":
			return " ", nil // Never replaces a text by nothing.
		}
		return "x" + text, nil
	}
	must(t, w.SetText("c", "fr", FormOne, "mine"))
	result, err = w.TranslateMissing(t.Context(), true, nil)
	must(t, err)
	requireResult(t, result, 2, "b", "c")
	requireTexts(t, w, "b", "en= fr=") // Without a translation, the main text stays empty.
	requireTexts(t, w, "c", "en= fr=mine")
	requireTexts(t, w, "d", "en=d fr=xd")
}

func TestTranslateWithoutTranslator(t *testing.T) {
	w := openFiles(t, files{"a.go": source(calls("a"))})
	_, err := w.TranslateKey(t.Context(), "a", false)
	requireError(t, err, ErrNoTranslator)
	_, err = w.TranslateMissing(t.Context(), false, nil)
	requireError(t, err, ErrNoTranslator)
	if w.Dirty() {
		t.Error("dirty")
	}
}

// running starts TranslateMissing and gives a function that waits for the request of
// a text and one that answers it. finish waits for the job.
type running struct {
	t       *testing.T
	asked   chan string
	answers chan string
	done    chan error
	result  TranslateResult
}

func start(ctx context.Context, t *testing.T, w *Workspace, f *fake, replace bool) *running {
	r := &running{t: t, asked: make(chan string), answers: make(chan string), done: make(chan error, 1)}
	f.on = func(ctx context.Context, text string) (string, error) {
		r.asked <- text
		select {
		case answer := <-r.answers:
			return answer, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	go func() {
		result, err := w.TranslateMissing(ctx, replace, nil)
		r.result = result
		r.done <- err
	}()
	return r
}

func (r *running) expect(text string) {
	r.t.Helper()
	select {
	case got := <-r.asked:
		if got != text {
			r.t.Fatalf("request for %q, want %q", got, text)
		}
	case err := <-r.done:
		r.t.Fatalf("the job ended with %v before %q", err, text)
	}
}

func (r *running) finish() error {
	r.t.Helper()
	select {
	case got := <-r.asked:
		r.t.Fatalf("request for %q", got)
		return nil
	case err := <-r.done:
		return err
	}
}

func TestTranslateDuringEdits(t *testing.T) {
	w, f, root := openFake(t, files{
		"a.go": source(calls("a", "b", "c", "d", "e", "f", "g")), "tr/en.json": `{"x": "X"}`,
	})
	must(t, w.SetText("a", "en", FormOne, "A"))
	r := start(t.Context(), t, w, f, false)
	r.expect("A")
	must(t, w.SetText("a", "fr", FormOne, "mine")) // The target.
	r.answers <- "1"
	r.expect("b")
	must(t, w.SetText("b", "en", FormOne, "B")) // The source.
	r.answers <- "2"
	r.expect("c")
	must(t, w.SetPlural("c", true)) // The type.
	r.answers <- "3"
	r.expect("d")
	must(t, w.SetText("e", "fr", FormOne, "E")) // Filled before it is sent: no request.
	must(t, w.CreateKey("k", false))
	write(t, root, files{"a.go": source(calls("a", "b", "c", "e", "g"))}) // d and f are gone.
	rescan(t, w)
	_, err := w.TranslateKey(t.Context(), "a", true)
	requireError(t, err, ErrTranslating)
	other := &fake{}
	w.SetTranslator(other) // The job keeps its own.
	r.answers <- "4"
	r.expect("g")
	must(t, w.UseKeyAsText("g")) // The text that was sent.
	w.Undo()
	must(t, w.Redo())
	r.answers <- "7"
	must(t, r.finish())
	requireResult(t, r.result, 1)
	other.requireSent(t)

	check := func(e, g string) {
		t.Helper()
		requireTexts(t, w, "a", "en=A fr=mine")
		requireTexts(t, w, "b", "en=B fr=")
		requireTexts(t, w, "c", "en=/ fr=/")
		requireTexts(t, w, "e", e)
		requireTexts(t, w, "g", g)
		requireKeys(t, w, FilterAll, "a b c e g k x")
	}
	check("en=e fr=E", "en=g fr=7")
	w.Undo()
	check("en= fr=E", "en=g fr=")
	must(t, w.Redo())
	check("en=e fr=E", "en=g fr=7")
	w.Undo()
	w.Undo() // The user's own steps follow.
	requireTexts(t, w, "g", "en= fr=")
	requireKeys(t, w, FilterAll, "a b c e g k x")
	w.Undo()
	requireKeys(t, w, FilterAll, "a b c e g x")
	for range 3 {
		must(t, w.Redo())
	}
	check("en=e fr=E", "en=g fr=7")

	_, err = w.TranslateKey(t.Context(), "b", false) // The job is over.
	must(t, err)
	other.requireSent(t, "B")
}

// Undoing an edit during a job is another change of the text.
func TestTranslateDuringUndo(t *testing.T) {
	w, f, _ := openFake(t, files{"a.go": source(calls("a", "b"))})
	must(t, w.SetText("b", "en", FormOne, "B"))
	must(t, w.SetText("a", "en", FormOne, "A"))
	r := start(t.Context(), t, w, f, false)
	r.expect("A")
	w.Undo()
	r.answers <- "1"
	r.expect("B")
	must(t, w.Redo())
	w.Undo()
	r.answers <- "2"
	must(t, r.finish())
	requireResult(t, r.result, 1)
	requireTexts(t, w, "a", "en= fr=")
	requireTexts(t, w, "b", "en=B fr=2")
	w.Undo()
	requireTexts(t, w, "b", "en=B fr=")
	w.Undo()
	requireTexts(t, w, "b", "en= fr=")
}

func TestTranslateCancelled(t *testing.T) {
	w, f, _ := openFake(t, files{"a.go": source(calls("a", "b", "c"))})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	changes := 0
	defer w.OnChange(func() { changes++ })()
	r := start(ctx, t, w, f, false)
	r.expect("a")
	r.answers <- "1"
	r.expect("b")
	must(t, w.SetText("c", "fr", FormOne, "mine"))
	cancel()
	requireError(t, r.finish(), context.Canceled)
	requireResult(t, r.result, 1)
	requireTexts(t, w, "a", "en=a fr=1")
	requireTexts(t, w, "c", "en= fr=mine")
	if changes != 2 {
		t.Errorf("%d notifications, want one for the edit and one for the batch", changes)
	}
	w.Undo()
	requireTexts(t, w, "a", "en= fr=")
	requireTexts(t, w, "c", "en= fr=mine")

	// Cancelled before it starts.
	_, err := w.TranslateMissing(ctx, false, nil)
	requireError(t, err, context.Canceled)
	requireTexts(t, w, "a", "en= fr=")
	if !w.CanRedo() {
		t.Error("a job that did nothing ended what can be redone")
	}
}

// A key that the user removed during the job stays removed, also on redo.
func TestTranslateRemovedKey(t *testing.T) {
	w, f, root := openFake(t, files{"a.go": source(calls("a", "b")), "tr/en.json": `{"a": "A", "b": "B"}`})
	r := start(t.Context(), t, w, f, false)
	r.expect("A")
	write(t, root, files{"a.go": source(calls("b"))})
	rescan(t, w)
	must(t, w.RemoveUnused([]engine.Key{"a"}))
	r.answers <- "1"
	r.expect("B")
	r.answers <- "2"
	must(t, r.finish())
	requireKeys(t, w, FilterAll, "b")
	w.Undo()
	requireKeys(t, w, FilterAll, "b")
	must(t, w.Redo())
	requireKeys(t, w, FilterAll, "b")
	requireTexts(t, w, "b", "en=B fr=2")
	w.Undo()
	w.Undo()
	requireTexts(t, w, "a", "en=A fr=")
}

// Steps on top of a batch can be repeated after a rescan, with every text.
func TestTranslateRedoAfterARescan(t *testing.T) {
	w, _, root := openFake(t, files{"a.go": source(calls(typo, "a"))})
	_, err := w.TranslateMissing(t.Context(), false, nil)
	must(t, err)
	must(t, w.SetText("a", "fr", FormOne, "mine"))
	write(t, root, files{"a.go": source(calls(corrected))})
	rescan(t, w)
	must(t, w.ConfirmRename(typo, corrected, true))
	must(t, w.RemoveUnused([]engine.Key{"a"}))
	for range 2 {
		for w.Undo() {
		}
		if w.Dirty() {
			t.Error("dirty after undoing everything")
		}
		requireKeys(t, w, FilterAll, corrected)
		rescan(t, w)
		must(t, w.Redo())
		requireTexts(t, w, typo, fmt.Sprintf("en=%s fr=fr(%[1]s)", typo))
		must(t, w.Redo())
		requireTexts(t, w, "a", "en=a fr=mine")
		must(t, w.Redo())
		requireTexts(t, w, corrected, fmt.Sprintf("en=%s fr=fr(%s)", corrected, typo))
		must(t, w.Redo())
		requireKeys(t, w, FilterAll, corrected)
	}
}

func TestTranslateConcurrentUse(t *testing.T) {
	w, _, _ := openFake(t, files{"a.go": source(calls("a", "b", "c"))})
	var all sync.WaitGroup
	for i := range 4 {
		all.Go(func() {
			for j := range 20 {
				_, _ = w.TranslateMissing(t.Context(), i%2 == 0, func(int, int) { w.Counts() })
				_, _ = w.TranslateKey(t.Context(), "a", true)
				w.WouldReplace("a")
				w.SetTranslator(&fake{})
				_ = w.SetText("b", "en", FormOne, fmt.Sprint(i, j))
				w.Undo()
				_ = w.Redo()
				if j%10 == 0 {
					_ = w.Rescan()
				}
			}
		})
	}
	all.Wait()
}

// Text that the user edits before its turn is as safe as while it is translated.
func TestTranslateReplaceKeepsEdits(t *testing.T) {
	w, f, _ := openFake(t, files{
		"a.go":       source(calls("a", "b", "c", "d")),
		"tr/en.json": `{"a": "A", "b": "B", "c": "C", "d": "D"}`,
		"tr/fr.json": `{"a": "1", "b": "2", "c": "3", "d": "4"}`,
	})
	r := start(t.Context(), t, w, f, true)
	r.expect("A")
	must(t, w.SetText("b", "fr", FormOne, "mine"))
	must(t, w.SetText("c", "en", FormOne, "new C"))
	must(t, w.SetText("d", "fr", FormOne, ""))
	r.answers <- "x"
	r.expect("new C")
	r.answers <- "y"
	must(t, r.finish())
	requireResult(t, r.result, 2)
	requireTexts(t, w, "a", "en=A fr=x")
	requireTexts(t, w, "b", "en=B fr=mine")
	requireTexts(t, w, "c", "en=new C fr=y")
	requireTexts(t, w, "d", "en=D fr=")
}

func TestTranslateFieldEmptiedAgain(t *testing.T) {
	w, f, _ := openFake(t, files{"a.go": source(calls("a", "b"))})
	r := start(t.Context(), t, w, f, false)
	r.expect("a")
	must(t, w.SetText("b", "fr", FormOne, "mine"))
	must(t, w.SetText("a", "en", FormOne, "a"))
	must(t, w.SetText("b", "fr", FormOne, ""))
	r.answers <- "1"
	r.expect("b")
	r.answers <- "2"
	must(t, r.finish())
	requireTexts(t, w, "a", "en=a fr=1")
	requireTexts(t, w, "b", "en=b fr=2")
}

func TestTranslateRefusedLanguage(t *testing.T) {
	root := t.TempDir()
	write(t, root, files{"a.go": source(calls("a", "b", "c"))})
	project, err := engine.ProjectNew(root, "tr", []string{"en", "en-GB", "fr"})
	must(t, err)
	must(t, engine.ProjectSave(&project))
	w, f := open(t, root), &fake{refused: "en-GB"}
	w.SetTranslator(f)
	result, err := w.TranslateMissing(t.Context(), false, nil)
	requireError(t, err, deepl.ErrLanguages)
	if !strings.Contains(fmt.Sprint(err), `"en-GB"`) {
		t.Errorf("error %q does not name the language", err)
	}
	requireResult(t, result, 3)
	f.requireSent(t, "a", "a", "b", "c") // en-GB is tried once.
	requireTexts(t, w, "a", "en=a en-GB= fr=fr(a)")
	requireTexts(t, w, "c", "en=c en-GB= fr=fr(c)")
	w.Undo()
	if w.Dirty() || w.CanUndo() {
		t.Error("not one step")
	}

	// Another failure still stops the job, and does not hide the language.
	failure := errors.New("no network")
	f.on = func(context.Context, string) (string, error) { return "", failure }
	_, err = w.TranslateMissing(t.Context(), false, nil)
	requireError(t, err, failure)
	requireError(t, err, deepl.ErrLanguages)
}

func TestTranslateFailedKeyChangesNothing(t *testing.T) {
	w, f, _ := openFake(t, files{"a.go": source(calls("a"), `lokyn.P("p", 2)`), "tr/fr.json": `{"a": "x"}`})
	must(t, w.SetText("a", "fr", FormOne, "y"))
	w.Undo()
	failure := errors.New("no network")
	for _, answer := range []error{failure, deepl.ErrPlaceholder, deepl.ErrText, deepl.ErrLanguages} {
		f.on = func(context.Context, string) (string, error) { return "", answer }
		result, err := w.TranslateKey(t.Context(), "p", false)
		rejected := answer == deepl.ErrPlaceholder || answer == deepl.ErrText
		if (err == nil) != rejected || (len(result.Rejected) == 1) != rejected {
			t.Errorf("%v: result %+v, error %v", answer, result, err)
		}
		requireTexts(t, w, "p", "en=/ fr=/")
		if w.Dirty() || !w.CanRedo() {
			t.Errorf("%v: dirty %v, can redo %v", answer, w.Dirty(), w.CanRedo())
		}
	}
	// One translation is enough.
	f.on = func(_ context.Context, text string) (string, error) {
		if len(f.texts) > 5 {
			return "", failure
		}
		return "x", nil
	}
	f.texts = make([]string, 4)
	_, err := w.TranslateKey(t.Context(), "p", false)
	requireError(t, err, failure)
	requireTexts(t, w, "p", "en=p/p fr=x/")
	// So is that none is needed.
	_, err = w.TranslateKey(t.Context(), "a", false)
	must(t, err)
	requireTexts(t, w, "a", "en=a fr=x")
}

func TestTranslateRejectedTellsWhy(t *testing.T) {
	root := t.TempDir()
	write(t, root, files{"a.go": source(`lokyn.P("p", 2)`, `lokyn.L("s")`)})
	project, err := engine.ProjectNew(root, "tr", []string{"en", "de", "fr"})
	must(t, err)
	must(t, engine.ProjectSave(&project))
	w, f := open(t, root), &fake{}
	w.SetTranslator(f)
	f.on = func(_ context.Context, text string) (string, error) {
		if text == "p" {
			return "", fmt.Errorf("lost {{.N}}: %w", deepl.ErrPlaceholder)
		}
		return " ", nil
	}
	result, err := w.TranslateMissing(t.Context(), false, nil)
	must(t, err)
	requireResult(t, result, 0, "p", "s")
	reason := result.Rejected[0].Err
	requireError(t, reason, deepl.ErrPlaceholder)
	for _, part := range []string{`"de"`, `"fr"`, "lost {{.N}}"} {
		if !strings.Contains(reason.Error(), part) {
			t.Errorf("reason %q does not contain %s", reason, part)
		}
	}
	if n := strings.Count(reason.Error(), `"de"`); n != 1 {
		t.Errorf("the reason for both forms is given %d times", n)
	}
	if reason := result.Rejected[1].Err.Error(); !strings.Contains(reason, "empty") {
		t.Errorf("reason for a blank answer = %q", reason)
	}
	for i, want := range []error{deepl.ErrPlaceholder, ErrNoTranslation} {
		var langs []engine.Lang
		for _, r := range result.Rejected[i].Reasons() {
			langs = append(langs, r.Lang)
			requireError(t, r, want)
		}
		if !slices.Equal(langs, []engine.Lang{"de", "fr"}) {
			t.Errorf("reasons for %q", langs)
		}
	}
}
