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

// validExportDir keeps the export folder inside the project, and written with
// slashes so that the project file works on every system.
func validExportDir(dir string) (string, error) {
	dir = strings.TrimSpace(dir)
	if !filepath.IsLocal(dir) {
		return "", fmt.Errorf("export folder %q: enter a folder inside the project, relative to it", dir)
	}
	return filepath.ToSlash(filepath.Clean(dir)), nil
}

// validLanguages checks a list of languages. The form of those in known is accepted.
func validLanguages(languages []string, known ...Lang) ([]Lang, error) {
	if len(languages) == 0 {
		return nil, errors.New("no language: enter at least one, such as \"en\"")
	}
	langs := make([]Lang, len(languages))
	// Compared without case: their files would collide on some systems.
	seen := make(map[string]bool, len(languages))
	for i, language := range languages {
		language = strings.TrimSpace(language)
		if !slices.Contains(known, Lang(language)) && !languagePattern.MatchString(language) {
			return nil, fmt.Errorf("language %q: use a language code such as \"en\" or \"pt-BR\"", language)
		}
		folded := strings.ToLower(language)
		if seen[folded] {
			return nil, fmt.Errorf("language %q is listed twice: remove one", language)
		}
		seen[folded] = true
		langs[i] = Lang(language)
	}
	return langs, nil
}
