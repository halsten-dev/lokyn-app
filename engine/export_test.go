package engine

import (
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestExportAllTranslationsMultiline(t *testing.T) {
	tests := []struct {
		name string
		data KeyLangMap
		want string
	}{
		{
			name: "singular",
			data: KeyLangMap{"Hello": {"en": {OneValue: "Hello there"}}},
			want: "{\n\t\"Hello\": \"Hello there\"\n}\n",
		},
		{
			name: "plural",
			data: KeyLangMap{"Items": {"en": {OneValue: "One item", OtherValue: "Many items", IsPlural: true}}},
			want: "{\n\t\"Items\": {\n\t\t\"One\": \"One item\",\n\t\t\"Other\": \"Many items\"\n\t}\n}\n",
		},
		{
			name: "escaped strings",
			data: KeyLangMap{"Say \"hello\"": {"en": {OneValue: "Line one\nLine two\tC:\\temp"}}},
			want: "{\n\t\"Say \\\"hello\\\"\": \"Line one\\nLine two\\tC:\\\\temp\"\n}\n",
		},
		{
			name: "empty",
			data: KeyLangMap{},
			want: "{}\n",
		},
		{
			name: "skip untranslated",
			data: KeyLangMap{"Missing": {"en": {OneValue: ""}}},
			want: "{}\n",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			project := newTestProject(t, t.TempDir(), ".", "en")
			if err := ExportAllTranslations(&project, test.data); err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(filepath.Join(project.LocationPath, "en.json"))
			if err != nil {
				t.Fatal(err)
			}
			if string(content) != test.want {
				t.Fatalf("export = %q, want %q", content, test.want)
			}
			if !json.Valid(content) {
				t.Fatalf("invalid JSON: %s", content)
			}
		})
	}
}

func TestExportAllTranslationsMultipleKeysAndLanguages(t *testing.T) {
	project := newTestProject(t, t.TempDir(), ".", "en", "fr")
	data := KeyLangMap{
		"Greeting": {
			"en": {OneValue: "Hello"},
			"fr": {OneValue: "Bonjour"},
		},
		"Items": {
			"en": {OneValue: "One \"item\"", OtherValue: "Many\nitems", IsPlural: true},
			"fr": {OneValue: "Un objet", OtherValue: "Des objets", IsPlural: true},
		},
	}
	if err := ExportAllTranslations(&project, data); err != nil {
		t.Fatal(err)
	}
	for _, lang := range project.ManagedLanguages {
		content, err := os.ReadFile(filepath.Join(project.LocationPath, string(lang)+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(content), ",\n\t\"") || !strings.HasSuffix(string(content), "\n}\n") {
			t.Fatalf("expected multiline export for %s: %s", lang, content)
		}
		var got map[string]any
		if err := json.Unmarshal(content, &got); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"Greeting": data["Greeting"][lang].OneValue,
			"Items": map[string]any{
				"One": data["Items"][lang].OneValue, "Other": data["Items"][lang].OtherValue,
			},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s export = %#v, want %#v", lang, got, want)
		}
	}
}

func TestExportAllTranslationsIsSortedAndStable(t *testing.T) {
	project := newTestProject(t, t.TempDir(), ".", "en")
	data := KeyLangMap{}
	for _, key := range []Key{"Zebra", "apple", "Delete %s?", "%d entries", "Banana", "Ändern"} {
		translation := Translation{OneValue: string(key)}
		if key == "%d entries" {
			translation.OtherValue, translation.IsPlural = string(key), true
		}
		data[key] = map[Lang]Translation{"en": translation}
	}
	export := func() string {
		t.Helper()
		if err := ExportAllTranslations(&project, data); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(project.LocationPath, "en.json"))
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	first := export()
	for range 5 {
		if again := export(); again != first {
			t.Fatalf("export changed between runs:\n%s\nthen:\n%s", first, again)
		}
	}
	want := "{\n" +
		"\t\"%d entries\": {\n\t\t\"One\": \"%d entries\",\n\t\t\"Other\": \"%d entries\"\n\t},\n" +
		"\t\"Banana\": \"Banana\",\n" +
		"\t\"Delete %s?\": \"Delete %s?\",\n" +
		"\t\"Zebra\": \"Zebra\",\n" +
		"\t\"apple\": \"apple\",\n" +
		"\t\"Ändern\": \"Ändern\"\n" +
		"}\n"
	if first != want {
		t.Fatalf("export =\n%s\nwant sorted:\n%s", first, want)
	}
}

// exportRoot creates a project whose translation files are in the folder
// "translations", and returns that folder.
func exportRoot(t *testing.T, languages ...string) (Project, string) {
	t.Helper()
	project := newTestProject(t, t.TempDir(), "translations", languages...)
	return project, filepath.Join(project.LocationPath, "translations")
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// assertOnly fails if dir holds anything else, such as a temporary file.
func assertOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	slices.Sort(names)
	if !slices.Equal(got, names) {
		t.Fatalf("%s holds %q, want %q", dir, got, names)
	}
}

func TestExportRoundTripIsIdentical(t *testing.T) {
	project, dir := exportRoot(t, "en", "fr")
	files := map[string]string{
		"en.json": "{\n" +
			"\t\"%d items\": {\n\t\t\"One\": \"%d item\",\n\t\t\"Other\": \"%d items\"\n\t},\n" +
			"\t\"Bold\": \"\\u003cb\\u003eSave \\u0026 close\\u003c/b\\u003e\",\n" +
			"\t\"Say \\\"hi\\\"\": \"Line one\\nLine two\\t\\\"quoted\\\" C:\\\\temp\",\n" +
			"\t\"Ändern\": \"é \\u2028\"\n" +
			"}\n",
		"fr.json": "{}\n",
	}
	old := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
		if err := os.Chtimes(filepath.Join(dir, name), old, old); err != nil {
			t.Fatal(err)
		}
	}
	data, err := ImportTranslations(&project)
	if err != nil {
		t.Fatal(err)
	}
	if err := ExportAllTranslations(&project, data); err != nil {
		t.Fatal(err)
	}
	for name, want := range files {
		path := filepath.Join(dir, name)
		if got := readFile(t, path); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !info.ModTime().Equal(old) {
			t.Fatalf("%s was rewritten although unchanged", name)
		}
	}
	assertOnly(t, dir, "en.json", "fr.json")
}

func TestExportKeepsOtherForms(t *testing.T) {
	project, dir := exportRoot(t, "en")
	writeFile(t, filepath.Join(dir, "en.json"),
		`{"n":{"MANY":"m","other":"o","Few":"f","one":"a","two":"","Zero":"z \"0\""}}`)
	data, err := ImportTranslations(&project)
	if err != nil {
		t.Fatal(err)
	}
	if err := ExportAllTranslations(&project, data); err != nil {
		t.Fatal(err)
	}
	want := "{\n\t\"n\": {\n\t\t\"One\": \"a\",\n\t\t\"Other\": \"o\",\n\t\t\"Zero\": \"z \\\"0\\\"\",\n" +
		"\t\t\"two\": \"\",\n\t\t\"Few\": \"f\",\n\t\t\"MANY\": \"m\"\n\t}\n}\n"
	if got := readFile(t, filepath.Join(dir, "en.json")); got != want {
		t.Fatalf("export = %q, want %q", got, want)
	}
	again, err := ImportTranslations(&project)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, data) {
		t.Fatalf("reimported %#v, want %#v", again, data)
	}
}

func TestExportPluralWithoutOne(t *testing.T) {
	for name, tc := range map[string]struct {
		translation Translation
		want        string
	}{
		"other only": {
			Translation{OtherValue: "o"},
			"{\n\t\"n\": {\n\t\t\"Other\": \"o\"\n\t}\n}\n",
		},
		"one only": {
			Translation{OneValue: "a"},
			"{\n\t\"n\": {\n\t\t\"One\": \"a\",\n\t\t\"Other\": \"\"\n\t}\n}\n",
		},
		"extra only": {
			Translation{Extra: map[string]string{"few": "f"}},
			"{\n\t\"n\": {\n\t\t\"few\": \"f\"\n\t}\n}\n",
		},
		"other and extra": {
			Translation{OtherValue: "o", Extra: map[string]string{"few": "f"}},
			"{\n\t\"n\": {\n\t\t\"Other\": \"o\",\n\t\t\"few\": \"f\"\n\t}\n}\n",
		},
		"no text":          {Translation{}, "{}\n"},
		"only empty extra": {Translation{Extra: map[string]string{"few": ""}}, "{}\n"},
	} {
		t.Run(name, func(t *testing.T) {
			project, dir := exportRoot(t, "en")
			tc.translation.IsPlural = true
			if err := ExportAllTranslations(&project, KeyLangMap{"n": {"en": tc.translation}}); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, filepath.Join(dir, "en.json")); got != tc.want {
				t.Fatalf("export = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestExportCreatesFolder(t *testing.T) {
	project := newTestProject(t, t.TempDir(), "assets/translations", "en")
	if err := ExportAllTranslations(&project, KeyLangMap{}); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(project.LocationPath, "assets", "translations")
	if got := readFile(t, filepath.Join(dir, "en.json")); got != "{}\n" {
		t.Fatalf("export = %q", got)
	}
	assertOnly(t, dir, "en.json")
}

func TestExportIsAllOrNothing(t *testing.T) {
	project, dir := exportRoot(t, "en", "fr")
	const before = "{\n\t\"Hello\": \"Hello\"\n}\n"
	writeFile(t, filepath.Join(dir, "en.json"), before)
	writeFile(t, filepath.Join(dir, "fr.json", "sentinel"), "unchanged")

	err := ExportAllTranslations(&project, KeyLangMap{"Hello": {"en": {OneValue: "Hi"}, "fr": {OneValue: "Salut"}}})
	if err == nil || !strings.Contains(err.Error(), "fr.json") {
		t.Fatalf("err = %v, want one naming fr.json", err)
	}
	if got := readFile(t, filepath.Join(dir, "en.json")); got != before {
		t.Fatalf("en.json changed: %q", got)
	}
	if got := readFile(t, filepath.Join(dir, "fr.json", "sentinel")); got != "unchanged" {
		t.Fatalf("fr.json changed: %q", got)
	}
	assertOnly(t, dir, "en.json", "fr.json")
}

func TestExportPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no Unix permissions")
	}
	project, dir := exportRoot(t, "en", "fr")
	writeFile(t, filepath.Join(dir, "en.json"), "{}\n")
	if err := os.Chmod(filepath.Join(dir, "en.json"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := ExportAllTranslations(&project, KeyLangMap{"a": {"en": {OneValue: "a"}}}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{"en.json": 0600, "fr.json": 0644} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Fatalf("%s mode = %o, want %o", name, got, want)
		}
	}
}

func TestExportKeepsSymbolicLinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges")
	}
	project, dir := exportRoot(t, "en", "fr")
	shared := filepath.Join(project.LocationPath, "shared")
	writeFile(t, filepath.Join(shared, "en.json"), "{}\n")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	// fr.json points to a file that does not exist yet.
	for _, name := range []string{"en.json", "fr.json"} {
		if err := os.Symlink(filepath.Join("..", "shared", name), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	data := KeyLangMap{"a": {"en": {OneValue: "x"}, "fr": {OneValue: "y"}}}
	if err := ExportAllTranslations(&project, data); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"en.json": "x", "fr.json": "y"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("%s is no longer a link", name)
		}
		want := "{\n\t\"a\": \"" + value + "\"\n}\n"
		if got := readFile(t, filepath.Join(shared, name)); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	assertOnly(t, dir, "en.json", "fr.json")
	assertOnly(t, shared, "en.json", "fr.json")
}

// Two languages in one file would silently lose the translations of one.
func TestExportRefusesLanguagesSharingAFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("links need privileges")
	}
	project, dir := exportRoot(t, "pt", "pt-BR")
	writeFile(t, filepath.Join(dir, "pt.json"), "{}\n")
	if err := os.Symlink("pt.json", filepath.Join(dir, "pt-BR.json")); err != nil {
		t.Fatal(err)
	}
	err := ExportAllTranslations(&project, KeyLangMap{"a": {"pt-BR": {OneValue: "x"}}})
	if err == nil || !strings.Contains(err.Error(), "pt-BR.json") {
		t.Fatalf("err = %v, want one naming pt-BR.json", err)
	}
	if got := readFile(t, filepath.Join(dir, "pt.json")); got != "{}\n" {
		t.Fatalf("pt.json changed: %q", got)
	}
	// The same content for both is no conflict.
	same := Translation{OneValue: "x"}
	if err := ExportAllTranslations(&project, KeyLangMap{"a": {"pt": same, "pt-BR": same}}); err != nil {
		t.Fatal(err)
	}
	assertOnly(t, dir, "pt-BR.json", "pt.json")
}

func TestStamp(t *testing.T) {
	project, dir := exportRoot(t, "en", "fr")
	writeFile(t, filepath.Join(dir, "en.json"), "{}\n")
	stamp, err := Stamp(&project)
	if err != nil {
		t.Fatal(err)
	}
	en := filepath.Join(dir, "en.json")
	want := map[string][32]byte{en: sha256.Sum256([]byte("{}\n"))}
	if !reflect.DeepEqual(stamp, want) {
		t.Fatalf("stamp = %x, want %x", stamp, want)
	}

	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	stamp, err = Stamp(&project)
	if err != nil {
		t.Fatal(err)
	}
	want[filepath.Join(project.LocationPath, PROJECT_DIR_NAME, PROJECT_FILE_NAME)] = sha256.Sum256(readProjectFile(t, project.LocationPath))
	if !reflect.DeepEqual(stamp, want) {
		t.Fatalf("stamp = %x, want %x", stamp, want)
	}

	if err := os.Mkdir(filepath.Join(dir, "fr.json"), 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := Stamp(&project); err == nil || !strings.Contains(err.Error(), "fr.json") {
		t.Fatalf("err = %v, want one naming fr.json", err)
	}
}

func TestExportRefusesToDropText(t *testing.T) {
	few := map[string]string{"few": "f"}
	for name, translation := range map[string]Translation{
		"singular with only other":    {OtherValue: "o"},
		"singular with only extra":    {Extra: few},
		"singular with one and other": {OneValue: "a", OtherValue: "o"},
		"singular with one and extra": {OneValue: "a", Extra: few},
		"unknown form":                {IsPlural: true, OneValue: "a", Extra: map[string]string{"several": "s"}},
		"one twice":                   {IsPlural: true, OneValue: "a", Extra: map[string]string{"one": "b"}},
		"other twice":                 {IsPlural: true, OtherValue: "o", Extra: map[string]string{"OTHER": "b"}},
		"extra form twice":            {IsPlural: true, Extra: map[string]string{"few": "a", "Few": "b"}},
		"invalid unicode":             {OneValue: "caf\xe9"},
		"invalid unicode in plural":   {IsPlural: true, OtherValue: "caf\xe9"},
	} {
		t.Run(name, func(t *testing.T) {
			project, dir := exportRoot(t, "en", "fr")
			writeFile(t, filepath.Join(dir, "en.json"), "{}\n")
			data := KeyLangMap{"a key": {"en": {OneValue: "fine"}, "fr": translation}}

			err := ExportAllTranslations(&project, data)
			if err == nil || !strings.Contains(err.Error(), "fr.json") || !strings.Contains(err.Error(), `"a key"`) {
				t.Fatalf("err = %v, want one naming fr.json and the key", err)
			}
			if got := readFile(t, filepath.Join(dir, "en.json")); got != "{}\n" {
				t.Fatalf("en.json changed: %q", got)
			}
			assertOnly(t, dir, "en.json")
		})
	}
}

func TestExportRefusesInvalidUnicodeKey(t *testing.T) {
	project, _ := exportRoot(t, "en")
	err := ExportAllTranslations(&project, KeyLangMap{"\xe9": {"en": {OneValue: "a"}}})
	if err == nil || !strings.Contains(err.Error(), "en.json") {
		t.Fatalf("err = %v, want one naming en.json", err)
	}
}
