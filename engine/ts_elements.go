package engine

import (
	"bytes"
	"strings"
)

// maxLookahead bounds the search for the end of type arguments and parameters,
// so that unfinished ones do not make the scan of a large file slow.
const maxLookahead = 4096

// startsElement reports whether the '<' at i, where an operand is expected,
// opens a JSX element. Types use the same character: a generic arrow function
// (<T,>, <T = U>, <T extends U>), a function type (<T>(x: T) => T) or the type
// arguments of a method named like a keyword (api.delete<T>(x)).
//
// Either mistake can hide keys, which would then be offered for deletion. So a
// type must look like one in every way that can be checked.
func (f *typeScriptFile) startsElement(i int) bool {
	src, name := f.src, i+1
	switch {
	case name >= len(src):
		return false
	case src[name] == '>':
		return true // A fragment.
	case !isIdentifierByte(src[name]) || isDigit(src[name]) || f.followsCallee(i):
		return false
	}
	nameEnd := elementNameEnd(src, name)
	next := skipSpace(src, nameEnd)
	hasArguments := false
	if nameEnd < len(src) && src[nameEnd] == '<' {
		if end, ok := typeArgumentsEnd(src, nameEnd); ok {
			next, hasArguments = skipSpace(src, end), true
		}
	}
	switch {
	case next >= len(src):
		return false
	case src[next] == '>':
		after := skipSpace(src, next+1)
		if after == len(src) || src[after] != '(' || hasArguments || identifierEnd(src, name) != nameEnd {
			return true // Not the name of a type parameter and its function.
		}
		return !f.isFunctionType(i, after)
	case strings.IndexByte(",=[]|&;()", src[next]) >= 0:
		return false
	}
	word := identifierEnd(src, next)
	switch {
	case string(src[next:word]) == "extends":
		return word < len(src) && !isSpace(src[word])
	case string(src[name:nameEnd]) == "const":
		return word == next // <const T>, unlike an element with an attribute.
	}
	return true
}

// followsCallee reports whether the '<' at i follows a function, although an
// operand is expected after its last token: api.delete<T>, of<T> or get!<T>.
func (f *typeScriptFile) followsCallee(i int) bool {
	before := bytes.TrimRight(f.src[:i], " \t\r\n")
	switch {
	case f.word != nil:
		switch string(f.word) {
		case "delete", "in", "of":
			return true // No element can follow the operators either.
		}
		before = bytes.TrimSuffix(before, f.word)
		return len(before) > 0 && before[len(before)-1] == '.'
	case f.prev == '!' && len(before) > 1:
		last := before[len(before)-2]
		return isIdentifierByte(last) || last == ')' || last == ']'
	}
	return false
}

// isFunctionType reports whether <T>, opening at i, and the parenthesis at open
// begin a function type or a method signature rather than an element with text.
func (f *typeScriptFile) isFunctionType(i, open int) bool {
	src := f.src
	if !startsParameters(src, open+1) {
		return false
	}
	limited := src[:min(len(src), open+maxLookahead)]
	end := open
	for {
		end = expressionEnd(limited, end+1)
		if end >= len(limited) || limited[end] != ',' {
			break
		}
	}
	if end < len(limited) || len(limited) == len(src) {
		if end >= len(limited) || limited[end] != ')' {
			return false
		}
		next := skipCommentsAndSpace(src, end+1)
		// A signature stands among the members of a type and can lack a result.
		isMember := f.word == nil && strings.IndexByte("{;,}?>", f.prev) >= 0
		switch {
		case bytes.HasPrefix(src[next:], []byte("=>")):
		case !isMember:
			return false
		case next == len(src) || strings.IndexByte(":;,}", src[next]) >= 0:
		case bytes.IndexByte(src[end:next], '\n') < 0:
			return false
		}
	}
	return !f.isClosed(i)
}

// startsParameters reports whether a list of parameters can start at i.
func startsParameters(src []byte, i int) bool {
	i = skipCommentsAndSpace(src, i)
	if i < len(src) && isIdentifierByte(src[i]) {
		i = skipCommentsAndSpace(src, identifierEnd(src, i))
		return i < len(src) && strings.IndexByte(":?,)=", src[i]) >= 0
	}
	return i < len(src) && strings.IndexByte("){[", src[i]) >= 0 || bytes.HasPrefix(src[i:], []byte("..."))
}

func skipCommentsAndSpace(src []byte, i int) int {
	for i = skipSpace(src, i); i < len(src); i = skipSpace(src, i) {
		end, ok := commentEnd(src, i)
		if !ok {
			break
		}
		i = end
	}
	return i
}

// isClosed reports whether the element that would open at i has a closing tag.
func (f *typeScriptFile) isClosed(i int) bool {
	if f.closed == nil {
		f.closed = closedElements(f.src)
	}
	return f.closed[i]
}

type pairKind int

const (
	pairBrace        pairKind = iota // Code in braces.
	pairSubstitution                 // Code in a template's "${…}".
	pairTag                          // From a tag's '<' to its '>'.
	pairText                         // An element's children.
)

type pairFrame struct {
	kind pairKind
	name string
	at   int
}

// elementPairs finds the elements that have a closing tag, in a single pass. It
// takes every possible tag for one, since it is what tells types apart: a type
// finds no closing tag, and the brace around it ends it.
type elementPairs struct {
	src    []byte
	frames []pairFrame
	braces []int            // The indexes of the braces in frames.
	names  map[string][]int // The indexes of the tags and texts in frames.
	closed map[int]bool
}

func closedElements(src []byte) map[int]bool {
	p := elementPairs{src: src, names: make(map[string][]int), closed: make(map[int]bool)}
	for i := 0; i < len(src); {
		kind := pairBrace
		if len(p.frames) > 0 {
			kind = p.frames[len(p.frames)-1].kind
		}
		switch {
		case src[i] == '{':
			p.push(pairFrame{kind: pairBrace})
			i++
		case src[i] == '}':
			i = p.closeBrace(i)
		case kind == pairTag:
			i = p.tag(i)
		case kind == pairText:
			i = p.text(i)
		default:
			i = p.code(i)
		}
	}
	return p.closed
}

func (p *elementPairs) push(frame pairFrame) {
	if frame.kind == pairTag || frame.kind == pairText {
		p.names[frame.name] = append(p.names[frame.name], len(p.frames))
	} else {
		p.braces = append(p.braces, len(p.frames))
	}
	p.frames = append(p.frames, frame)
}

// leave drops the frames from index on.
func (p *elementPairs) leave(index int) {
	for len(p.frames) > index {
		frame := p.frames[len(p.frames)-1]
		p.frames = p.frames[:len(p.frames)-1]
		if frame.kind == pairTag || frame.kind == pairText {
			p.names[frame.name] = p.names[frame.name][:len(p.names[frame.name])-1]
		} else {
			p.braces = p.braces[:len(p.braces)-1]
		}
	}
}

// closeBrace leaves the innermost brace, with the unfinished tags and texts in it.
func (p *elementPairs) closeBrace(i int) int {
	if len(p.braces) == 0 {
		return i + 1
	}
	index := p.braces[len(p.braces)-1]
	kind := p.frames[index].kind
	p.leave(index)
	if kind == pairSubstitution {
		return p.template(i + 1)
	}
	return i + 1
}

func (p *elementPairs) template(i int) int {
	end, open := templateText(p.src, i)
	if open {
		p.push(pairFrame{kind: pairSubstitution})
	}
	return end
}

func (p *elementPairs) code(i int) int {
	if end, ok := commentEnd(p.src, i); ok {
		return end
	}
	switch p.src[i] {
	case '"', '\'':
		return quotedEnd(p.src, i)
	case '`':
		return p.template(i + 1)
	case '/':
		if operandExpectedAt(p.src, i) {
			return regexEnd(p.src, i)
		}
	case '<':
		if operandExpectedAt(p.src, i) {
			return p.open(i)
		}
	}
	return i + 1
}

func (p *elementPairs) text(i int) int {
	if p.src[i] != '<' {
		return i + 1
	}
	if i+1 < len(p.src) && p.src[i+1] == '/' {
		start := skipSpace(p.src, i+2)
		end := elementNameEnd(p.src, start)
		indexes := p.names[string(p.src[start:end])]
		if len(indexes) > 0 && (len(p.braces) == 0 || indexes[len(indexes)-1] > p.braces[len(p.braces)-1]) {
			index := indexes[len(indexes)-1]
			p.closed[p.frames[index].at] = true
			p.leave(index)
		}
		return end
	}
	return p.open(i)
}

// open enters the tag at i, if it is one.
func (p *elementPairs) open(i int) int {
	end := elementNameEnd(p.src, i+1)
	if end == i+1 {
		if end < len(p.src) && p.src[end] == '>' {
			p.push(pairFrame{kind: pairText, at: i}) // A fragment.
		}
		return end
	}
	if isDigit(p.src[i+1]) {
		return end
	}
	p.push(pairFrame{kind: pairTag, name: string(p.src[i+1 : end]), at: i})
	if end < len(p.src) && p.src[end] == '<' {
		if argumentsEnd, ok := typeArgumentsEnd(p.src, end); ok {
			return argumentsEnd
		}
	}
	return end
}

func (p *elementPairs) tag(i int) int {
	if end, ok := commentEnd(p.src, i); ok {
		return end
	}
	top := len(p.frames) - 1
	switch p.src[i] {
	case '"', '\'':
		if end := bytes.IndexByte(p.src[i+1:], p.src[i]); end >= 0 {
			return i + end + 2
		}
	case '<':
		p.leave(top) // It was not a tag, or is not finished.
		return i
	case '/':
		if i+1 < len(p.src) && p.src[i+1] == '>' {
			p.leave(top)
			return i + 2
		}
	case '>':
		p.frames[top].kind = pairText
	}
	return i + 1
}

// operandExpectedAt is operandExpected for any place in code.
func operandExpectedAt(src []byte, i int) bool {
	for i > 0 && isSpace(src[i-1]) {
		i--
	}
	if i == 0 {
		return true
	}
	if !isIdentifierByte(src[i-1]) {
		return strings.IndexByte("(,=:[!&|?{};+-*%<>~^/", src[i-1]) >= 0 // '/' ends a comment.
	}
	start := i
	for start > 0 && isIdentifierByte(src[start-1]) {
		start--
	}
	return expressionKeywords[string(src[start:i])] && (start == 0 || src[start-1] != '.')
}

// typeArgumentsEnd returns the index just past the type arguments opening at i,
// if they are complete.
func typeArgumentsEnd(src []byte, i int) (end int, ok bool) {
	src = src[:min(len(src), i+maxLookahead)]
	angles := 0
	var brackets []byte
	for i < len(src) {
		if end, ok := commentEnd(src, i); ok {
			i = end
			continue
		}
		switch c := src[i]; c {
		case '"', '\'':
			i = quotedEnd(src, i)
			continue
		case '`':
			i, _ = templateText(src, i+1)
			continue
		case '<':
			if i+1 < len(src) && src[i+1] == '/' {
				return i, false
			}
			angles++
		case '>':
			if src[i-1] == '=' {
				break // An arrow.
			}
			if src[i-1] == '/' {
				return i, false
			}
			if angles--; angles == 0 {
				return i + 1, len(brackets) == 0
			}
		case '(':
			brackets = append(brackets, ')')
		case '[':
			brackets = append(brackets, ']')
		case '{':
			brackets = append(brackets, '}')
		case ')', ']', '}':
			if len(brackets) == 0 || brackets[len(brackets)-1] != c {
				return i, false
			}
			brackets = brackets[:len(brackets)-1]
		case ';':
			if len(brackets) == 0 {
				return i, false
			}
		}
		i++
	}
	return i, false
}

// elementNameEnd returns the end of a name such as div, my-element or Menu.Item.
func elementNameEnd(src []byte, i int) int {
	for i < len(src) && (isIdentifierByte(src[i]) || src[i] == '.' || src[i] == '-' || src[i] == ':') {
		i++
	}
	return i
}

func isDigit(c byte) bool {
	return '0' <= c && c <= '9'
}
