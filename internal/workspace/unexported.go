package workspace

import (
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// ErrEditsChanged refuses to drop edits that are not those that the user agreed to lose.
var ErrEditsChanged = errors.New("the edits have changed since they were shown")

// Unexported is what the project's files do not hold, at one moment.
type Unexported struct {
	Keys []engine.Key // With other texts or another type, made by hand, renamed or removed.
	// Expressions holds those with another decision, as in the code and with their file.
	Expressions []string
	// LeftOut is in the recovery draft only, and goes with it.
	LeftOut []LeftOut
	Dirty   bool // There are edits.

	state   *state
	leftOut *[]LeftOut
}

// None reports whether there is nothing to lose.
func (u Unexported) None() bool { return !u.Dirty && len(u.LeftOut) == 0 }

// Same reports whether no edit was made between the two moments.
func (u Unexported) Same(other Unexported) bool {
	return u.state == other.state && u.leftOut == other.leftOut
}

// Unexported tells what would be lost by dropping the edits now.
func (w *Workspace) Unexported() Unexported {
	w.mu.Lock()
	defer w.mu.Unlock()
	u := Unexported{Dirty: w.current != w.saved, LeftOut: w.leftOut(), state: w.current, leftOut: w.draft.leftOut}
	if !u.Dirty {
		return u
	}
	all := diff(w.saved, w.current, w.project.ManagedLanguages, w.usages().keys)
	for _, edit := range all.Keys {
		u.Keys = append(u.Keys, edit.Key)
	}
	names := w.storedLinks(w.saved.links)
	maps.Copy(names, w.storedLinks(w.current.links))
	for _, edit := range all.Links {
		if sameDecision(edit.Loaded, edit.Link) {
			continue // Only a rename makes it an edit.
		}
		name := names[edit.Var]
		u.Expressions = append(u.Expressions, fmt.Sprintf("%s (%s)", name.Expression, name.File))
	}
	slices.Sort(u.Expressions)
	return u
}

// stillSeen is called with mu.
func (w *Workspace) stillSeen(seen Unexported) error {
	if seen.state != w.current || seen.leftOut != w.draft.leftOut {
		return fmt.Errorf("%w; nothing was dropped", ErrEditsChanged)
	}
	return nil
}

// ReloadSeen is Reload if the edits are still those that the user agreed to lose.
// Otherwise nothing changes and the error is ErrEditsChanged.
func (w *Workspace) ReloadSeen(seen Unexported) error {
	return w.reload(func() error { return w.stillSeen(seen) })
}

// CloseDiscarding closes and gives up the edits with their draft, if they are still those
// that the user agreed to lose. After any error, ErrEditsChanged for example, the project
// is still open and the edits are there. A draft that an earlier session left stays, as
// long as the user has not decided about it, and so does one that cannot be read. If
// keepDraft is true, the draft of these edits stays too, for when it cannot be removed.
func (w *Workspace) CloseDiscarding(seen Unexported, keepDraft bool) error {
	err := w.closeDiscarding(seen, keepDraft)
	if err != nil {
		w.notify()
	}
	return err
}

func (w *Workspace) closeDiscarding(seen Unexported, keepDraft bool) error {
	d := &w.draft
	d.working.Lock()
	defer d.working.Unlock()
	w.mu.Lock()
	defer w.mu.Unlock()
	if d.closed {
		return nil
	}
	if err := w.stillSeen(seen); err != nil {
		return err
	}
	if keepDraft || d.path == "" || d.blocked || d.pending != nil {
		w.close()
		return nil
	}
	d.stopTimer()
	w.mu.Unlock()
	err := removeDraft(d.path)
	w.mu.Lock()
	if err == nil {
		err = w.stillSeen(seen)
	}
	if err != nil { // The edits go on, so they need a draft again.
		d.synced = version{}
		w.scheduleDraft()
		return err
	}
	w.close()
	return nil
}
