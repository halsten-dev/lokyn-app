package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// This file only contains the public API of the engine package.

// OpenProject loads the project of the given folder without writing anything.
// The opened folder always wins over the location stored in the project file,
// which is kept as it is so a committed file does not change between checkouts.
func OpenProject(dir string) (Project, error) {
	var project Project
	root, err := filepath.Abs(dir)
	if err != nil {
		return project, err
	}
	if err := discoverProject(&project, root); err != nil {
		return Project{}, err
	}
	stored := project.LocationPath
	project.LocationPath, project.storedLocation = root, &stored
	return project, nil
}

// DiscoverKeys scans the folder path once. Unlike a Scanner, it reports the
// first broken file as an error, along with what the other files contain.
func DiscoverKeys(path string) (DiscoveredKeys, DiscoveredVars, error) {
	result, err := NewScanner(path).Scan()
	if err == nil && len(result.Broken) > 0 {
		err = result.Broken[0].Err
	}
	return result.Keys, result.Vars, err
}

// ProjectNew creates a project for the folder path and returns it. exportPath is
// relative to that folder, and the first language is the main one.
func ProjectNew(path, exportPath string, languages []string) (Project, error) {
	root, err := filepath.Abs(path)
	if err != nil {
		return Project{}, err
	}
	export, err := validExportDir(exportPath)
	if err != nil {
		return Project{}, err
	}
	langs, err := validLanguages(languages)
	if err != nil {
		return Project{}, err
	}

	stored := "."
	project := Project{
		LocationPath:     root,
		ExportDir:        export,
		ManagedLanguages: langs,
		storedLocation:   &stored,
	}
	project.InitVariableLinks()

	return project, nil
}

func ProjectSave(project *Project) error {
	project.InitVariableLinks()
	projectPath := path.Join(project.LocationPath, PROJECT_DIR_NAME)

	err := os.MkdirAll(projectPath, 0777)

	if err != nil {
		return err
	}

	err = projectSave(project, path.Join(projectPath, PROJECT_FILE_NAME))

	if err != nil {
		return err
	}

	return nil
}

func ImportTranslations(project *Project) (KeyLangMap, error) {
	langKeyMap, err := importAllTranslationFiles(*project)

	if err != nil {
		return nil, err
	}

	keyLangMap := ConvertLangKeyMap(langKeyMap)

	return keyLangMap, nil
}

func ExportAllTranslations(project *Project, data KeyLangMap) error {
	var err error
	var content bytes.Buffer
	var filePath string
	var count int

	exportData := ConvertKeyLangMap(data)

	for _, l := range project.ManagedLanguages {
		filePath = path.Join(project.LocationPath, project.ExportDir, fmt.Sprintf("%s.json", l))
		err = os.Remove(filePath)

		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}

		content.Reset()

		content.WriteString("{")

		count = 0

		// Sorted keys keep exports stable, so a round-trip makes no unrelated diff.
		translations := exportData[l]
		for _, k := range slices.Sorted(maps.Keys(translations)) {
			t := translations[k]
			if t.OneValue == "" {
				continue
			}

			if count > 0 {
				content.WriteString(",")
			}

			content.WriteString("\n\t")

			// Marshal each key/value through encoding/json so quotes, backslashes,
			// newlines, etc. in a translation are escaped. Interpolating them raw
			// produced invalid JSON (e.g. a value containing " broke the file).
			// json.Marshal of a string never errors, so the errors are ignored.
			keyJSON, _ := json.Marshal(string(k))

			if t.IsPlural {
				oneJSON, _ := json.Marshal(t.OneValue)
				otherJSON, _ := json.Marshal(t.OtherValue)
				content.WriteString(fmt.Sprintf("%s: {\n\t\t\"One\": %s,\n\t\t\"Other\": %s\n\t}",
					keyJSON, oneJSON, otherJSON))
			} else {
				valueJSON, _ := json.Marshal(t.OneValue)
				content.WriteString(fmt.Sprintf(`%s: %s`, keyJSON, valueJSON))
			}

			count++
		}

		if count > 0 {
			content.WriteString("\n")
		}

		content.WriteString("}\n")

		err = os.WriteFile(filePath, content.Bytes(), 0777)

		if err != nil {
			return err
		}
	}

	return nil
}
