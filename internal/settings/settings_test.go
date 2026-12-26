package settings

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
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

func requireLoad(t *testing.T, dir, cliDir string, want Settings) {
	t.Helper()
	got, err := Load(dir, cliDir)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("loaded %q %q %q, want %q %q %q", got.Language, got.DeepLKey.Text(), got.Recent, want.Language, want.DeepLKey.Text(), want.Recent)
	}
}

func requireMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s has mode %o, want %o", path, got, want)
	}
}

func TestLoadFromTheCLI(t *testing.T) {
	root := t.TempDir()
	dir, cliDir := filepath.Join(root, "app"), filepath.Join(root, "lokyn-cli")
	requireLoad(t, dir, cliDir, Settings{Language: "en"})

	const cli = "language = 'fr'\ndeeplapikey = 'secret:fx'\nother = 1\n"
	write(t, filepath.Join(cliDir, "lokyn.toml"), cli, 0o644)
	want := Settings{Language: "fr", DeepLKey: NewKey("secret:fx")}
	requireLoad(t, dir, cliDir, want)
	if _, err := os.Stat(dir); err == nil {
		t.Error("loading created the settings folder")
	}
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(cliDir, "lokyn.toml")); got != cli {
		t.Errorf("the file of the CLI is now %q", got)
	}
	// It is not read any more, not even for what is empty.
	if err := Save(dir, Settings{Language: "de"}); err != nil {
		t.Fatal(err)
	}
	requireLoad(t, dir, cliDir, Settings{Language: "de"})
}

func TestLoadCorruptCLIFile(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "lokyn.toml"), "deeplapikey = secret", 0o600)
	got, err := Load(filepath.Join(root, "app"), root)
	if err == nil || !strings.Contains(err.Error(), "lokyn.toml") || strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %v", err)
	}
	if got.Language != "en" || got.DeepLKey.Text() != "" {
		t.Errorf("loaded %v", got)
	}
}

func TestSave(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "app")
	want := Settings{Language: "de", DeepLKey: NewKey("k\"'\\é"), Recent: []string{"/b", `C:\a`}}
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	requireLoad(t, dir, "", want)
	requireMode(t, dir, 0o700)
	requireMode(t, filepath.Join(dir, fileName), 0o600)

	if err := os.Chmod(filepath.Join(dir, fileName), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, want); err != nil {
		t.Fatal(err)
	}
	requireMode(t, filepath.Join(dir, fileName), 0o600)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Errorf("the folder has %v (%v)", entries, err)
	}
}

func TestSaveFails(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	write(t, file, "", 0o600)
	err := Save(filepath.Join(file, "app"), Settings{DeepLKey: NewKey("secret")})
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("error = %v", err)
	}
}

func TestCorruptSettings(t *testing.T) {
	for _, corrupt := range []string{"language = 'fr'\ndeepl_key = secret\n", "deepl_key = ['secret']", "secret = 'x", "\x00secret"} {
		root := t.TempDir()
		path := filepath.Join(root, fileName)
		write(t, path, corrupt, 0o644)
		write(t, filepath.Join(root, "cli", "lokyn.toml"), "language = 'de'", 0o600)
		got, err := Load(root, filepath.Join(root, "cli"))
		if err == nil || !strings.Contains(err.Error(), fileName) || strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), "secret") {
			t.Errorf("%q: error = %#v", corrupt, err)
		}
		if !reflect.DeepEqual(got, Settings{Language: "en"}) {
			t.Errorf("%q: loaded %v", corrupt, got)
		}
		if now := readFile(t, path); now != corrupt {
			t.Errorf("loading changed the file to %q", now)
		}

		if err := Save(root, Settings{Language: "fr"}); err != nil {
			t.Fatal(err)
		}
		requireLoad(t, root, "", Settings{Language: "fr"})
		kept := filepath.Join(root, corruptName)
		if got := readFile(t, kept); got != corrupt {
			t.Errorf("kept %q, want %q", got, corrupt)
		}
		requireMode(t, kept, 0o600)
		// A good file is no reason to replace the copy.
		if err := Save(root, Settings{Language: "de"}); err != nil {
			t.Fatal(err)
		}
		if got := readFile(t, kept); got != corrupt {
			t.Errorf("the copy is now %q", got)
		}
	}
}

func TestKeyIsNotPrinted(t *testing.T) {
	type nested struct {
		s Settings
		p *Settings
		k Key
		m map[string]Settings
	}
	s := Settings{Language: "en", DeepLKey: NewKey("secret"), Recent: []string{"/a"}}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		for _, value := range []any{s, &s, []Settings{s}, struct{ S Settings }{s}, s.DeepLKey, &s.DeepLKey,
			nested{s, &s, s.DeepLKey, map[string]Settings{"a": s}}, &nested{s: s}} {
			if got := fmt.Sprintf(verb, value); strings.Contains(got, "secret") || strings.Contains(got, "736563") {
				t.Errorf("%s prints %s", verb, got)
			}
		}
	}
	if got, err := json.Marshal(s); err != nil || strings.Contains(string(got), "secret") {
		t.Errorf("as JSON: %s, %v", got, err)
	}
	if got := fmt.Sprint(s, NewKey("")); !strings.Contains(got, "hidden") || !strings.Contains(got, "none") {
		t.Errorf("printed %s", got)
	}
	if got := fmt.Sprint(s); !strings.Contains(got, "/a") {
		t.Errorf("printed %s", got)
	}
}

func TestAddRecent(t *testing.T) {
	var s Settings
	for i := range 12 {
		s.AddRecent(fmt.Sprintf("/p%d", i))
	}
	before := s
	s.AddRecent("/p5")
	want := []string{"/p5", "/p11", "/p10", "/p9", "/p8", "/p7", "/p6", "/p4", "/p3", "/p2"}
	if !slices.Equal(s.Recent, want) {
		t.Errorf("recent = %q, want %q", s.Recent, want)
	}
	if before.Recent[0] != "/p11" {
		t.Error("a copy changed too")
	}
}
