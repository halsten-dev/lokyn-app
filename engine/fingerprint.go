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
// It changes when v moves to another block or gains a use, but not with line
// numbers or other code. all holds every expression of the scan.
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
	contexts := make([][][]string, len(vars))
	twins := make(map[string][]int)
	for i := range vars {
		contexts[i] = sortedContexts(vars[i].Uses)
		// Expressions that only their position tells apart.
		distinct := slices.CompactFunc(slices.Clone(contexts[i]), slices.Equal)
		group := encode(vars[i].File, vars[i].Expression, distinct)
		twins[group] = append(twins[group], i)
	}
	result := make(map[Var]string, len(vars))
	for _, group := range twins {
		// Code added above twins gives the ID of one to the next. Only their order
		// tells: their number and contexts stay the same.
		slices.SortFunc(group, func(a, b int) int {
			return cmp.Or(compareFirstUse(vars[a].Uses, vars[b].Uses), cmp.Compare(vars[a].Var, vars[b].Var))
		})
		for order, i := range group {
			hash := sha256.Sum256([]byte(encode(contexts[i], len(group), order)))
			result[vars[i].Var] = fingerprintVersion + hex.EncodeToString(hash[:])
		}
	}
	return result
}

// compareFirstUse compares the places of the first uses, which come sorted.
func compareFirstUse(a, b []Location) int {
	if len(a) == 0 || len(b) == 0 {
		return cmp.Compare(len(a), len(b))
	}
	return cmp.Or(cmp.Compare(a[0].Line, b[0].Line), cmp.Compare(a[0].Column, b[0].Column))
}

func sortedContexts(uses []Location) [][]string {
	contexts := make([][]string, len(uses))
	for i, use := range uses {
		contexts[i] = use.Context
	}
	slices.SortFunc(contexts, slices.Compare)
	return contexts
}

func encode(values ...any) string {
	content, _ := json.Marshal(values) // Never fails for strings and numbers.
	return string(content)
}
