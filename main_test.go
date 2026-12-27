package main

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFolderArg(t *testing.T) {
	cwd := t.TempDir()
	other := t.TempDir()
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, ""},
		{[]string{"lokyn"}, ""},
		{[]string{"lokyn", "shop"}, filepath.Join(cwd, "shop")},
		{[]string{"lokyn", "."}, cwd},
		{[]string{"lokyn", "-psn_0_1", other}, other},
		{[]string{"lokyn", ""}, ""},
	} {
		if got := folderArg(c.args, cwd); got != c.want {
			t.Errorf("%q gives %q, want %q", c.args, got, c.want)
		}
	}
}

func TestStateDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home) // The same on Windows.
	config := filepath.Join(home, "config")
	for _, c := range []struct{ system, xdg, want string }{
		{"linux", "", filepath.Join(home, ".local/state/lokyn-app")},
		{"linux", filepath.Join(home, "state"), filepath.Join(home, "state/lokyn-app")},
		{"linux", "relative", filepath.Join(home, ".local/state/lokyn-app")}, // Invalid by the standard.
		{"darwin", filepath.Join(home, "state"), config},
		{"windows", "", config},
	} {
		t.Setenv("XDG_STATE_HOME", c.xdg)
		if got := stateDir(c.system, config); got != c.want {
			t.Errorf("%+v: got %q", c, got)
		}
	}
}

// Closing the window and quitting go the same way, whichever comes first.
func TestEnding(t *testing.T) {
	var asked []func()
	e := ending{leave: func(then func()) { asked = append(asked, then) }}
	var log []string
	quit := func() { log = append(log, "quit") }
	if e.may(quit) || e.may(quit) {
		t.Fatal("quitting before the project is left")
	}
	// The user stays, and later leaves.
	if e.may(quit) || len(asked) != 3 || len(log) != 0 {
		t.Fatalf("asked %d times, %q", len(asked), log)
	}
	asked[2]()
	if !slices.Equal(log, []string{"quit"}) || !e.may(quit) || len(asked) != 3 {
		t.Errorf("%q, asked %d times", log, len(asked))
	}
}

// Windows ends the process soon after the answer, so the draft is saved before it.
func TestQuitSavesFirst(t *testing.T) {
	var log []string
	e := ending{leave: func(func()) { log = append(log, "leave") }, save: func() { log = append(log, "save") }}
	if e.quit(func() {}) || !slices.Equal(log, []string{"save", "leave"}) {
		t.Errorf("%q", log)
	}
	e.left.Store(true)
	if !e.quit(func() {}) || len(log) != 2 {
		t.Errorf("%q", log)
	}
	e = ending{leave: func(func()) {}} // The other systems wait.
	if e.quit(func() {}) {
		t.Error("quits before the project is left")
	}
}

// If the names differ, the window has a generic icon in the task bar.
func TestAppIDIsTheSameEverywhere(t *testing.T) {
	for file, line := range map[string]string{
		"wails.yaml":                "  identifier: " + appID,
		"build/linux/lokyn.desktop": "StartupWMClass=" + appID,
	} {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), line) {
			t.Errorf("%s has no line %q", file, line)
		}
	}
	if img, err := png.DecodeConfig(bytes.NewReader(icon)); err != nil || img.Width != img.Height {
		t.Errorf("the icon is %+v, %v", img, err)
	}
}
