package engine

import "errors"

// ErrNoProject reports a folder that has no project file yet.
var ErrNoProject = errors.New("no project found")
