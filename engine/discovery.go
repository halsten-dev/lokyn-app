package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// discoverProject loads the project file of the folder directory and returns its
// content.
func discoverProject(project *Project, directory string) ([]byte, error) {
	// A missing folder is not a folder without a project.
	if _, err := os.Stat(directory); err != nil {
		return nil, err
	}

	projectFile := filepath.Join(directory, PROJECT_DIR_NAME, PROJECT_FILE_NAME)
	content, err := projectRead(project, projectFile)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%w: %s does not exist, create a project for this folder", ErrNoProject, projectFile)
	}
	if err != nil {
		return nil, fmt.Errorf("project file %s: %w", projectFile, err)
	}
	if err := checkDecisions(projectFile, content); err != nil {
		return nil, err
	}

	return content, nil
}
