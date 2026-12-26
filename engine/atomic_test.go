package engine

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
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

// A backup that cannot be put back is the last copy of the previous content.
func TestWriteFilesReportsFailedRestore(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), "old a")
	writeFile(t, filepath.Join(dir, "b"), "old b")
	backups := func() []string {
		found, err := filepath.Glob(filepath.Join(dir, ".lokyn-backup-*"))
		if err != nil {
			t.Fatal(err)
		}
		return found
	}
	renames := 0
	failRename(t, func(string) bool {
		if renames == 0 && len(backups()) != 2 {
			t.Errorf("backups before the first rename: %q, want 2", backups())
		}
		renames++
		// Only the first rename succeeds: neither b nor the restore of a does.
		return renames > 1
	})

	err := writeFiles([]fileContent{
		{filepath.Join(dir, "a"), []byte("new a")},
		{filepath.Join(dir, "b"), []byte("new b")},
	})
	kept := backups()
	if len(kept) != 1 {
		t.Fatalf("backups = %q, want the one of a", kept)
	}
	if got := readFile(t, kept[0]); got != "old a" {
		t.Fatalf("backup = %q, want the previous content of a", got)
	}
	if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "a")+": could not restore") || !strings.Contains(err.Error(), kept[0]) {
		t.Fatalf("err = %v, want it to name a and %s", err, kept[0])
	}
	var rollback *RollbackError
	if !errors.As(err, &rollback) || len(rollback.Files) != 1 || rollback.Files[0].Path != filepath.Join(dir, "a") || rollback.Files[0].Backup != kept[0] {
		t.Fatalf("err = %#v, want the file and its backup in it", err)
	}
	assertOnly(t, dir, filepath.Base(kept[0]), "a", "b")
}

func TestWriteFilesPreparesEverythingFirst(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("cannot make a folder read-only")
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a"), "old a")
	locked := filepath.Join(dir, "locked")
	writeFile(t, filepath.Join(locked, "b"), "old b")
	if err := os.Chmod(locked, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0755) })
	failRename(t, func(string) bool {
		t.Error("renamed although a file could not be prepared")
		return true
	})

	err := writeFiles([]fileContent{
		{filepath.Join(dir, "a"), []byte("new a")},
		{filepath.Join(dir, "new", "c"), []byte("new c")},
		{filepath.Join(locked, "b"), []byte("new b")},
	})
	if err == nil || !strings.Contains(err.Error(), filepath.Join(locked, "b")) {
		t.Fatalf("err = %v, want one naming b", err)
	}
	if got := readFile(t, filepath.Join(dir, "a")); got != "old a" {
		t.Fatalf("a = %q, want %q", got, "old a")
	}
	assertOnly(t, dir, "a", "locked")
	assertOnly(t, locked, "b")
}

func TestWriteFilesRemovesTheFoldersItCreated(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "c"), "old c")
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0755); err != nil {
		t.Fatal(err)
	}
	failRename(t, func(target string) bool { return target == "c" })

	err := writeFiles([]fileContent{
		{filepath.Join(dir, "new", "deep", "a"), []byte("a")},
		{filepath.Join(dir, "new", "other", "b"), []byte("b")},
		{filepath.Join(dir, "empty", "d"), []byte("d")},
		{filepath.Join(dir, "c"), []byte("new c")},
	})
	if err == nil {
		t.Fatal("no error")
	}
	// The folder that was already there stays.
	assertOnly(t, dir, "c", "empty")
	assertOnly(t, filepath.Join(dir, "empty"))
}
