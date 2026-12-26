package main

import (
	"path/filepath"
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
