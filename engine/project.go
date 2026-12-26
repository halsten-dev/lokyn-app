package engine

import (
	"encoding/json"
	"os"
)

func projectSave(p *Project, filePath string) error {
	content, err := projectContent(p)
	if err != nil {
		return err
	}
	// Associations are committed before leaving reconciliation. Replace the
	// project atomically so a failed write cannot destroy the previous links.
	return writeFiles([]fileContent{{filePath, content}})
}

// projectContent gives the bytes of the project file.
func projectContent(p *Project) ([]byte, error) {
	stored := *p
	if p.storedLocation != nil {
		stored.LocationPath = *p.storedLocation
	}
	return json.Marshal(stored)
}

func projectLoad(p *Project, filePath string) error {
	_, err := projectRead(p, filePath)
	return err
}

// projectRead is projectLoad that also returns the content of the file.
func projectRead(p *Project, filePath string) ([]byte, error) {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	err = json.Unmarshal(content, p)
	if err != nil {
		return nil, err
	}
	p.InitVariableLinks()

	return content, nil
}
