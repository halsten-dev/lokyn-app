package engine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// discoverProject loads the project file of the folder directory.
func discoverProject(project *Project, directory string) error {
	// A missing folder is not a folder without a project.
	if _, err := os.Stat(directory); err != nil {
		return err
	}

	projectFile := filepath.Join(directory, PROJECT_DIR_NAME, PROJECT_FILE_NAME)
	err := projectLoad(project, projectFile)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s does not exist, create a project for this folder", ErrNoProject, projectFile)
	}
	if err != nil {
		return fmt.Errorf("project file %s: %w", projectFile, err)
	}

	return nil
}
