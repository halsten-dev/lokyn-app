package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"
	"github.com/wailsapp/wails/v3/pkg/fluidui"

	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

// leaveQuestion is asked when leaving a project would lose something.
type leaveQuestion struct {
	session *session
	name    string // Of the project.
	stake   stake
	created string // The folder of a project that was created just before, or empty.
	purpose purpose
}

// stake is what would be lost by leaving. It is an error so that leaving can end with it.
type stake struct {
	lists []string // The expressions whose lists of keys have changes that are not confirmed.
	edits workspace.Unexported
	// err tells why the project cannot be closed, or, if there are edits, why they are not
	// protected against a crash either.
	err error
	// stuck means that the user wanted to discard the edits, but their draft cannot be
	// removed. It stays if the user leaves nevertheless.
	stuck bool
}

func (s *stake) Error() string {
	if s.err != nil {
		return s.err.Error()
	}
	return "there are edits that are not exported, or lists that are not confirmed"
}

// consent is what the user has agreed to lose by leaving.
type consent struct {
	silent bool   // Nobody can be asked: the edits go into the recovery draft.
	lists  string // As listsText has them.
	edits  *workspace.Unexported
	// anyway is the project to close even if its draft then does not fit.
	anyway *session
}

func listsText(lists []string) string { return strings.Join(lists, "\n") }

// purpose is what the user leaves a project for. It is dropped if the user asks for
// another project meanwhile.
type purpose struct {
	then func() // To be called on another goroutine, or nil.
	open string // The folder of a project to open, or empty.
}

// LeaveThen closes the open project, if any, and then calls then on another goroutine. If
// there are edits that are not exported, the project stays open and the user is asked
// whether to export or to discard them; only a button in that question gives them up. While
// a project is being left already, the call waits for that and takes the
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
// if it is being left already. Nobody can be asked then, so the edits stay in the recovery
// draft, and lists of keys that are not confirmed are lost. Not to be called on the UI
// thread.
func (a *App) Leave() error {
	a.mu.Lock()
	n := a.beginLeave()
	a.mu.Unlock()
	return a.leaveNow(n, consent{silent: true}, purpose{})
}

// leaveAnyway is an answer to the question, and the only way to lose edits. It agrees only
// to what the question was about.
func (a *App) leaveAnyway() {
	a.mu.Lock()
	defer a.mu.Unlock()
	q := a.question
	if q == nil || a.leaves > 0 {
		return
	}
	agreed := consent{lists: listsText(q.stake.lists)}
	if q.stake.edits.Dirty {
		agreed.edits = &q.stake.edits
	}
	if q.stake.stuck || !q.stake.edits.Dirty && q.stake.err != nil { // Only if the question told why.
		agreed.anyway = q.session
	}
	n := a.beginLeave()
	go func() { _ = a.leaveNow(n, agreed, q.purpose) }()
}

// exportAndLeave is the other answer. The project stays open until everything about the
// export is settled.
func (a *App) exportAndLeave() {
	a.mu.Lock()
	q := a.question
	if q == nil || a.leaves > 0 {
		a.mu.Unlock()
		return
	}
	a.askLeave(nil)
	l := &leaving{request: a.opening, lists: listsText(q.stake.lists), purpose: q.purpose}
	a.mu.Unlock()
	a.startExport(l)
}

// leaveAfterExport leaves, unless the user wants something else by now.
func (a *App) leaveAfterExport(l *leaving) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.opening != l.request || a.leaves > 0 {
		return
	}
	n := a.beginLeave()
	go func() { _ = a.leaveNow(n, consent{lists: l.lists}, l.purpose) }()
}

// leaveDrawn is the question on screen.
type leaveDrawn struct {
	onScreen
	question *leaveQuestion
}

// answerLeave does what a button of the question says, if the user could read it.
func (a *App) answerLeave(do func()) {
	seen := a.leaveDrawn.wasSeen(a)
	a.mu.Lock()
	seen = seen && a.leaveDrawn.question == a.question
	a.mu.Unlock()
	if seen {
		do()
		return
	}
	a.tellTooEarly(a.leaveNote)
}

// beginLeave drops a project that is just being opened, and shows that the open one is
// being closed. Called with mu. leaveNow has to follow, with the result.
func (a *App) beginLeave() int {
	a.leaves++
	a.opening++
	a.waiting, a.next = false, ""
	a.problem.Set("")
	a.askLeave(nil)
	a.exporting.open.Set(false) // Its answer could only come too late.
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
		a.askLeave(newLeaveQuestion(s, err, *p))
	case err == nil && p.open != "":
		a.openLocked(p.open) // With the same lock, so that no newer request gets lost.
	}
	a.endLeave()
	return err
}

func newLeaveQuestion(s *session, err error, p purpose) *leaveQuestion {
	q := &leaveQuestion{session: s, name: filepath.Base(s.root), purpose: p}
	if at := (*stake)(nil); errors.As(err, &at) {
		q.stake = *at
	} else {
		q.stake.err = err
	}
	return q
}

// leave closes the open project after its running work is cancelled and has ended. If
// that would lose something that the user has not agreed to, it goes on, and the error is
// a stake. Called with switching, while leaves is not 0.
func (a *App) leave(agreed consent) error {
	s := a.current()
	if s == nil {
		return nil
	}
	s.stop() // Before looking, since its work makes edits.
	if err := a.close(s, agreed); err != nil {
		a.begins(s)
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.session = nil
	a.askLeave(nil) // It was about this project.
	return nil
}

func (a *App) close(s *session, agreed consent) error {
	if agreed.silent {
		return s.ws.Close()
	}
	at := &stake{lists: a.unconfirmedIn(s), edits: s.ws.Unexported()}
	undecided := len(at.lists) > 0 && listsText(at.lists) != agreed.lists
	if undecided || at.edits.Dirty && agreed.edits == nil {
		// The edits are protected while the user thinks. Without any, a draft can be left over
		// that Close could not remove, and the question has to tell.
		at.err = s.ws.SaveDraft()
		return at
	}
	if at.edits.Dirty {
		if at.err = s.ws.CloseDiscarding(*agreed.edits, agreed.anyway == s); at.err == nil {
			return nil
		}
		at.stuck = !errors.Is(at.err, workspace.ErrEditsChanged)
		at.edits = s.ws.Unexported()
		if !at.stuck { // The question tells the new ones.
			at.err = s.ws.SaveDraft()
		}
		return at
	}
	if at.err = s.ws.Close(); at.err != nil && agreed.anyway != s {
		return at
	} else if at.err != nil {
		s.ws.Abandon()
	}
	return nil
}

// unconfirmedIn names the expressions whose lists have changes that are not confirmed.
func (a *App) unconfirmedIn(s *session) []string {
	var names []string
	for _, r := range a.unconfirmed.Get().in(s) {
		names = append(names, oneLine(r.Expression)+" ("+place(r.File, r.Line)+")")
	}
	slices.Sort(names)
	return names
}

// askLeave asks a question in place of the one before, or none if q is nil. Called with
// mu.
func (a *App) askLeave(q *leaveQuestion) {
	a.question = q
	a.leaveNote.Set("")
	if q != nil {
		a.leaveProblem.Set(leaveMessage(q))
		a.leaveEdits.Set(q.stake.edits.Dirty)
		if a.config.Raise != nil {
			go a.config.Raise()
		}
	}
	a.leaveOpen.Set(q != nil)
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

func (a *App) leaveDialog() fluidui.Element {
	button := func(id, label string, do func()) fluidui.Element {
		b := fluidui.Button(label).ID(id).OnClick(func() { a.answerLeave(do) })
		b.Widget.OnPointer = a.notePress
		return b
	}
	discard := fluidui.Computed(a.leaveEdits, func(edits bool) string {
		if edits {
			return lokyn.L("Discard and leave")
		}
		return lokyn.L("Leave anyway")
	})
	focus := a.focusFirst("leave-stay")
	return question(
		smallText("leave-note", a.leaveNote),
		scrollingText("leave-text", a.leaveProblem),
		fluidui.FlexRow(
			fluidui.Button(lokyn.L("Cancel")).ID("leave-stay").Variant(fluidui.Outline).OnClick(a.stay),
			button("leave-anyway", "", a.leaveAnyway).BindText(discard).Variant(fluidui.Destructive),
			button("leave-export", lokyn.L("Export and leave"), a.exportAndLeave).BindVisible(a.leaveEdits),
		).Wrap().WithBeforeLayout(func(ui *fluidui.UI, w *fluidui.Widget) {
			if !a.leaveOpen.Get() { // A closed dialog is not hidden.
				return
			}
			a.mu.Lock()
			q := a.question
			a.mu.Unlock()
			a.leaveDrawn.drawn(a, ui, w, a.leaveDrawn.question == q)
			a.leaveDrawn.question = q
		}),
	).ID("leave-ask").Title(lokyn.L("Leave the project?")).BindOpen(a.leaveOpen).
		OnOpenChange(func(open bool) {
			focus(open)
			if !open && !a.leaveOpen.Get() { // By Escape, for example.
				a.stay()
			}
		})
}
