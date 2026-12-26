// Package settings keeps the settings of the app in the user's config folder.
package settings

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/pelletier/go-toml/v2"

	"github.com/halsten-dev/lokyn-app/internal/userfile"
)

const (
	fileName    = "settings.toml"
	corruptName = "settings.corrupt.toml"
	cliFileName = "lokyn.toml" // Of LokynCLI.

	defaultLanguage = "en"
	maxRecent       = 10
)

// Settings holds what the user chose for the app. Printing it hides the DeepL key.
type Settings struct {
	Language string   `toml:"language"`
	DeepLKey string   `toml:"deepl_key"`
	Recent   []string `toml:"recent,omitempty"` // Project folders, the newest first.
}

// Format hides the key, whatever the verb.
func (s Settings) Format(f fmt.State, _ rune) {
	key := "none"
	if s.DeepLKey != "" {
		key = "hidden"
	}
	fmt.Fprintf(f, "{Language:%s DeepLKey:(%s) Recent:%q}", s.Language, key, s.Recent)
}

// Load reads the settings in dir. If there are none yet, it takes the language and the
// DeepL key from the settings of LokynCLI in cliDir. It writes nothing. If a file
// cannot be read, the error names it and the settings are the defaults, so they can be
// used anyway.
func Load(dir, cliDir string) (Settings, error) {
	s := Settings{}
	err := read(filepath.Join(dir, fileName), &s)
	if errors.Is(err, fs.ErrNotExist) {
		var cli struct {
			Language string `toml:"language"`
			Key      string `toml:"deeplapikey"`
		}
		err = read(filepath.Join(cliDir, cliFileName), &cli)
		if errors.Is(err, fs.ErrNotExist) {
			err = nil
		}
		s = Settings{Language: cli.Language, DeepLKey: cli.Key}
	}
	if err != nil {
		s = Settings{} // Not the half that was read.
	}
	if s.Language == "" {
		s.Language = defaultLanguage
	}
	return s, err
}

// Save replaces the settings in dir. If those there are corrupt, they are kept in
// another file, since the DeepL key may still be readable in them.
func Save(dir string, s Settings) error {
	path := filepath.Join(dir, fileName)
	if err := read(path, &Settings{}); errors.Is(err, errCorrupt) {
		content, err := os.ReadFile(path)
		if err == nil {
			err = userfile.Write(filepath.Join(dir, corruptName), content)
		}
		if err != nil {
			return fmt.Errorf("keeping a copy of the corrupt settings: %w; move %s away and try again", err, path)
		}
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	content, err := toml.Marshal(s)
	if err != nil {
		// Without the reason, which may quote the key.
		return errors.New("saving the settings: they hold text that cannot be written; enter them again")
	}
	if err := userfile.Write(path, content); err != nil {
		return fmt.Errorf("saving the settings: %w; check the folder and try again", err)
	}
	return nil
}

var errCorrupt = errors.New("not valid settings")

// read decodes a file. Its errors never quote the content, which may be the key.
func read(path string, into any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("settings: %w; check the file", err)
	}
	if err := toml.Unmarshal(content, into); err != nil {
		var decode *toml.DecodeError
		if errors.As(err, &decode) {
			line, _ := decode.Position()
			return fmt.Errorf("settings %s: line %d: %w; correct the file, or save the settings again", path, line, errCorrupt)
		}
		return fmt.Errorf("settings %s: %w; correct the file, or save the settings again", path, errCorrupt)
	}
	return nil
}

// AddRecent puts a project folder first in Recent.
func (s *Settings) AddRecent(project string) {
	recent := []string{project} // Not in place: copies of s share the old one.
	for _, other := range s.Recent {
		if other != project && !slices.Contains(recent, other) && len(recent) < maxRecent {
			recent = append(recent, other)
		}
	}
	s.Recent = recent
}
