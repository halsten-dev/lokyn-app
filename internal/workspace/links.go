package workspace

import (
	"cmp"
	"encoding/json"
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
	// SuggestedMoved is a decision about a similar expression that is gone.
	SuggestedMoved
)

// LinkSuggestion is an earlier decision that the user can confirm for another
// expression.
type LinkSuggestion struct {
	From    engine.Var
	Reason  SuggestionReason
	Keys    engine.Keys
	Ignored bool // The expression was ignored. Any keys are from before that.
}

// InactiveLink is a stored decision about an expression that is not in the code.
type InactiveLink struct {
	Var     engine.Var
	Keys    engine.Keys
	Ignored bool
}

// Link records that v stands for keys, in the code as it was last scanned. It
// refuses keys of the other type, with ErrKeyType. If the keys are those of a
// suggestion for a moved expression, in any order, that decision has moved to v.
func (w *Workspace) Link(v engine.Var, keys engine.Keys) error {
	return w.decide(v, func(project *engine.Project, found engine.DiscoveredVar) error {
		if err := engine.ValidateLinkedKeys(keys); err != nil {
			return fmt.Errorf("expression %q: %w", found.Expression, err)
		}
		for _, key := range keys {
			if w.hasOtherType(found, key) {
				return fmt.Errorf("expression %q, key %q: %w; choose another key or change its type",
					found.Expression, key, ErrKeyType)
			}
		}
		w.takeMoved(project, found, func(s LinkSuggestion) bool { return sameKeys(s.Keys, keys) })
		return project.LinkVariable(found, w.found.Vars, keys)
	})
}

// Ignore records that v needs no keys, in the code as it was last scanned. The keys
// that it has stay stored, inactive.
func (w *Workspace) Ignore(v engine.Var) error {
	return w.decide(v, func(project *engine.Project, found engine.DiscoveredVar) error {
		// One with keys stays, since v does not get them.
		w.takeMoved(project, found, func(s LinkSuggestion) bool { return s.Ignored && len(s.Keys) == 0 })
		project.IgnoreVariable(found, w.found.Vars)
		return nil
	})
}

// decide runs a decision about v on a copy of the links and commits it if it
// changed something.
func (w *Workspace) decide(v engine.Var, decision func(*engine.Project, engine.DiscoveredVar) error) error {
	return w.change(func() (bool, error) {
		found, err := w.knownExpression(v)
		if err != nil {
			return false, err
		}
		project := w.projectWithLinks().CloneVariableLinks()
		if err := decision(&project, found); err != nil {
			return false, err
		}
		w.dropOldFormat(&project, found.Expression)
		return w.commitLinks(project), nil
	})
}

func (w *Workspace) knownExpression(v engine.Var) (engine.DiscoveredVar, error) {
	found, ok := w.expression(v)
	if !ok {
		return found, fmt.Errorf("expression %s: %w; it may have moved or been removed", v, ErrUnknownExpression)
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

// dropOldFormat removes the decision stored under the text of an expression once no
// expression with that text is unresolved. An incomplete scan may lack one.
func (w *Workspace) dropOldFormat(project *engine.Project, expression string) {
	if len(w.found.Broken) > 0 {
		return
	}
	statuses := project.Statuses(w.found.Vars)
	for _, v := range w.found.Vars {
		if v.Expression == expression && statuses[v.Var] == engine.VariableUnresolved {
			return
		}
	}
	project.ResetVariable(engine.Var(expression))
}

func sameKeys(a, b engine.Keys) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// Reset forgets the decision about v, which is then unresolved.
func (w *Workspace) Reset(v engine.Var) error {
	return w.change(func() (bool, error) {
		if _, err := w.knownExpression(v); err != nil {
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
	for v, link := range w.storedLinks() {
		if _, ok := w.usages().statuses[v]; !ok {
			inactive = append(inactive, link)
		}
	}
	slices.SortFunc(inactive, func(a, b InactiveLink) int { return cmp.Compare(a.Var, b.Var) })
	return inactive
}

// storedLinks returns a copy of every decision, by expression.
func (w *Workspace) storedLinks() map[engine.Var]InactiveLink {
	stored := make(map[engine.Var]InactiveLink)
	for v, keys := range w.current.links.keys {
		if len(keys) > 0 {
			stored[v] = InactiveLink{Var: v, Keys: slices.Clone(keys)}
		}
	}
	for v, ignored := range w.current.links.ignored {
		if ignored {
			stored[v] = InactiveLink{Var: v, Keys: stored[v].Keys, Ignored: true}
		}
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

// suggestions returns the decisions that may be for v, best first.
func (w *Workspace) suggestions(v engine.DiscoveredVar) []LinkSuggestion {
	if w.usages().statuses[v.Var] != engine.VariableUnresolved {
		return nil
	}
	type scored struct {
		LinkSuggestion
		score int
	}
	var moved []scored
	for _, link := range w.inactiveLinks() {
		if score := w.movedScore(link, v); score > 0 {
			moved = append(moved, scored{LinkSuggestion{link.Var, SuggestedMoved, link.Keys, link.Ignored}, score})
		}
	}
	slices.SortStableFunc(moved, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	var all []LinkSuggestion
	for _, m := range moved {
		all = append(all, m.LinkSuggestion)
	}
	// Offered after an incomplete scan too: it does not depend on what is gone.
	if link, ok := w.storedLinks()[engine.Var(v.Expression)]; ok {
		all = append(all, LinkSuggestion{link.Var, SuggestedOldFormat, link.Keys, link.Ignored})
	}
	return all
}

// movedScore tells how well v fits an inactive link as the place that its
// expression moved to: 0 if it does not, and most for the same file and block.
func (w *Workspace) movedScore(link InactiveLink, v engine.DiscoveredVar) int {
	old, seen := w.seen[link.Var]
	if !seen {
		// Gone since before the project was opened. An ID of a Go expression still
		// tells its file. One of TypeScript has no more than file and text, so with
		// both the same it would not be gone.
		var id []string
		if json.Unmarshal([]byte(link.Var), &id) != nil || len(id) != 3 {
			return 0
		}
		old = engine.DiscoveredVar{File: id[0], Expression: id[2]}
		// Only the keys can tell that it had the other type.
		if slices.ContainsFunc(link.Keys, func(key engine.Key) bool { return w.hasOtherType(v, key) }) {
			return 0
		}
	} else if old.IsPlural != v.IsPlural && old.Err == nil && v.Err == nil {
		return 0
	}
	if old.Expression != v.Expression {
		return 0
	}
	score := 0
	if old.File == v.File {
		score += 2
	}
	if shareInnermostBlock(old.Uses, v.Uses) {
		score++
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
