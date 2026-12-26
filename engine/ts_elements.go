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
func (f *typeScriptFile) startsElement(i int) bool {
	src := f.src
	name := skipSpace(src, i+1)
	if name >= len(src) {
		return false
	}
	if src[name] == '>' {
		return name == i+1 // A fragment.
	}
	if !isIdentifierByte(src[name]) || isDigit(src[name]) {
		return false
	}
	nameEnd := elementNameEnd(src, name)
	next := skipSpace(src, nameEnd)
	if nameEnd < len(src) && src[nameEnd] == '<' {
		if end, ok := typeArgumentsEnd(src, nameEnd); ok {
			next = skipSpace(src, end)
		}
	}
	switch {
	case next >= len(src):
		return false
	case src[next] == '>':
		// Only the closing tag tells <T>(x: T) => T from <B>(text) => text</B>.
		if after := skipSpace(src, next+1); after < len(src) && src[after] == '(' {
			// Without one, parentheses that do not match are the text of an
			// element that is still being written.
			return f.isClosed(i) || !parenthesesMatch(src, after)
		}
		return name == i+1
	case strings.IndexByte(",=[]|&;()", src[next]) >= 0:
		return false
	}
	word := identifierEnd(src, next)
	switch {
	case name != i+1:
		return false
	case string(src[next:word]) == "extends":
		return word < len(src) && !isSpace(src[word])
	case string(src[name:nameEnd]) == "const":
		return word == next // <const T>, unlike an element with an attribute.
	}
	return true
}

// isClosed reports whether the element that would open at i has a closing tag.
func (f *typeScriptFile) isClosed(i int) bool {
	if f.closed == nil {
		f.closed = closedElements(f.src)
	}
	return f.closed[i]
}

// closedElements pairs the opening and closing tags of a whole file in a single
// pass and returns the offsets of those that have a pair. It cannot know yet
// which '<' belong to types; those simply find no closing tag.
func closedElements(src []byte) map[int]bool {
	closed := make(map[int]bool)
	open := make(map[string][]int)
	// The tags and braces around the current position. A tag stays here up to
	// its '>' only, and '/>' takes it back from open.
	const brace = ""
	var around []string
	inTag := func() bool { return len(around) > 0 && around[len(around)-1] != brace }
	leave := func() { around = around[:len(around)-1] }
	for i := 0; i < len(src); i++ {
		switch c := src[i]; {
		case c == '{':
			around = append(around, brace)
		case c == '}':
			if len(around) > 0 && !inTag() {
				leave()
			}
		case c == '<' && i+1 < len(src) && src[i+1] == '/':
			if inTag() {
				leave() // It was not a tag, or is not finished.
			}
			start := skipSpace(src, i+2)
			end := elementNameEnd(src, start)
			if name := string(src[start:end]); len(open[name]) > 0 {
				last := len(open[name]) - 1
				closed[open[name][last]] = true
				open[name] = open[name][:last]
			}
			i = max(i+1, end-1)
		case c == '<' && (i == 0 || !isIdentifierByte(src[i-1])):
			start := skipSpace(src, i+1)
			end := elementNameEnd(src, start)
			if start == end || isDigit(src[start]) {
				continue
			}
			if inTag() {
				leave()
			}
			name := string(src[start:end])
			open[name] = append(open[name], i)
			around = append(around, name)
			i = end - 1
			if end < len(src) && src[end] == '<' {
				if end, ok := typeArgumentsEnd(src, end); ok {
					i = end - 1
				}
			}
		case !inTag():
		case c == '"' || c == '\'':
			if end := bytes.IndexByte(src[i+1:], c); end >= 0 {
				i += end + 1
			}
		case c == '>':
			if src[i-1] == '/' {
				name := around[len(around)-1]
				if last := len(open[name]) - 1; last >= 0 {
					open[name] = open[name][:last]
				}
			}
			leave()
		}
	}
	return closed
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

// parenthesesMatch reports whether the '(' at i has its ')' when read as code.
// Those too long to tell are taken for code.
func parenthesesMatch(src []byte, i int) bool {
	limited := src[:min(len(src), i+maxLookahead)]
	for {
		i = expressionEnd(limited, i+1)
		if i >= len(limited) {
			return len(limited) < len(src)
		}
		if limited[i] != ',' {
			return limited[i] == ')'
		}
	}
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
