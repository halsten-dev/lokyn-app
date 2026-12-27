package workspace

import (
	"cmp"
	"maps"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"

	"github.com/halsten-dev/lokyn-app/engine"
)

// Filter selects keys by their state.
type Filter int

const (
	FilterAll      Filter = iota
	FilterMissing         // At least one managed language lacks text.
	FilterNew             // Used by the code, but in no translation file.
	FilterUnused          // Not used by the code nor by an active link.
	FilterProblems        // The code disagrees with itself or with the stored type.
)

// Form is a plural form that can be edited. A singular key only has FormOne.
type Form int

const (
	FormOne Form = iota
	FormOther
)

// KeyRow is a key in a list.
type KeyRow struct {
	Key                                   engine.Key
	Plural, Missing, New, Unused, Problem bool
}

// KeyDetail is everything about one key.
type KeyDetail struct {
	KeyRow
	ProblemText string
	// Translations holds the managed languages in the order of the project. If
	// there is a problem, their types can differ.
	Translations []engine.Translation
	// Uses holds the places that name the key, then those of the expressions that
	// are linked to it.
	Uses []engine.Location
}

// Counts holds how many keys each filter has.
type Counts struct {
	All, Missing, New, Unused, Problems int
	// Expressions counts the unresolved expressions and those to review.
	Expressions int
	// Ignored counts the ignored expressions. Unused keys can be theirs.
	Ignored int
}

// usage is how the code uses a key, itself or through linked expressions.
type usage struct {
	plural  bool // Of the first use.
	both    bool // Used as singular and as plural.
	literal bool // Written in the code itself, not only linked.
	uses    []engine.Location
}

// usages depends on the last scan and the link decisions only, so that typing
// does not compare every expression with its code again.
type usages struct {
	found     *engine.ScanResult
	links     *links
	keys      map[engine.Key]*usage
	statuses  map[engine.Var]engine.VariableStatus
	undecided int // Expressions that are unresolved or to review.
	ignored   int // Expressions that count as ignored.
}

func (w *Workspace) usages() *usages {
	if w.used != nil && w.used.found == w.found && w.used.links == w.current.links {
		return w.used
	}
	u := &usages{found: w.found, links: w.current.links, keys: make(map[engine.Key]*usage, len(w.found.Keys))}
	for _, key := range w.found.Keys {
		u.add(key.Key, key.IsPlural, key.Err != nil, key.Uses)
		u.keys[key.Key].literal = true
	}
	// Not Project.ActiveLinks: it gives neither the uses nor the undecided ones.
	u.statuses = w.projectWithLinks().Statuses(w.found.Vars)
	for _, v := range w.found.Vars {
		status := u.statuses[v.Var]
		if status == engine.VariableUnresolved || status == engine.VariableReview {
			u.undecided++
		}
		if status == engine.VariableIgnored {
			u.ignored++
		}
		if status == engine.VariableLinked || status == engine.VariableReview {
			for _, key := range u.links.keys[v.Var] {
				u.add(key, v.IsPlural, v.Err != nil, v.Uses)
			}
		}
	}
	w.used = u
	return u
}

func (u *usages) add(key engine.Key, isPlural, both bool, uses []engine.Location) {
	known := u.keys[key]
	if known == nil {
		u.keys[key] = &usage{plural: isPlural, both: both, uses: slices.Clip(uses)}
		return
	}
	known.both = known.both || both || known.plural != isPlural
	known.uses = append(known.uses, uses...)
}

type problem int

const (
	noProblem problem = iota
	usedAsBoth
	storedAsPlural
	storedAsSingular
)

func (p problem) text() string {
	switch p {
	case usedAsBoth:
		return lokyn.L("The code uses this key both as singular and as plural. Use a different key for one of them.")
	case storedAsPlural:
		return lokyn.L("The translations are plural, but the code uses this key as singular. Choose the type to keep.")
	case storedAsSingular:
		return lokyn.L("The translations are singular, but the code uses this key as plural. Choose the type to keep.")
	}
	return ""
}

// stored reports whether a key exists for what it holds, even if the code does not
// use it.
func (w *Workspace) stored(key engine.Key) bool {
	e := w.current.keys[key]
	return e != nil && (e.manual || w.onDisk[key] || e.hasText())
}

// storedTypes tells which types a key has by itself: none if it follows the code,
// both if its languages differ.
func (w *Workspace) storedTypes(key engine.Key) (hasSingular, hasPlural bool) {
	e := w.current.keys[key]
	if e == nil {
		return false, false
	}
	for _, lang := range w.project.ManagedLanguages {
		if t, ok := e.texts[lang]; ok {
			hasSingular, hasPlural = hasSingular || !t.IsPlural, hasPlural || t.IsPlural
		}
	}
	if !hasSingular && !hasPlural {
		return e.kind == singular, e.kind == plural
	}
	return hasSingular, hasPlural
}

// typeIsOpen reports whether a key is used as both types and has none by itself.
func (w *Workspace) typeIsOpen(key engine.Key) bool {
	hasSingular, hasPlural := w.storedTypes(key)
	used := w.usages().keys[key]
	return !hasSingular && !hasPlural && used != nil && used.both
}

// row tells the state of a key, and whether there is such a key.
func (w *Workspace) row(key engine.Key) (KeyRow, problem, bool) {
	used, e := w.usages().keys[key], w.current.keys[key]
	if used == nil && !w.stored(key) {
		return KeyRow{}, noProblem, false
	}

	hasSingular, hasPlural := w.storedTypes(key)
	row := KeyRow{
		Key:    key,
		Plural: hasPlural || !hasSingular && used != nil && used.plural,
		New:    used != nil && !w.onDisk[key],
		Unused: used == nil && !e.manual,
	}
	for _, lang := range w.project.ManagedLanguages {
		if t := translation(key, lang, e, row.Plural); t.OneValue == "" || row.Plural && t.OtherValue == "" {
			row.Missing = true
			break
		}
	}
	issue := noProblem
	switch {
	case used == nil:
	case used.both:
		issue = usedAsBoth
	case hasPlural && !used.plural:
		issue = storedAsPlural
	case hasSingular && used.plural:
		issue = storedAsSingular
	}
	row.Problem = issue != noProblem
	return row, issue, true
}

// translation gives an empty one, of the type of the key, if e has none.
func translation(key engine.Key, lang engine.Lang, e *entry, isPlural bool) engine.Translation {
	if e != nil {
		if t, ok := e.texts[lang]; ok {
			return t
		}
	}
	return engine.Translation{Key: key, Lang: lang, IsPlural: isPlural}
}

// index holds the rows of every key in display order.
type index struct {
	state  *state
	used   *usages
	rows   []KeyRow
	counts Counts
}

func (w *Workspace) keyIndex() *index {
	used := w.usages()
	if w.index != nil && w.index.state == w.current && w.index.used == used {
		return w.index
	}
	type sortedRow struct {
		KeyRow
		folded string
	}
	rows := make([]sortedRow, 0, max(len(w.current.keys), len(used.keys)))
	add := func(key engine.Key) {
		if row, _, ok := w.row(key); ok {
			rows = append(rows, sortedRow{row, strings.ToLower(string(key))})
		}
	}
	for key := range w.current.keys {
		add(key)
	}
	for key := range used.keys {
		if w.current.keys[key] == nil {
			add(key)
		}
	}
	slices.SortFunc(rows, func(a, b sortedRow) int {
		return cmp.Or(strings.Compare(a.folded, b.folded), cmp.Compare(a.Key, b.Key))
	})

	x := &index{state: w.current, used: used, rows: make([]KeyRow, len(rows))}
	x.counts = Counts{All: len(rows), Expressions: used.undecided, Ignored: used.ignored}
	for i, row := range rows {
		x.rows[i] = row.KeyRow
		for filter, count := range map[Filter]*int{
			FilterMissing: &x.counts.Missing, FilterNew: &x.counts.New,
			FilterUnused: &x.counts.Unused, FilterProblems: &x.counts.Problems,
		} {
			if row.matches(filter) {
				*count++
			}
		}
	}
	w.index = x
	return x
}

func (r KeyRow) matches(f Filter) bool {
	switch f {
	case FilterMissing:
		return r.Missing
	case FilterNew:
		return r.New
	case FilterUnused:
		return r.Unused
	case FilterProblems:
		return r.Problem
	}
	return true
}

// Keys returns the keys of a filter whose name or translations contain search, in
// any letter case, sorted without regard to case.
func (w *Workspace) Keys(f Filter, search string) []KeyRow {
	w.mu.Lock()
	defer w.mu.Unlock()
	search = strings.ToLower(search)
	var rows []KeyRow
	for _, row := range w.keyIndex().rows {
		if row.matches(f) && (search == "" || w.contains(row.Key, search)) {
			rows = append(rows, row)
		}
	}
	return rows
}

func (w *Workspace) contains(key engine.Key, search string) bool {
	matches := func(text string) bool { return strings.Contains(strings.ToLower(text), search) }
	if matches(string(key)) {
		return true
	}
	e := w.current.keys[key]
	if e == nil {
		return false
	}
	for _, lang := range w.project.ManagedLanguages {
		t := e.texts[lang]
		if matches(t.OneValue) || matches(t.OtherValue) {
			return true
		}
		for _, text := range t.Extra {
			if matches(text) {
				return true
			}
		}
	}
	return false
}

// Key returns everything about a key, and whether there is such a key.
func (w *Workspace) Key(k engine.Key) (KeyDetail, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	row, issue, ok := w.row(k)
	if !ok {
		return KeyDetail{}, false
	}
	d := KeyDetail{KeyRow: row, ProblemText: issue.text()}
	for _, lang := range w.project.ManagedLanguages {
		t := translation(k, lang, w.current.keys[k], row.Plural)
		t.Extra = maps.Clone(t.Extra)
		d.Translations = append(d.Translations, t)
	}
	if used := w.usages().keys[k]; used != nil {
		for _, use := range used.uses {
			d.Uses = append(d.Uses, cloneLocation(use))
		}
	}
	return d, true
}

func cloneLocation(l engine.Location) engine.Location {
	l.Context, l.Origin = slices.Clone(l.Context), slices.Clone(l.Origin)
	return l
}

// Counts returns how many keys each filter has.
func (w *Workspace) Counts() Counts {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.keyIndex().counts
}
