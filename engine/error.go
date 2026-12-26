package engine

import "errors"

// ErrNoProject reports a folder that has no project file yet.
var ErrNoProject = errors.New("no project found")

// ErrChangedOnDisk reports files that are not what they were when they were loaded.
var ErrChangedOnDisk = errors.New("files changed on disk")
