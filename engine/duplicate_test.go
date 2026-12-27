package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The app writes each name once, but a conflict solved by hand can leave two.
func TestOpenProjectRefusesTwoDecisions(t *testing.T) {
	for name, test := range map[string]struct {
		content, field string
		variable       Var
		lines          [2]int
	}{
		"lists":          {"{\"VarsKeysLink\":{\n\"x\":[\"a\"],\n\"y\":[],\n\"x\":[\"b\"]}}", "VarsKeysLink", "x", [2]int{2, 4}},
		"escaped":        {"{\"VarsKeysLink\":{\"x\":[\"a\"],\n\"\\u0078\":[\"b\"]}}", "VarsKeysLink", "x", [2]int{1, 2}},
		"list and none":  {"{\"VarsKeysLink\":{\"x\":[\"a\"],\n\"x\":null}}", "VarsKeysLink", "x", [2]int{1, 2}},
		"field's case":   {"{\"varskeyslink\":{\"x\":[\"a\"],\n\"x\":[\"b\"]}}", "varskeyslink", "x", [2]int{1, 2}},
		"ignored":        {"{\"VarsIgnored\":{\"x\":true,\n\"x\":false}}", "VarsIgnored", "x", [2]int{1, 2}},
		"fingerprints":   {"{\"VarsFingerprint\":{\"x\":\"1\",\n\"x\":\"2\"}}", "VarsFingerprint", "x", [2]int{1, 2}},
		"field":          {"{\"VarsKeysLink\":{\"x\":[\"a\"]},\n\"VarsKeysLink\":{\"x\":[\"b\"]}}", "VarsKeysLink", "", [2]int{1, 2}},
		"field and none": {"{\"VarsKeysLink\":{\"x\":[\"a\"]},\n\"VarsKeysLink\":null}", "VarsKeysLink", "", [2]int{1, 2}},
		"field in case":  {"{\"ManagedLanguages\":[\"en\",\"fr\"],\n\"managedLanguages\":[\"en\"]}", "ManagedLanguages", "", [2]int{1, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeProjectFile(t, root, []byte(test.content))
			_, err := OpenProject(root)
			var twice *DuplicateDecisionError
			if !errors.As(err, &twice) {
				t.Fatalf("err = %v", err)
			}
			if filepath.Base(twice.File) != PROJECT_FILE_NAME || twice.Field != test.field || twice.Var != test.variable || twice.Lines != test.lines {
				t.Errorf("err = %+v", twice)
			}
			for _, part := range []string{PROJECT_FILE_NAME, test.field, string(test.variable), fmt.Sprintf("lines %d and %d", test.lines[0], test.lines[1]), "try again"} {
				if !strings.Contains(err.Error(), part) {
					t.Errorf("error %q does not name %s", err, part)
				}
			}
		})
	}
}

func TestOpenProjectAcceptsTheSameDecisionTwice(t *testing.T) {
	root := t.TempDir()
	writeProjectFile(t, root, []byte(`{"ExportDir":"tr","ExportDir":"tr","VarsKeysLink":{"x":["a","b"],"X":["c"],"x":[ "a", "\u0062" ]}}`))
	project, err := OpenProject(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(project.VarsKeysLink["x"], Keys{"a", "b"}) || !slices.Equal(project.VarsKeysLink["X"], Keys{"c"}) {
		t.Errorf("links = %v", project.VarsKeysLink)
	}
}
