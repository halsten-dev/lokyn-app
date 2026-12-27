package engine

import (
	"cmp"
	"context"
	"errors"
	"go/parser"
	"go/scanner"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// skippedDirectories hold dependencies and generated code, never translation calls.
var skippedDirectories = map[string]bool{"node_modules": true, "dist": true, "bin": true, "bindings": true}

// SkipsFolder reports whether scans ignore the folders of this name below the root.
func SkipsFolder(name string) bool {
	return strings.HasPrefix(name, ".") || skippedDirectories[name]
}

// IsSource reports whether scans read the files of this name.
func IsSource(name string) bool {
	ext := filepath.Ext(name)
	return !strings.HasPrefix(name, ".") && (ext == ".go" || ext == ".ts" || ext == ".tsx")
}

// Location is a place in a source file where a key or an expression is used.
type Location struct {
	File         string // Relative to the scanned root, slash-separated.
	Line, Column int    // Both start at 1; Column counts bytes.
	// Context holds the headers of the enclosing blocks, outermost first. It
	// does not depend on line numbers, comments, formatting or the blocks' bodies.
	Context []string
	// Origin holds, for the identifiers of an expression, where their values come
	// from: the declaration and assignments of each. An identifier without a known
	// one has no entry, and neither do keys. It ignores what Context ignores.
	Origin []string
	Plural bool // Used with a number.
}

// BrokenFile is a file or folder that could not be read or parsed.
type BrokenFile struct {
	File string // Relative to the scanned root, slash-separated.
	Err  error
}

// ScanResult is what a scan found. While Broken is not empty the result is
// incomplete: broken files count with their last good version, if there is one.
type ScanResult struct {
	Keys   DiscoveredKeys
	Vars   DiscoveredVars
	Broken []BrokenFile
}

// Scanner finds the keys and expressions of a source tree. It remembers the last
// good version of each file between scans. It is not safe for concurrent use.
type Scanner struct {
	root string
	good map[string][]byte // By path relative to the root, slash-separated.
}

func NewScanner(root string) *Scanner {
	return &Scanner{root: root}
}

// Scan reads the whole tree. It fails only if the root is unreadable.
func (s *Scanner) Scan() (ScanResult, error) { return s.ScanContext(context.Background()) }

// ScanContext is a Scan that ends early with the error of ctx when ctx does. Then the
// scanner is as it was before.
func (s *Scanner) ScanContext(ctx context.Context) (ScanResult, error) {
	root, err := filepath.Abs(s.root)
	if err != nil {
		return ScanResult{}, err
	}
	// WalkDir does not follow a linked root, and the go.mod file above the project
	// is only found on the real path. If this fails, WalkDir reports why.
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	var result ScanResult
	source := newGoSource(root)
	// Only what this scan meets is kept, so deleted files are forgotten.
	good := make(map[string][]byte)

	add := func(file string, content []byte) error {
		if filepath.Ext(file) == ".go" {
			path := filepath.Join(root, filepath.FromSlash(file))
			parsed, err := parser.ParseFile(source.fset, path, content, 0)
			if err != nil {
				// The errors name the whole path.
				var list scanner.ErrorList
				if errors.As(err, &list) {
					for _, e := range list {
						e.Pos.Filename = file
					}
				}
				return err
			}
			source.add(path, parsed)
		} else {
			discoverTypeScript(&result.Keys, &result.Vars, file, content)
		}
		good[file] = content
		return nil
	}
	useLastGood := func(file string) {
		if content, ok := s.good[file]; ok {
			_ = add(file, content) // It parsed before.
		}
	}

	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if path == root && err != nil {
			return err
		}
		if path != root && entry.IsDir() && SkipsFolder(entry.Name()) {
			return filepath.SkipDir
		}
		if path != root && strings.HasPrefix(entry.Name(), ".") {
			return nil
		}
		file := relativeSourcePath(root, path)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // Deleted during the scan.
			}
			result.Broken = append(result.Broken, BrokenFile{file, err})
			for _, known := range slices.Sorted(maps.Keys(s.good)) {
				if strings.HasPrefix(known, file+"/") {
					useLastGood(known)
				}
			}
			return filepath.SkipDir
		}
		if entry.IsDir() || !IsSource(entry.Name()) {
			return nil
		}
		content, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err == nil {
			err = add(file, content)
		}
		if err != nil {
			result.Broken = append(result.Broken, BrokenFile{file, err})
			useLastGood(file)
		}
		return nil
	})
	if err != nil {
		return ScanResult{}, err
	}
	if err := source.discover(ctx, &result.Keys, &result.Vars); err != nil {
		return ScanResult{}, err
	}
	s.good = good
	for _, key := range result.Keys {
		sortUses(key.Uses)
	}
	for _, variable := range result.Vars {
		sortUses(variable.Uses)
	}
	return result, nil
}

// Source returns the code of a file, relative to the root and slash-separated, that
// the last successful Scan took its results from. It must not be changed, but stays
// valid after later scans.
func (s *Scanner) Source(file string) ([]byte, bool) {
	content, ok := s.good[file]
	return content, ok
}

func sortUses(uses []Location) {
	slices.SortFunc(uses, func(a, b Location) int {
		return cmp.Or(strings.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column))
	})
}

// addUse adds a use unless that place is already known: a wrapper can pass the
// same argument to several calls.
func addUse(uses []Location, use Location) []Location {
	for _, known := range uses {
		if known.File == use.File && known.Line == use.Line && known.Column == use.Column {
			return uses
		}
	}
	return append(uses, use)
}

func relativeSourcePath(root, path string) string {
	file, _ := filepath.Rel(root, path)
	return filepath.ToSlash(file)
}
