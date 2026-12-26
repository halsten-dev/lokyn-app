package engine

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
)

// This file only contains the public API of the engine package.

// OpenProject loads the project of the given folder without writing anything.
// The opened folder always wins over the location stored in the project file,
// which is kept as it is so a committed file does not change between checkouts.
func OpenProject(dir string) (Project, error) {
	project, _, err := openProject(dir)
	return project, err
}

// openProject also returns the content of the project file.
func openProject(dir string) (Project, []byte, error) {
	var project Project
	root, err := filepath.Abs(dir)
	if err != nil {
		return project, nil, err
	}
	content, err := discoverProject(&project, root)
	if err != nil {
		return Project{}, nil, err
	}
	stored := project.LocationPath
	project.LocationPath, project.storedLocation = root, &stored
	return project, content, nil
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
// relative to that folder, and the first language is the main one. It reads and writes
// no files. The error holds everything that is wrong: ErrExportDir, and ErrNoLanguage
// or a LanguageError.
func ProjectNew(path, exportPath string, languages []string) (Project, error) {
	root, err := filepath.Abs(path)
	if err != nil {
		return Project{}, err
	}
	export, langs, err := validSettings(exportPath, languages)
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
	files, err := LoadTranslations(project)
	return files.Translations, err
}

// ExportAllTranslations writes the translation file of every managed language,
// all of them or none.
func ExportAllTranslations(project *Project, data KeyLangMap) error {
	files, err := translationContents(project, data)
	if err != nil {
		return err
	}
	return writeFiles(files)
}

func translationContents(project *Project, data KeyLangMap) ([]fileContent, error) {
	exportData := ConvertKeyLangMap(data)

	files := make([]fileContent, 0, len(project.ManagedLanguages))
	for _, lang := range project.ManagedLanguages {
		file := translationFilePath(project, lang)
		content, err := translationFileContent(exportData[lang])
		if err != nil {
			return nil, fmt.Errorf("%s: %w; correct it and try again", file, err)
		}
		files = append(files, fileContent{file, content})
	}
	return files, nil
}

// Stamp hashes the project file and the translation files, by absolute path, to
// tell whether they changed on disk. A missing file has no entry.
func Stamp(project *Project) (Stamps, error) {
	paths, err := FilePaths(project)
	if err != nil {
		return nil, err
	}
	return stampFiles(paths)
}
