package ui

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

func titleOf(key engine.Key) string {
	if key == "" {
		return oneLine("")
	}
	return string(key)
}

// stateText tells the state of a key in plain words.
func stateText(k workspace.KeyDetail) string {
	var lines, missing []string
	for _, t := range k.Translations {
		if t.OneValue == "" || k.Plural && t.OtherValue == "" {
			missing = append(missing, string(t.Lang))
		}
	}
	if len(missing) > 0 {
		lines = append(lines, fmt.Sprintf(lokyn.L("Missing: %s"), strings.Join(missing, ", ")))
	} else if len(k.Translations) > 0 { // Without languages nothing can be complete.
		lines = append(lines, lokyn.L("Complete: every language has its text."))
	}
	switch {
	case k.New:
		lines = append(lines, lokyn.L("New: the code uses it, but it is not in the translation files yet."))
	case k.Unused:
		lines = append(lines, lokyn.L("Unused: the code does not use it. It is kept until you remove it."))
	case len(k.Uses) == 0:
		lines = append(lines, lokyn.L("Added by hand: the code does not use it yet."))
	}
	return strings.Join(lines, "\n")
}

// usesText lists where the code uses a key, by type if it is a problem.
func usesText(k workspace.KeyDetail) string {
	if len(k.Uses) == 0 {
		return ""
	}
	places := map[bool][]string{}
	for _, use := range k.Uses {
		places[use.Plural] = append(places[use.Plural], fmt.Sprintf("%s:%d", use.File, use.Line))
	}
	list := func(title string, places []string) string {
		return title + "\n" + strings.Join(slices.Compact(places), "\n")
	}
	if !k.Problem {
		return list(lokyn.L("Used in the code:"), append(places[false], places[true]...))
	}
	var parts []string
	if len(places[false]) > 0 {
		parts = append(parts, list(lokyn.L("Used in the code as singular:"), places[false]))
	}
	if len(places[true]) > 0 {
		parts = append(parts, list(lokyn.L("Used in the code as plural:"), places[true]))
	}
	return strings.Join(parts, "\n")
}

// extraText shows the plural forms that the app keeps but does not edit.
func extraText(t engine.Translation) string {
	var lines []string
	for _, form := range slices.Sorted(maps.Keys(t.Extra)) {
		if t.Extra[form] != "" {
			lines = append(lines, form+": "+t.Extra[form])
		}
	}
	if len(lines) == 0 {
		return ""
	}
	return lokyn.L("Other forms, which are kept as they are:") + "\n" + strings.Join(lines, "\n")
}
