package deepl

import (
	"slices"
	"strings"

	"github.com/halsten-dev/lokyn-app/engine"
)

// variants holds the regional targets that differ from their language alone.
var variants = []string{"DE-CH", "EN-GB", "EN-US", "ES-419", "FR-CA", "PT-BR", "PT-PT", "ZH-HANS", "ZH-HANT"}

// defaults holds the targets that DeepL wants with a region or script.
var defaults = map[string]string{"EN": "EN-US", "PT": "PT-PT", "ZH": "ZH-HANS"}

// scripts holds the script of regions that write Chinese in the traditional one.
var scripts = map[string]string{"TW": "HANT", "HK": "HANT", "MO": "HANT"}

func subtags(lang engine.Lang) []string {
	return strings.FieldsFunc(strings.ToUpper(string(lang)), func(r rune) bool { return r == '-' || r == '_' })
}

// sourceCode returns the language without its region, which DeepL refuses.
func sourceCode(lang engine.Lang) string {
	if tags := subtags(lang); len(tags) > 0 {
		return tags[0]
	}
	return ""
}

// targetCode returns the variant that DeepL knows for a language such as "pt_BR", or
// else the language alone.
func targetCode(lang engine.Lang) string {
	base := sourceCode(lang)
	for i, tag := range subtags(lang) {
		if i == 0 {
			continue
		}
		if script := scripts[tag]; base == "ZH" && script != "" {
			tag = script
		}
		if code := base + "-" + tag; slices.Contains(variants, code) {
			return code
		}
	}
	if code := defaults[base]; code != "" {
		return code
	}
	return base
}
