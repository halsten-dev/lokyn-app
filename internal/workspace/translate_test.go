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
}

func (f *fake) Translate(ctx context.Context, text string, source, target engine.Lang) (string, error) {
	f.mu.Lock()
	f.texts = append(f.texts, text)
	f.mu.Unlock()
	if source != "en" {
		return "", fmt.Errorf("source %s", source)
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
	if got.Translated != translated || !slices.Equal(got.Rejected, rejected) {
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
	requireResult(t, result, 2, "b")
	requireTexts(t, w, "b", "en=b fr=")
	requireTexts(t, w, "c", "en=c fr=mine")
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
	must(t, w.ConfirmRename(typo, corrected))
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
