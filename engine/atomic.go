package engine

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// fileContent is a file to write and what it must hold.
type fileContent struct {
	path    string
	content []byte
}

// stagedFile is a file whose new content waits in a temporary file beside it.
type stagedFile struct {
	path     string // As given, for messages.
	target   string // The file to replace: path, or where its links lead.
	content  []byte
	previous []byte
	info     fs.FileInfo // Of the previous file; nil if there was none.
	temp     string      // Empty once renamed, or if nothing changes.
	backup   string      // Holds previous beside the target; empty if not needed.
}

// rename is replaced by tests, which cannot otherwise make a rename fail after
// every file was prepared.
var rename = os.Rename

// writeFiles replaces the content of all the files or of none. The new content
// and a backup of the old one are first written beside every target, so that a
// full disk or a missing permission is found before anything is touched, and
// restoring is only a rename. A file that already holds its content is left
// alone, and missing folders are created.
func writeFiles(files []fileContent) error {
	return writeFilesIf(files, func() error { return nil })
}

// writeFilesIf is writeFiles if check allows it, which runs once everything is
// prepared, just before the first file is replaced.
func writeFilesIf(files []fileContent, check func() error) (err error) {
	staged := make([]*stagedFile, 0, len(files))
	var created []string // Folders, the deepest first.
	defer func() {
		for _, file := range staged {
			for _, name := range []string{file.temp, file.backup} {
				if name != "" {
					os.Remove(name)
				}
			}
		}
		if err != nil {
			// Only removes what is empty.
			for _, dir := range created {
				os.Remove(dir)
			}
		}
	}()

	for _, f := range files {
		file, err := inspect(f)
		if err != nil {
			return writeError(f.path, err)
		}
		for _, other := range staged {
			// The second rename would silently discard the content of the first.
			if sameTarget(file, other) && !bytes.Equal(file.content, other.content) {
				return fmt.Errorf("%s and %s are the same file but need different content; make them separate files and try again", other.path, file.path)
			}
		}
		staged = append(staged, file)
	}

	for _, file := range staged {
		if file.unchanged() {
			continue
		}
		dir := filepath.Dir(file.path)
		// Before the folders created so far, which may hold these ones.
		created = append(missingFolders(dir), created...)
		if err := os.MkdirAll(dir, 0777); err != nil {
			return writeError(file.path, err)
		}
		if err := file.prepare(); err != nil {
			return writeError(file.path, err)
		}
	}

	if err := check(); err != nil {
		return err
	}

	for i, file := range staged {
		if file.temp == "" {
			continue
		}
		if err := rename(file.temp, file.target); err != nil {
			err = writeError(file.path, err)
			if kept := restore(staged[:i]); len(kept) > 0 {
				return &RollbackError{err, kept}
			}
			return err
		}
		file.temp = ""
	}

	return nil
}

func writeError(path string, err error) error {
	return fmt.Errorf("%s: %w; check the file and its folder, then try again", path, err)
}

// missingFolders gives dir and its parents that do not exist, the deepest first.
func missingFolders(dir string) []string {
	var missing []string
	for {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			return missing
		}
		missing = append(missing, dir)
		dir = filepath.Dir(dir)
	}
}

// inspect reads what a file holds now, without writing anything.
func inspect(f fileContent) (*stagedFile, error) {
	target, err := followLinks(f.path)
	if err != nil {
		return nil, err
	}
	file := &stagedFile{path: f.path, target: target, content: f.content}

	info, err := os.Stat(target)
	if errors.Is(err, os.ErrNotExist) {
		return file, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	file.info = info
	file.previous, err = os.ReadFile(target)
	return file, err
}

// followLinks gives the file that a symbolic link leads to, which may not exist
// yet, so that it is replaced and the link kept.
func followLinks(path string) (string, error) {
	// The limit of Linux, which stops at a loop of links.
	for range 40 {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) || (err == nil && info.Mode()&fs.ModeSymlink == 0) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
		destination, err := os.Readlink(path)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(destination) {
			// A relative link starts from the real folder of the link.
			dir, err := filepath.EvalSymlinks(filepath.Dir(path))
			if err != nil {
				return "", err
			}
			destination = filepath.Join(dir, destination)
		}
		path = destination
	}
	return "", errors.New("too many symbolic links")
}

func sameTarget(a, b *stagedFile) bool {
	if a.target == b.target {
		return true
	}
	return a.info != nil && b.info != nil && os.SameFile(a.info, b.info)
}

// unchanged reports that the target already holds the content, so that it is
// not touched and keeps its modification time.
func (s *stagedFile) unchanged() bool {
	return s.info != nil && bytes.Equal(s.previous, s.content)
}

// prepare writes the new content, and a backup of the previous one, to files
// with the permissions that the target must have.
func (s *stagedFile) prepare() (err error) {
	mode := fs.FileMode(0644)
	if s.info != nil {
		mode = s.info.Mode().Perm()
	}
	if s.temp, err = writeTemp(s.target, ".lokyn-tmp-*", s.content, mode); err != nil {
		return err
	}
	if s.info != nil {
		s.backup, err = writeTemp(s.target, ".lokyn-backup-*", s.previous, mode)
	}
	return err
}

// writeTemp writes a new file beside target and gives its name, which is empty
// on error.
func writeTemp(target, pattern string, content []byte, mode fs.FileMode) (name string, err error) {
	file, err := os.CreateTemp(filepath.Dir(target), pattern)
	if err != nil {
		return "", err
	}
	defer func() {
		file.Close()
		if err != nil {
			os.Remove(file.Name())
			name = ""
		}
	}()

	if err := file.Chmod(mode); err != nil {
		return "", err
	}
	if _, err := file.Write(content); err != nil {
		return "", err
	}
	// Without this a crash soon after the rename could leave an empty file.
	if err := file.Sync(); err != nil {
		return "", err
	}
	return file.Name(), file.Close()
}

// RollbackError reports that writing the files failed and that some could not be put back
// either, so that they are a mix of old and new ones.
type RollbackError struct {
	Cause error // Why the files were not written.
	Files []NotRestored
}

// NotRestored is a file that still has its new content.
type NotRestored struct {
	Path string
	// Backup is the file with the previous content, to be copied over Path. It is empty if
	// Path did not exist before and is to be deleted.
	Backup string
	Err    error
}

func (e *RollbackError) Error() string {
	text := e.Cause.Error()
	for _, f := range e.Files {
		text += fmt.Sprintf("\n%s: could not restore the previous content: %v; ", f.Path, f.Err)
		if f.Backup == "" {
			text += "delete this file before going on"
		} else {
			text += fmt.Sprintf("it is kept in %s: copy that file over this one before going on", f.Backup)
		}
	}
	return text
}

func (e *RollbackError) Unwrap() []error {
	all := []error{e.Cause}
	for _, f := range e.Files {
		all = append(all, f.Err)
	}
	return all
}

// restore puts back the files that were already replaced, and returns those that could
// not be.
func restore(replaced []*stagedFile) (failures []NotRestored) {
	done := make(map[string]bool, len(replaced))
	for _, file := range replaced {
		if file.unchanged() || done[file.target] {
			continue
		}
		done[file.target] = true
		if backup, err := file.restore(); err != nil {
			failures = append(failures, NotRestored{file.path, backup, err})
		}
	}
	return failures
}

// restore returns the name of the backup, if there is one, for when it fails.
func (s *stagedFile) restore() (backup string, err error) {
	if s.info == nil {
		return "", os.Remove(s.target)
	}
	backup = s.backup
	// Never removed from here on: if the rename fails, it is the only copy.
	s.backup = ""
	return backup, rename(backup, s.target)
}
