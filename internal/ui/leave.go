package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// leaveQuestion is asked when a project could not be left without losing edits.
type leaveQuestion struct {
	session *session
	name    string // Of the project.
	err     error  // Why the edits cannot be saved for later.
	created string // The folder of a project that was created just before, or empty.
	purpose purpose
	consent consent // What the user has agreed to before this question.
}

// consent is what may be lost by leaving. Each question asks for one of them only.
type consent struct {
	lists bool     // Changes to lists of keys that are not confirmed.
	edits *session // The project whose edits may be lost.
}

// unconfirmedError says that lists of keys have changes that are not confirmed. They are
// in no draft, since nothing that is not confirmed may ever be taken for a decision.
type unconfirmedError struct{ expressions []string }

func (e *unconfirmedError) Error() string {
	return "unconfirmed changes to the lists of " + strings.Join(e.expressions, ", ")
}

// purpose is what the user leaves a project for. It is dropped if the user asks for
// another project meanwhile.
type purpose struct {
	then func() // To be called on another goroutine, or nil.
	open string // The folder of a project to open, or empty.
}

// LeaveThen closes the open project, if any, and then calls then on another goroutine.
// Edits that are not exported stay in the recovery draft. If they cannot be saved there,
// the project stays open and the user is asked; only the button in that question gives
// them up. While a project is being left already, the call waits for that and takes the
// place of what should follow it. If another project is requested meanwhile, that counts
// and then is not called. It returns at once.
func (a *App) LeaveThen(then func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.leaves > 0 {
		a.afterLeave = then
		return
	}
	a.startLeave(then)
}

// startLeave is called with mu, while no project is being left.
func (a *App) startLeave(then func()) {
	n := a.beginLeave()
	go func() { _ = a.leaveNow(n, consent{}, purpose{then: then}) }()
}

// endLeave follows each increase of leaves, with mu.
func (a *App) endLeave() {
	a.leaves--
	if then := a.afterLeave; then != nil && a.leaves == 0 {
		a.afterLeave = nil
		a.startLeave(then) // There can be a project again, or still.
		return
	}
	a.settle()
}

// SaveDraft writes edits that are not exported to the recovery draft without delay, for
// when the system may end the app at any moment. Leaving asks if this fails, so it does
// not tell.
func (a *App) SaveDraft() {
	if s := a.current(); s != nil {
		_ = s.ws.SaveDraft()
	}
}

// Leave is LeaveThen for the end of the app: it waits until the project is closed, also
// if it is being left already. Nobody can be asked then, so lists of keys that are not
// confirmed are lost. Not to be called on the UI thread.
func (a *App) Leave() error {
	a.mu.Lock()
	n := a.beginLeave()
	a.mu.Unlock()
	return a.leaveNow(n, consent{lists: true}, purpose{})
}

// leaveAnyway is the answer to the question, and the only way to lose edits. It agrees only
// to what the question was about.
func (a *App) leaveAnyway() {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := a.question
	if q == nil || a.leaves > 0 {
		return
	}
	agreed := q.consent
	var lists *unconfirmedError
	if errors.As(q.err, &lists) {
		agreed.lists = true
	} else {
		agreed.edits = q.session
	}
	n := a.beginLeave()
	go func() { _ = a.leaveNow(n, agreed, q.purpose) }()
}

// leaveDrawn is the question on screen.
type leaveDrawn struct {
	onScreen
	question *leaveQuestion
}

// answerLeave leaves if the user could read the question. The answer to one question can
// bring up the next one in the same place.
func (a *App) answerLeave() {
	seen := a.leaveDrawn.wasSeen(a)
	a.mu.Lock()
	seen = seen && a.leaveDrawn.question == a.question
	a.mu.Unlock()
	if seen {
		a.leaveAnyway()
		return
	}
	a.leaveNote.Set(tooEarly())
	if ui := a.ui.Load(); ui != nil {
		ui.Announce(tooEarly())
	}
}

// beginLeave drops a project that is just being opened, and shows that the open one is
// being closed. Called with mu. leaveNow has to follow, with the result.
func (a *App) beginLeave() int {
	a.leaves++
	a.opening++
	a.waiting, a.next = false, ""
	a.problem.Set("")
	a.askLeave(nil)
	a.showClosing()
	return a.opening
}

// showClosing is called with mu.
func (a *App) showClosing() {
	a.cancellable.Set(false)
	if a.session != nil {
		a.loading.Set(fmt.Sprintf(lokyn.L("Closing %s…"), filepath.Base(a.session.root)))
	}
}

func (a *App) leaveNow(n int, agreed consent, p purpose) error {
	err := a.leaveFor(n, agreed, &p)
	if err == nil && p.then != nil {
		p.then()
	}
	return err
}

// leaveFor leaves the project and does what follows, except for p.then. It clears p if
// something newer counts.
func (a *App) leaveFor(n int, agreed consent, p *purpose) error {
	a.switching.Lock()
	defer a.switching.Unlock() // Last, so that the question is about the project that is open.
	s := a.current()
	err := a.leave(agreed)

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.opening != n || a.afterLeave != nil {
		*p = purpose{}
	}
	switch {
	case err != nil && !a.waiting && a.afterLeave == nil: // Otherwise the newer request asks.
		a.askLeave(&leaveQuestion{session: s, name: filepath.Base(s.root), err: err, purpose: *p, consent: agreed})
	case err == nil && p.open != "":
		a.openLocked(p.open) // With the same lock, so that no newer request gets lost.
	}
	a.endLeave()
	return err
}

// leave closes the open project after its running work is cancelled and has ended. If
// its edits cannot be saved for later, or there are lists of keys to confirm, it goes on,
// unless the user agreed to lose them. Called with switching, while leaves is not 0.
func (a *App) leave(agreed consent) error {
	s := a.current()
	if s == nil {
		return nil
	}
	if lists := a.unconfirmed.Get().in(s); len(lists) > 0 && !agreed.lists {
		e := &unconfirmedError{}
		for _, r := range lists {
			e.expressions = append(e.expressions, oneLine(r.Expression)+" ("+place(r.File, r.Line)+")")
		}
		slices.Sort(e.expressions)
		return e
	}
	s.stop()
	if err := s.ws.Close(); err != nil {
		if s != agreed.edits {
			a.begins(s)
			return err
		}
		s.ws.Abandon()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.session = nil
	a.askLeave(nil) // It was about this project.
	return nil
}

// askLeave asks a question in place of the one before, or none if q is nil. Called with
// mu.
func (a *App) askLeave(q *leaveQuestion) {
	a.question = q
	a.leaveNote.Set("")
	if q == nil {
		a.leaveProblem.Set("")
	} else {
		a.leaveProblem.Set(leaveMessage(q))
	}
}

func (a *App) stay() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.askLeave(nil)
}

// back leaves the project for the start page.
func (a *App) back() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.leaves == 0 { // Otherwise it is a double click, which is no answer to a question.
		a.startLeave(a.checkRecent)
	}
}

// leaveNotice shows the question. The buttons are below the text, which is long.
func (a *App) leaveNotice() fluidui.Element {
	return fluidui.FlexColumn(
		fluidui.Text("").ID("leave-text").BindText(a.leaveProblem).Tone(fluidui.ToneDestructive).FontSize(14),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Stay")).ID("leave-stay").Variant(fluidui.Outline).Small().OnClick(a.stay),
			fluidui.Button(lokyn.L("Leave anyway")).ID("leave-anyway").Variant(fluidui.Destructive).Small().OnClick(a.answerLeave),
		).Gap(8),
		fluidui.Text("").ID("leave-note").BindText(a.leaveNote).FontSize(13).Fluid().BindVisible(filled(a.leaveNote)),
	).ID("leave").Gap(10).Padding(10, 12, 10, 12).NoShrink().
		Background(fluidui.Solid(fluidui.ColorMuted)).Radius(8).Margin(16, 24, 0, 24).
		BindVisible(filled(a.leaveProblem)).
		WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
			a.mu.Lock()
			q := a.question
			a.mu.Unlock()
			a.leaveDrawn.drawn(a, ui, w, a.leaveDrawn.question == q)
			a.leaveDrawn.question = q
		})
}
