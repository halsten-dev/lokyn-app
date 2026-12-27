package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// DuplicateKeyError reports a key that a translation file has twice with different texts,
// as a merge of two branches can leave it, or a plural form that a key has twice. Nobody
// has chosen which text counts, and an export would delete the other one.
type DuplicateKeyError struct {
	File  string
	Key   Key
	Form  string // As the file writes it first. Empty if the whole key is there twice.
	Lines [2]int
}

func (e *DuplicateKeyError) Error() string {
	what := fmt.Sprintf("key %q", e.Key)
	if e.Form != "" {
		what += fmt.Sprintf(": plural form %q", e.Form)
	}
	return fmt.Sprintf("%s: %s is written twice, at lines %d and %d, with different texts; remove one and try again",
		e.File, what, e.Lines[0], e.Lines[1])
}

// DuplicateDecisionError reports an expression that a field of the project file has twice
// with different values, such as two lists of keys. Reading only the last one would link
// the expression to keys that nobody confirmed. If Var is empty, the field is there twice.
type DuplicateDecisionError struct {
	File  string
	Field string
	Var   Var
	Lines [2]int
}

func (e *DuplicateDecisionError) Error() string {
	what := "field " + e.Field
	if e.Var != "" {
		what += fmt.Sprintf(": expression %q", string(e.Var))
	}
	return fmt.Sprintf("%s: %s is written twice, at lines %d and %d, with different values; remove one and try again",
		e.File, what, e.Lines[0], e.Lines[1])
}

// member is a name with its value in a JSON object. The offsets are those in the file.
type member struct {
	name       string // Decoded, so that it does not matter how it is escaped.
	end        int    // Of the name.
	value      json.RawMessage
	valueStart int
}

// members lists what an object holds, in its order and with names that are there again:
// decoding into a map would keep the last value of those without a word. The value must be
// valid JSON and starts at offset in the file. Anything but an object has no members.
func members(value []byte, offset int) ([]member, error) {
	decoder := json.NewDecoder(bytes.NewReader(value))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return nil, err
	}
	var all []member
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		m := member{end: offset + int(decoder.InputOffset())}
		m.name, _ = token.(string)
		if err := decoder.Decode(&m.value); err != nil {
			return nil, err
		}
		m.valueStart = offset + int(decoder.InputOffset()) - len(m.value)
		all = append(all, m)
	}
	return all, nil
}

// twice returns the first member that is there again with another value, and that one.
// sameName gives what is equal for names that are read as the same.
func twice(all []member, sameName func(string) string) ([]member, error) {
	first := make(map[string]member)
	for _, m := range all {
		name := sameName(m.name)
		before, again := first[name]
		if !again {
			first[name] = m
			continue
		}
		var a, b any
		if err := errors.Join(json.Unmarshal(before.value, &a), json.Unmarshal(m.value, &b)); err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(a, b) {
			return []member{before, m}, nil
		}
	}
	return nil, nil
}

func exactly(name string) string { return name }

func linesOf(content []byte, pair []member) [2]int {
	return [2]int{lineAt(content, pair[0].end), lineAt(content, pair[1].end)}
}

// checkDuplicates returns a DuplicateKeyError if a translation file has two texts for a key
// or for a plural form of one. The content must be valid JSON.
func checkDuplicates(file string, content []byte) error {
	keys, err := members(content, 0)
	if err != nil {
		return err
	}
	// The forms first: two objects can look the same if only their last texts are compared.
	for _, key := range keys {
		forms, err := members(key.value, key.valueStart)
		if err != nil {
			return err
		}
		// "One" and "one" are the same form, here and in the Lokyn library.
		pair, err := twice(forms, strings.ToLower)
		if err != nil {
			return err
		}
		if pair != nil {
			return &DuplicateKeyError{File: file, Key: Key(key.name), Form: pair[0].name, Lines: linesOf(content, pair)}
		}
	}
	pair, err := twice(keys, exactly)
	if err != nil || pair == nil {
		return err
	}
	return &DuplicateKeyError{File: file, Key: Key(pair[0].name), Lines: linesOf(content, pair)}
}

// checkDecisions returns a DuplicateDecisionError if a project file has two values for an
// expression or for a whole field. The content must be valid JSON.
func checkDecisions(file string, content []byte) error {
	fields, err := members(content, 0)
	if err != nil {
		return err
	}
	for _, field := range fields {
		decisions, err := members(field.value, field.valueStart)
		if err != nil {
			return err
		}
		pair, err := twice(decisions, exactly)
		if err != nil {
			return err
		}
		if pair != nil {
			return &DuplicateDecisionError{File: file, Field: field.name, Var: Var(pair[0].name), Lines: linesOf(content, pair)}
		}
	}
	pair, err := twice(fields, strings.ToLower) // The decoder ignores the case of fields.
	if err != nil || pair == nil {
		return err
	}
	return &DuplicateDecisionError{File: file, Field: pair[0].name, Lines: linesOf(content, pair)}
}

// CheckProjectFile returns a DuplicateDecisionError if the project file has one, and
// otherwise the stamp of what it read. A file that is missing or no JSON is no error: it
// holds no decisions that can be told apart, and the user can agree to replace it.
func CheckProjectFile(project *Project) (Stamps, error) {
	file, err := filepath.Abs(projectFilePath(project))
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return Stamps{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w; check the file and try again", err)
	}
	if json.Valid(content) {
		if err := checkDecisions(file, content); err != nil {
			return nil, err
		}
	}
	return Stamps{file: sha256.Sum256(content)}, nil
}
