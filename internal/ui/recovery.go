package ui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const restoreButton = "restore"

// recovery is the decision about the draft of an earlier session.
type recovery struct {
	drawn, asked    gate[draftBase]
	note, askedNote *fluidui.Property[string]
}

func newRecovery() recovery {
	return recovery{note: fluidui.NewProperty(""), askedNote: fluidui.NewProperty("")}
}

// draftBase is everything that the decision is based on.
type draftBase struct {
	project          string
	pending, blocked bool
	saved            int64
	files, languages string
	problem          string
}

func (a *App) draftBase() draftBase {
	v := a.view.Get()
	return draftBase{v.Name, v.Pending, v.DraftBlocked, v.Draft.SavedAt.UnixNano(), v.Draft.Files, languageList(v.Draft.Languages), v.DraftProblem}
}

// recoveryQuestion asks what to do with the draft of an earlier session. The page shows it
// in place of the project, so that nothing can be edited before.
func (a *App) recoveryQuestion() fluidui.Element {
	saved := fluidui.Computed(a.view, func(v projectView) string {
		return fmt.Sprintf(lokyn.L("The app was closed with edits that were not exported. They were last saved on %s."),
			v.Draft.SavedAt.Local().Format("2006-01-02 15:04"))
	})
	changed := fluidui.Computed(a.view, func(v projectView) string {
		if !v.Draft.FilesChanged {
			return ""
		}
		return lokyn.L("The project's files have changed since. Your edits would be applied over the current files.")
	})
	languages := fluidui.Computed(a.view, func(v projectView) string {
		if len(v.Draft.Languages) == 0 {
			return ""
		}
		return fmt.Sprintf(lokyn.L("The edits need languages that the project does not have now: %s. Add them in the project settings, and then restore. Or close the project, go back to the version of the project that has them, and open it again. Until then the edits stay as they are."),
			languageList(v.Draft.Languages))
	})
	idle := fluidui.Computed(a.deciding, func(busy bool) bool { return !busy })
	r := &a.recovery
	return fluidui.FlexColumn(
		fluidui.Text(lokyn.L("Restore your earlier edits?")).Weight(600).FontSize(16),
		fluidui.Text("").ID("draft-saved").BindText(saved),
		fluidui.Text("").ID("draft-changed").BindText(changed).BindVisible(filled(changed)),
		fluidui.Text("").ID("draft-languages").BindText(languages).Tone(fluidui.ToneWarning).Fluid().BindVisible(filled(languages)),
		fluidui.Text(lokyn.L("Restoring writes nothing into the project until you export.")).Muted(),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Restore edits")).ID(restoreButton).BindEnabled(idle).OnClick(a.restoreDraft),
			fluidui.Button(lokyn.L("Discard…")).ID("discard").Variant(fluidui.Outline).BindEnabled(idle).OnClick(a.askToDiscard),
			fluidui.Button(lokyn.L("Project settings")).ID("recovery-settings").Variant(fluidui.Outline).BindEnabled(idle).
				BindVisible(filled(languages)).OnClick(a.openProjectSettings),
		).Gap(8),
		smallText("recovery-note", r.note),
	).Gap(12).Fluid().BindVisible(fluidui.Computed(a.view, func(v projectView) bool { return v.Pending })).
		WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) { r.drawn.draw(a, ui, w, a.draftBase()) })
}

// draftNotice tells that edits are not protected, and offers what can change that.
func (a *App) draftNotice() fluidui.Element {
	blocked := fluidui.Computed(a.view, func(v projectView) bool { return v.DraftBlocked })
	idle := fluidui.Computed(a.deciding, func(busy bool) bool { return !busy })
	return notice("draft-problem", fluidui.ToneWarning, fluidui.Computed(a.view, func(v projectView) string { return v.DraftProblem }),
		fluidui.Button(lokyn.L("Try again")).ID("draft-retry").Variant(fluidui.Outline).BindEnabled(idle).BindVisible(blocked).
			OnClick(func() { a.decide((*workspace.Workspace).RetryDraft) }),
		fluidui.Button(lokyn.L("Discard…")).ID("draft-aside").Variant(fluidui.Outline).BindEnabled(idle).BindVisible(blocked).
			OnClick(a.askToDiscard))
}

func draftProblemText(err error, blocked bool) string {
	if !blocked {
		return lokyn.L("There is a problem with the recovery copy, which protects edits that are not exported.") + "\n" + detail(err)
	}
	return lokyn.L("The earlier recovery copy cannot be used, so edits that are not exported are not protected. Correct the cause and try again, or discard that copy. Until then, export often.") +
		"\n" + detail(err)
}

func (a *App) restoreDraft() {
	r := &a.recovery
	if !r.drawn.allows(a, a.draftBase()) {
		a.tellTooEarly(r.note)
		return
	}
	s, seen := a.current(), a.view.Get().Draft
	a.decide(func(w *workspace.Workspace) error {
		// The window may not know yet that a file has changed.
		told := a.outside.Get()
		changed, err := w.CheckDisk()
		if err != nil {
			return err
		}
		a.outside.Set(changed && w.Dirty())
		if !told && a.outside.Get() {
			err = workspace.ErrDraftOutdated
		} else {
			err = w.RestoreSeen(seen)
		}
		if errors.Is(err, workspace.ErrDraftOutdated) {
			a.post(func(*fluidui.UI) { // The page asks again.
				if a.current() == s {
					a.tellTooEarly(r.note)
				}
			})
			return nil
		}
		return err
	})
}

func languageList(langs []engine.Lang) string {
	names := make([]string, len(langs))
	for i, lang := range langs {
		names[i] = string(lang)
	}
	return strings.Join(names, ", ")
}

func (a *App) askToDiscard() {
	a.recovery.askedNote.Set("")
	a.askDiscard.Set(true)
}

// discardDraft deletes a draft, or puts the file aside if nobody can tell what is in it.
func (a *App) discardDraft() {
	r, base := &a.recovery, a.draftBase()
	if !r.asked.allows(a, base) {
		a.tellTooEarly(r.askedNote)
		return
	}
	a.askDiscard.Set(false)
	switch {
	case base.pending:
		a.decide((*workspace.Workspace).DiscardDraft)
	case base.blocked:
		a.decide(func(w *workspace.Workspace) error {
			kept, err := w.SetDraftAside()
			if err == nil && kept != "" {
				a.info.Set(fmt.Sprintf(lokyn.L("Edits are protected from now on. The earlier recovery copy is now in %s. Delete it if you do not need it."), kept))
			}
			return err
		})
	}
}

func (a *App) discardDialog() fluidui.Element {
	r := &a.recovery
	about := fluidui.Computed(a.view, func(v projectView) string {
		if v.DraftBlocked {
			return lokyn.L("The app cannot read what is in it. The file is moved aside, not deleted, and edits are protected from then on.")
		}
		return lokyn.L("They cannot be brought back.")
	})
	confirm := fluidui.Button(lokyn.L("Discard edits")).ID("discard-confirm").Variant(fluidui.Destructive).OnClick(a.discardDraft)
	confirm.Widget.OnPointer = a.notePress
	return question(
		fluidui.Text("").ID("discard-about").BindText(about).Fluid(),
		smallText("discard-note", r.askedNote),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Keep")).ID("discard-cancel").Variant(fluidui.Outline).CloseTarget("discard-ask"),
			confirm,
		).WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
			if a.askDiscard.Get() { // A closed dialog is not hidden.
				r.asked.draw(a, ui, w, a.draftBase())
			}
		}),
	).ID("discard-ask").Title(lokyn.L("Discard the earlier edits?")).BindOpen(a.askDiscard).
		OnOpenChange(a.focusFirst("discard-cancel"))
}

// decide does something with the draft. The workspace tells refresh when it is done.
func (a *App) decide(what func(*workspace.Workspace) error) {
	s := a.current()
	if s == nil || a.deciding.Get() {
		return
	}
	a.problem.Set("")
	a.recovery.note.Set("")
	a.deciding.Set(true)
	if !s.run(func(ctx context.Context) {
		defer a.deciding.Set(false)
		a.translation.finish(ctx)
		// The parts that were left out stay on the page, so they need no message here.
		if err := what(s.ws); err != nil && !errors.Is(err, workspace.ErrDraftIncomplete) {
			a.fail(err)
		}
	}) {
		a.deciding.Set(false)
	}
}

// leftOutNotice has the earlier edits that could not be restored as a text to select and copy.
func (a *App) leftOutNotice() fluidui.Element {
	left := fluidui.Computed(a.view, func(v projectView) string { return v.LeftOut })
	text := fluidui.Textarea().ID("left-out-text").AccessibleName(lokyn.L("Earlier edits that were left out")).BindValue(left).Fluid().
		Height(fluidui.Px(96))
	text.Widget.ReadOnly = true
	return fluidui.FlexColumn(
		fluidui.FlexRow(
			fluidui.Text(lokyn.L("These earlier edits do not fit the project any more and were left out. Copy what you still need: the app keeps them only until you export or discard your edits.")).
				Tone(fluidui.ToneWarning).FontSize(14).Grow(1).Basis(fluidui.Px(0)).MinWidth(fluidui.Px(0)),
			fluidui.Button(lokyn.L("Copy")).ID("left-out-copy").Variant(fluidui.Outline).OnClick(func() { a.copyText(left.Get()) }),
		).Gap(12).Align(fluidui.AlignCenter).Fluid(),
		text,
	).ID("left-out").Gap(8).Padding(10, 12, 10, 12).Fluid().NoShrink().
		Background(fluidui.Solid(fluidui.ColorMuted)).Radius(8).BindVisible(filled(left))
}

func (a *App) copyText(text string) {
	ui := a.ui.Load()
	if ui == nil || ui.Clipboard == nil {
		return
	}
	if err := ui.Clipboard.WriteText(text); err != nil {
		a.problem.Set(lokyn.L("The text could not be copied. Select it and copy it yourself.") + "\n" + detail(err))
		return
	}
	ui.Announce(lokyn.L("Copied."))
}
