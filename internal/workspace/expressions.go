package workspace

import (
	"cmp"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"

	"github.com/halsten-dev/lokyn-app/engine"
)

// ExpressionRow is an expression in a list.
type ExpressionRow struct {
	Var              engine.Var
	Expression, File string
	Line             int // Of the first use.
	Plural           bool
	Status           engine.VariableStatus
	// Problem is an expression that the code uses both as singular and as plural,
	// or one with an active link to a key of the other type.
	Problem bool
}

// Snippet is the code around a use of an expression.
type Snippet struct {
	Location  engine.Location
	FirstLine int // The line number of the first line of Text.
	Text      string
}

// ExpressionDetail is everything about one expression.
type ExpressionDetail struct {
	ExpressionRow
	Scope string
	// Keys holds the linked keys. Those of an ignored expression are inactive.
	Keys     engine.Keys
	Snippets []Snippet // One for each use.
	// Suggestions holds earlier decisions that may be for this expression, if it is
	// unresolved. None applies until the user confirms it, with Link or Ignore.
	Suggestions []LinkSuggestion
}

// LinkCheck tells what linking a key would mean.
type LinkCheck struct {
	Key           engine.Key
	WillBeCreated bool // There is no such key yet.
	// Similar holds the existing keys that a key to be created may be a
	// misspelling of, best first.
	Similar  []engine.Key
	Conflict string // Why Link would refuse the key, for the user.
}

// expression returns an expression of the last scan.
func (w *Workspace) expression(v engine.Var) (engine.DiscoveredVar, bool) {
	i := w.found.Vars.VarIndex(v)
	if i < 0 {
		return engine.DiscoveredVar{}, false
	}
	return w.found.Vars[i], true
}

func (w *Workspace) expressionRow(v engine.DiscoveredVar) ExpressionRow {
	row := ExpressionRow{
		Var: v.Var, Expression: v.Expression, File: v.File, Line: v.Line, Plural: v.IsPlural,
		Status: w.usages().statuses[v.Var], Problem: v.Err != nil,
	}
	if len(v.Uses) > 0 {
		row.Line = v.Uses[0].Line // The first one found need not come first.
	}
	if row.Status == engine.VariableLinked || row.Status == engine.VariableReview {
		row.Problem = row.Problem || slices.ContainsFunc(w.current.links.keys[v.Var], func(key engine.Key) bool {
			return w.hasOtherType(v, key)
		})
	}
	return row
}

// hasOtherType reports whether a key exists with another type than v. None has for
// an expression used as both, or it could only be ignored, which would expose its
// keys to removal.
func (w *Workspace) hasOtherType(v engine.DiscoveredVar, key engine.Key) bool {
	if v.Err != nil {
		return false
	}
	row, _, ok := w.row(key)
	return ok && row.Plural != v.IsPlural
}

var statusOrder = []engine.VariableStatus{
	engine.VariableUnresolved, engine.VariableReview, engine.VariableLinked, engine.VariableIgnored,
}

// Expressions returns the expressions whose text, file or linked keys contain
// search, in any letter case. Those that need a decision come first: unresolved, to
// review, linked and then ignored, each by file and line.
func (w *Workspace) Expressions(search string) []ExpressionRow {
	w.mu.Lock()
	defer w.mu.Unlock()
	search = strings.ToLower(search)
	matches := func(text string) bool { return strings.Contains(strings.ToLower(text), search) }
	var rows []ExpressionRow
	for _, v := range w.found.Vars {
		if matches(v.Expression) || matches(v.File) || slices.ContainsFunc(w.current.links.keys[v.Var],
			func(key engine.Key) bool { return matches(string(key)) }) {
			rows = append(rows, w.expressionRow(v))
		}
	}
	slices.SortStableFunc(rows, func(a, b ExpressionRow) int {
		return cmp.Or(
			cmp.Compare(slices.Index(statusOrder, a.Status), slices.Index(statusOrder, b.Status)),
			cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Var, b.Var),
		)
	})
	return rows
}

// Expression returns everything about an expression, and whether the last scan
// found it.
func (w *Workspace) Expression(v engine.Var) (ExpressionDetail, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	found, ok := w.expression(v)
	if !ok {
		return ExpressionDetail{}, false
	}
	d := ExpressionDetail{
		ExpressionRow: w.expressionRow(found),
		Scope:         found.Scope,
		Keys:          slices.Clone(w.current.links.keys[v]),
		Suggestions:   w.suggestions(found),
	}
	for _, use := range found.Uses {
		if source, ok := w.sources[use.File]; ok {
			d.Snippets = append(d.Snippets, snippet(string(source), use, found.Expression))
		}
	}
	return d, true
}

// snippetMargin is how many lines a snippet shows before and after the use.
const snippetMargin = 3

func snippet(source string, use engine.Location, expression string) Snippet {
	lines := strings.Split(strings.TrimSuffix(source, "\n"), "\n")
	last := use.Line + strings.Count(expression, "\n")
	end := min(last+snippetMargin, len(lines))
	start := min(max(use.Line-snippetMargin, 1), end)
	text := make([]string, 0, end-start+1)
	for _, line := range lines[start-1 : end] {
		text = append(text, strings.TrimSuffix(line, "\r"))
	}
	return Snippet{Location: cloneLocation(use), FirstLine: start, Text: strings.Join(text, "\n")}
}

// CheckLinks tells for each key what linking it to v would mean. It changes
// nothing. The result is empty if the last scan did not find v.
func (w *Workspace) CheckLinks(v engine.Var, keys engine.Keys) []LinkCheck {
	w.mu.Lock()
	defer w.mu.Unlock()
	found, ok := w.expression(v)
	if !ok {
		return nil
	}
	checks := make([]LinkCheck, len(keys))
	for i, key := range keys {
		check := LinkCheck{Key: key}
		_, _, exists := w.row(key)
		switch {
		case strings.TrimSpace(string(key)) == "":
			check.Conflict = lokyn.L("A key cannot be empty.")
		case slices.Contains(keys[:i], key):
			check.Conflict = lokyn.L("This key is already in the list.")
		case !exists:
			check.WillBeCreated = true
			check.Similar = w.similarKeys(key)
		case w.hasOtherType(found, key) && found.IsPlural:
			check.Conflict = lokyn.L("This key is singular, but the code uses the expression as plural.")
		case w.hasOtherType(found, key):
			check.Conflict = lokyn.L("This key is plural, but the code uses the expression as singular.")
		}
		checks[i] = check
	}
	return checks
}
