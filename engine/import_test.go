package engine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// importEnglish imports a project whose only translation file is en.json with
// the given content. A nil content leaves the file missing.
func importEnglish(t *testing.T, content []byte) (KeyLangMap, error) {
	t.Helper()
	root := t.TempDir()
	if content != nil {
		if err := os.WriteFile(filepath.Join(root, "en.json"), content, 0644); err != nil {
			t.Fatal(err)
		}
	}
	return ImportTranslations(&Project{LocationPath: root, ExportDir: ".", ManagedLanguages: []Lang{"en"}})
}

func TestImportTranslationValues(t *testing.T) {
	plural := Translation{OneValue: "apple", OtherValue: "apples", IsPlural: true}
	tests := []struct {
		name, content string
		want          Translation
	}{
		{"string", `{"n":"hello"}`, Translation{OneValue: "hello"}},
		{"lowercase forms", `{"n":{"one":"apple","other":"apples"}}`, plural},
		{"capitalised forms", `{"n":{"One":"apple","Other":"apples"}}`, plural},
		{"other only", `{"n":{"other":"d"}}`, Translation{OtherValue: "d", IsPlural: true}},
		{
			"more forms", `{"n":{"one":"a","few":"b","many":"c","other":"d"}}`,
			Translation{OneValue: "a", OtherValue: "d", IsPlural: true, Extra: map[string]string{"few": "b", "many": "c"}},
		},
		{
			"names kept as written", `{"n":{"ZERO":"z","Two":""}}`,
			Translation{IsPlural: true, Extra: map[string]string{"ZERO": "z", "Two": ""}},
		},
		{"byte order mark", "\uFEFF" + `{"n":"hello"}`, Translation{OneValue: "hello"}},
		{"written twice, the same", "{\"n\":\"a\",\n\"\\u006e\" : \"\\u0061\"}", Translation{OneValue: "a"}},
		{
			"plural written twice, in another order", `{"n":{"One":"apple","Other":"apples"},"n":{ "Other":"apples", "One":"apple" }}`, plural,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data, err := importEnglish(t, []byte(test.content))
			if err != nil {
				t.Fatal(err)
			}
			want := test.want
			want.Key, want.Lang = "n", "en"
			if got := data["n"]["en"]; !reflect.DeepEqual(got, want) {
				t.Fatalf("translation = %#v, want %#v", got, want)
			}
		})
	}
}

func TestImportRejectsInvalidValues(t *testing.T) {
	values := map[string]string{
		"number":              `3`,
		"boolean":             `true`,
		"array":               `["a"]`,
		"null":                `null`,
		"empty object":        `{}`,
		"number form":         `{"one":1}`,
		"null form":           `{"one":"a","few":null}`,
		"unknown form":        `{"lots":"x"}`,
		"form written twice":  `{"One":"a","one":"b"}`,
		"other written twice": `{"other":"a","OTHER":"b"}`,
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		t.Run(name, func(t *testing.T) {
			_, err := importEnglish(t, []byte(`{"ok":"fine","bad_key":`+values[name]+`}`))
			if err == nil {
				t.Fatal("no error")
			}
			for _, part := range []string{"en.json", `"bad_key"`} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not name %s", err, part)
				}
			}
		})
	}
}

func TestImportNamesFileAndLineOfBrokenJSON(t *testing.T) {
	tests := map[string]struct {
		content, line string
	}{
		"syntax":              {"{\n\t\"a\": \"b\",\n\t\"c\" \"d\"\n}\n", "line 3"},
		"newline in a string": {"{\n\t\"a\": \"b\n}\n", "line 2"},
		"truncated":           {"\uFEFF{\n\t\"a\": \"b\",", "line 2"},
		"not an object":       {"\n[\"a\"]", "line 2"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := importEnglish(t, []byte(test.content))
			if err == nil {
				t.Fatal("no error")
			}
			for _, part := range []string{"en.json", test.line} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not name %s", err, part)
				}
			}
		})
	}
}

// Keeping one of the texts would delete the other one at the next export.
func TestImportRefusesAKeyWithTwoTexts(t *testing.T) {
	for name, test := range map[string]struct {
		content, key string
		lines        [2]int
	}{
		"text":             {"{\n\"n\":\"first\",\n\"m\":\"\",\n\"n\":\"last\"\n}", "n", [2]int{2, 4}},
		"mark and CRLF":    {"\uFEFF{\r\n\"n\":\"first\",\r\n\"n\":\"last\"}", "n", [2]int{2, 3}},
		"one line":         {`{"n":"first","n":"last"}`, "n", [2]int{1, 1}},
		"key with escapes": {"{\"a\":\"1\",\n\"\\u0061\":\"2\"}", "a", [2]int{1, 2}},
		"line break":       {"{\"a\\nb\":\"1\",\n\"a\\nb\"\n:\n\"2\"}", "a\nb", [2]int{1, 2}},
		"empty text":       {"{\"n\":\"\",\n\"n\":\"last\"}", "n", [2]int{1, 2}},
		"plural form":      {"{\"n\":{\"One\":\"a\",\"Other\":\"b\"},\n\"n\":{\"One\":\"a\",\"Other\":\"c\"}}", "n", [2]int{1, 2}},
		"text and plural":  {"{\"n\":\"a\",\n\"n\":{\"One\":\"a\"}}", "n", [2]int{1, 2}},
		"no text first":    {"{\"n\":3,\n\"n\":\"a\"}", "n", [2]int{1, 2}},
		"third differs":    {"{\"n\":\"a\",\n\"n\":\"a\",\n\"n\":\"b\"}", "n", [2]int{1, 3}},
		"empty key":        {"{\"\":\"a\",\n\"\":\"b\"}", "", [2]int{1, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := importEnglish(t, []byte(test.content))
			var twice *DuplicateKeyError
			if !errors.As(err, &twice) {
				t.Fatalf("err = %v", err)
			}
			if filepath.Base(twice.File) != "en.json" || twice.Key != Key(test.key) || twice.Lines != test.lines {
				t.Errorf("err = %+v, want key %q in lines %v", twice, test.key, test.lines)
			}
			for _, part := range []string{"en.json", fmt.Sprintf("%q", test.key), fmt.Sprintf("lines %d and %d", test.lines[0], test.lines[1]), "try again"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not name %s", err, part)
				}
			}
		})
	}
}

func TestImportRefusesAFormWithTwoTexts(t *testing.T) {
	for name, test := range map[string]struct {
		content, form string
		lines         [2]int
	}{
		"same name":         {"{\"n\":{\n\"One\":\"a\",\n\"Other\":\"c\",\n\"One\":\"b\"}}", "One", [2]int{2, 4}},
		"other letter case": {"{\"n\":{\n\"One\":\"a\",\n\"one\":\"b\"}}", "One", [2]int{2, 3}},
		"escaped":           {"{\"n\":{\"other\":\"a\",\n\"\\u006fther\":\"b\"}}", "other", [2]int{1, 2}},
		"another form":      {"{\"n\":{\"few\":\"a\",\n\"Few\":\"b\"}}", "few", [2]int{1, 2}},
		"empty text":        {"{\"n\":{\"One\":\"\",\n\"One\":\"b\"}}", "One", [2]int{1, 2}},
		"mark and CRLF":     {"\uFEFF{\r\n\"m\":\"\",\"n\" :\r\n {\"One\":\"a\",\r\n\"One\":\"b\"} \r\n}", "One", [2]int{3, 4}},
		// The last object looks like the first one if only the last texts count.
		"key twice as well": {"{\"n\":{\"One\":\"b\"},\n\"n\":{\"One\":\"a\",\n\"One\":\"b\"}}", "One", [2]int{2, 3}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := importEnglish(t, []byte(test.content))
			var twice *DuplicateKeyError
			if !errors.As(err, &twice) {
				t.Fatalf("err = %v", err)
			}
			if filepath.Base(twice.File) != "en.json" || twice.Key != "n" || twice.Form != test.form || twice.Lines != test.lines {
				t.Errorf("err = %+v, want form %q in lines %v", twice, test.form, test.lines)
			}
			for _, part := range []string{"en.json", `"n"`, fmt.Sprintf("%q", test.form), fmt.Sprintf("lines %d and %d", test.lines[0], test.lines[1]), "try again"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not name %s", err, part)
				}
			}
		})
	}
}

// Nothing is lost if both texts are the same. The entry can be written again.
func TestImportAcceptsAFormTwiceWithOneText(t *testing.T) {
	for _, forms := range []string{`"One":"a","Other":"b","One":"a"`, `"One":"a","one":"a","Other":"b"`, `"One":"a","Other":"b","few":"c","Few":"c"`} {
		data, err := importEnglish(t, []byte(`{"n":{`+forms+`}}`))
		if err != nil {
			t.Errorf("%s: %v", forms, err)
			continue
		}
		if got := data["n"]["en"]; got.OneValue != "a" || got.OtherValue != "b" || len(got.Extra) > 1 {
			t.Errorf("%s: %+v", forms, got)
		}
		if err := checkWritable("n", data["n"]["en"]); err != nil {
			t.Errorf("%s: %v", forms, err)
		}
	}
}

func TestImportEmptyOrMissingFile(t *testing.T) {
	tests := map[string][]byte{
		"missing":             nil,
		"empty":               {},
		"byte order mark":     []byte("\uFEFF"),
		"whitespace":          []byte(" \r\n\t\n"),
		"mark and whitespace": []byte("\uFEFF\n"),
	}
	for name, content := range tests {
		t.Run(name, func(t *testing.T) {
			data, err := importEnglish(t, content)
			if err != nil || len(data) != 0 {
				t.Fatalf("data = %v, err = %v, want neither", data, err)
			}
		})
	}
}

func TestImportNamesUnreadableFile(t *testing.T) {
	root := t.TempDir()
	// A folder in place of the file cannot be read, whoever runs the test.
	if err := os.Mkdir(filepath.Join(root, "en.json"), 0755); err != nil {
		t.Fatal(err)
	}
	_, err := ImportTranslations(&Project{LocationPath: root, ExportDir: ".", ManagedLanguages: []Lang{"en"}})
	if err == nil {
		t.Fatal("no error")
	}
	for _, part := range []string{"en.json", "try again"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("error %q does not say %s", err, part)
		}
	}
}

func TestImportTranslationFileNotAnObject(t *testing.T) {
	for _, content := range []string{`[]`, `"hello"`, `3`, `true`} {
		_, err := importEnglish(t, []byte(content))
		if err == nil || !strings.Contains(err.Error(), "en.json") || !strings.Contains(err.Error(), "must hold an object of keys") {
			t.Fatalf("%s: err = %v", content, err)
		}
		if strings.Contains(err.Error(), "map[string]") {
			t.Fatalf("%s: internal type in message: %v", content, err)
		}
	}
}

func TestImportTranslationFileNull(t *testing.T) {
	data, err := importEnglish(t, []byte("null\n"))
	if err != nil || len(data) != 0 {
		t.Fatalf("data = %v, err = %v", data, err)
	}
}

// Decoding would replace these with U+FFFD, and an export would then destroy the
// text or merge two keys into one.
func TestImportRefusesInvalidUnicode(t *testing.T) {
	for name, test := range map[string]struct {
		content, line, advice string
	}{
		"latin-1 value":          {"{\n\"a\":\"caf\xe9\"}", "line 2", "UTF-8"},
		"latin-1 keys":           {"{\"\xe9\":\"1\",\"\xe8\":\"2\"}", "line 1", "UTF-8"},
		"utf-16":                 {"\xff\xfe{\x00}\x00", "line 1", "UTF-8"},
		"lone high surrogate":    {"{\n\n\"a\":\"x\\ud83d\"}", "line 3", `\ud83d`},
		"lone low surrogate":     {`{"a":"\uDE00x"}`, "line 1", `\uDE00`},
		"surrogate in a key":     {`{"\ud83d":"x"}`, "line 1", `\ud83d`},
		"high then a character":  {`{"a":"\ud83d\u0041"}`, "line 1", `\ud83d`},
		"high then another high": {`{"a":"\ud83d\ud83d\ude00"}`, "line 1", `\ud83d`},
		"high after a backslash": {`{"a":"\\\ud83d"}`, "line 1", `\ud83d`},
		"surrogate in a plural":  {`{"a":{"other":"\ud83d"}}`, "line 1", `\ud83d`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := importEnglish(t, []byte(test.content))
			if err == nil {
				t.Fatal("no error")
			}
			for _, part := range []string{"en.json", test.line, test.advice} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not name %s", err, part)
				}
			}
		})
	}
}

func TestImportKeepsValidUnicode(t *testing.T) {
	for content, want := range map[string]string{
		"{\"n\":\"\uFFFD\"}":   "\uFFFD",
		`{"n":"\ufffd"}`:       "\uFFFD",
		`{"n":"\ud83d\ude00"}`: "\U0001F600",
		`{"n":"\uD83D\uDE00"}`: "\U0001F600",
		`{"n":"\\ud83d"}`:      `\ud83d`,
		`{"n":"\\\\ud83d"}`:    `\\ud83d`,
	} {
		data, err := importEnglish(t, []byte(content))
		if err != nil {
			t.Fatalf("%s: %v", content, err)
		}
		if got := data["n"]["en"].OneValue; got != want {
			t.Fatalf("%s = %q, want %q", content, got, want)
		}
	}
}
