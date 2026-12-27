package ui

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// translation is the translation job, of which there is one at a time, and what the last
// one did.
type translation struct {
	running  *fluidui.Property[bool]
	progress *fluidui.Property[progress]
	result   *fluidui.Property[string]
	rejected *fluidui.Property[[]rejectedKey]

	// The question before a job. start belongs to the UI thread.
	ask, canKeep *fluidui.Property[bool]
	title, text  *fluidui.Property[string]
	start        func(replace bool)
	noKey        *fluidui.Property[bool]

	mu     *sync.Mutex
	cancel context.CancelFunc // Nil if no job runs.
	done   chan struct{}      // Closed when the last job ends.
}

// progress counts keys. Total is 0 if there is nothing to count.
type progress struct{ Done, Total int }

// rejectedKey is a key with a text that DeepL could not translate.
type rejectedKey struct {
	Key          engine.Key
	Name, Reason string
}

func newTranslation() translation {
	on, text := fluidui.NewProperty[bool], fluidui.NewProperty[string]
	return translation{running: on(false), progress: fluidui.NewProperty(progress{}), result: text(""),
		rejected: fluidui.NewProperty([]rejectedKey(nil)), ask: on(false), canKeep: on(false), title: text(""), text: text(""),
		noKey: on(false), mu: &sync.Mutex{}}
}

func (t *translation) idle() fluidui.Ref[bool] {
	return fluidui.Computed(t.running, func(on bool) bool { return !on })
}

// reset forgets the last result.
func (t *translation) reset() {
	t.result.Set("")
	t.rejected.Set(nil)
}

// stop cancels the job, if one runs. What has arrived is kept.
func (t *translation) stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cancel != nil {
		t.cancel()
	}
}

// finish cancels the job, if one runs, and waits until what has arrived is in the project.
func (t *translation) finish(ctx context.Context) {
	t.stop()
	t.mu.Lock()
	done := t.done
	t.mu.Unlock()
	if done == nil {
		return
	}
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// translator returns the translation service, or nil without a DeepL key.
func (a *App) translator() workspace.Translator {
	a.mu.Lock()
	key := a.settings.DeepLKey.Text()
	a.mu.Unlock()
	if key == "" {
		return nil
	}
	return a.newTranslator(key)
}

// canTranslate tells the user why no job can start now, if so.
func (a *App) canTranslate() (*session, bool) {
	s := a.current()
	if s == nil {
		return nil, false
	}
	if a.translation.running.Get() {
		a.info.Set(message(workspace.ErrTranslating))
		return nil, false
	}
	if a.translator() == nil {
		a.translation.noKey.Set(true)
		return nil, false
	}
	return s, true
}

// translateSelected fills the other languages of the selected key. It asks first if that
// can replace texts.
func (a *App) translateSelected() {
	chosen := a.selected.Get()
	if !chosen.On || !isKeys(a.filter.Get()) { // Otherwise the user does not see it.
		a.info.Set(lokyn.L("First select a key in the list."))
		return
	}
	s, ok := a.canTranslate()
	if !ok || a.detail.session != s || a.detail.key != chosen {
		return // The key was selected just now, and the user does not see its texts yet.
	}
	start := func(replace bool) {
		a.translate(s, func(ctx context.Context) (workspace.TranslateResult, error) {
			return s.ws.TranslateKey(ctx, chosen.Key, replace)
		})
	}
	if !s.ws.WouldReplace(chosen.Key) {
		start(false)
		return
	}
	k, _ := s.ws.Key(chosen.Key)
	t := &a.translation
	t.title.Set(lokyn.L("Replace existing texts?"))
	t.text.Set(lokyn.L("Some languages of this key have a text already."))
	t.canKeep.Set(k.Missing)
	t.start = start
	t.ask.Set(true)
}

// translateMissing asks what to do with existing texts and then translates all keys.
func (a *App) translateMissing() {
	s, ok := a.canTranslate()
	if !ok {
		return
	}
	n := 0
	for _, row := range s.ws.Keys(workspace.FilterMissing, "") {
		if !row.Unused {
			n++
		}
	}
	missing := lokyn.L("No key that the code uses lacks a text.")
	if n > 0 {
		missing = fmt.Sprintf(lokyn.P("%d keys lack a text. DeepL translates them from the main language.", n), n)
	}
	t := &a.translation
	t.title.Set(lokyn.L("Translate missing texts?"))
	t.text.Set(missing + " " +
		lokyn.L("Replace also translates the texts again that you have already. Unused keys are left out."))
	t.canKeep.Set(n > 0)
	t.start = func(replace bool) {
		a.translate(s, func(ctx context.Context) (workspace.TranslateResult, error) {
			return s.ws.TranslateMissing(ctx, replace, func(done, total int) { t.progress.Set(progress{done, total}) })
		})
	}
	t.ask.Set(true)
}

// translate runs a job in the background. Leaving the project cancels it.
func (a *App) translate(s *session, job func(context.Context) (workspace.TranslateResult, error)) {
	t := &a.translation
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.cancel != nil {
		return
	}
	mine, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	// All of this before the job, which can be at its end before run returns.
	lastResult, lastRejected, last := t.result.Get(), t.rejected.Get(), t.done
	t.cancel, t.done = cancel, done
	t.reset()
	t.progress.Set(progress{})
	t.running.Set(true)
	if !s.run(func(ctx context.Context) {
		defer close(done)
		defer context.AfterFunc(ctx, cancel)()
		result, err := job(mine)
		cancel()
		text := translatedText(result, err)
		rejected := make([]rejectedKey, len(result.Rejected))
		for i, r := range result.Rejected {
			rejected[i] = rejectedKey{r.Key, oneLine(string(r.Key)), rejectedText(r)}
		}
		t.rejected.Set(rejected)
		t.result.Set(text)
		t.mu.Lock()
		t.cancel = nil
		t.running.Set(false)
		t.mu.Unlock()
		a.post(func(ui *fluidui.UI) { ui.Announce(text) })
	}) {
		cancel()
		t.cancel, t.done = nil, last
		t.running.Set(false)
		t.rejected.Set(lastRejected)
		t.result.Set(lastResult)
	}
}

// translationPanel shows the job and then its result.
func (a *App) translationPanel() fluidui.Element {
	t := &a.translation
	text := fluidui.Computed(t.progress, func(p progress) string {
		if p.Total == 0 {
			return lokyn.L("Translating…")
		}
		return fmt.Sprintf(lokyn.P("Translating: %d of %d keys", p.Total), p.Done, p.Total)
	})
	part := fluidui.Computed(t.progress, func(p progress) float64 { return float64(p.Done) / float64(max(p.Total, 1)) })
	chosen := fluidui.NewProperty(rejectedKey{})
	list := openRows(fluidui.List(t.rejected, func(r rejectedKey) fluidui.Element {
		return fluidui.FlexColumn(
			fluidui.Text(r.Name).ID("name").Weight(500).Truncate(),
			fluidui.Text(r.Reason).ID("reason").Muted().FontSize(13),
		).Gap(2).Padding(2, 0, 2, 0)
	}).ID("rejected").Key(func(r rejectedKey) string {
		if r.Name == "" {
			return ""
		}
		return "=" + string(r.Key)
	}).Select(chosen).Element, func() { a.reveal(chosen.Get().Key) })
	some := fluidui.Computed(t.rejected, func(all []rejectedKey) bool { return len(all) > 0 })
	// It is as high as its rows, up to a limit.
	fit := func(ui *fluidui.UI, w *fluidui.Widget) {
		_, height := slotOf(ui, "rejected", 0)
		w.Flex.Height = fluidui.Px(min(max(height, 44)*float64(len(t.rejected.Get())), 140))
	}
	box := func(e fluidui.Element) fluidui.Element {
		return e.Padding(10, 12, 10, 12).Fluid().NoShrink().Background(fluidui.Solid(fluidui.ColorMuted)).Radius(8)
	}
	return fluidui.FlexColumn(
		box(fluidui.FlexRow(
			fluidui.Text("").ID("translating").BindText(text).NoShrink(),
			fluidui.NewProgress(0).BindNumber(part).AccessibleName(lokyn.L("Progress")).
				Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(20)),
			fluidui.Button(lokyn.L("Cancel")).ID("translate-stop").Variant(fluidui.Outline).OnClick(t.stop),
		).Gap(12).Align(fluidui.AlignCenter)).BindVisible(t.running),
		box(fluidui.FlexColumn(
			fluidui.FlexRow(
				fluidui.Text("").ID("translated-text").BindText(t.result).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
				fluidui.Button(lokyn.L("Close")).ID("translated-close").Variant(fluidui.Ghost).OnClick(t.reset),
			).Gap(12).Align(fluidui.AlignCenter).Fluid(),
			list.Fluid().Height(fluidui.Px(44)).NoShrink().WithBeforeLayout(fit).BindVisible(some),
		).Gap(6)).ID("translated").BindVisible(filled(t.result)),
	).Fluid().NoShrink().BindVisible(fluidui.Computed2(t.running, t.result, func(on bool, text string) bool { return on || text != "" }))
}

func (a *App) translationDialog() fluidui.Element {
	t := &a.translation
	answer := func(replace bool) func() {
		return func() {
			if start := t.start; start != nil {
				t.start = nil
				start(replace)
			}
		}
	}
	return fluidui.AlertDialog(fluidui.FlexRow(
		fluidui.Button(lokyn.L("Cancel")).ID("translate-cancel").Variant(fluidui.Outline).CloseTarget("translate-ask"),
		fluidui.Button(lokyn.L("Replace")).ID("translate-replace").Variant(fluidui.Outline).CloseTarget("translate-ask").
			OnClick(answer(true)),
		fluidui.Button(lokyn.L("Keep existing text")).ID("translate-keep").CloseTarget("translate-ask").
			OnClick(answer(false)).BindVisible(t.canKeep),
	).Wrap()).ID("translate-ask").BindTitle(t.title).BindDescription(t.text).BindOpen(t.ask).
		OnOpenChange(func(open bool) {
			if !open {
				return
			}
			first := "translate-cancel"
			if t.canKeep.Get() {
				first = "translate-keep"
			}
			a.post(func(ui *fluidui.UI) { ui.FocusWidget(first) })
		})
}

func (a *App) noDeepLDialog() fluidui.Element {
	return fluidui.AlertDialog(fluidui.FlexRow(
		fluidui.Button(lokyn.L("Cancel")).ID("no-deepl-cancel").Variant(fluidui.Outline).CloseTarget("no-deepl"),
		fluidui.Button(lokyn.L("Open settings")).ID("no-deepl-settings").CloseTarget("no-deepl").
			OnClick(a.showSettings),
	)).ID("no-deepl").Title(lokyn.L("Translate with DeepL")).
		Description(lokyn.L("The app translates with DeepL, which needs a key of a DeepL account. A free account is enough. Enter the key in the settings.")).
		CancelID("no-deepl-settings").BindOpen(a.translation.noKey)
}

// rejectedText tells for each language why the text was not translated.
func rejectedText(r workspace.Rejection) string {
	var reasons []string
	langs := map[string][]string{}
	for _, l := range r.Reasons() {
		text := reason(l.Err)
		if langs[text] == nil {
			reasons = append(reasons, text)
		}
		langs[text] = append(langs[text], string(l.Lang))
	}
	for i, text := range reasons {
		reasons[i] = strings.Join(langs[text], ", ") + ": " + text
	}
	return strings.Join(reasons, "\n")
}
