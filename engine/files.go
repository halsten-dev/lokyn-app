package engine

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Stamps holds the hashes of files by absolute path. A missing file has none.
type Stamps = map[string][32]byte

// ProjectFiles is a project with what its files held when they were read.
type ProjectFiles struct {
	Project      Project
	Translations KeyLangMap
	// Stamps are of the very bytes that were read, so that any later change shows.
	Stamps Stamps
	// Present holds the languages with a file that is not blank. A blank one has no
	// translations, but can also be a file that another program is about to write.
	Present []Lang
}

func projectFilePath(project *Project) string {
	return filepath.Join(project.LocationPath, PROJECT_DIR_NAME, PROJECT_FILE_NAME)
}

// LoadProject reads the project of a folder with all its translations. It fails if
// any of the files cannot be read whole.
func LoadProject(dir string) (ProjectFiles, error) {
	project, content, err := openProject(dir)
	if err != nil {
		return ProjectFiles{}, err
	}
	files, err := LoadTranslations(&project)
	if err != nil {
		return ProjectFiles{}, err
	}
	files.Stamps[projectFilePath(&project)] = sha256.Sum256(content)
	return files, nil
}

// LoadTranslations reads the translation file of every managed language, but not the
// project file.
func LoadTranslations(project *Project) (ProjectFiles, error) {
	files := ProjectFiles{Project: *project, Stamps: make(Stamps)}
	byLang := make(LangKeyMap)
	for _, lang := range project.ManagedLanguages {
		file, err := filepath.Abs(translationFilePath(project, lang))
		if err != nil {
			return ProjectFiles{}, err
		}
		content, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return ProjectFiles{}, fmt.Errorf("%w; check the file and try again", err)
		}
		if byLang[lang], err = parseTranslations(file, lang, content); err != nil {
			return ProjectFiles{}, err
		}
		if !isBlank(content) {
			files.Present = append(files.Present, lang)
		}
		files.Stamps[file] = sha256.Sum256(content)
	}
	files.Translations = ConvertLangKeyMap(byLang)
	return files, nil
}

// Export writes the project file and the translation file of every managed language
// together: all of them or none. If expected is not nil and one of the files is not
// what it tells, nothing is written and the error is ErrChangedOnDisk. The result
// tells what the files hold now.
func Export(project *Project, data KeyLangMap, expected Stamps) (Stamps, error) {
	files, err := translationContents(project, data)
	if err != nil {
		return nil, err
	}
	content, err := projectContent(project)
	if err != nil {
		return nil, err
	}
	return writeExpected(append(files, fileContent{projectFilePath(project), content}), expected)
}

// SaveProjectFile is Export for the project file only.
func SaveProjectFile(project *Project, expected Stamps) (Stamps, error) {
	content, err := projectContent(project)
	if err != nil {
		return nil, err
	}
	return writeExpected([]fileContent{{projectFilePath(project), content}}, expected)
}

func writeExpected(files []fileContent, expected Stamps) (Stamps, error) {
	stamps := make(Stamps, len(files))
	paths := make([]string, len(files))
	for i, file := range files {
		path, err := filepath.Abs(file.path)
		if err != nil {
			return nil, err
		}
		paths[i] = path
		// Not read back: that could hide a change made right after the writing.
		stamps[path] = sha256.Sum256(file.content)
	}
	check := func() error {
		if expected == nil {
			return nil
		}
		now, err := stampFiles(paths)
		if err != nil {
			return err
		}
		if changed := ChangedFiles(expected, now, paths); len(changed) > 0 {
			return fmt.Errorf("%w: %s; reload the project or overwrite them", ErrChangedOnDisk, strings.Join(changed, ", "))
		}
		return nil
	}
	if err := writeFilesIf(files, check); err != nil {
		return nil, err
	}
	return stamps, nil
}

// ChangedFiles returns those of the paths that were added, removed or changed.
func ChangedFiles(before, after Stamps, paths []string) []string {
	var changed []string
	for _, path := range paths {
		old, had := before[path]
		if now, has := after[path]; had != has || old != now {
			changed = append(changed, path)
		}
	}
	return changed
}

// FilePaths returns the absolute paths of the project file and then of the
// translation files, whether they exist or not.
func FilePaths(project *Project) ([]string, error) {
	paths := []string{projectFilePath(project)}
	for _, lang := range project.ManagedLanguages {
		paths = append(paths, translationFilePath(project, lang))
	}
	for i, path := range paths {
		var err error
		if paths[i], err = filepath.Abs(path); err != nil {
			return nil, err
		}
	}
	return paths, nil
}

func stampFiles(paths []string) (Stamps, error) {
	stamps := make(Stamps, len(paths))
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("%w; check the file and try again", err)
		}
		stamps[path] = sha256.Sum256(content)
	}
	return stamps, nil
}

// WithSettings returns the project with another export folder and other languages,
// after checking them as ProjectNew does. What the project already has is accepted
// as it is. The link decisions are shared.
func (p Project) WithSettings(exportDir string, languages []string) (Project, error) {
	if exportDir != p.ExportDir {
		dir, err := validExportDir(exportDir)
		if err != nil {
			return Project{}, err
		}
		p.ExportDir = dir
	}
	langs, err := validLanguages(languages, p.ManagedLanguages...)
	if err != nil {
		return Project{}, err
	}
	p.ManagedLanguages = slices.Clip(langs)
	return p, nil
}
