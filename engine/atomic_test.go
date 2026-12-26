package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// failRename makes renaming onto a file called target fail when fails says so.
func failRename(t *testing.T, fails func(target string) bool) {
	t.Helper()
	real := rename
	t.Cleanup(func() { rename = real })
	rename = func(from, to string) error {
		if fails(filepath.Base(to)) {
			return errors.New("rename refused")
		}
		return real(from, to)
	}
}

func TestWriteFilesRestoresAfterFailedRename(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), "old a")
	writeFile(t, filepath.Join(dir, "c"), "old c")
	failRename(t, func(target string) bool { return target == "c" })

	err := writeFiles([]fileContent{
		{filepath.Join(dir, "a"), []byte("new a")},
		{filepath.Join(dir, "b"), []byte("new b")},
		{filepath.Join(dir, "c"), []byte("new c")},
	})
	if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "c")) {
		t.Fatalf("err = %v, want one naming c", err)
	}
	for name, want := range map[string]string{"a": "old a", "c": "old c"} {
		if got := readFile(t, filepath.Join(dir, name)); got != want {
			t.Fatalf("%s = %q, want %q", name, got, want)
		}
	}
	// b did not exist before, and no temporary file remains.
	assertOnly(t, dir, "a", "c")
}

func TestWriteFilesReportsFailedRestore(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), "old a")
	writeFile(t, filepath.Join(dir, "b"), "old b")
	renamed := false
	failRename(t, func(string) bool {
		// Only the first rename succeeds: neither b nor the restore of a does.
		failed := renamed
		renamed = true
		return failed
	})

	err := writeFiles([]fileContent{
		{filepath.Join(dir, "a"), []byte("new a")},
		{filepath.Join(dir, "b"), []byte("new b")},
	})
	if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "a")+": could not restore") {
		t.Fatalf("err = %v, want it to say that a was not restored", err)
	}
	assertOnly(t, dir, "a", "b")
}

func TestWriteFilesPreparesEverythingFirst(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), "old a")
	writeFile(t, filepath.Join(dir, "file"), "")
	failRename(t, func(string) bool {
		t.Fatal("renamed although a file could not be prepared")
		return true
	})

	err := writeFiles([]fileContent{
		{filepath.Join(dir, "a"), []byte("new a")},
		// Its folder is a file, so it cannot be created.
		{filepath.Join(dir, "file", "b"), []byte("new b")},
	})
	if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "file")) {
		t.Fatalf("err = %v, want one naming the blocked file", err)
	}
	assertOnly(t, dir, "a", "file")
	if _, err := os.ReadFile(filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
}
