package engine

import (
	"bytes"
	"strings"
)

type braceKind int

const (
	blockBrace        braceKind = iota // Statements or class members.
	objectBrace                        // An object literal, destructuring pattern or type literal.
	jsxAttributeBrace                  // An attribute's value, which is part of its element's header.
	jsxChildBrace                      // An expression among an element's children.
)

// statement is the statement or object member being read. Its offsets are in
// headerTracker.text.
type statement struct {
	start   int
	control bool // The last outermost "(" followed if, for or while.
	isIf    bool // It followed if.
	ifEnd   int  // Just past the last outermost "if (…)", or 0.
}

type openBrace struct {
	statement // The one it belongs to, whose text up to at is its header.
	kind      braceKind
	at        int // Where the header ends: the brace itself.
	inner     int // Just past the brace.
	brackets  int // How many brackets were open around it.
}

// headerTracker keeps the header of each open brace: the statement it belongs
// to, without the bodies that statement already closed. The header is rebuilt
// from tokens with spacing of its own, so that it does not depend on the
// formatting of the source. Bodies and siblings are dropped, since editing them
// does not change where an expression stands.
type headerTracker struct {
	text []byte
	statement
	braces   []openBrace
	brackets []int  // Offsets just past each open "(", "[" or "${".
	ifHead   []byte // The conditions of the statement that just ended, for its else.
}

// objectWords are followed by an object, pattern or type rather than a block.
var objectWords = wordSet("return case yield await typeof void delete throw in of " +
	"const let var import export default extends as satisfies")

// continuationWords never end nor start a statement, even at a line break.
var continuationWords = wordSet("extends implements instanceof in of is as satisfies from")

// spacedWords are separated from an opening bracket, unlike a called function.
var spacedWords = wordSet("if for while switch catch return case yield await typeof " +
	"void delete throw in of else async const let var extends as default")

func wordSet(words string) map[string]bool {
	set := make(map[string]bool)
	for _, word := range strings.Fields(words) {
		set[word] = true
	}
	return set
}

// context returns the headers of the open braces, outermost first. The body of
// an arrow function counts as a block even without braces, or a.map((x) => t(x))
// and b.map((x) => t(x)) would look the same.
func (h *headerTracker) context() []string {
	var headers []string
	for _, brace := range h.braces {
		headers = append(headers, string(bytes.TrimSpace(h.text[brace.start:brace.at])))
	}
	if arrow := bytes.LastIndex(h.text[h.start:], []byte("=>")); arrow >= 0 {
		headers = append(headers, string(bytes.TrimSpace(h.text[h.start:h.start+arrow+2])))
	}
	return headers
}

func (h *headerTracker) top() openBrace {
	if len(h.braces) == 0 {
		return openBrace{}
	}
	return h.braces[len(h.braces)-1]
}

// inBrackets reports whether a bracket is open inside the innermost brace.
// Semicolons and braces there do not end the statement.
func (h *headerTracker) inBrackets() bool {
	return len(h.brackets) > h.top().brackets
}

func (h *headerTracker) truncate(end int) {
	h.text = h.text[:min(end, len(h.text))]
}

// endStatement starts a new header. An object keeps its text, because it can
// itself be a part of the enclosing header.
func (h *headerTracker) endStatement() {
	if len(h.text) == h.start {
		return // Already ended, by a brace and then a line break for example.
	}
	h.ifHead = append(h.ifHead[:0], h.text[h.start:max(h.start, h.ifEnd)]...)
	if top := h.top(); top.kind == blockBrace {
		h.truncate(top.inner)
	}
	h.statement = statement{start: len(h.text)}
}

// lineBreak ends the statement if the line break before word does, as the
// language's automatic semicolons would. previous is the token before the
// break and ended whether an operand could end there.
func (h *headerTracker) lineBreak(previous []byte, ended bool, word []byte) {
	switch top := h.top(); {
	case h.inBrackets() || top.kind == jsxAttributeBrace || top.kind == jsxChildBrace:
	case !ended || continuationWords[string(previous)] || continuationWords[string(word)]:
	case h.control && bytes.HasSuffix(h.text, []byte{')'}): // if (…) and its statement.
	default:
		h.endStatement()
	}
}

// open enters a brace.
func (h *headerTracker) open(kind braceKind) {
	at := len(h.text)
	if kind == objectBrace || kind == blockBrace {
		h.space('{')
	}
	h.text = append(h.text, '{')
	h.braces = append(h.braces, openBrace{h.statement, kind, at, len(h.text), len(h.brackets)})
	h.statement = statement{start: len(h.text)}
}

// openCode enters a brace found in code after the byte prev and, if prev ends
// one, the identifier word.
func (h *headerTracker) openCode(prev byte, word []byte) {
	kind := blockBrace
	switch {
	case word != nil:
		if objectWords[string(word)] {
			kind = objectBrace
		}
	case prev == ':':
		statement := bytes.TrimSpace(h.text[h.start:])
		if !bytes.HasPrefix(statement, []byte("case ")) && !bytes.HasPrefix(statement, []byte("default:")) {
			kind = objectBrace
		}
	case prev == '{':
		if top := h.top().kind; top == jsxAttributeBrace || top == jsxChildBrace {
			kind = objectBrace
		}
	case prev != 0 && strings.IndexByte("(,[=?&|<", prev) >= 0:
		kind = objectBrace
	}
	h.open(kind)
}

// close leaves the innermost brace.
func (h *headerTracker) close() {
	if len(h.braces) == 0 {
		return
	}
	brace := h.top()
	h.braces = h.braces[:len(h.braces)-1]
	h.closeBrackets(brace.brackets)
	h.statement = brace.statement
	switch {
	case brace.kind == jsxChildBrace:
		h.truncate(brace.at)
	case brace.kind != blockBrace:
		h.dropTrailingComma()
		h.text = append(h.text, '}')
	case h.inBrackets() || h.top().kind != blockBrace:
		h.truncate(brace.inner)
		h.text = append(h.text, '}')
	default:
		h.endStatement()
	}
}

func (h *headerTracker) closeBrackets(count int) {
	h.brackets = h.brackets[:min(count, len(h.brackets))]
}

func (h *headerTracker) dropTrailingComma() {
	if len(h.text) > h.top().inner {
		h.text = bytes.TrimSuffix(h.text, []byte{','})
	}
}

// punctuation adds a code byte other than a brace. word is the identifier
// before it, if any.
func (h *headerTracker) punctuation(c byte, word []byte) {
	switch c {
	case ';':
		if !h.inBrackets() {
			h.endStatement()
			return
		}
	case ',':
		if !h.inBrackets() {
			if h.top().kind == objectBrace {
				h.text = append(h.text, c)
				h.endStatement()
				return
			}
		} else if at := h.brackets[len(h.brackets)-1]; h.text[at-1] == '[' && h.text[len(h.text)-1] == '}' {
			// Rows of a table are siblings, not a part of each other's header.
			h.truncate(at)
			return
		}
	case ')', ']':
		h.dropTrailingComma()
	}
	h.space(c)
	h.text = append(h.text, c)
	switch c {
	case '(', '[':
		if !h.inBrackets() {
			h.isIf = string(word) == "if"
			h.control = h.isIf || string(word) == "for" || string(word) == "while" || string(word) == "await"
		}
		h.brackets = append(h.brackets, len(h.text))
	case ')', ']':
		if h.inBrackets() {
			h.closeBrackets(len(h.brackets) - 1)
			if h.isIf && !h.inBrackets() {
				h.ifEnd = len(h.text)
			}
		}
	}
}

func (h *headerTracker) word(word []byte) {
	if string(word) == "else" && h.top().kind == blockBrace && !h.inBrackets() && !bytes.HasSuffix(h.text, []byte{'.'}) {
		// An else says nothing by itself: start it with the conditions before it.
		h.endStatement()
		h.text = append(h.text, h.ifHead...)
	}
	h.space(word[0])
	h.text = append(h.text, word...)
}

// literal adds a string or regular expression. Quotes are a matter of formatting.
func (h *headerTracker) literal(text []byte) {
	h.space('"')
	h.text = appendLiteral(h.text, text)
}

func appendLiteral(to, text []byte) []byte {
	if last := len(text) - 1; last > 0 && text[0] == '\'' && text[last] == '\'' && !bytes.ContainsAny(text, `"\`) {
		to = append(to, '"')
		to = append(to, text[1:last]...)
		return append(to, '"')
	}
	return append(to, text...)
}

// templateStart separates a template from the code before it.
func (h *headerTracker) templateStart() {
	h.space('`')
	h.text = append(h.text, '`')
}

// template adds template text; open tells that it stops at a "${", which holds
// an expression of the same statement and so acts as a bracket.
func (h *headerTracker) template(text []byte, open bool) {
	h.text = append(h.text, text...)
	if open {
		h.brackets = append(h.brackets, len(h.text))
	}
}

// element starts a JSX element and returns where its text starts, to drop it
// once the element is closed. inCode tells it from a child of another element.
func (h *headerTracker) element(inCode bool) int {
	at := len(h.text)
	if inCode {
		h.space('"')
	}
	h.text = append(h.text, '<')
	return at
}

// tagToken adds a part of a JSX tag; joined tells that it touches the previous one.
func (h *headerTracker) tagToken(token []byte, joined bool) {
	if len(h.text) > 0 && isIdentifierByte(token[0]) {
		last := h.text[len(h.text)-1]
		if last == '"' || last == '\'' || last == '}' || isIdentifierByte(last) && !joined {
			h.text = append(h.text, ' ')
		}
	}
	h.text = appendLiteral(h.text, token)
}

// space adds a space if one belongs between the text and a token starting with
// next. Only the tokens may decide it, never the spacing of the source.
func (h *headerTracker) space(next byte) {
	if h.needsSpace(next) {
		h.text = append(h.text, ' ')
	}
}

func (h *headerTracker) needsSpace(next byte) bool {
	if len(h.text) == 0 {
		return false
	}
	const operators = "=+-*/%&|^<>!"
	in := func(set string, c byte) bool { return strings.IndexByte(set, c) >= 0 }
	last := h.text[len(h.text)-1]
	switch {
	case in("),];.:?", next), in("([{.!~@#<", last):
		return false
	case in(",;:?", last), bytes.HasSuffix(h.text, []byte("=>")):
		return true
	case in(operators, last):
		return !in(operators, next)
	case next == '(' || next == '[' || next == '<' || next == '`':
		start := len(h.text)
		for start > 0 && isIdentifierByte(h.text[start-1]) {
			start--
		}
		return spacedWords[string(h.text[start:])]
	}
	return next != '>'
}
