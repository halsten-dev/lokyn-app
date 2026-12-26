package engine

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const projectName = PROJECT_DIR_NAME + "/" + PROJECT_FILE_NAME

// savedProject has the languages en and fr, with one text in en.
func savedProject(t *testing.T) (project Project, dir string) {
	t.Helper()
	project, dir = exportRoot(t, "en", "fr")
	if err := ProjectSave(&project); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "en.json"), "{\n\t\"a\": \"A\"\n}\n")
	return project, dir
}

func TestLoadProject(t *testing.T) {
	project, dir := savedProject(t)
	files, err := LoadProject(project.LocationPath)
	if err != nil {
		t.Fatal(err)
	}
	if got := files.Translations["a"]["en"].OneValue; got != "A" || files.Project.LocationPath != project.LocationPath {
		t.Errorf("loaded %+v", files)
	}
	stamp, err := Stamp(&files.Project)
	if err != nil || !maps.Equal(files.Stamps, stamp) || len(stamp) != 2 {
		t.Errorf("stamps = %x, want %x (%v)", files.Stamps, stamp, err)
	}
	writeFile(t, filepath.Join(dir, "fr.json"), `{"a": `)
	if _, err := LoadProject(project.LocationPath); err == nil || !strings.Contains(err.Error(), "fr.json") {
		t.Errorf("err = %v, want one naming fr.json", err)
	}
}

func TestExportWritesProjectAndTranslations(t *testing.T) {
	project, dir := savedProject(t)
	loaded, err := LoadProject(project.LocationPath)
	if err != nil {
		t.Fatal(err)
	}
	loaded.Project.VarsKeysLink["x"] = Keys{"a"}
	loaded.Translations["a"]["fr"] = Translation{OneValue: "FR"}
	stamps, err := Export(&loaded.Project, loaded.Translations, loaded.Stamps)
	if err != nil {
		t.Fatal(err)
	}
	if now, err := Stamp(&project); err != nil || !maps.Equal(stamps, now) {
		t.Errorf("stamps = %x, want %x (%v)", stamps, now, err)
	}
	again, err := LoadProject(project.LocationPath)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(again.Project.VarsKeysLink["x"], Keys{"a"}) || again.Translations["a"]["fr"].OneValue != "FR" {
		t.Errorf("stored %+v", again)
	}
	assertOnly(t, dir, "en.json", "fr.json")
}

func TestExportStopsHalfWay(t *testing.T) {
	for _, failing := range []string{"en.json", "fr.json", PROJECT_FILE_NAME} {
		t.Run(failing, func(t *testing.T) {
			project, dir := savedProject(t)
			files, err := LoadProject(project.LocationPath)
			if err != nil {
				t.Fatal(err)
			}
			before := readProjectFile(t, project.LocationPath)
			files.Project.VarsKeysLink["x"] = Keys{"a"}
			files.Translations["a"]["en"] = Translation{OneValue: "new"}
			first := true
			failRename(t, func(target string) bool {
				fails := target == failing && first
				first = first && !fails
				return fails
			})
			if _, err := Export(&files.Project, files.Translations, files.Stamps); err == nil {
				t.Fatal("no error")
			}
			if !reflect.DeepEqual(readProjectFile(t, project.LocationPath), before) {
				t.Error("the project file changed")
			}
			if got := readFile(t, filepath.Join(dir, "en.json")); got != "{\n\t\"a\": \"A\"\n}\n" {
				t.Errorf("en.json = %q", got)
			}
			assertOnly(t, dir, "en.json")
			assertOnly(t, filepath.Join(project.LocationPath, PROJECT_DIR_NAME), PROJECT_FILE_NAME)
		})
	}
}

func TestExportRefusesChangedFiles(t *testing.T) {
	for name, change := range map[string]func(dir string) (string, error){
		"changed": func(dir string) (string, error) {
			return "en.json", os.WriteFile(filepath.Join(dir, "en.json"), []byte("{}"), 0644)
		},
		"added": func(dir string) (string, error) {
			return "fr.json", os.WriteFile(filepath.Join(dir, "fr.json"), []byte("{}"), 0644)
		},
		"removed": func(dir string) (string, error) { return "en.json", os.Remove(filepath.Join(dir, "en.json")) },
		"project": func(dir string) (string, error) {
			return PROJECT_FILE_NAME, os.WriteFile(filepath.Join(filepath.Dir(dir), projectName), []byte("{}"), 0644)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			project := newTestProject(t, root, "tr", "en", "fr")
			dir := filepath.Join(root, "tr")
			if err := ProjectSave(&project); err != nil {
				t.Fatal(err)
			}
			writeFile(t, filepath.Join(dir, "en.json"), `{"a": "A"}`)
			files, err := LoadProject(root)
			if err != nil {
				t.Fatal(err)
			}
			file, err := change(dir)
			if err != nil {
				t.Fatal(err)
			}
			before, err := Stamp(&project)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Export(&files.Project, files.Translations, files.Stamps)
			if !errors.Is(err, ErrChangedOnDisk) || !strings.Contains(err.Error(), file) {
				t.Fatalf("err = %v, want ErrChangedOnDisk naming %s", err, file)
			}
			if after, err := Stamp(&project); err != nil || !maps.Equal(before, after) {
				t.Errorf("files were written (%v)", err)
			}
			// Without stamps, whatever is there is replaced.
			if _, err := Export(&files.Project, files.Translations, nil); err != nil {
				t.Fatal(err)
			}
			if again, err := LoadProject(root); err != nil || again.Translations["a"]["en"].OneValue != "A" {
				t.Errorf("loaded %+v, %v", again, err)
			}
		})
	}
}

func TestSaveSettings(t *testing.T) {
	project, dir := savedProject(t)
	files, err := LoadProject(project.LocationPath)
	if err != nil {
		t.Fatal(err)
	}
	next, err := files.Project.WithSettings(" other ", []string{"fr", "de"})
	if err != nil {
		t.Fatal(err)
	}
	// Only the project file counts here.
	writeFile(t, filepath.Join(dir, "en.json"), "{}")
	if _, err := SaveProjectFile(&next, files.Stamps); err != nil {
		t.Fatal(err)
	}
	again, err := OpenProject(project.LocationPath)
	if err != nil || again.ExportDir != "other" || !slices.Equal(again.ManagedLanguages, []Lang{"fr", "de"}) {
		t.Errorf("stored %+v, %v", again, err)
	}
	if _, err := SaveProjectFile(&next, files.Stamps); !errors.Is(err, ErrChangedOnDisk) {
		t.Errorf("err = %v, want ErrChangedOnDisk", err)
	}
}

func TestWithSettingsValidates(t *testing.T) {
	// Values that an older project already has stay allowed.
	project := Project{ExportDir: "../shared", ManagedLanguages: []Lang{"en", "x_old_language"}}
	if _, err := project.WithSettings("../shared", []string{"x_old_language", "fr"}); err != nil {
		t.Error(err)
	}
	for _, bad := range []struct {
		dir   string
		langs []string
	}{{"../new", []string{"en"}}, {"tr", nil}, {"tr", []string{"en", "EN"}}, {"tr", []string{"a/b"}}} {
		if _, err := project.WithSettings(bad.dir, bad.langs); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
