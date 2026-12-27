//go:build !windows

package watch

import "github.com/fsnotify/fsnotify"

func newFolders(string) (folders, <-chan fsnotify.Event, <-chan error, error) {
	files, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, nil, nil, err
	}
	return files, files.Events, files.Errors, nil
}
