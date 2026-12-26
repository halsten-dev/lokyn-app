package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/deepl"
)

var (
	ErrNoTranslator = errors.New("there is no translation service; enter a DeepL key in the app settings")
	// ErrTranslating refuses a second translation job.
	ErrTranslating = errors.New("a translation is already running; wait for it or cancel it")

	// ErrNoTranslation is about one text only, like deepl.ErrText.
	ErrNoTranslation = errors.New("the service answered with an empty text; translate it by hand")
)

// TranslateResult tells what a translation job did, also when it failed.
type TranslateResult struct {
	// Translated counts the texts that were filled with a translation.
	Translated int
	// Rejected holds the keys with a text that the service could not translate, or not
	// without losing a placeholder, each once.
	Rejected []Rejection
}

// Rejection tells why texts of a key were not translated.
type Rejection struct {
	Key engine.Key
	Err error // Names every language concerned.
}

// RejectedLanguage tells why a text was not translated to a language.
type RejectedLanguage struct {
	Lang engine.Lang
	Err  error
}

func (r *RejectedLanguage) Error() string {
	return fmt.Sprintf("translating to %q: %s", r.Lang, r.Err)
}

func (r *RejectedLanguage) Unwrap() error { return r.Err }

// Reasons takes Err apart.
func (r Rejection) Reasons() []*RejectedLanguage {
	var all []*RejectedLanguage
	var add func(err error)
	add = func(err error) {
		switch err := err.(type) {
		case *RejectedLanguage:
			all = append(all, err)
		case interface{ Unwrap() []error }:
			for _, part := range err.Unwrap() {
				add(part)
			}
		}
	}
	add(r.Err)
	return all
}

// SetTranslator replaces the translator, also by nil. A running job keeps its own.
func (w *Workspace) SetTranslator(t Translator) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.options.Translator = t
}

// WouldReplace reports whether translating the key with replace would overwrite text.
func (w *Workspace) WouldReplace(k engine.Key) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	row, _, ok := w.row(k)
	if !ok {
		return false
	}
	for _, f := range w.fields(k) {
		if r, ok := w.request(f, row, true); ok && r.old != "" {
			return true
		}
	}
	return false
}

// TranslateKey fills the other languages of a key from the main one. An empty main
// text is set to the key as well, unless every translation failed. Texts that are not
// empty are kept unless replace is true, and those edited during the job always.
//
// It is one undo step, made at the end. Until then nothing changes, and other edits
// are possible. A translation is dropped if its key, type, source or target has
// changed meanwhile. After an error or once ctx is cancelled, what is already
// translated is kept. A language that the service refuses is left out, and named in
// the error at the end.
func (w *Workspace) TranslateKey(ctx context.Context, k engine.Key, replace bool) (TranslateResult, error) {
	return w.translate(ctx, replace, nil, func() ([]KeyRow, error) {
		row, err := w.known(k)
		return []KeyRow{row}, err
	})
}

// TranslateMissing is TranslateKey for every key that is not unused, as one undo
// step. A text that cannot be translated does not stop it. progress, which may be
// nil, is called with the number of keys that are done.
func (w *Workspace) TranslateMissing(ctx context.Context, replace bool, progress func(done, total int)) (TranslateResult, error) {
	return w.translate(ctx, replace, progress, func() ([]KeyRow, error) {
		var rows []KeyRow
		for _, row := range w.keyIndex().rows {
			if !row.Unused && (replace || row.Missing) {
				rows = append(rows, row)
			}
		}
		return rows, nil
	})
}

// fill is a text for a field, with what it was made from.
type fill struct {
	field
	text string
	old  string // The text of the field.
	// source is the main text that was translated. It is the key if emptySource is
	// true. A fill of the main language has none.
	source      string
	emptySource bool
	// The type of the key and of the translation.
	keyPlural, plural bool
}

// job holds the results of a translation until they become one step. Writing each
// at once would put steps of the user between them.
type job struct {
	*Workspace
	translator Translator
	replace    bool
	before     *state // The one that the job started with.
	fills      map[field]fill
	refused    []engine.Lang // The target languages that the service refused.
	refusal    error         // Names them.
	result     TranslateResult
}

// translate runs a job for the keys that pick returns, which is called with the lock.
func (w *Workspace) translate(ctx context.Context, replace bool, progress func(done, total int), pick func() ([]KeyRow, error)) (result TranslateResult, err error) {
	if progress == nil {
		progress = func(int, int) {}
	}
	j, rows, err := w.startJob(replace, pick)
	if err != nil {
		return TranslateResult{}, err
	}
	defer func() {
		j.finish()
		result = j.result
	}()
	if len(rows) > 0 {
		progress(0, len(rows))
	}
	for i, row := range rows {
		if err := j.translateKey(ctx, row); err != nil {
			return result, errors.Join(err, j.refusal)
		}
		progress(i+1, len(rows))
	}
	return result, j.refusal
}

func (w *Workspace) startJob(replace bool, pick func() ([]KeyRow, error)) (*job, []KeyRow, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.options.Translator == nil {
		return nil, nil, ErrNoTranslator
	}
	if w.translating {
		return nil, nil, ErrTranslating
	}
	if _, err := w.mainLanguage(); err != nil {
		return nil, nil, err
	}
	rows, err := pick()
	if err != nil {
		return nil, nil, err
	}
	w.translating = true
	return &job{Workspace: w, translator: w.options.Translator, replace: replace, before: w.current, fills: make(map[field]fill)}, rows, nil
}

// translateKey requests the translations of a key. was is its state when the job
// started.
func (j *job) translateKey(ctx context.Context, was KeyRow) error {
	var mains []fill
	needed, translated := false, false
	for _, f := range j.begin(&was) {
		if ctx.Err() != nil {
			j.keep(mains, translated)
			return fmt.Errorf("translating key %q: %w", was.Key, ctx.Err())
		}
		r, main, ok := j.prepare(f, was)
		if main.text != "" {
			mains = append(mains, main)
		}
		if !ok {
			continue
		}
		needed = true
		if slices.Contains(j.refused, f.lang) {
			continue
		}
		text, err := j.translator.Translate(ctx, r.source, main.lang, f.lang)
		switch {
		case errors.Is(err, deepl.ErrLanguages):
			j.refuse(f.lang, err)
		case errors.Is(err, deepl.ErrPlaceholder), errors.Is(err, deepl.ErrText),
			err == nil && strings.TrimSpace(text) == "": // Text is never replaced by nothing.
			if err == nil {
				err = ErrNoTranslation
			}
			j.reject(f, err)
		case err != nil:
			j.keep(mains, translated)
			return fmt.Errorf("translating key %q to %q: %w", f.key, f.lang, err)
		default:
			r.text = text
			j.fills[f] = r
			translated = true
		}
	}
	j.keep(mains, translated || !needed)
	return nil
}

// keep adds the main texts set to the key to the results if wanted: a key whose
// translations all failed stays as it is.
func (j *job) keep(mains []fill, wanted bool) {
	for _, main := range mains {
		if wanted {
			j.fills[main.field] = main
		}
	}
}

// reject notes why a text was not translated. Both forms of a plural often fail for
// the same reason, which is noted once.
func (j *job) reject(f field, err error) {
	err = &RejectedLanguage{f.lang, err}
	i := slices.IndexFunc(j.result.Rejected, func(r Rejection) bool { return r.Key == f.key })
	if i < 0 {
		j.result.Rejected = append(j.result.Rejected, Rejection{f.key, err})
		return
	}
	if known := j.result.Rejected[i].Err; !strings.Contains(known.Error(), err.Error()) {
		j.result.Rejected[i].Err = errors.Join(known, err)
	}
}

// refuse leaves a target language out of the rest of the job.
func (j *job) refuse(lang engine.Lang, err error) {
	j.refused = append(j.refused, lang)
	j.refusal = errors.Join(j.refusal, fmt.Errorf("translating to %q: %w", lang, err))
}

// begin returns the fields of a key whose turn it is, and takes over a type that it
// got since the job started.
func (j *job) begin(was *KeyRow) []field {
	j.mu.Lock()
	defer j.mu.Unlock()
	if row, _, ok := j.row(was.Key); ok {
		was.Plural = row.Plural
	}
	return j.fields(was.Key)
}

// prepare returns the request for a field as it is now, if one is needed, and a fill
// of the main language. That has a text if the main text is empty.
func (j *job) prepare(f field, was KeyRow) (r, main fill, ok bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	main.field = field{f.key, j.project.ManagedLanguages[0], f.form}
	row, _, ok := j.row(f.key)
	if !ok || row.Plural != was.Plural || row.Unused && !was.Unused {
		return r, main, false
	}
	if now, ok := j.fieldNow(main.field, row); ok && now.old == "" {
		main = now
		main.text = string(f.key)
	}
	r, ok = j.request(f, row, j.replace)
	// A field that the user edited since the job started is theirs.
	return r, main, ok && r.old == j.before.text(f)
}

// fields returns every text field that a key can have, also those of the main
// language and of the other type.
func (w *Workspace) fields(k engine.Key) []field {
	var all []field
	for _, lang := range w.project.ManagedLanguages {
		all = append(all, field{k, lang, FormOne}, field{k, lang, FormOther})
	}
	return all
}

// fieldNow returns a fill without a text for a field, or false if the translation
// does not have that form.
func (w *Workspace) fieldNow(f field, row KeyRow) (fill, bool) {
	t := translation(f.key, f.lang, w.current.keys[f.key], row.Plural)
	return fill{field: f, old: textOf(t, f.form), keyPlural: row.Plural, plural: t.IsPlural}, f.form == FormOne || t.IsPlural
}

// request returns what to translate for a field, or false if there is nothing to do.
func (w *Workspace) request(f field, row KeyRow, replace bool) (fill, bool) {
	r, ok := w.fieldNow(f, row)
	if !ok || f.lang == w.project.ManagedLanguages[0] || r.old != "" && !replace {
		return r, false
	}
	r.source = w.mainText(f, row)
	if r.source == "" {
		r.source, r.emptySource = string(f.key), true
	}
	return r, strings.TrimSpace(r.source) != ""
}

// mainText returns the text that a field is translated from. A main text that is
// singular serves both forms.
func (w *Workspace) mainText(f field, row KeyRow) string {
	t := translation(f.key, w.project.ManagedLanguages[0], w.current.keys[f.key], row.Plural)
	if !t.IsPlural {
		return t.OneValue
	}
	return textOf(t, f.form)
}

// finish ends the job and makes the results that still fit one step.
func (j *job) finish() {
	_ = j.change(func() (bool, error) {
		j.translating = false
		next := &state{keys: maps.Clone(j.current.keys), links: j.current.links}
		changed := false
		for f, r := range j.fills {
			if !j.fits(r) {
				continue
			}
			if r.source != "" {
				j.result.Translated++
			}
			if r.text == r.old {
				continue
			}
			e := next.keys[f.key]
			t := translation(f.key, f.lang, e, r.plural)
			if f.form == FormOther {
				t.OtherValue = r.text
			} else {
				t.OneValue = r.text
			}
			next.keys[f.key] = e.withText(t)
			changed = true
		}
		if changed {
			j.commit(next)
		}
		return changed, nil
	})
}

// fits reports whether the key, the source and the field of a fill are what they
// were when it was made.
func (w *Workspace) fits(r fill) bool {
	row, _, ok := w.row(r.key)
	if !ok || row.Plural != r.keyPlural {
		return false
	}
	now, ok := w.fieldNow(r.field, row)
	if !ok || now.plural != r.plural || now.old != r.old {
		return false
	}
	if r.source == "" {
		return true
	}
	source := w.mainText(r.field, row)
	return source == r.source || source == "" && r.emptySource
}
