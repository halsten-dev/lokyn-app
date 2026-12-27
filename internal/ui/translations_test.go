package ui

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/halsten-dev/lokyn-app/engine"
	"github.com/halsten-dev/lokyn-app/internal/workspace"
)

const repository = "../.."

// copyOfThisProject has what the app reads of this repository, so that no test can change it.
func copyOfThisProject(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(filepath.WalkDir(repository, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name, inside := entry.Name(), path != repository
		if entry.IsDir() {
			if inside && name != ".lokyn" && engine.SkipsFolder(name) {
				return fs.SkipDir
			}
			return nil
		}
		if name != "go.mod" && filepath.Ext(name) != ".json" && !engine.IsSource(name) {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(repository, path)
		if err != nil {
			return err
		}
		target := filepath.Join(root, relative)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		return os.WriteFile(target, content, 0o600)
	}))
	return root
}

// The app is a Lokyn project itself, with nothing left to do in it.
func TestAppIsFullyTranslated(t *testing.T) {
	t.Parallel()
	w, err := workspace.Open(copyOfThisProject(t), workspace.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c := w.Counts()
	if c.All < 300 || c.Missing+c.New+c.Unused+c.Problems+c.Expressions > 0 || len(w.Broken()) > 0 {
		t.Errorf("%+v, broken: %v", c, w.Broken())
	}
	for name, filter := range map[string]workspace.Filter{"missing": workspace.FilterMissing, "new": workspace.FilterNew,
		"unused": workspace.FilterUnused, "a problem": workspace.FilterProblems} {
		for _, row := range w.Keys(filter, "") {
			t.Errorf("%q is %s", row.Key, name)
		}
	}
	if langs := w.Project().ManagedLanguages; !slices.Equal(langs, []engine.Lang{"en", "fr", "de"}) {
		t.Errorf("languages %q", langs)
	}

	verbs := regexp.MustCompile(`%[^a-zA-Z%]*[a-zA-Z%]`)
	for _, row := range w.Keys(workspace.FilterAll, "") {
		key := string(row.Key)
		// One that counts something needs a form for one.
		if !row.Plural && strings.Contains(key, "%d") {
			t.Errorf("%q counts, but has no plural forms", key)
		}
		k, _ := w.Key(row.Key)
		for _, text := range k.Translations {
			forms := []string{text.OneValue}
			if row.Plural {
				forms = append(forms, text.OtherValue)
			}
			for _, form := range forms { // In this order, since the texts go through Sprintf.
				if want, got := verbs.FindAllString(key, -1), verbs.FindAllString(form, -1); !slices.Equal(got, want) {
					t.Errorf("%s: %q has %q, want %q", text.Lang, form, got, want)
				}
			}
		}
	}
}

// "This expression" would be the one on screen, but the text is about the earlier one.
func TestOldExpressionIsNotThisOne(t *testing.T) {
	const key = "That expression had another text. Use the earlier decision only if it fits this one."
	for lang, wrong := range map[string]string{"de": "Dieser", "fr": "Cette"} {
		content, err := os.ReadFile("../../translations/" + lang + ".json")
		must(t, err)
		var texts map[string]any
		must(t, json.Unmarshal(content, &texts))
		if text, _ := texts[key].(string); text == "" || strings.HasPrefix(text, wrong) {
			t.Errorf("%s: %q", lang, text)
		}
	}
}
