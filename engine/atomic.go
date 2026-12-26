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
}

// rename is replaced by tests, which cannot otherwise make a rename fail after
// every file was prepared.
var rename = os.Rename

// writeFiles replaces the content of all the files or of none. Every file is
// first written beside its target, so that a full disk or a missing permission
// is found before anything is touched. A file that already holds its content is
// left alone, and missing folders are created.
func writeFiles(files []fileContent) (err error) {
	staged := make([]*stagedFile, 0, len(files))
	defer func() {
		for _, file := range staged {
			if file.temp != "" {
				os.Remove(file.temp)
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
		if err := file.prepare(); err != nil {
			return writeError(file.path, err)
		}
	}

	for i, file := range staged {
		if file.temp == "" {
			continue
		}
		if err := rename(file.temp, file.target); err != nil {
			return errors.Join(writeError(file.path, err), restore(staged[:i]))
		}
		file.temp = ""
	}

	return nil
}

func writeError(path string, err error) error {
	return fmt.Errorf("%s: %w; check the file and its folder, then try again", path, err)
}

// inspect creates the folder of a file and reads what it holds now.
func inspect(f fileContent) (*stagedFile, error) {
	if err := os.MkdirAll(filepath.Dir(f.path), 0777); err != nil {
		return nil, err
	}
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

// prepare writes the new content to a temporary file with the permissions that
// the target must have.
func (s *stagedFile) prepare() error {
	mode := fs.FileMode(0644)
	if s.info != nil {
		mode = s.info.Mode().Perm()
	}
	temp, err := writeTemp(s.target, s.content, mode)
	s.temp = temp
	return err
}

// writeTemp writes a new file beside target and gives its name, which is empty
// on error.
func writeTemp(target string, content []byte, mode fs.FileMode) (name string, err error) {
	file, err := os.CreateTemp(filepath.Dir(target), ".lokyn-tmp-*")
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

// restore puts back the files that were already replaced, and reports those that
// could not be.
func restore(replaced []*stagedFile) error {
	var failures []error
	done := make(map[string]bool, len(replaced))
	for _, file := range replaced {
		if file.unchanged() || done[file.target] {
			continue
		}
		done[file.target] = true
		if err := file.restore(); err != nil {
			failures = append(failures, fmt.Errorf("%s: could not restore the previous content: %w; check this file before going on", file.path, err))
		}
	}
	return errors.Join(failures...)
}

func (s *stagedFile) restore() error {
	if s.info == nil {
		return os.Remove(s.target)
	}
	temp, err := writeTemp(s.target, s.previous, s.info.Mode().Perm())
	if err != nil {
		return err
	}
	if err := rename(temp, s.target); err != nil {
		os.Remove(temp)
		return err
	}
	return nil
}
