package workspace

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/halsten-dev/lokyn-app/engine"
)

// SuggestionReason tells why an earlier decision may be for an expression.
type SuggestionReason int

const (
	// SuggestedOldFormat is a decision stored under the text of the expression, as
	// older versions of the CLI did. It may be for any expression with that text.
	SuggestedOldFormat SuggestionReason = iota
	// SuggestedMoved is a decision about a similar expression that is gone. Its text can be
	// another one, if the expression was in the same place.
	SuggestedMoved
)

// LinkSuggestion is an earlier decision that the user can confirm for another
// expression.
type LinkSuggestion struct {
	From   engine.Var
	Reason SuggestionReason
	// File, Scope and Expression describe From, as in an InactiveLink.
	File, Scope, Expression string
	Keys                    engine.Keys
	Ignored                 bool // The expression was ignored. Any keys are from before that.
}

// InactiveLink is a stored decision about an expression that is not in the code.
type InactiveLink struct {
	Var engine.Var
	// Scope is empty for TypeScript, and File too for the CLI's older format.
	File, Scope, Expression string
	Keys                    engine.Keys
	Ignored                 bool
}

// Link records that v stands for keys. shown is the Token of the detail that the
// user decided on: if the code, the list or the status has changed since, nothing
// happens and the error is ErrExpressionChanged. Keys of the other type are refused with
// ErrKeyType.
// If the keys are those of a suggestion for a moved expression, in any order, that
// decision has moved to v.
func (w *Workspace) Link(v engine.Var, shown string, keys engine.Keys) error {
	return w.decide(v, shown, func(project *engine.Project, found engine.DiscoveredVar) error {
		if err := engine.ValidateLinkedKeys(keys); err != nil {
			return fmt.Errorf("expression %q: %w", found.Expression, err)
		}
		for _, key := range keys {
			if w.typeConflict(found, key) != noConflict {
				return fmt.Errorf("expression %q, key %q: %w; choose another key or change its type",
					found.Expression, key, ErrKeyType)
			}
		}
		w.takeMoved(project, found, func(s LinkSuggestion) bool { return sameKeys(s.Keys, keys) })
		return project.LinkVariable(found, w.found.Vars, keys)
	})
}

// Ignore records that v needs no keys. The keys that it has stay stored, inactive.
// shown is as for Link.
func (w *Workspace) Ignore(v engine.Var, shown string) error {
	return w.decide(v, shown, func(project *engine.Project, found engine.DiscoveredVar) error {
		// One with keys stays, since v does not get them.
		w.takeMoved(project, found, func(s LinkSuggestion) bool { return s.Ignored && len(s.Keys) == 0 })
		project.IgnoreVariable(found, w.found.Vars)
		return nil
	})
}

// decide runs a decision about v on a copy of the links and commits it if it
// changed something.
func (w *Workspace) decide(v engine.Var, shown string, decision func(*engine.Project, engine.DiscoveredVar) error) error {
	return w.change(func() (bool, error) {
		found, err := w.shownExpression(v, shown)
		if err != nil {
			return false, err
		}
		project := w.projectWithLinks().CloneVariableLinks()
		if err := decision(&project, found); err != nil {
			return false, err
		}
		// The older format does not tell which expression with that text it is for.
		if old := engine.Var(found.Expression); w.canDrop(project, old) {
			project.ResetVariable(old)
		}
		before := w.current.links
		if !w.commitLinks(project) {
			return false, nil
		}
		last := &w.undo[len(w.undo)-1]
		for other := range w.storedLinks(before) {
			if !w.current.links.has(other) {
				last.dropped = append(last.dropped, other)
			}
		}
		return true, nil
	})
}

// shownExpression returns the expression v if it still is the one that was shown.
func (w *Workspace) shownExpression(v engine.Var, shown string) (engine.DiscoveredVar, error) {
	found, ok := w.expression(v)
	if !ok {
		return found, fmt.Errorf("expression %s: %w; it may have moved or been removed", v, ErrUnknownExpression)
	}
	if w.shown(found).Token != shown {
		return found, fmt.Errorf("expression %q in %s: %w; look at it again before deciding", found.Expression, found.File, ErrExpressionChanged)
	}
	return found, nil
}

// commitLinks makes the links of project current and reports whether they differ.
func (w *Workspace) commitLinks(project engine.Project) bool {
	old, next := w.current.links, &links{
		keys: project.VarsKeysLink, ignored: project.VarsIgnored, fingerprints: project.VarsFingerprint,
	}
	if maps.EqualFunc(old.keys, next.keys, slices.Equal) && maps.Equal(old.ignored, next.ignored) &&
		maps.Equal(old.fingerprints, next.fingerprints) {
		return false
	}
	w.commit(&state{keys: w.current.keys, links: next})
	return true
}

// takeMoved removes the decision of the best suggestion of a moved expression that
// matches. Others stay: they can be for another expression that moved as well.
func (w *Workspace) takeMoved(project *engine.Project, v engine.DiscoveredVar, matches func(LinkSuggestion) bool) {
	for _, s := range w.suggestions(v) {
		if s.Reason == SuggestedMoved && matches(s) {
			project.ResetVariable(s.From)
			return
		}
	}
}

// canDrop reports whether the decision about v is of no more use with the links of
// project: v is gone and, if v is the text of expressions, none of those is
// unresolved. After an incomplete scan that is not known.
func (w *Workspace) canDrop(project engine.Project, v engine.Var) bool {
	if len(w.found.Broken) > 0 || w.found.Vars.ContainsVar(v) {
		return false
	}
	statuses := project.Statuses(w.found.Vars)
	return !slices.ContainsFunc(w.found.Vars, func(other engine.DiscoveredVar) bool {
		return other.Expression == string(v) && statuses[other.Var] == engine.VariableUnresolved
	})
}

func sameKeys(a, b engine.Keys) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// Reset forgets the decision about v, which is then unresolved. shown is as for
// Link.
func (w *Workspace) Reset(v engine.Var, shown string) error {
	return w.change(func() (bool, error) {
		if _, err := w.shownExpression(v, shown); err != nil {
			return false, err
		}
		if w.usages().statuses[v] == engine.VariableUnresolved {
			return false, nil
		}
		project := w.projectWithLinks().CloneVariableLinks()
		project.ResetVariable(v)
		return w.commitLinks(project), nil
	})
}

// InactiveLinks returns the stored decisions about expressions that are not in the
// code. They keep no key in use. There are none after an incomplete scan, since the
// expressions may be in a file that could not be read.
func (w *Workspace) InactiveLinks() []InactiveLink {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.inactiveLinks()
}

func (w *Workspace) inactiveLinks() []InactiveLink {
	if len(w.found.Broken) > 0 {
		return nil
	}
	var inactive []InactiveLink
	for v, link := range w.storedLinks(w.current.links) {
		if _, ok := w.usages().statuses[v]; !ok {
			inactive = append(inactive, link)
		}
	}
	slices.SortFunc(inactive, func(a, b InactiveLink) int { return cmp.Compare(a.Var, b.Var) })
	return inactive
}

// storedLinks returns a copy of every decision, by expression.
func (w *Workspace) storedLinks(l *links) map[engine.Var]InactiveLink {
	stored := make(map[engine.Var]InactiveLink)
	for v, keys := range l.keys {
		if len(keys) > 0 {
			stored[v] = InactiveLink{Var: v, Keys: slices.Clone(keys)}
		}
	}
	for v, ignored := range l.ignored {
		if ignored {
			stored[v] = InactiveLink{Var: v, Keys: stored[v].Keys, Ignored: true}
		}
	}
	for v, link := range stored {
		link.File, link.Scope, link.Expression = engine.ParseVar(v)
		stored[v] = link
	}
	return stored
}

// DeleteInactiveLink deletes one of the InactiveLinks.
func (w *Workspace) DeleteInactiveLink(v engine.Var) error {
	return w.change(func() (bool, error) {
		if !slices.ContainsFunc(w.inactiveLinks(), func(l InactiveLink) bool { return l.Var == v }) {
			if len(w.found.Broken) > 0 {
				return false, fmt.Errorf("link of %s: %w while a file cannot be read; correct it and scan again", v, ErrNotInactive)
			}
			return false, fmt.Errorf("link of %s: %w; reset the expression instead if it is in the code", v, ErrNotInactive)
		}
		project := w.projectWithLinks().CloneVariableLinks()
		project.ResetVariable(v)
		return w.commitLinks(project), nil
	})
}

func (l InactiveLink) suggestion(reason SuggestionReason) LinkSuggestion {
	return LinkSuggestion{
		From: l.Var, Reason: reason, File: l.File, Scope: l.Scope, Expression: l.Expression,
		Keys: l.Keys, Ignored: l.Ignored,
	}
}

// suggestions returns the decisions that may be for v, best first.
func (w *Workspace) suggestions(v engine.DiscoveredVar) []LinkSuggestion {
	if w.usages().statuses[v.Var] != engine.VariableUnresolved {
		return nil
	}
	type scored struct {
		LinkSuggestion
		score int
	}
	// An old-format entry has no file. It is not about an expression that is gone.
	var same, others []InactiveLink // With the same text, and with others in the same file.
	for _, link := range w.inactiveLinks() {
		switch {
		case link.File == "":
		case link.Expression == v.Expression:
			same = append(same, link)
		case link.File == v.File:
			others = append(others, link)
		}
	}
	var moved []scored
	for _, link := range same {
		if score := w.movedScore(link, v, len(same) == 1); score > 0 {
			moved = append(moved, scored{link.suggestion(SuggestedMoved), score})
		}
	}
	only := len(others) == 1 && w.isOnlyUnresolved(v) &&
		!slices.ContainsFunc(same, func(l InactiveLink) bool { return l.File == v.File })
	for _, link := range others {
		if only || link.Scope != "" && link.Scope == v.Scope {
			if score := w.movedScore(link, v, only); score > 0 {
				moved = append(moved, scored{link.suggestion(SuggestedMoved), score})
			}
		}
	}
	slices.SortStableFunc(moved, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	var all, otherTexts []LinkSuggestion
	for _, m := range moved {
		if m.Expression == v.Expression {
			all = append(all, m.LinkSuggestion)
		} else {
			otherTexts = append(otherTexts, m.LinkSuggestion)
		}
	}
	// Offered after an incomplete scan too: it does not depend on what is gone. It is about
	// the same text, which counts more than the place.
	if link, ok := w.storedLinks(w.current.links)[engine.Var(v.Expression)]; ok {
		all = append(all, link.suggestion(SuggestedOldFormat))
	}
	return append(all, otherTexts...)
}

// isOnlyUnresolved reports whether no other expression in the file of v is unresolved.
func (w *Workspace) isOnlyUnresolved(v engine.DiscoveredVar) bool {
	return !slices.ContainsFunc(w.found.Vars, func(other engine.DiscoveredVar) bool {
		return other.File == v.File && other.Var != v.Var && w.usages().statuses[other.Var] == engine.VariableUnresolved
	})
}

// movedScore tells how well v fits an inactive link as the place that its expression
// moved to: 0 if it does not, and most for the same file and block. only means that no
// other inactive link comes into question.
func (w *Workspace) movedScore(link InactiveLink, v engine.DiscoveredVar, only bool) int {
	const sameFile, sameBlock, onlyOne = 4, 2, 1
	// One that was gone before the project was opened has no known type or blocks. If
	// the type changed, Link refuses the keys.
	old, seen := w.seen[link.Var]
	if seen && old.IsPlural != v.IsPlural && old.Err == nil && v.Err == nil {
		return 0
	}
	score := 0
	if link.File == v.File {
		score += sameFile
	}
	if link.Scope != "" && link.Scope == v.Scope || shareInnermostBlock(old.Uses, v.Uses) {
		score += sameBlock
	}
	if only {
		score += onlyOne
	}
	return score
}

func shareInnermostBlock(a, b []engine.Location) bool {
	for _, x := range a {
		for _, y := range b {
			if len(x.Context) > 0 && len(y.Context) > 0 && x.Context[len(x.Context)-1] == y.Context[len(y.Context)-1] {
				return true
			}
		}
	}
	return false
}
