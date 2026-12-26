package engine

import (
	"go/ast"
	"go/token"
	"go/types"
	"math"
	"slices"
	"strings"
)

// goOrigins knows, for every variable and constant, the statements that give it
// a value.
type goOrigins struct {
	variables map[types.Object]*originVariable
	inits     map[ast.Stmt]bool // The "v := f()" of "if v := f(); v".
	posts     map[ast.Stmt]bool // The "v = f()" of "for ; ; v = f()".
}

func newGoOrigins() *goOrigins {
	return &goOrigins{variables: make(map[types.Object]*originVariable), inits: make(map[ast.Stmt]bool), posts: make(map[ast.Stmt]bool)}
}

// visit collects the declarations and assignments of node, which block encloses.
// Nodes come in the order of ast.Inspect.
func (o *goOrigins) visit(node ast.Node, block *goBlock, info *types.Info) {
	switch n := node.(type) {
	case *ast.IfStmt:
		o.inits[n.Init] = true
	case *ast.ForStmt:
		o.inits[n.Init], o.posts[n.Post] = true, true
	case *ast.SwitchStmt:
		o.inits[n.Init] = true
	case *ast.TypeSwitchStmt:
		o.inits[n.Init] = true
	case *ast.AssignStmt:
		if o.inits[n] {
			block = block.outer // It runs whatever the condition says.
		}
		for i, name := range n.Lhs {
			o.add(name, n, block, info, assignedValues(i, n.Lhs, n.Rhs))
		}
	case *ast.RangeStmt:
		o.add(n.Key, n, block, info, nil)
		o.add(n.Value, n, block, info, nil)
	case *ast.ValueSpec:
		for i, name := range n.Names {
			o.add(name, n, block, info, assignedValues(i, n.Names, n.Values))
		}
	case *ast.Field: // A parameter, a result or a receiver.
		for _, name := range n.Names {
			o.add(name, n, block, info, nil)
		}
	}
}

// assignedValues returns what the i-th name gets: all the values if one call
// gives them.
func assignedValues[E any](i int, names []E, values []ast.Expr) []ast.Expr {
	if len(names) == len(values) {
		return values[i : i+1]
	}
	return values
}

// add notes that node gives the variable name a value made from values.
func (o *goOrigins) add(name ast.Expr, node ast.Node, block *goBlock, info *types.Info, values []ast.Expr) {
	if name == nil {
		return
	}
	id, ok := ast.Unparen(name).(*ast.Ident)
	if !ok {
		return
	}
	object := info.Defs[id]
	defined := object != nil
	if !defined {
		object = info.Uses[id]
	}
	if object == nil {
		return
	}
	if field, ok := object.(*types.Var); ok && field.IsField() {
		return
	}
	if object.Pkg() != nil && object.Parent() == object.Pkg().Scope() {
		if !defined {
			return // Any function can assign it: only its declaration counts.
		}
		values = nil
	}
	variable := o.variables[object]
	if variable == nil {
		variable = &originVariable{}
		o.variables[object] = variable
	}
	post, _ := node.(ast.Stmt)
	isPost := post != nil && o.posts[post] // Not run yet in the first round.
	variable.statements = append(variable.statements, &originStatement{
		order: int(node.Pos()), block: block.extent(), conditional: isPost,
		read: func() (string, []*originVariable) {
			var made []*originVariable
			if assign, ok := node.(*ast.AssignStmt); ok && assign.Tok != token.ASSIGN && assign.Tok != token.DEFINE {
				made = append(made, variable) // "s += x" also reads s.
			}
			for _, value := range values {
				made = o.in(value, info, made)
			}
			return printOrigin(object, node), made
		},
	})
}

// in adds the variables in expr to known, in the order they appear. The bodies of
// function literals do not count.
func (o *goOrigins) in(expr ast.Expr, info *types.Info, known []*originVariable) []*originVariable {
	ast.Inspect(expr, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.Ident:
			if variable := o.variables[info.Uses[n]]; variable != nil && !slices.Contains(known, variable) {
				known = append(known, variable)
			}
		}
		return true
	})
	return known
}

// of returns the origins of the variables in expr. All files must be visited.
func (o *goOrigins) of(expr ast.Expr, info *types.Info) []string {
	return originsOf(o.in(expr, info, nil))
}

// extent is the part of the source that runs only if the block does.
func (b *goBlock) extent() *originBlock {
	if b == nil {
		return &originBlock{0, math.MaxInt}
	}
	node := b.node
	if branch, ok := node.(*ast.IfStmt); ok {
		node = branch.Body
		if b.isElse {
			node = branch.Else
		}
	}
	return &originBlock{int(node.Pos()), int(node.End())}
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
