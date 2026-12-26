package engine

import "errors"

// ErrNoProject reports a folder that has no project file yet.
var ErrNoProject = errors.New("no project found")

const ERROR_MALFORMED_PLURAL_JSON string = "malformed plural in json with key : %s"
