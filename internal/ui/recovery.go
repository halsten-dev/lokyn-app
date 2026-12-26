package ui

import (
	"context"
	"errors"
	"fmt"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const restoreButton = "restore"

// recoveryQuestion asks what to do with the draft of an earlier session. The page shows it
// in place of the project, so that nothing can be edited before.
func (a *App) recoveryQuestion() fluidui.Element {
	saved := fluidui.Computed(a.view, func(v projectView) string {
		return fmt.Sprintf(lokyn.L("The app was closed with edits that were not exported. They were last saved on %s."),
			v.SavedAt.Local().Format("2006-01-02 15:04"))
	})
	changed := fluidui.Computed(a.view, func(v projectView) string {
		if !v.FilesChanged {
			return ""
		}
		return lokyn.L("The project's files have changed since. Your edits would be applied over the current files.")
	})
	idle := fluidui.Computed(a.deciding, func(busy bool) bool { return !busy })
	return fluidui.FlexColumn(
		fluidui.Text(lokyn.L("Restore your earlier edits?")).Weight(600).FontSize(16),
		fluidui.Text("").ID("draft-saved").BindText(saved),
		fluidui.Text("").ID("draft-changed").BindText(changed).BindVisible(filled(changed)),
		fluidui.Text(lokyn.L("Restoring writes nothing into the project until you export.")).Muted(),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Restore edits")).ID(restoreButton).BindEnabled(idle).
				OnClick(func() { a.decide((*workspace.Workspace).RestoreDraft) }),
			fluidui.Button(lokyn.L("Discard…")).ID("discard").Variant(fluidui.Outline).BindEnabled(idle).
				OnClick(func() { a.askDiscard.Set(true) }),
		).Gap(8),
	).Gap(12).Fluid().BindVisible(fluidui.Computed(a.view, func(v projectView) bool { return v.Pending }))
}

func (a *App) discardDialog() fluidui.Element {
	return fluidui.AlertDialog(fluidui.FlexRow(
		fluidui.Button(lokyn.L("Keep")).ID("discard-cancel").Variant(fluidui.Outline).CloseTarget("discard-ask"),
		fluidui.Button(lokyn.L("Discard edits")).ID("discard-confirm").Variant(fluidui.Destructive).CloseTarget("discard-ask").
			OnClick(func() { a.decide((*workspace.Workspace).DiscardDraft) }),
	)).ID("discard-ask").Title(lokyn.L("Discard the earlier edits?")).
		Description(lokyn.L("They cannot be brought back.")).CancelID("discard-cancel").BindOpen(a.askDiscard)
}

// decide restores or discards the draft. The workspace tells refresh when it is done.
func (a *App) decide(what func(*workspace.Workspace) error) {
	s := a.current()
	if s == nil {
		return
	}
	a.problem.Set("")
	a.deciding.Set(true)
	if !s.run(func(context.Context) {
		defer a.deciding.Set(false)
		// The parts that were left out stay on the page, so they need no message here.
		if err := what(s.ws); err != nil && !errors.Is(err, workspace.ErrDraftIncomplete) {
			a.fail(err)
		}
	}) {
		a.deciding.Set(false)
	}
}
