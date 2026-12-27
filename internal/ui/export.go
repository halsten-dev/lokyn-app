package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const exportConfirm = "export-confirm"

// exporting is an export, or a decision about files that were changed outside the app.
type exporting struct {
	busy, open  *fluidui.Property[bool]
	title, text *fluidui.Property[string]
	confirm     *fluidui.Property[string] // The text of the button.
	note        *fluidui.Property[string]
	hasReload   *fluidui.Property[bool]

	// These belong to the UI thread. A question is never changed, only replaced, so that
	// the same pointer means the same one.
	question *exportQuestion
	drawn    gate[*exportQuestion]
}

func newExporting() exporting {
	on, text := fluidui.NewProperty[bool], fluidui.NewProperty[string]
	return exporting{busy: on(false), open: on(false), title: text(""), text: text(""), confirm: text(""), note: text(""), hasReload: on(false)}
}

func (e *exporting) idle() fluidui.Ref[bool] {
	return fluidui.Computed(e.busy, func(on bool) bool { return !on })
}

// exportQuestion is what the user has to agree to.
type exportQuestion struct {
	session *session
	report  workspace.ExportReport
	edits   workspace.Unexported // Reloading drops them.
	leaving *leaving
}

// leaving is a wish to leave the project once its edits are exported.
type leaving struct {
	request int // It is outdated if there is a newer one.
	lists   string
	purpose purpose
}

func (a *App) export() { a.startExport(nil) }

// startExport exports, after a question if there is anything to confirm. l is nil if the
// project then stays open.
func (a *App) startExport(l *leaving) {
	a.fileJob(func(ctx context.Context, s *session) {
		for ctx.Err() == nil {
			q, err := a.askable(ctx, s, l)
			if err != nil {
				a.exportFailed(err)
				return
			}
			if q.report.NeedsConfirmation() {
				a.askExport(q, "")
				return
			}
			if a.exportAs(q) {
				return
			}
		}
	})
}

// decideFiles asks what to do with files that were changed outside the app.
func (a *App) decideFiles() {
	a.fileJob(func(ctx context.Context, s *session) {
		q, err := a.askable(ctx, s, nil)
		switch {
		case err != nil:
			a.exportFailed(err)
		case len(q.report.ChangedOnDisk) > 0:
			a.askExport(q, "")
		default: // Exporting now is more than the user asked for.
			a.checkDisk(s)
			a.info.Set(lokyn.L("The files are as the app knows them again. There is nothing to decide."))
		}
	})
}

// fileJob runs a job that deals with the project's files, one at a time. It ends before
// the project is left.
func (a *App) fileJob(job func(context.Context, *session)) {
	e, s := &a.exporting, a.current()
	if s == nil || e.busy.Get() {
		return
	}
	a.problem.Set("")
	a.info.Set("")
	e.busy.Set(true)
	if !s.run(func(ctx context.Context) {
		defer e.busy.Set(false)
		job(ctx, s)
	}) {
		e.busy.Set(false)
	}
}

// askable returns what an export would do now. A translation that runs ends first, with
// what it has brought in the project.
func (a *App) askable(ctx context.Context, s *session, l *leaving) (*exportQuestion, error) {
	a.translation.finish(ctx)
	report, err := s.ws.CheckExport()
	return &exportQuestion{session: s, report: report, edits: s.ws.Unexported(), leaving: l}, err
}

// exportAs exports what the question told, and reports whether that is settled. It is not
// if something has changed since.
func (a *App) exportAs(q *exportQuestion) bool {
	err := q.session.ws.ExportReported(q.report)
	switch {
	case outdated(err):
		return false
	case err != nil:
		a.exportFailed(err)
		return true
	}
	a.outside.Set(false)
	text := exportedText(q.report.Missing, len(q.session.ws.Project().ManagedLanguages) == 0)
	a.info.Set(text)
	a.post(func(ui *fluidui.UI) { ui.Announce(text) })
	if q.leaving != nil {
		a.leaveAfterExport(q.leaving)
	}
	return true
}

func outdated(err error) bool {
	for _, changed := range []error{workspace.ErrReportOutdated, workspace.ErrChangedOnDisk, workspace.ErrTranslating, workspace.ErrEditsChanged} {
		if errors.Is(err, changed) {
			return true
		}
	}
	return false
}

func (a *App) exportFailed(err error) {
	text := message(err)
	if kept := editsKept(); !strings.Contains(text, kept) {
		text += "\n" + kept
	}
	a.problem.Set(text)
}

// askExport shows a question, or replaces the one that is there. note tells why.
func (a *App) askExport(q *exportQuestion, note string) {
	a.post(func(ui *fluidui.UI) {
		if a.current() != q.session || a.isLeaving() || q.leaving != nil && a.isOutdated(q.leaving) {
			return
		}
		e := &a.exporting
		e.question = q
		files := len(q.report.ChangedOnDisk) > 0
		title, confirm := lokyn.L("Export anyway?"), lokyn.L("Export anyway")
		if files {
			title, confirm = lokyn.L("Files were changed outside the app"), lokyn.L("Overwrite")
		}
		e.title.Set(title)
		e.confirm.Set(confirm)
		e.text.Set(exportText(q.report, q.edits))
		e.hasReload.Set(files)
		e.note.Set(note)
		if note != "" {
			ui.Announce(note)
		}
		e.open.Set(true)
	})
}

// isLeaving reports whether the project is being left, or the user is asked about that.
func (a *App) isLeaving() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.leaves > 0 || a.question != nil
}

// isOutdated reports whether the user wants something else by now than to leave.
func (a *App) isOutdated(l *leaving) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.opening != l.request || a.leaves > 0
}

// answerExport does what a button of the question says, if the user could read it. do
// reports whether that is settled. If not, the question is asked again.
func (a *App) answerExport(do func(*exportQuestion) bool) {
	e := &a.exporting
	q := e.question
	if q == nil || !e.open.Get() || e.busy.Get() {
		return
	}
	if !e.drawn.allows(a, q) {
		a.tellTooEarly(e.note)
		return
	}
	a.fileJob(func(ctx context.Context, s *session) {
		if s != q.session {
			return
		}
		settled := func() {
			a.post(func(*fluidui.UI) {
				if e.question == q {
					e.open.Set(false)
				}
			})
		}
		if do(q) {
			settled()
			return
		}
		next, err := a.askable(ctx, s, q.leaving)
		if err != nil {
			settled() // The message would be behind the question, which nothing can answer now.
			a.exportFailed(err)
			return
		}
		a.askExport(next, tooEarly())
	})
}

func (a *App) confirmExport() { a.answerExport(a.exportAs) }

// reloadFiles drops the edits that the question names. A wish to leave ends with it, as the
// user has not seen the files yet.
func (a *App) reloadFiles() {
	a.answerExport(func(q *exportQuestion) bool {
		err := q.session.ws.ReloadSeen(q.edits)
		switch {
		case outdated(err):
			return false
		case err != nil:
			a.exportFailed(err)
			return true
		}
		a.outside.Set(false)
		a.info.Set(lokyn.L("The files were loaded again."))
		return true
	})
}

// recheckExport brings an open question up to date with the project and its files.
func (a *App) recheckExport(s *session) {
	e := &a.exporting
	if !e.open.Get() || e.busy.Get() {
		return
	}
	report, err := s.ws.CheckExport()
	if err != nil {
		return // The export will tell.
	}
	edits := s.ws.Unexported()
	a.post(func(*fluidui.UI) {
		q := e.question
		if q == nil || q.session != s || !e.open.Get() || e.busy.Get() || q.report.Same(report) && q.edits.Same(edits) {
			return
		}
		a.askExport(&exportQuestion{session: s, report: report, edits: edits, leaving: q.leaving}, tooEarly())
	})
}

func (a *App) exportDialog() fluidui.Element {
	e := &a.exporting
	button := func(id, label string, do func()) fluidui.Element {
		b := fluidui.Button(label).ID(id).BindEnabled(e.idle()).OnClick(do)
		b.Widget.OnPointer = a.notePress
		return b
	}
	return question(
		smallText("export-note", e.note),
		scrollingText("export-text", e.text),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Cancel")).ID("export-cancel").Variant(fluidui.Outline).CloseTarget("export-ask"),
			button("export-reload", lokyn.L("Reload the files"), a.reloadFiles).Variant(fluidui.Outline).BindVisible(e.hasReload),
			button(exportConfirm, "", a.confirmExport).BindText(e.confirm).Variant(fluidui.Destructive),
		).Wrap().WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
			if e.open.Get() { // A closed dialog is not hidden.
				e.drawn.draw(a, ui, w, e.question)
			}
		}),
	).ID("export-ask").BindTitle(e.title).BindOpen(e.open).OnOpenChange(a.focusFirst("export-cancel"))
}

// focusFirst moves the focus to the harmless button of a dialog that opens.
func (a *App) focusFirst(id string) func(open bool) {
	return func(open bool) {
		if open {
			a.post(func(ui *fluidui.UI) { ui.FocusWidget(id) })
		}
	}
}
