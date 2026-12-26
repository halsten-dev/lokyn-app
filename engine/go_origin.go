package engine

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// goOrigins knows, for every variable and constant, the statements that give it
// a value. They are printed only for the variables that expressions use.
type goOrigins struct {
	nodes map[types.Object][]ast.Node
	texts map[types.Object]string
}

func newGoOrigins() *goOrigins {
	return &goOrigins{nodes: make(map[types.Object][]ast.Node), texts: make(map[types.Object]string)}
}

// add collects the declarations and assignments of a file.
func (o *goOrigins) add(file *ast.File, info *types.Info) {
	note := func(name ast.Expr, node ast.Node) {
		for {
			parens, ok := name.(*ast.ParenExpr)
			if !ok {
				break
			}
			name = parens.X
		}
		id, ok := name.(*ast.Ident)
		if !ok {
			return
		}
		object := info.Defs[id]
		if object == nil {
			object = info.Uses[id]
			// Any function can assign a package-level variable: only its declaration counts.
			if object != nil && object.Pkg() != nil && object.Parent() == object.Pkg().Scope() {
				return
			}
		}
		if field, ok := object.(*types.Var); object == nil || ok && field.IsField() {
			return
		}
		o.nodes[object] = append(o.nodes[object], node)
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.AssignStmt:
			for _, name := range n.Lhs {
				note(name, n)
			}
		case *ast.RangeStmt:
			note(n.Key, n)
			note(n.Value, n)
		case *ast.ValueSpec:
			for _, name := range n.Names {
				note(name, n)
			}
		case *ast.Field: // A parameter, a result or a receiver.
			for _, name := range n.Names {
				note(name, n)
			}
		}
		return true
	})
}

// of returns the origins of the variables in expr, in the order they appear.
func (o *goOrigins) of(expr ast.Expr, info *types.Info) []string {
	var origins []string
	var seen []types.Object
	ast.Inspect(expr, func(node ast.Node) bool {
		id, ok := node.(*ast.Ident)
		if !ok {
			return true
		}
		object := info.Uses[id]
		if object == nil || len(o.nodes[object]) == 0 || slices.Contains(seen, object) {
			return true
		}
		seen = append(seen, object)
		origins = append(origins, o.text(object))
		return true
	})
	return origins
}

func (o *goOrigins) text(object types.Object) string {
	text, ok := o.texts[object]
	if !ok {
		var statements []string
		for _, node := range o.nodes[object] {
			statements = append(statements, printOrigin(object, node))
		}
		text = shortenOrigin(strings.Join(statements, "; "))
		o.texts[object] = text
	}
	return text
}

func printOrigin(object types.Object, node ast.Node) string {
	switch n := node.(type) {
	case *ast.Field:
		return object.Name() + " " + printGo(n.Type)
	case *ast.RangeStmt:
		return printRangeHeader(n)
	case *ast.ValueSpec:
		// Without the documentation, and "=" as a declaration of its own has.
		return strings.TrimPrefix(printGo(&ast.GenDecl{Tok: token.VAR, Specs: []ast.Spec{n}}), "var ")
	}
	return printGo(node)
}
