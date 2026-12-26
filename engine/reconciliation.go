package engine

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

func (p *Project) InitVariableLinks() {
	if p.VarsKeysLink == nil {
		p.VarsKeysLink = make(map[Var]Keys)
	}
	if p.VarsIgnored == nil {
		p.VarsIgnored = make(map[Var]bool)
	}
	if p.VarsFingerprint == nil {
		p.VarsFingerprint = make(map[Var]string)
	}
}

// CloneVariableLinks keeps unvalidated UI edits separate from the loaded project.
func (p Project) CloneVariableLinks() Project {
	copy := p
	copy.VarsKeysLink = make(map[Var]Keys, len(p.VarsKeysLink))
	copy.VarsIgnored = make(map[Var]bool, len(p.VarsIgnored))
	for variable, keys := range p.VarsKeysLink {
		copy.VarsKeysLink[variable] = slices.Clone(keys)
	}
	for variable, ignored := range p.VarsIgnored {
		copy.VarsIgnored[variable] = ignored
	}
	copy.VarsFingerprint = make(map[Var]string, len(p.VarsFingerprint))
	maps.Copy(copy.VarsFingerprint, p.VarsFingerprint)
	return copy
}

// Status tells what the user decided about v and whether that still holds. all
// holds every expression of the scan. Use Statuses for more than a few.
func (p Project) Status(v DiscoveredVar, all DiscoveredVars) VariableStatus {
	return p.status(v.Var, Fingerprint(v, all))
}

// Statuses returns the Status of every expression without comparing each one
// with all the others.
func (p Project) Statuses(vars DiscoveredVars) map[Var]VariableStatus {
	result := make(map[Var]VariableStatus, len(vars))
	for variable, fingerprint := range fingerprints(vars) {
		result[variable] = p.status(variable, fingerprint)
	}
	return result
}

func (p Project) status(variable Var, fingerprint string) VariableStatus {
	ignored := p.VarsIgnored[variable]
	switch {
	case !ignored && len(p.VarsKeysLink[variable]) == 0:
		return VariableUnresolved
	case p.VarsFingerprint[variable] != fingerprint:
		return VariableReview
	case ignored:
		return VariableIgnored
	}
	return VariableLinked
}

func ValidateLinkedKeys(keys Keys) error {
	if len(keys) == 0 {
		return fmt.Errorf("link at least one concrete key, or explicitly ignore the expression")
	}
	seen := make(map[Key]bool)
	for _, key := range keys {
		if strings.TrimSpace(string(key)) == "" {
			return fmt.Errorf("translation keys cannot be empty")
		}
		if seen[key] {
			return fmt.Errorf("duplicate linked key %q", key)
		}
		seen[key] = true
	}
	return nil
}

// LinkVariable records that v stands for keys, in the code as it is now.
func (p *Project) LinkVariable(v DiscoveredVar, all DiscoveredVars, keys Keys) error {
	if err := ValidateLinkedKeys(keys); err != nil {
		return err
	}
	p.InitVariableLinks()
	p.VarsKeysLink[v.Var] = slices.Clone(keys)
	delete(p.VarsIgnored, v.Var)
	p.VarsFingerprint[v.Var] = Fingerprint(v, all)
	return nil
}

// IgnoreVariable records that v needs no keys, in the code as it is now.
func (p *Project) IgnoreVariable(v DiscoveredVar, all DiscoveredVars) {
	p.InitVariableLinks()
	// Keep links for review/reuse; ignored links do not activate keys.
	p.VarsIgnored[v.Var] = true
	p.VarsFingerprint[v.Var] = Fingerprint(v, all)
}

func (p *Project) ResetVariable(variable Var) {
	delete(p.VarsKeysLink, variable)
	delete(p.VarsIgnored, variable)
	delete(p.VarsFingerprint, variable)
}

// DropStaleFingerprints forgets the code that decisions about expressions missing
// from vars were made for. Their keys and ignore decisions stay, but an expression
// that gets one of these IDs later is to review instead of settled.
//
// Call it after every complete scan, one without broken files, before the user can
// confirm anything on that scan. Never call it after an incomplete one: the
// expressions of a broken file would all have to be reviewed again. The result
// stays in memory until the project is next saved.
// LinkVariable and IgnoreVariable cannot tell, so they do not call it.
func (p *Project) DropStaleFingerprints(vars DiscoveredVars) {
	found := make(map[Var]bool, len(vars))
	for i := range vars {
		found[vars[i].Var] = true
	}
	maps.DeleteFunc(p.VarsFingerprint, func(variable Var, _ string) bool { return !found[variable] })
}

// ActiveLinks returns the keys that linked expressions and those to review keep
// alive. Links of expressions that are gone stay stored, but activate nothing.
func (p Project) ActiveLinks(vars DiscoveredVars) DiscoveredKeys {
	var keys DiscoveredKeys
	statuses := p.Statuses(vars)
	for _, variable := range vars {
		if status := statuses[variable.Var]; status != VariableLinked && status != VariableReview {
			continue
		}
		for _, key := range p.VarsKeysLink[variable.Var] {
			appendDiscoveredKey(&keys, string(key), variable.IsPlural, variable.Err)
		}
	}
	return keys
}
