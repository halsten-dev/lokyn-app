package engine

import (
	"bytes"
	"slices"
	"strings"
)

type braceKind int

const (
	blockBrace        braceKind = iota // Statements or class members.
	labelBrace                         // The statements after "case …:", up to the next label.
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
	angles  int  // How many "<" are open outside brackets, as in "Map<K, V>".
	typeEnd int  // Just past the last ">" that closed one.
	isCase  bool // It is a label that is not complete yet.

	// condition is just past what decides whether the code that follows runs, or
	// 0: the heads of if, else, for and while, a condition's operator, an arrow.
	// headEnd is the same for the heads alone, which hold for the whole statement.
	condition, headEnd int

	// parens is what the last "(…)" holds, and parensLevel how many brackets are
	// open around it. They can be the parameters of the function that follows.
	parens      span
	parensLevel int
}

type openBracket struct {
	kind      byte // "(", "[" or "{" for a template's "${".
	at        int  // Just past the bracket.
	condition int  // The one outside, which holds again after it.
	dropped   bool // It is left out of the text.
}

// span is a part of the text that is not a part of the headers, as long as the
// code being read stands beside it: the rows before it in an array, or the other
// branch of a ternary. Once the array or ternary is complete, it counts again.
type span struct{ from, to int }

// ternary is a "?" that waits for its ":".
type ternary struct {
	at               int // Just past the "?".
	braces, brackets int // How many were open around it.
}

type openBrace struct {
	statement // The one it belongs to, whose text up to at is its header.
	kind      braceKind
	at        int  // Where the header ends: the brace itself.
	inner     int  // Just past the brace.
	brackets  int  // How many brackets were open around it.
	used      bool // A label's: statements have followed it.
}

// headerTracker keeps the header of each open brace: the statement it belongs
// to, without the bodies that statement already closed. The header is rebuilt
// from tokens with spacing of its own, so that it does not depend on the
// formatting of the source. Bodies and siblings are dropped, since editing them
// does not change where an expression stands.
type headerTracker struct {
	text []byte
	statement
	braces    []openBrace
	brackets  []openBracket
	ternaries []ternary
	siblings  []span // What the headers of the code being read leave out.
	ifHead    []byte // The conditions of the statement that just ended, for its else.
	origins   originTracker
}

// objectWords are followed by an object, pattern or type rather than a block.
var objectWords = wordSet("return case yield await typeof void delete throw in of " +
	"const let var import export default extends as satisfies readonly")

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

// context returns the headers of the open braces, outermost first. Code also
// depends on conditions and arrows that have no braces: a.map((x) => t(x)),
// "a && t(x)" or "if (a) t(x)" end with what precedes t(x).
func (h *headerTracker) context() []string {
	var headers []string
	for _, brace := range h.braces {
		headers = append(headers, h.header(brace.start, brace.at))
	}
	if end := min(h.condition, len(h.text)); end > h.start {
		headers = append(headers, h.header(h.start, end))
	}
	return headers
}

func (h *headerTracker) header(start, end int) string {
	var header []byte
	for _, sibling := range h.siblings {
		if sibling.from < start || sibling.to > end {
			continue
		}
		header = append(header, h.text[start:sibling.from]...)
		start = sibling.to
		if h.text[sibling.from-1] == '[' && start < end && h.text[start] == ' ' {
			start++ // As if the row were the first one.
		}
	}
	return string(bytes.TrimSpace(append(header, h.text[start:end]...)))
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

// inStatements reports whether the innermost brace holds statements.
func (h *headerTracker) inStatements() bool {
	kind := h.top().kind
	return kind == blockBrace || kind == labelBrace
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
	h.leave(h.start)
	h.noteStatement()
	switch top := h.top(); {
	case h.inStatements():
		h.truncate(top.inner)
		if top.kind == labelBrace {
			h.braces[len(h.braces)-1].used = true
		}
	case h.text[len(h.text)-1] != ',':
		// Members can end with a comma, a semicolon or a line break.
		h.text = append(h.text, ',')
	}
	h.statement = statement{start: len(h.text)}
}

// startLabel starts "case" or "default". It ends the statements of the label
// before it, unless that one has none: then both lead to the same statements.
func (h *headerTracker) startLabel() {
	if label := h.top(); label.kind == labelBrace {
		h.origins.leave(label.start)
		h.braces = h.braces[:len(h.braces)-1]
		if label.used {
			h.truncate(label.start)
		}
		h.statement = statement{start: label.start}
	}
	h.isCase = true
}

// noteStatement looks for declarations and assignments in the statement that ends.
func (h *headerTracker) noteStatement() {
	if h.inStatements() && len(h.text) > h.start {
		h.origins.statement(h.text[h.start:])
	}
}

// finish ends the file.
func (h *headerTracker) finish() {
	h.origins.leave(h.start)
	h.noteStatement()
	h.origins.leave(-2)
}

// leave forgets the ternaries, siblings and scopes of the code read since from.
func (h *headerTracker) leave(from int) {
	h.origins.leave(from)
	for len(h.ternaries) > 0 && h.ternaries[len(h.ternaries)-1].at > from {
		h.ternaries = h.ternaries[:len(h.ternaries)-1]
	}
	for len(h.siblings) > 0 && h.siblings[len(h.siblings)-1].from >= from {
		h.siblings = h.siblings[:len(h.siblings)-1]
	}
}

// inTernary reports whether a "?" at this very level waits for its ":".
func (h *headerTracker) inTernary() bool {
	if len(h.ternaries) == 0 {
		return false
	}
	last := h.ternaries[len(h.ternaries)-1]
	return last.braces == len(h.braces) && last.brackets == len(h.brackets)
}

// lineBreak ends the statement if the line break before word does, as the
// language's automatic semicolons would. previous is the token before the
// break and ended whether an operand could end there.
func (h *headerTracker) lineBreak(previous []byte, ended bool, word []byte) {
	// These end a type as well as they precede an operand.
	ended = ended || string(previous) == "return" || string(previous) == "void" || h.typeEnd == len(h.text) ||
		bytes.HasSuffix(h.text, []byte{'!'}) || bytes.HasSuffix(h.text, []byte("++")) || bytes.HasSuffix(h.text, []byte("--"))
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
	h.enter(kind, at)
}

func (h *headerTracker) enter(kind braceKind, at int) {
	h.braces = append(h.braces, openBrace{statement: h.statement, kind: kind, at: at, inner: len(h.text), brackets: len(h.brackets)})
	if kind == blockBrace || kind == labelBrace {
		h.origins.enter(len(h.text))
		if kind == blockBrace && !bytes.HasSuffix(h.text[:at], []byte("=>")) { // An arrow has its own scope.
			h.origins.parameters(h.parameters())
		}
	}
	h.statement = statement{start: len(h.text)}
}

// parameters returns the last "(…)", unless it belongs to a call in brackets that
// are closed by now or to a statement such as if.
func (h *headerTracker) parameters() []byte {
	if h.parens.to == 0 || h.parensLevel != len(h.brackets) || h.parens.to > len(h.text) {
		return nil
	}
	before := bytes.TrimRight(h.text[h.start:h.parens.from-1], " ")
	start := len(before)
	for start > 0 && isIdentifierByte(before[start-1]) {
		start--
	}
	switch string(before[start:]) {
	case "if", "for", "await", "while", "switch":
		return nil
	}
	return h.text[h.parens.from:h.parens.to]
}

// closedParens notes the "(…)" that ends the text and holds what follows from.
func (h *headerTracker) closedParens(from int) {
	h.parens, h.parensLevel = span{from, len(h.text) - 1}, len(h.brackets)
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
		if h.top().kind != labelBrace || len(h.text) > h.start { // Not just after a label.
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
	if len(h.braces) > 0 {
		h.origins.leave(h.start)
		h.noteStatement() // The last one can go without a semicolon.
	}
	if h.top().kind == labelBrace {
		h.closeBrackets(h.top().brackets)
		h.braces = h.braces[:len(h.braces)-1]
	}
	if len(h.braces) == 0 {
		return
	}
	brace := h.top()
	h.braces = h.braces[:len(h.braces)-1]
	h.closeBrackets(brace.brackets)
	h.statement = brace.statement
	h.leave(brace.at)
	switch {
	case brace.kind == jsxChildBrace:
		h.truncate(brace.at)
	case brace.kind == jsxAttributeBrace && isPlainString(h.text[brace.inner:]):
		h.text = append(h.text[:brace.at], h.text[brace.inner:]...) // name={"a"} is name="a".
	case brace.kind != blockBrace:
		h.dropTrailingComma()
		h.text = append(h.text, '}')
	case h.inBrackets() || h.inTernary() || !h.inStatements():
		h.truncate(brace.inner)
		h.text = append(h.text, '}')
	default:
		h.truncate(brace.inner)
		h.endStatement()
	}
}

func (h *headerTracker) closeBrackets(count int) {
	if count < len(h.brackets) {
		h.condition = h.brackets[count].condition
		h.leave(h.brackets[count].at)
		h.brackets = h.brackets[:count]
	}
}

// openBracket notes the bracket that ends the text.
func (h *headerTracker) openBracket(kind byte) {
	h.brackets = append(h.brackets, openBracket{kind: kind, at: len(h.text), condition: h.condition})
}

func (h *headerTracker) dropTrailingComma() {
	if len(h.text) > h.top().inner {
		h.text = bytes.TrimSuffix(h.text, []byte{','})
	}
}

// punctuation adds a code byte other than a brace. word is the identifier before
// it, if any, and after the code that follows it.
func (h *headerTracker) punctuation(c byte, word []byte, after []byte) {
	next, last := byte(0), byte(0)
	if len(after) > 0 {
		next = after[0]
	}
	if len(h.text) > h.top().inner {
		last = h.text[len(h.text)-1]
	}
	switch c {
	case ';':
		if !h.inBrackets() {
			h.endStatement()
			return
		}
	case ',':
		if h.comma() {
			return
		}
	case ':':
		if h.colon() {
			return
		}
	case '|':
		if next != '|' && last != 0 && strings.IndexByte(":=(<,[", last) >= 0 {
			return // Prettier starts the lines of a long union with it.
		}
	case ')', ']':
		h.dropTrailingComma()
		if h.inBrackets() && h.brackets[len(h.brackets)-1].dropped {
			at := h.brackets[len(h.brackets)-1].at
			h.closeBrackets(len(h.brackets) - 1)
			if next == ':' || bytes.HasPrefix(after, []byte("=>")) {
				// They were an arrow function's parameters after all.
				at = min(at+len(" "), len(h.text))
				h.text = slices.Insert(h.text, at, '(')
				h.text = append(h.text, ')')
				h.closedParens(at + 1)
			}
			return
		}
	case '>':
		h.dropTrailingComma()
	}
	h.space(c)
	h.text = append(h.text, c)
	switch c {
	case '(', '[':
		if !h.inBrackets() {
			h.control = h.isControl(word)
			h.isIf = h.control && string(word) == "if"
		}
		h.openBracket(c)
		if string(word) == "return" || bytes.HasSuffix(h.text, []byte("=> (")) {
			h.dropGrouping() // Prettier adds them around what takes several lines.
		}
	case ')', ']':
		if h.inBrackets() {
			from := h.brackets[len(h.brackets)-1].at
			h.closeBrackets(len(h.brackets) - 1)
			if c == ')' && from < len(h.text) {
				h.closedParens(from)
			}
			if h.control && !h.inBrackets() {
				if !h.isIf && from < len(h.text) { // The variables of a for.
					h.origins.enter(len(h.text))
					h.origins.declarations(h.text[from:len(h.text)-1], true)
				}
				h.headEnd, h.condition = len(h.text), len(h.text)
				if h.isIf {
					h.ifEnd = len(h.text)
				}
			}
		}
	case '&', '|':
		if last == c {
			h.condition = len(h.text)
		}
	case '?':
		switch {
		case last == c:
			h.condition = len(h.text)
		case strings.IndexByte("?.:),;=]}", next) < 0: // Not "??", "?." nor an optional name.
			h.condition = len(h.text)
			h.ternaries = append(h.ternaries, ternary{len(h.text), len(h.braces), len(h.brackets)})
		}
	case '<':
		if !h.inBrackets() && next != '=' {
			h.angles++
		}
	case '>':
		if last == '=' {
			single := h.arrow()
			h.origins.enter(len(h.text))
			if single == "" {
				h.origins.parameters(h.parameters())
			} else {
				h.origins.declare(single, nil)
			}
			h.condition = len(h.text)
		} else if !h.inBrackets() && h.angles > 0 {
			h.angles--
			h.typeEnd = len(h.text)
		}
	}
}

// isControl reports whether a "(" after word holds the head of a statement.
func (h *headerTracker) isControl(word []byte) bool {
	before := bytes.TrimRight(h.text[h.start:len(h.text)-1], " ")
	before = bytes.TrimSuffix(before, word)
	switch string(word) {
	case "if", "for", "while":
		return !bytes.HasSuffix(before, []byte{'.'}) // Symbol.for(…) is a call.
	case "await":
		return bytes.HasSuffix(before, []byte("for "))
	}
	return false
}

// comma reports whether it dealt with a comma.
func (h *headerTracker) comma() bool {
	if !h.inBrackets() {
		if h.top().kind == objectBrace && h.angles == 0 {
			h.text = append(h.text, ',')
			h.endStatement()
			return true
		}
		h.leave(h.start)
		h.condition = h.headEnd
		return false
	}
	bracket := h.brackets[len(h.brackets)-1]
	h.leave(bracket.at)
	h.condition = bracket.condition
	if bracket.kind == '[' {
		h.text = append(h.text, ',')
		h.siblings = append(h.siblings, span{bracket.at, len(h.text)})
		return true
	}
	return false
}

// colon reports whether it dealt with a ":" that ends a label or the first
// branch of a ternary.
func (h *headerTracker) colon() bool {
	if h.inTernary() {
		at := h.ternaries[len(h.ternaries)-1].at
		h.ternaries = h.ternaries[:len(h.ternaries)-1]
		h.leave(at)
		h.siblings = append(h.siblings, span{at, len(h.text)})
		h.text = append(h.text, ':')
		h.condition = len(h.text)
		return true
	}
	if h.inBrackets() {
		return false
	}
	if h.isCase {
		h.text = append(h.text, ':')
		h.enter(labelBrace, len(h.text))
		return true
	}
	if h.top().kind == objectBrace {
		// Prettier removes the quotes a name does not need.
		name := bytes.TrimSpace(h.text[h.start:])
		if isPlainString(name) && identifierEnd(name, 1) == len(name)-1 {
			h.text = append(h.text[:len(h.text)-len(name)], name[1:len(name)-1]...)
		}
	}
	return false
}

// arrow adds the parentheses that a single parameter can go without, and returns
// that parameter.
func (h *headerTracker) arrow() string {
	end := len(bytes.TrimRight(h.text[:len(h.text)-len("=>")], " "))
	start := end
	for start > h.start && isIdentifierByte(h.text[start-1]) {
		start--
	}
	if start < end {
		parameter := string(h.text[start:end])
		before := bytes.TrimRight(h.text[:start], " ")
		h.text = append(h.text[:start], "("+parameter+") =>"...)
		if !bytes.HasSuffix(before, []byte("):")) { // Else it is the type of the result.
			return parameter
		}
	}
	return ""
}

func (h *headerTracker) word(word []byte) {
	isElse := false
	if h.inStatements() && !h.inBrackets() {
		switch string(word) {
		case "case", "default":
			if len(h.text) == h.start {
				h.startLabel()
			}
		case "else":
			if isElse = !bytes.HasSuffix(h.text, []byte{'.'}); isElse {
				// An else says nothing by itself: start it with the conditions before it.
				h.endStatement()
				h.text = append(h.text, h.ifHead...)
			}
		}
	}
	h.space(word[0])
	h.text = append(h.text, word...)
	if isElse {
		h.headEnd, h.condition = len(h.text), len(h.text)
	}
}

// literal adds a string or regular expression. Quotes are a matter of formatting.
func (h *headerTracker) literal(text []byte) {
	h.space('"')
	h.text = appendLiteral(h.text, text)
}

func appendLiteral(to, text []byte) []byte {
	last := len(text) - 1
	if last < 1 || text[0] != text[last] || text[0] != '"' && text[0] != '\'' {
		return append(to, text...)
	}
	to = append(to, '"')
	for i := 1; i < last; i++ {
		if text[i] == '\\' && i+1 < last {
			i++
			if text[i] != '"' && text[i] != '\'' { // Which quotes are escaped depends on the outer ones.
				to = append(to, '\\')
			}
		}
		to = append(to, text[i])
	}
	return append(to, '"')
}

// isPlainString reports whether text is one string without escapes or quotes.
func isPlainString(text []byte) bool {
	last := len(text) - 1
	return last > 0 && text[0] == '"' && text[last] == '"' && !bytes.ContainsAny(text[1:last], `"\`)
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
		h.openBracket('{')
	}
}

// element starts a JSX element and returns where its text starts, to drop it
// once the element is closed. inCode tells it from a child of another element.
func (h *headerTracker) element(inCode bool) int {
	if inCode {
		h.dropGrouping() // Prettier adds them to an element that takes several lines.
	}
	at := len(h.text)
	if inCode {
		h.space('"')
	}
	h.text = append(h.text, '<')
	return at
}

// dropGrouping leaves out the parentheses that open at the end of the text.
func (h *headerTracker) dropGrouping() {
	for i := len(h.brackets) - 1; i >= h.top().brackets; i-- {
		bracket := &h.brackets[i]
		if bracket.kind != '(' || bracket.dropped || bracket.at != len(h.text) {
			return
		}
		h.text = bytes.TrimRight(h.text[:bracket.at-1], " ")
		bracket.dropped, bracket.at = true, len(h.text)
	}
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
