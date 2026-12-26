package engine

import (
	"bytes"
)

// maxExpressionTokens limits how much of an expression is searched for names, so
// that malformed source with calls nested in calls does not take forever.
const maxExpressionTokens = 1000

// tsReference is a name that waits for its declaration, which can follow it: a
// name in an expression, to be found, or the name that a statement assigns, to
// add the statement to.
type tsReference struct {
	found     **originVariable
	statement *originStatement
}

// tsScope is a block, or the code after a head without one: "(x) => t(x)".
type tsScope struct {
	at       int // Where it starts in the headers' text; -1 for the file.
	block    *originBlock
	declared map[string]*originVariable
	waiting  map[string][]tsReference
}

// originTracker finds the declarations of names lexically, from the statements
// that the header tracker reads. It is a best effort: what a name refers to is
// looked up in the enclosing blocks, and "var" is taken for "let".
type originTracker struct {
	scopes []tsScope
	order  int
}

func (o *originTracker) scope() *tsScope {
	if len(o.scopes) == 0 {
		o.scopes = append(o.scopes, tsScope{at: -1, block: &originBlock{start: o.next()}})
	}
	return &o.scopes[len(o.scopes)-1]
}

func (o *originTracker) enter(at int) {
	o.scope() // The file's comes first.
	o.scopes = append(o.scopes, tsScope{at: at, block: &originBlock{start: o.next()}})
}

// leave ends the scopes that start after from.
func (o *originTracker) leave(from int) {
	for len(o.scopes) > 0 && o.scope().at > from {
		o.leaveScope()
	}
}

func (o *originTracker) leaveScope() {
	inner := *o.scope()
	inner.block.end = o.next()
	o.scopes = o.scopes[:len(o.scopes)-1]
	for name, variable := range inner.declared {
		for _, reference := range inner.waiting[name] {
			if reference.found != nil {
				*reference.found = variable
			} else {
				variable.statements = append(variable.statements, reference.statement)
			}
		}
		delete(inner.waiting, name)
	}
	if len(o.scopes) == 0 {
		return
	}
	// The smaller part moves, so that deep nesting stays cheap.
	outer := o.scope()
	if len(outer.waiting) < len(inner.waiting) {
		outer.waiting, inner.waiting = inner.waiting, outer.waiting
	}
	for name, references := range inner.waiting {
		known := outer.waiting[name]
		if len(known) < len(references) {
			known, references = references, known
		}
		outer.waiting[name] = append(known, references...)
	}
}

func (o *originTracker) wait(name string, reference tsReference) {
	scope := o.scope()
	if scope.waiting == nil {
		scope.waiting = make(map[string][]tsReference)
	}
	scope.waiting[name] = append(scope.waiting[name], reference)
}

// declare adds a name to the innermost scope. statement is nil for a parameter,
// which only hides outer declarations: the context already shows it.
func (o *originTracker) declare(name string, statement *originStatement) {
	scope := o.scope()
	if scope.declared == nil {
		scope.declared = make(map[string]*originVariable)
	}
	variable := scope.declared[name]
	if variable == nil {
		variable = &originVariable{}
		scope.declared[name] = variable
	}
	if statement != nil {
		variable.statements = append(variable.statements, statement)
	}
}

// newStatement returns a statement of the innermost scope that gives a value made
// from the names in value.
func (o *originTracker) newStatement(text string, value []byte) *originStatement {
	return &originStatement{order: o.next(), block: o.scope().block, text: shortenOrigin(text), names: o.use(value)}
}

func (o *originTracker) next() int {
	o.order++
	return o.order
}

// use returns the variables in expression, in the order they appear. They are
// filled in once their scopes ended, and stay nil if they are not found.
func (o *originTracker) use(expression []byte) []*originVariable {
	names := expressionNames(expression)
	variables := make([]*originVariable, len(names))
	for i, name := range names {
		o.wait(name, tsReference{found: &variables[i]})
	}
	return variables
}

// statement reads the declarations and assignments of a complete statement, or
// of the head of a for. Bodies in it are empty.
func (o *originTracker) statement(text []byte) {
	if !o.declarations(text, false) {
		o.assignments(text, true)
	}
}

// declarations reports whether text declares variables, and adds them. Those that
// the head of a for declares end the search for where a value comes from.
func (o *originTracker) declarations(text []byte, isHead bool) bool {
	text = bytes.TrimSpace(text)
	for _, prefix := range []string{"export ", "declare "} {
		text = bytes.TrimPrefix(text, []byte(prefix))
	}
	kind := string(text[:identifierEnd(text, 0)])
	if !isDeclarationWord(kind) {
		return false
	}
	for i := len(kind); i < len(text); {
		start := skipSpace(text, i)
		var names []string
		after := bindingNames(text, start, &names)
		if len(names) == 0 {
			break
		}
		// "a = new Map<B, C>()" has a comma that does not end it.
		end := expressionEnd(text, after)
		angles := openAngles(text[after:end])
		for end < len(text) && text[end] == ',' && !startsDeclarator(text, end+1, angles > 0) {
			next := expressionEnd(text, end+1)
			angles += openAngles(text[end+1 : next])
			end = next
		}
		value := text[after:end]
		if isHead {
			value = nil
		}
		declaration := o.newStatement(kind+" "+string(text[start:end]), value)
		for _, name := range names {
			o.declare(name, declaration)
		}
		o.assignments(text[after:end], false)
		if end >= len(text) || text[end] != ',' {
			break
		}
		i = end + 1
	}
	return true
}

func isDeclarationWord(word string) bool {
	return word == "const" || word == "let" || word == "var"
}

func openAngles(text []byte) int {
	return bytes.Count(text, []byte{'<'}) - bytes.Count(text, []byte{'>'}) + bytes.Count(text, []byte("=>"))
}

// startsDeclarator tells the comma of "let a = 1, b = 2" from that of a type.
func startsDeclarator(text []byte, i int, inType bool) bool {
	i = skipSpace(text, i)
	end := identifierEnd(text, i)
	next := skipSpace(text, end)
	switch {
	case end == i:
		return !inType && i < len(text) && (text[i] == '{' || text[i] == '[')
	case next == len(text) || text[next] == ',' || text[next] == ':' || text[next] == '!':
		return !inType
	}
	return assignmentEnd(text, next) == next+1
}

// parameters hides the outer variables with the names of a function's parameters.
func (o *originTracker) parameters(text []byte) {
	for i := 0; i < len(text); i++ {
		var names []string
		i = expressionEnd(text, bindingNames(text, i, &names))
		for _, name := range names {
			o.declare(name, nil)
		}
	}
}

// bindingNames adds the names that the binding at i declares, a name or a
// destructuring pattern, and returns the index past it.
func bindingNames(text []byte, i int, names *[]string) int {
	i = skipSpace(text, i)
	if bytes.HasPrefix(text[i:], []byte("...")) {
		i = skipSpace(text, i+len("..."))
	}
	if i >= len(text) {
		return i
	}
	open := text[i]
	if open != '{' && open != '[' {
		end := identifierEnd(text, i)
		if end > i {
			*names = append(*names, string(text[i:end]))
		}
		return end
	}
	for i++; i < len(text); i++ {
		i = skipSpace(text, i)
		if open == '{' {
			if name := propertyNameEnd(text, i); name > i {
				if colon := skipSpace(text, name); colon < len(text) && text[colon] == ':' {
					i = colon + 1 // The property's name; what it is bound to follows.
				}
			}
		}
		i = expressionEnd(text, bindingNames(text, i, names)) // Past the default value.
		if i < len(text) && text[i] != ',' {
			return i + 1
		}
	}
	return len(text)
}

// propertyNameEnd returns the index past the name at i, or i if there is none.
func propertyNameEnd(text []byte, i int) int {
	if i < len(text) && (text[i] == '"' || text[i] == '\'') {
		return quotedEnd(text, i)
	}
	return identifierEnd(text, i)
}

// assignments adds what text assigns to names, at any depth. Only the assignment
// that starts a statement is sure to run: "if (a) s = x()" has another.
func (o *originTracker) assignments(text []byte, isStatement bool) {
	budget := 4 * len(text) // Assignments can nest, and each is read to its end.
	previous, word := byte(0), ""
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case isSpace(c):
			i++
			continue
		case c == '"' || c == '\'':
			i = quotedEnd(text, i)
		case c == '`':
			i = templateEnd(text, i+1)
		case isIdentifierByte(c):
			end := identifierEnd(text, i)
			name := string(text[i:end])
			value := assignmentEnd(text, skipSpace(text, end))
			if value > 0 && previous != '.' && !isDeclarationWord(word) && budget > 0 {
				stop := expressionEnd(text, value)
				budget -= stop - i
				read := text[value:stop]
				if operator := bytes.TrimSpace(text[end:value]); len(operator) > 1 {
					read = text[i:stop] // "s += x" also reads s.
				}
				statement := o.newStatement(string(text[i:stop]), read)
				statement.conditional = i > 0 || !isStatement
				o.wait(name, tsReference{statement: statement})
			}
			i, previous, word = end, c, name
			continue
		default:
			i++
		}
		previous, word = c, ""
	}
}

// As the header tracker spaces them.
var assignmentOperators = []string{">>>=", "**=", "<<=", ">>=", "&&=", "||=", "?? =", "+=", "-=", "*=", "/=", "%=", "&=", "|=", "^=", "="}

// assignmentEnd returns the index past the assignment operator at i, or 0.
func assignmentEnd(text []byte, i int) int {
	for _, operator := range assignmentOperators {
		if bytes.HasPrefix(text[i:], []byte(operator)) {
			end := i + len(operator)
			if operator == "=" && end < len(text) && (text[end] == '=' || text[end] == '>') {
				return 0 // A comparison or an arrow.
			}
			return end
		}
	}
	return 0
}

func containsName(names []string, name []byte) bool {
	for _, known := range names {
		if known == string(name) {
			return true
		}
	}
	return false
}

// expressionNames returns the names in an expression, except those of properties,
// in the order they first appear.
func expressionNames(src []byte) []string {
	var names []string
	var templates []int // The brace depths of the open "${".
	depth := 0
	previous := byte(0)
	template := func(i int) int {
		end, open := templateText(src, i)
		if open {
			templates = append(templates, depth)
		}
		return end
	}
	for i, tokens := 0, 0; i < len(src) && tokens < maxExpressionTokens; tokens++ {
		if end, ok := commentEnd(src, i); ok {
			i = end
			continue
		}
		c := src[i]
		switch {
		case isSpace(c):
			i = skipSpace(src, i)
			continue
		case c == '"' || c == '\'':
			i = quotedEnd(src, i)
		case c == '`':
			i = template(i + 1)
		case c == '}' && len(templates) > 0 && templates[len(templates)-1] == depth:
			templates = templates[:len(templates)-1]
			i = template(i + 1)
		case isIdentifierByte(c):
			end := identifierEnd(src, i)
			next := skipSpace(src, end)
			isKey := (previous == '{' || previous == ',') && next < len(src) && src[next] == ':'
			if previous != '.' && !isKey && (c < '0' || c > '9') && !containsName(names, src[i:end]) {
				names = append(names, string(src[i:end]))
			}
			i = end
		case bytes.HasPrefix(src[i:], []byte("...")):
			i += len("...")
			c = 0
		default:
			switch c {
			case '{':
				depth++
			case '}':
				depth--
			}
			i++
		}
		previous = c
	}
	return names
}
