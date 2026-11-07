package rules

import (
	"go/ast"
	"go/token"
	"go/types"

	"github.com/securego/gosec/v2"
)

const confidentialKeyringPackage = "github.com/zarldev/zarlmono/zarlos/apps/zarlplayer/internal/keyring"

// marshalResultOnlyInKeyring fails closed unless every use of the fresh bytes
// is exclusively the confidential argument of the exact keyring interface.
func marshalResultOnlyInKeyring(marshal *ast.CallExpr, ctx *gosec.Context) bool {
	if ctx.Root == nil || ctx.Info == nil {
		return false
	}
	var body *ast.BlockStmt
	ast.Inspect(ctx.Root, func(n ast.Node) bool {
		if body != nil {
			return false
		}
		fn, ok := n.(*ast.FuncDecl)
		if ok && fn.Body != nil && fn.Body.Pos() <= marshal.Pos() && marshal.End() <= fn.Body.End() {
			body = fn.Body
			return false
		}
		return true
	})
	if body == nil {
		return false
	}
	var result types.Object
	ast.Inspect(body, func(n ast.Node) bool {
		assign, ok := n.(*ast.AssignStmt)
		if !ok || assign.Tok != token.DEFINE || len(assign.Rhs) != 1 || assign.Rhs[0] != marshal || len(assign.Lhs) != 2 {
			return true
		}
		id, ok := assign.Lhs[0].(*ast.Ident)
		if ok && id.Name != "_" {
			result = ctx.Info.Defs[id]
		}
		return false
	})
	if result == nil {
		return false
	}

	uses, safe := 0, true
	var path []ast.Node
	var visit func(ast.Node)
	visit = func(node ast.Node) {
		if node == nil || !safe {
			return
		}
		path = append(path, node)
		if id, ok := node.(*ast.Ident); ok && ctx.Info.Uses[id] == result {
			uses++
			for _, ancestor := range path[:len(path)-1] {
				if _, nested := ancestor.(*ast.FuncLit); nested {
					safe = false
				}
			}
			if !keyringStoreArgument(path, ctx) {
				safe = false
			}
		}
		ast.Inspect(node, func(child ast.Node) bool {
			if child == node {
				return true
			}
			if child != nil {
				visit(child)
			}
			return false
		})
		path = path[:len(path)-1]
	}
	visit(body)
	return safe && uses > 0
}

func keyringStoreArgument(path []ast.Node, ctx *gosec.Context) bool {
	if len(path) < 2 {
		return false
	}
	arg := ast.Expr(path[len(path)-1].(*ast.Ident))
	parent := path[len(path)-2]
	if cast, ok := parent.(*ast.CallExpr); ok {
		builtin, ok := cast.Fun.(*ast.Ident)
		if !ok || builtin.Name != "string" || len(cast.Args) != 1 || cast.Args[0] != arg || ctx.Info.Uses[builtin] != types.Universe.Lookup("string") {
			return false
		}
		arg = cast
		if len(path) < 3 {
			return false
		}
		parent = path[len(path)-3]
	}
	call, ok := parent.(*ast.CallExpr)
	if !ok || len(call.Args) != 3 || call.Args[2] != arg {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Store" || ctx.Info.Selections[sel] == nil {
		return false
	}
	named, ok := types.Unalias(ctx.Info.TypeOf(sel.X)).(*types.Named)
	if !ok || named.Obj().Name() != "Backend" || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != confidentialKeyringPackage {
		return false
	}
	_, ok = named.Underlying().(*types.Interface)
	return ok
}
