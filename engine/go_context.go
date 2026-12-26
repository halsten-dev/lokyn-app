package engine

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/token"
	"regexp"
	"slices"
	"strings"
)

// goBlock is a Go construct that encloses code. Blocks form a list to the
// outermost one, and their headers are printed only for the calls that matter.
type goBlock struct {
	outer  *goBlock
	node   ast.Node
	isElse bool // The else branch of node, an if statement.
	text   string
}

// inspectBlocks calls visit for every node under root with the block enclosing
// it. The header of a statement counts as enclosed by it: what is declared in
// "if v := a[0]; f(v)" belongs to that statement.
func inspectBlocks(root ast.Node, visit func(ast.Node, *goBlock)) {
	type level struct {
		node  ast.Node
		block *goBlock
	}
	var levels []level
	ast.Inspect(root, func(node ast.Node) bool {
		if node == nil {
			levels = levels[:len(levels)-1]
			return true
		}
		var parent level
		if len(levels) > 0 {
			parent = levels[len(levels)-1]
		}
		block := enclosingBlock(node, parent.node, parent.block)
		levels = append(levels, level{node, block})
		visit(node, block)
		return true
	})
}

func enclosingBlock(node, parent ast.Node, block *goBlock) *goBlock {
	if branch, ok := parent.(*ast.IfStmt); ok && node == branch.Else {
		// The else branch replaces the if statement it belongs to.
		block = &goBlock{outer: block.outer, node: parent, isElse: true}
	}
	switch node.(type) {
	case *ast.FuncDecl, *ast.FuncLit, *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt, *ast.SwitchStmt,
		*ast.TypeSwitchStmt, *ast.SelectStmt, *ast.CaseClause, *ast.CommClause:
		return &goBlock{outer: block, node: node}
	case *ast.BlockStmt:
		switch parent.(type) {
		case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause, *ast.LabeledStmt:
			return &goBlock{outer: block, node: node}
		}
	}
	return block
}

// context returns the headers of the block and those around it, outermost first.
func (b *goBlock) context() []string {
	var headers []string
	for ; b != nil; b = b.outer {
		if b.text == "" {
			b.text = b.header()
		}
		headers = append(headers, b.text)
	}
	slices.Reverse(headers)
	return headers
}

func (b *goBlock) header() string {
	empty := &ast.BlockStmt{}
	switch n := b.node.(type) {
	case *ast.FuncDecl:
		if n.Recv == nil || len(n.Recv.List) == 0 {
			return n.Name.Name
		}
		receiver := printGo(n.Recv.List[0].Type)
		if strings.HasPrefix(receiver, "*") {
			receiver = "(" + receiver + ")"
		}
		return receiver + "." + n.Name.Name
	case *ast.FuncLit:
		return "func literal"
	case *ast.BlockStmt:
		return "block"
	case *ast.IfStmt:
		text := printHeader(&ast.IfStmt{Init: n.Init, Cond: n.Cond, Body: empty})
		if b.isElse {
			return "else of " + text
		}
		return text
	case *ast.ForStmt:
		return printHeader(&ast.ForStmt{Init: n.Init, Cond: n.Cond, Post: n.Post, Body: empty})
	case *ast.RangeStmt:
		statement := *n
		statement.Body = empty
		return printHeader(&statement)
	case *ast.SwitchStmt:
		return printHeader(&ast.SwitchStmt{Init: n.Init, Tag: n.Tag, Body: empty})
	case *ast.TypeSwitchStmt:
		return printHeader(&ast.TypeSwitchStmt{Init: n.Init, Assign: n.Assign, Body: empty})
	case *ast.SelectStmt:
		return "select"
	case *ast.CaseClause:
		return strings.TrimSuffix(printGo(&ast.CaseClause{List: n.List}), ":")
	case *ast.CommClause:
		return strings.TrimSuffix(printGo(&ast.CommClause{Comm: n.Comm}), ":")
	}
	return ""
}

// printHeader prints a statement whose body is empty, without that body.
func printHeader(statement ast.Stmt) string {
	text := printGo(statement)
	return strings.TrimSpace(text[:strings.LastIndexByte(text, '{')])
}

var lineBreaks = regexp.MustCompile(`\s*\n\s*`)

// printGo prints a node on one line. The file set is empty on purpose: the
// printer follows the source's line breaks when it knows them.
func printGo(node ast.Node) string {
	// The body of a function literal is not a part of the header it appears in.
	bodies := make(map[*ast.FuncLit]*ast.BlockStmt)
	ast.Inspect(node, func(n ast.Node) bool {
		literal, ok := n.(*ast.FuncLit)
		if ok {
			bodies[literal] = literal.Body
			literal.Body = &ast.BlockStmt{}
		}
		return true
	})
	var text bytes.Buffer
	_ = format.Node(&text, token.NewFileSet(), node)
	for literal, body := range bodies {
		literal.Body = body
	}
	return lineBreaks.ReplaceAllString(strings.TrimSpace(text.String()), " ")
}
