package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverProjectUsesSelectedDirectory(t *testing.T) {
	oldRoot := t.TempDir()
	for _, savedRoot := range []string{oldRoot, filepath.Join(oldRoot, "missing")} {
		t.Run(savedRoot, func(t *testing.T) {
			root := t.TempDir()
			original := newTestProject(t, root, "translations", "en", "fr")
			original.storedLocation = &savedRoot
			if err := ProjectSave(&original); err != nil {
				t.Fatal(err)
			}
			before := readProjectFile(t, root)

			project, err := OpenProject(root)
			if err != nil {
				t.Fatal(err)
			}
			if project.LocationPath != root {
				t.Fatalf("LocationPath = %q, want %q", project.LocationPath, root)
			}
			if project.ExportDir != original.ExportDir || !reflect.DeepEqual(project.ManagedLanguages, original.ManagedLanguages) {
				t.Fatalf("project settings changed: %+v", project)
			}
			if after := readProjectFile(t, root); !bytes.Equal(after, before) {
				t.Fatalf("opening rewrote the project file:\n%s\nwant:\n%s", after, before)
			}
		})
	}
}

func TestDiscoverMovedProjectFromCurrentDirectory(t *testing.T) {
	parent := t.TempDir()
	oldRoot := filepath.Join(parent, "old")
	newRoot := filepath.Join(parent, "moved")
	project := newTestProject(t, oldRoot, "translations", "en")
	// A CLI project file stores the absolute folder it was created in.
	project.storedLocation = &oldRoot
	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(oldRoot, "translations"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldRoot, "translations", "en.json"), []byte(`{"Hello":"Hello there"}`), 0644); err != nil {
		t.Fatal(err)
	}
	source := "package example\nimport (\n\"github.com/halsten-dev/lokyn\"\n)\nvar greeting = lokyn.L(\"Hello\")\n"
	if err := os.WriteFile(filepath.Join(oldRoot, "example.go"), []byte(source), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(oldRoot, newRoot); err != nil {
		t.Fatal(err)
	}
	t.Chdir(newRoot)

	project, err := OpenProject(".")
	if err != nil {
		t.Fatal(err)
	}
	if project.LocationPath != newRoot {
		t.Fatalf("LocationPath = %q, want %q", project.LocationPath, newRoot)
	}
	keys, _, err := DiscoverKeys(project.LocationPath)
	if err != nil {
		t.Fatal(err)
	}
	if !keys.ContainsKey("Hello") {
		t.Fatal("key discovery did not use the moved project")
	}
	data, err := ImportTranslations(&project)
	if err != nil {
		t.Fatal(err)
	}
	if got := data["Hello"]["en"].OneValue; got != "Hello there" {
		t.Fatalf("imported translation = %q, want %q", got, "Hello there")
	}
	if err := ExportAllTranslations(&project, data); err != nil {
		t.Fatalf("export from moved project: %v", err)
	}
	if _, err := os.Stat(oldRoot); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("something was written to the old folder: %v", err)
	}
}

func TestOpenProjectDoesNotWrite(t *testing.T) {
	root := t.TempDir()
	stored := filepath.Join(t.TempDir(), "another-checkout")
	content := []byte(`{"LocationPath":` + quote(t, stored) + `,"ExportDir":"translations","ManagedLanguages":["en"]}`)
	writeProjectFile(t, root, content)

	project, err := OpenProject(root)
	if err != nil {
		t.Fatal(err)
	}
	if project.LocationPath != root {
		t.Fatalf("LocationPath = %q, want %q", project.LocationPath, root)
	}
	if after := readProjectFile(t, root); !bytes.Equal(after, content) {
		t.Fatalf("opening rewrote the project file: %s", after)
	}

	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	var saved Project
	if err := json.Unmarshal(readProjectFile(t, root), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.LocationPath != stored {
		t.Fatalf("stored LocationPath = %q, want %q", saved.LocationPath, stored)
	}
}

// The CLI accepted values that ProjectNew refuses. Such a project must stay
// usable, and saving it must not silently rewrite its settings.
func TestOpenProjectKeepsValuesNewProjectsRefuse(t *testing.T) {
	root := t.TempDir()
	const exportDir = "../shared"
	languages := []Lang{"EN", "english"}
	if _, err := ProjectNew(root, exportDir, []string{"EN", "english"}); err == nil {
		t.Fatal("ProjectNew accepts these values, so this test proves nothing")
	}
	writeProjectFile(t, root, []byte(`{"LocationPath":".","ExportDir":"../shared","ManagedLanguages":["EN","english"]}`))

	project, err := OpenProject(root)
	if err != nil {
		t.Fatal(err)
	}
	if project.ExportDir != exportDir || !reflect.DeepEqual(project.ManagedLanguages, languages) {
		t.Fatalf("loaded %q %q, want %q %q", project.ExportDir, project.ManagedLanguages, exportDir, languages)
	}

	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	var saved Project
	if err := json.Unmarshal(readProjectFile(t, root), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.ExportDir != exportDir || !reflect.DeepEqual(saved.ManagedLanguages, languages) {
		t.Fatalf("saved %q %q, want %q %q", saved.ExportDir, saved.ManagedLanguages, exportDir, languages)
	}
}

func TestOpenProjectWithoutProject(t *testing.T) {
	empty := t.TempDir()
	withoutFile := t.TempDir()
	if err := os.Mkdir(filepath.Join(withoutFile, PROJECT_DIR_NAME), 0755); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{"no .lokyn": empty, "no project file": withoutFile} {
		t.Run(name, func(t *testing.T) {
			if _, err := OpenProject(root); !errors.Is(err, ErrNoProject) {
				t.Fatalf("err = %v, want ErrNoProject", err)
			}
		})
	}
	// A folder that is not there must not be offered a new project.
	if _, err := OpenProject(filepath.Join(empty, "missing")); err == nil || errors.Is(err, ErrNoProject) {
		t.Fatalf("missing folder: err = %v", err)
	}
}

func TestProjectNewIsRelative(t *testing.T) {
	root := t.TempDir()
	project := newTestProject(t, root, "translations", "en")
	if project.LocationPath != root {
		t.Fatalf("LocationPath = %q, want %q", project.LocationPath, root)
	}
	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	if content := readProjectFile(t, root); !bytes.Contains(content, []byte(`"LocationPath":"."`)) {
		t.Fatalf("project file is not relative: %s", content)
	}
}

func TestProjectNewValidates(t *testing.T) {
	root := t.TempDir()
	en := []string{"en"}
	for name, tc := range map[string]struct {
		export    string
		languages []string
	}{
		"empty export path":         {"", en},
		"blank export path":         {"  ", en},
		"absolute export path":      {filepath.Join(root, "translations"), en},
		"export outside project":    {"../x", en},
		"no languages":              {"translations", nil},
		"duplicate languages":       {"translations", []string{"en", " en"}},
		"duplicates differing case": {"translations", []string{"en", "EN"}},
		"empty language":            {"translations", []string{"en", " "}},
		"path as language":          {"translations", []string{"../x"}},
		"one letter":                {"translations", []string{"e"}},
		"trailing separator":        {"translations", []string{"en-"}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ProjectNew(root, tc.export, tc.languages); err == nil {
				t.Fatalf("ProjectNew(%q, %q) succeeded", tc.export, tc.languages)
			}
		})
	}

	project, err := ProjectNew(root, "translations", []string{" en ", "fr-CA", "zh_Hans", "gsw"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Lang{"en", "fr-CA", "zh_Hans", "gsw"}
	if !reflect.DeepEqual(project.ManagedLanguages, want) {
		t.Fatalf("languages = %q, want %q", project.ManagedLanguages, want)
	}
}

func newTestProject(t *testing.T, root, export string, languages ...string) Project {
	t.Helper()
	project, err := ProjectNew(root, export, languages)
	if err != nil {
		t.Fatal(err)
	}
	return project
}

func quote(t *testing.T, value string) string {
	t.Helper()
	content, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func writeProjectFile(t *testing.T, root string, content []byte) {
	t.Helper()
	dir := filepath.Join(root, PROJECT_DIR_NAME)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, PROJECT_FILE_NAME), content, 0644); err != nil {
		t.Fatal(err)
	}
}

func readProjectFile(t *testing.T, root string) []byte {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, PROJECT_DIR_NAME, PROJECT_FILE_NAME))
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func TestProjectNewReportsEveryProblem(t *testing.T) {
	_, err := ProjectNew(t.TempDir(), "", nil)
	if !errors.Is(err, ErrExportDir) || !errors.Is(err, ErrNoLanguage) {
		t.Errorf("error %v lacks the folder or the languages", err)
	}
	for language, twice := range map[string]bool{"english!": false, "EN": true} {
		_, err := ProjectNew(t.TempDir(), "tr", []string{"en", language})
		var problem *LanguageError
		if !errors.As(err, &problem) || problem.Language != language || problem.Twice != twice {
			t.Errorf("%s: error %v", language, err)
		}
	}
}
