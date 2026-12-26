package engine

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
)

// fingerprintVersion starts every stored fingerprint. One with another version
// never matches, so what it was made for has to be reviewed.
const fingerprintVersion = "v1:"

// Fingerprint identifies the code that a decision about v is made for, because
// v.Var does not: another expression can get that ID when code is added above.
// It covers the blocks around each use, where the values come from, the expressions
// that differ from v in neither, and whether v is used as singular, plural or both.
// So it changes when v moves to another block, gains or loses a use, gets its value
// elsewhere or changes its type, and when such a twin comes, goes or changes places
// with v. Line numbers and other code do not count.
//
// It misses code that takes the place of other code with the same blocks and
// origins; see TestStatusKnownLimits. all holds every expression of the scan.
func Fingerprint(v DiscoveredVar, all DiscoveredVars) string {
	alike := DiscoveredVars{v}
	for i := range all {
		other := &all[i]
		if other.Var != v.Var && other.File == v.File && other.Expression == v.Expression {
			alike = append(alike, *other)
		}
	}
	return fingerprints(alike)[v.Var]
}

// fingerprints returns the fingerprint of every expression in one pass.
func fingerprints(vars DiscoveredVars) map[Var]string {
	uses := make([][]codePlace, len(vars))
	twins := make(map[string][]int)
	for i := range vars {
		uses[i] = sortedPlaces(vars[i].Uses)
		// Expressions that only their position tells apart.
		distinct := slices.CompactFunc(slices.Clone(uses[i]), codePlace.equal)
		group := encode(vars[i].File, vars[i].Expression, distinct)
		twins[group] = append(twins[group], i)
	}
	result := make(map[Var]string, len(vars))
	for _, group := range twins {
		// Code added above twins gives the ID of one to the next. Only their order
		// tells: their number and places stay the same.
		slices.SortFunc(group, func(a, b int) int {
			return cmp.Or(compareFirstUse(vars[a].Uses, vars[b].Uses), cmp.Compare(vars[a].Var, vars[b].Var))
		})
		for order, i := range group {
			hash := sha256.Sum256([]byte(encode(uses[i], len(group), order, useKind(vars[i]))))
			result[vars[i].Var] = fingerprintVersion + hex.EncodeToString(hash[:])
		}
	}
	return result
}

func useKind(v DiscoveredVar) string {
	switch {
	case v.Err != nil:
		return "both" // IsPlural is then only that of the use found first.
	case v.IsPlural:
		return "plural"
	}
	return "singular"
}

// compareFirstUse compares the places of the first uses, which come sorted.
func compareFirstUse(a, b []Location) int {
	if len(a) == 0 || len(b) == 0 {
		return cmp.Compare(len(a), len(b))
	}
	return cmp.Or(cmp.Compare(a[0].Line, b[0].Line), cmp.Compare(a[0].Column, b[0].Column))
}

// codePlace is what a fingerprint keeps of a use.
type codePlace struct{ Context, Origin []string }

func (p codePlace) compare(other codePlace) int {
	return cmp.Or(slices.Compare(p.Context, other.Context), slices.Compare(p.Origin, other.Origin))
}

func (p codePlace) equal(other codePlace) bool { return p.compare(other) == 0 }

func sortedPlaces(uses []Location) []codePlace {
	places := make([]codePlace, len(uses))
	for i, use := range uses {
		places[i] = codePlace{use.Context, use.Origin}
	}
	slices.SortFunc(places, codePlace.compare)
	return places
}

func encode(values ...any) string {
	content, _ := json.Marshal(values) // Never fails for text and numbers.
	return string(content)
}
