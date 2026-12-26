package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A language names a translation file, so only plain language tags are accepted.
var languagePattern = regexp.MustCompile(`^[A-Za-z]{2,3}([-_][A-Za-z0-9]{2,8})*$`)

var (
	// ErrExportDir reports an export folder that is missing or not inside the project.
	ErrExportDir = errors.New("enter a folder inside the project, relative to it")
	// ErrNoLanguage reports a project without any language.
	ErrNoLanguage = errors.New("no language: enter at least one, such as \"en\"")
)

// LanguageError reports a language that a project cannot have.
type LanguageError struct {
	Language string
	Twice    bool // It is in the list already. Otherwise it is not a language code.
}

func (e *LanguageError) Error() string {
	if e.Twice {
		return fmt.Sprintf("language %q is listed twice: remove one", e.Language)
	}
	return fmt.Sprintf("language %q: use a language code such as \"en\" or \"pt-BR\"", e.Language)
}

// validSettings checks both and reports what is wrong with each.
func validSettings(dir string, languages []string) (string, []Lang, error) {
	export, dirErr := validExportDir(dir)
	langs, langErr := validLanguages(languages)
	return export, langs, errors.Join(dirErr, langErr)
}

// validExportDir keeps the export folder inside the project, and written with
// slashes so that the project file works on every system.
func validExportDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if !filepath.IsLocal(dir) {
		return "", fmt.Errorf("export folder %q: %w", dir, ErrExportDir)
	}
	return filepath.ToSlash(filepath.Clean(dir)), nil
}

// validLanguages checks a list of languages. The form of those in known is accepted.
func validLanguages(languages []string, known ...Lang) ([]Lang, error) {
	if len(languages) == 0 {
		return nil, ErrNoLanguage
	}
	langs := make([]Lang, len(languages))
	// Compared without case: their files would collide on some systems.
	seen := make(map[string]bool, len(languages))
	for i, language := range languages {
		language = strings.TrimSpace(language)
		if !slices.Contains(known, Lang(language)) && !languagePattern.MatchString(language) {
			return nil, &LanguageError{Language: language}
		}
		folded := strings.ToLower(language)
		if seen[folded] {
			return nil, &LanguageError{Language: language, Twice: true}
		}
		seen[folded] = true
		langs[i] = Lang(language)
	}
	return langs, nil
}
