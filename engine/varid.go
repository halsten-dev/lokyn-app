package engine

import (
	"encoding/json"
	"strings"
)

// goVar gives the ID of a Go expression.
func goVar(file, scope, expression string) Var {
	id, _ := json.Marshal([]string{file, scope, expression}) // Never fails for text.
	return Var(id)
}

// typeScriptVar gives the ID of a TypeScript expression.
func typeScriptVar(file, expression string) Var {
	return Var(file + ":" + expression)
}

// ParseVar gives what an ID says about its expression, for those that are not in
// the code any more. TypeScript IDs have no scope. Any other ID is taken for the
// text of an expression, which is what older versions of the CLI stored.
func ParseVar(v Var) (file, scope, expression string) {
	id := string(v)
	var parts []string
	if json.Unmarshal([]byte(id), &parts) == nil && len(parts) == 3 && parts[0] != "" && parts[2] != "" {
		return parts[0], parts[1], parts[2]
	}
	// The first extension followed by a colon ends the file: the text can have more.
	end := -1
	for _, extension := range []string{".ts", ".tsx"} {
		if i := strings.Index(id, extension+":"); i > 0 && (end < 0 || i+len(extension) < end) {
			end = i + len(extension)
		}
	}
	if end < 0 || end+1 == len(id) {
		return "", "", id
	}
	return id[:end], "", id[end+1:]
}
