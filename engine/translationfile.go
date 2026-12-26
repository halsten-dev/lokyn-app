package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
)

// pluralForms are the CLDR plural categories.
var pluralForms = []string{"zero", "one", "two", "few", "many", "other"}

// importTranslationFile reads the translation file of one language. It accepts
// what the Lokyn library accepts, except the values that the library would read
// as no text at all. A missing or blank file holds no translations.
func importTranslationFile(exportDir string, lang Lang) (map[Key]Translation, error) {
	file := path.Join(exportDir, fmt.Sprintf("%s.json", lang))

	content, err := os.ReadFile(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w; check the file and try again", err)
	}

	// Some editors start a file with a byte order mark, which is not JSON.
	content = bytes.TrimPrefix(content, []byte("\uFEFF"))
	if len(bytes.Trim(content, " \t\r\n")) == 0 {
		return nil, nil
	}

	var entries map[string]any
	if err := json.Unmarshal(content, &entries); err != nil {
		return nil, jsonError(file, content, err)
	}

	translations := make(map[Key]Translation, len(entries))

	// Sorted, so that the same file always reports the same broken key.
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		translation, err := newTranslation(Key(name), lang, entries[name])
		if err != nil {
			return nil, fmt.Errorf("%s: key %q: %w; correct it and try again", file, name, err)
		}
		translations[translation.Key] = translation
	}

	return translations, nil
}

// newTranslation reads one entry: a string, or an object of plural forms whose
// names may be written in any letter case.
func newTranslation(key Key, lang Lang, value any) (Translation, error) {
	translation := Translation{Key: key, Lang: lang}

	switch v := value.(type) {
	case string:
		translation.OneValue = v
		return translation, nil
	case map[string]any:
		if len(v) == 0 {
			return translation, errors.New("the object has no plural form")
		}
		translation.IsPlural = true
		return translation, translation.setForms(v)
	default:
		return translation, errors.New("expected a string or an object of plural forms")
	}
}

func (t *Translation) setForms(forms map[string]any) error {
	written := make(map[string]string, len(forms))

	for _, name := range slices.Sorted(maps.Keys(forms)) {
		form := strings.ToLower(name)
		if !slices.Contains(pluralForms, form) {
			return fmt.Errorf("%q is not a plural form (%s)", name, strings.Join(pluralForms, ", "))
		}
		if other, ok := written[form]; ok {
			return fmt.Errorf("plural forms %q and %q are the same form", other, name)
		}
		written[form] = name

		text, ok := forms[name].(string)
		if !ok {
			return fmt.Errorf("plural form %q must be a string", name)
		}

		switch form {
		case "one":
			t.OneValue = text
		case "other":
			t.OtherValue = text
		default:
			if t.Extra == nil {
				t.Extra = make(map[string]string)
			}
			t.Extra[name] = text
		}
	}

	return nil
}

// jsonError names the file and, when the decoder gives a position, the line.
func jsonError(file string, content []byte, err error) error {
	var offset int64
	var syntax *json.SyntaxError
	var mismatch *json.UnmarshalTypeError

	switch {
	case errors.As(err, &syntax):
		offset = syntax.Offset
	case errors.As(err, &mismatch):
		offset = mismatch.Offset
	}

	if offset > 0 {
		// The offset is past the offending byte, which may itself be a newline.
		line := 1 + bytes.Count(content[:offset-1], []byte("\n"))
		file = fmt.Sprintf("%s: line %d", file, line)
	}

	return fmt.Errorf("%s: %w; correct the file and try again", file, err)
}

func importAllTranslationFiles(project Project) (LangKeyMap, error) {
	var langKeyMap LangKeyMap

	langKeyMap = make(LangKeyMap)

	for _, lang := range project.ManagedLanguages {
		translations, err := importTranslationFile(path.Join(project.LocationPath, project.ExportDir), lang)

		if err != nil {
			return nil, err
		}

		langKeyMap[lang] = translations

	}

	return langKeyMap, nil

}
