package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
)

// DuplicateKeyError reports a key that a translation file has twice with different texts,
// as a merge of two branches can leave it. Nobody has chosen which text counts, and an
// export would delete the other one.
type DuplicateKeyError struct {
	File  string
	Key   Key
	Lines [2]int
}

func (e *DuplicateKeyError) Error() string {
	return fmt.Sprintf("%s: key %q is written twice, at lines %d and %d, with different texts; remove one and try again",
		e.File, e.Key, e.Lines[0], e.Lines[1])
}

// checkDuplicates returns a DuplicateKeyError for the first key of a file that is there again
// with another value. The content must be valid JSON. Decoding it into a map would keep the
// last value without a word.
func checkDuplicates(file string, content []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(content))
	if start, err := decoder.Token(); err != nil || start != json.Delim('{') {
		return err // It is null, which holds no keys.
	}
	type entry struct {
		value json.RawMessage
		end   int64 // Of the key.
	}
	first := make(map[string]entry)
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		name, _ := token.(string) // Decoded, so that it does not matter how it is escaped.
		now := entry{end: decoder.InputOffset()}
		if err := decoder.Decode(&now.value); err != nil {
			return err
		}
		before, again := first[name]
		if !again {
			first[name] = now
			continue
		}
		var a, b any
		if err := json.Unmarshal(before.value, &a); err != nil {
			return err
		}
		if err := json.Unmarshal(now.value, &b); err != nil {
			return err
		}
		if !reflect.DeepEqual(a, b) {
			return &DuplicateKeyError{File: file, Key: Key(name), Lines: [2]int{lineAt(content, int(before.end)), lineAt(content, int(now.end))}}
		}
	}
	return nil
}
