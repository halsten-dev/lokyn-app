package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// pluralForms are the CLDR plural categories.
var pluralForms = []string{"zero", "one", "two", "few", "many", "other"}

func translationFilePath(project *Project, lang Lang) string {
	return filepath.Join(project.LocationPath, project.ExportDir, fmt.Sprintf("%s.json", lang))
}

// importTranslationFile reads the translation file of one language. It accepts
// what the Lokyn library accepts, except the values that the library would read
// as no text at all. A missing or blank file holds no translations.
func importTranslationFile(project *Project, lang Lang) (map[Key]Translation, error) {
	file := translationFilePath(project, lang)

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

	// The decoder replaces what is not Unicode with U+FFFD, which an export would
	// then write over the text of the user.
	if offset := invalidUTF8(content); offset >= 0 {
		return nil, fmt.Errorf("%s: line %d: not valid UTF-8; save the file as UTF-8 and try again", file, lineAt(content, offset))
	}

	var entries map[string]any
	if err := json.Unmarshal(content, &entries); err != nil {
		return nil, jsonError(file, content, err)
	}
	if offset := loneSurrogate(content); offset >= 0 {
		return nil, fmt.Errorf("%s: line %d: the escape %s is only half of a character; correct it and try again", file, lineAt(content, offset), content[offset:offset+6])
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

// lineAt gives the line of the byte at offset.
func lineAt(content []byte, offset int) int {
	return 1 + bytes.Count(content[:offset], []byte("\n"))
}

// invalidUTF8 gives the position of the first byte that is not UTF-8, or -1.
func invalidUTF8(content []byte) int {
	for offset := 0; offset < len(content); {
		// A U+FFFD written in the file has a size of three, unlike a bad byte.
		r, size := utf8.DecodeRune(content[offset:])
		if r == utf8.RuneError && size == 1 {
			return offset
		}
		offset += size
	}
	return -1
}

// loneSurrogate gives the position of the first \u escape of half a surrogate
// pair, or -1. The content must be valid JSON, where a backslash only starts an
// escape inside a string.
func loneSurrogate(content []byte) int {
	// escaped gives the UTF-16 unit of the \u escape at offset.
	escaped := func(offset int) (rune, bool) {
		if offset+6 > len(content) || content[offset] != '\\' || content[offset+1] != 'u' {
			return 0, false
		}
		unit, err := strconv.ParseUint(string(content[offset+2:offset+6]), 16, 16)
		return rune(unit), err == nil
	}

	for offset := 0; offset < len(content); offset++ {
		if content[offset] != '\\' {
			continue
		}
		unit, ok := escaped(offset)
		if !ok || !utf16.IsSurrogate(unit) {
			// Skips the escaped character, which may be another backslash.
			offset++
			continue
		}
		low, ok := escaped(offset + 6)
		if !ok || utf16.DecodeRune(unit, low) == utf8.RuneError {
			return offset
		}
		offset += 11
	}
	return -1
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
		// The decoder would otherwise name the Go type it was reading into.
		if mismatch.Type.Kind() == reflect.Map {
			err = errors.New("the file must hold an object of keys")
		}
	}

	if offset > 0 {
		// The offset is past the offending byte, which may itself be a newline.
		file = fmt.Sprintf("%s: line %d", file, lineAt(content, int(offset-1)))
	}

	return fmt.Errorf("%s: %w; correct the file and try again", file, err)
}

func importAllTranslationFiles(project Project) (LangKeyMap, error) {
	var langKeyMap LangKeyMap

	langKeyMap = make(LangKeyMap)

	for _, lang := range project.ManagedLanguages {
		translations, err := importTranslationFile(&project, lang)

		if err != nil {
			return nil, err
		}

		langKeyMap[lang] = translations

	}

	return langKeyMap, nil

}

// hasText reports that at least one form of the entry has text.
func (t Translation) hasText() bool {
	return t.OneValue != "" || t.OtherValue != "" || t.hasExtraText()
}

func (t Translation) hasExtraText() bool {
	for _, text := range t.Extra {
		if text != "" {
			return true
		}
	}
	return false
}

// checkWritable reports why an entry cannot be written without losing text.
func checkWritable(key Key, t Translation) error {
	texts := append(slices.Collect(maps.Values(t.Extra)), string(key), t.OneValue, t.OtherValue)
	if slices.ContainsFunc(texts, func(text string) bool { return !utf8.ValidString(text) }) {
		return errors.New("the text is not valid Unicode")
	}

	if !t.IsPlural {
		if t.OtherValue != "" || t.hasExtraText() {
			return errors.New("a singular entry also has plural forms, which would be lost")
		}
		return nil
	}

	// The forms that OneValue and OtherValue are written as.
	written := map[string]bool{"one": t.OneValue != "", "other": t.OneValue != "" || t.OtherValue != ""}
	for _, name := range slices.Sorted(maps.Keys(t.Extra)) {
		form := strings.ToLower(name)
		if !slices.Contains(pluralForms, form) {
			if t.Extra[name] != "" {
				return fmt.Errorf("%q is not a plural form, so its text would be lost", name)
			}
			continue
		}
		if written[form] {
			return fmt.Errorf("the plural form %q is given twice", form)
		}
		written[form] = true
	}
	return nil
}

// translationFileContent gives the bytes of a translation file, in the format of
// LokynCLI so that an export makes no unrelated diff.
func translationFileContent(translations map[Key]Translation) ([]byte, error) {
	var content bytes.Buffer
	separator := ""

	content.WriteString("{")

	// Sorted keys keep exports stable.
	for _, key := range slices.Sorted(maps.Keys(translations)) {
		t := translations[key]
		if err := checkWritable(key, t); err != nil {
			return nil, fmt.Errorf("key %q: %w", key, err)
		}
		if !t.hasText() {
			continue
		}

		value := jsonString(t.OneValue)
		if t.IsPlural {
			value = pluralContent(t)
		}
		fmt.Fprintf(&content, "%s\n\t%s: %s", separator, jsonString(string(key)), value)
		separator = ","
	}

	if separator != "" {
		content.WriteString("\n")
	}
	content.WriteString("}\n")

	return content.Bytes(), nil
}

// pluralContent gives the object of a plural entry. LokynCLI always writes
// "Other" beside "One", even empty.
func pluralContent(t Translation) string {
	var members []string
	add := func(name, text string) {
		members = append(members, fmt.Sprintf("\n\t\t%s: %s", jsonString(name), jsonString(text)))
	}

	if t.OneValue != "" {
		add("One", t.OneValue)
	}
	if t.OneValue != "" || t.OtherValue != "" {
		add("Other", t.OtherValue)
	}
	// In the order of the plural categories, under the names of the file.
	names := slices.Sorted(maps.Keys(t.Extra))
	for _, form := range pluralForms {
		for _, name := range names {
			if strings.ToLower(name) == form {
				add(name, t.Extra[name])
			}
		}
	}

	return "{" + strings.Join(members, ",") + "\n\t}"
}

// jsonString escapes a text as LokynCLI does, including "<", ">" and "&".
func jsonString(text string) string {
	// A string never fails to marshal.
	content, _ := json.Marshal(text)
	return string(content)
}
