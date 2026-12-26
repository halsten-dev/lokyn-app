package workspace

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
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
	// Token stands for everything here that a decision is based on, for Link, Ignore
	// and Reset: the code, the type, the stored list and the status. After a scan, Var
	// can be the ID of another expression.
	Token string
	// Code stands for the code alone, as the user sees it. Lines that only moved do not
	// change it. The fingerprint would not do: it cannot tell some expressions apart that
	// look different.
	Code string
	// Keys holds the linked keys. Those of an ignored expression are inactive.
	Keys engine.Keys
	// Ignored means that the last decision was to ignore it. If the status is to
	// review, that decision does not hold any more.
	Ignored bool
	// Recorded means that the code of the last decision is known. If it is not, as for
	// decisions made in the CLI, the review is not due to a change of the code.
	Recorded bool
	Snippets []Snippet // One for each use.
	// Suggestions holds earlier decisions that may be for this expression, if it is
	// unresolved. None applies until the user confirms it, with Link or Ignore.
	Suggestions []LinkSuggestion
}

// LinkCheck tells what linking a key would mean.
type LinkCheck struct {
	Key engine.Key
	// WillBeCreated is a key that nothing but links names: it has no translation, is
	// not written in the code and was not created by hand.
	WillBeCreated bool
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
			return w.typeConflict(v, key) != noConflict
		})
	}
	return row
}

type conflict int

const (
	noConflict conflict = iota
	keyIsSingular
	keyIsPlural
	keyIsBoth
)

func (c conflict) text() string {
	switch c {
	case keyIsSingular:
		return lokyn.L("This key is singular, but the code uses the expression as plural.")
	case keyIsPlural:
		return lokyn.L("This key is plural, but the code uses the expression as singular.")
	case keyIsBoth:
		return lokyn.L("The code uses this key both as singular and as plural. Choose its type, or use another key.")
	}
	return ""
}

// typeConflict tells how the type of a key disagrees with v. None does with an
// expression used as both, or it could only be ignored, which would expose its keys
// to removal.
func (w *Workspace) typeConflict(v engine.DiscoveredVar, key engine.Key) conflict {
	row, _, ok := w.row(key)
	switch {
	case !ok || v.Err != nil:
		return noConflict
	case w.typeIsOpen(key):
		return keyIsBoth // Each use is as wrong as the others.
	case row.Plural == v.IsPlural:
		return noConflict
	case row.Plural:
		return keyIsPlural
	}
	return keyIsSingular
}

// confirmed reports whether something other than a link says that a key exists.
func (w *Workspace) confirmed(key engine.Key) bool {
	used := w.usages().keys[key]
	return used != nil && used.literal || w.stored(key)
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
	return w.expressions(search)
}

func (w *Workspace) expressions(search string) []ExpressionRow {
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
	d := w.shown(found)
	d.Suggestions = w.suggestions(found)
	return d, true
}

// shown returns the detail of an expression without suggestions.
func (w *Workspace) shown(found engine.DiscoveredVar) ExpressionDetail {
	d := ExpressionDetail{
		ExpressionRow: w.expressionRow(found),
		Scope:         found.Scope,
		Keys:          slices.Clone(w.current.links.keys[found.Var]),
		Ignored:       w.current.links.ignored[found.Var],
		Recorded:      w.current.links.fingerprints[found.Var] != "",
	}
	code := []any{engine.Fingerprint(found, w.found.Vars), found.IsPlural}
	for _, use := range found.Uses {
		if source, ok := w.sources[use.File]; ok {
			s := snippet(string(source), use, found.Expression)
			d.Snippets = append(d.Snippets, s)
			code = append(code, use.File, use.Plural, use.Line-s.FirstLine, s.Text)
		}
	}
	d.Code = digest(code...)
	d.Token = digest(d.Code, d.Keys, d.Status, d.Ignored, d.Recorded)
	return d
}

// digest returns a short text that differs if one of the parts does.
func digest(parts ...any) string {
	h := sha256.New()
	for _, part := range parts {
		fmt.Fprintf(h, "%#v\n", part) // Quoted, so that no text can run into the next.
	}
	return hex.EncodeToString(h.Sum(nil))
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
		switch {
		case strings.TrimSpace(string(key)) == "":
			check.Conflict = lokyn.L("A key cannot be empty.")
		case slices.Contains(keys[:i], key):
			check.Conflict = lokyn.L("This key is already in the list.")
		default:
			check.Conflict = w.typeConflict(found, key).text()
			if !w.confirmed(key) {
				check.WillBeCreated = true
				check.Similar = w.similarKeys(key)
			}
		}
		checks[i] = check
	}
	return checks
}
