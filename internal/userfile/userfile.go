// Package userfile writes the app's own files, which only the user can read.
package userfile

import (
	"os"
	"path/filepath"
)

// Write replaces a file whole, with mode 0600, or leaves it as it was. Missing
// folders are created with mode 0700. A symbolic link is kept.
func Write(path string, content []byte) (err error) {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".lokyn-tmp-*") // With mode 0600.
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	if _, err := file.Write(content); err != nil {
		return err
	}
	// Without this a crash soon after the rename could leave an empty file.
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
