package program

import (
	"strings"
	"unicode/utf8"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// LiteralReadCalls identifies complete read-only requests in either wire format.
// A mixed batch must never be skipped because some of its reads are redundant.
func LiteralReadCalls(params tools.ToolParameters) ([]tools.ToolCall, bool) {
	if len(params) != 1 {
		return nil, false
	}
	if script, ok := params["script"].(string); ok {
		return LiteralReads(script)
	}
	args, err := tools.DecodeArgs[Args](params)
	if err != nil || len(args.Calls) == 0 || len(args.Calls) > defaultLimits().MaxToolCalls {
		return nil, false
	}
	reads := make([]tools.ToolCall, 0, len(args.Calls))
	for _, entry := range args.Calls {
		if entry.Name != code.ToolNameRead {
			return nil, false
		}
		reads = append(reads, tools.ToolCall{ToolName: entry.Name, Arguments: entry.Args})
	}
	return reads, true
}

// LiteralReads returns the nested read requests of a simple, complete program,
// in declaration order and with their original arguments. It recognizes one
// literal call or nonempty call_many, followed by a single emit (optionally
// through local aliases and fixed result projections). Anything unproven
// returns nil, false. It does not run the script or authorize the requests.
func LiteralReads(script string) ([]tools.ToolCall, bool) {
	limits := defaultLimits()
	const maxStatements = 8
	if len(script) > limits.MaxScriptBytes {
		return nil, false
	}
	file, err := (&syntax.FileOptions{TopLevelControl: true}).Parse("program.star", script, 0)
	if err != nil || len(file.Stmts) == 0 || len(file.Stmts) > maxStatements {
		return nil, false
	}
	last := len(file.Stmts) - 1
	stmt, ok := file.Stmts[last].(*syntax.ExprStmt)
	if !ok {
		return nil, false
	}
	emit, ok := readUnparen(stmt.X).(*syntax.CallExpr)
	if !ok || readIdent(emit.Fn) != builtinEmit || len(emit.Args) != 1 {
		return nil, false
	}

	plan := readPlan{maxCalls: limits.MaxToolCalls, locals: make(map[string]readResult, last)}
	for _, stmt := range file.Stmts[:last] {
		assign, ok := stmt.(*syntax.AssignStmt)
		if !ok || assign.Op != syntax.EQ {
			return nil, false
		}
		name := readIdent(assign.LHS)
		switch name {
		case "", builtinCall, builtinCallMany, builtinEmit, "bash", builtinResultGet, "true", "false":
			return nil, false
		}
		if starlark.Universe.Has(name) || plan.locals[name] != 0 {
			return nil, false
		}
		shape := plan.result(assign.RHS, 0)
		if shape == 0 {
			return nil, false
		}
		plan.locals[name] = shape
	}

	// Allow a flat list of projections only at emit, not in assignments that
	// could repeatedly wrap or duplicate earlier lists.
	if list, ok := readUnparen(emit.Args[0]).(*syntax.ListExpr); ok {
		if len(list.List) == 0 || len(list.List) > limits.MaxToolCalls {
			return nil, false
		}
		for _, item := range list.List {
			if plan.result(item, 0) == 0 {
				return nil, false
			}
		}
	} else if plan.result(emit.Args[0], 0) == 0 {
		return nil, false
	}
	if len(plan.calls) == 0 {
		return nil, false
	}
	return plan.calls, true
}

// A positive shape is a batch of that length; zero is unproven. An opaque
// value is safe to emit but not to index, since its contents are not known.
type readResult int

const (
	readEnvelope readResult = -1
	readOpaque   readResult = -2
)

type readPlan struct {
	maxCalls int
	calls    []tools.ToolCall
	locals   map[string]readResult
}

func (p *readPlan) result(expr syntax.Expr, depth int) readResult {
	if depth > 2 { // At most batch[index]["field"].
		return 0
	}
	switch x := readUnparen(expr).(type) {
	case *syntax.Ident:
		return p.locals[x.Name]
	case *syntax.CallExpr:
		if len(p.calls) == 0 {
			return p.request(x)
		}
	case *syntax.IndexExpr:
		base := p.result(x.X, depth+1)
		if base > 0 {
			if i, ok := readInt(x.Y); ok && i >= 0 && i < int64(base) {
				return readEnvelope
			}
		} else if base == readEnvelope {
			if key, ok := readString(x.Y); ok {
				switch key {
				case "ok", "data", "error", "name":
					return readOpaque
				}
			}
		}
	}
	return 0
}

func (p *readPlan) request(call *syntax.CallExpr) readResult {
	switch readIdent(call.Fn) {
	case builtinCall:
		if len(call.Args) != 2 {
			return 0
		}
		if req, ok := literalReadRequest(call.Args[0], call.Args[1]); ok {
			p.calls = []tools.ToolCall{req}
			return readEnvelope
		}
	case builtinCallMany:
		if len(call.Args) != 1 {
			return 0
		}
		list, ok := readUnparen(call.Args[0]).(*syntax.ListExpr)
		if !ok || len(list.List) == 0 || len(list.List) > p.maxCalls {
			return 0
		}
		calls := make([]tools.ToolCall, 0, len(list.List))
		for _, item := range list.List {
			entry := readDict(item, 2)
			if len(entry) != 2 {
				return 0
			}
			req, ok := literalReadRequest(entry["name"], entry["args"])
			if !ok {
				return 0
			}
			calls = append(calls, req)
		}
		p.calls = calls
		return readResult(len(calls))
	}
	return 0
}

func literalReadRequest(name, args syntax.Expr) (tools.ToolCall, bool) {
	if name, ok := readString(name); !ok || name != code.ToolNameRead.String() {
		return tools.ToolCall{}, false
	}
	dict := readDict(args, 4)
	path, ok := readString(dict["path"])
	if !ok || path == "" || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return tools.ToolCall{}, false
	}
	params := tools.ToolParameters{"path": path}
	for key, expr := range dict {
		switch key {
		case "path":
			continue
		case argOffset, "limit", "hash_len":
			n, ok := readInt(expr)
			if !ok || int64(int(n)) != n || (key == "hash_len" && n != 0 && n != 3 && n != 4) {
				return tools.ToolCall{}, false
			}
			params[key] = n // fromStarlark also preserves Starlark ints as int64.
		default:
			return tools.ToolCall{}, false
		}
	}
	return tools.ToolCall{ToolName: code.ToolNameRead, Arguments: params}, true
}

func readDict(expr syntax.Expr, maxEntries int) map[string]syntax.Expr {
	dict, ok := readUnparen(expr).(*syntax.DictExpr)
	if !ok || len(dict.List) > maxEntries {
		return nil
	}
	out := make(map[string]syntax.Expr, len(dict.List))
	for _, item := range dict.List {
		entry, ok := item.(*syntax.DictEntry)
		if !ok {
			return nil
		}
		key, ok := readString(entry.Key)
		if !ok || out[key] != nil {
			return nil
		}
		out[key] = entry.Value
	}
	return out
}

func readString(expr syntax.Expr) (string, bool) {
	lit, ok := readUnparen(expr).(*syntax.Literal)
	if !ok || lit.Token != syntax.STRING {
		return "", false
	}
	value, ok := lit.Value.(string)
	return value, ok
}

func readInt(expr syntax.Expr) (int64, bool) {
	expr = readUnparen(expr)
	negative := false
	if unary, ok := expr.(*syntax.UnaryExpr); ok && unary.Op == syntax.MINUS {
		expr, negative = readUnparen(unary.X), true
	}
	lit, ok := expr.(*syntax.Literal)
	if !ok || lit.Token != syntax.INT {
		return 0, false
	}
	n, ok := lit.Value.(int64)
	if negative {
		n = -n
	}
	return n, ok
}

func readIdent(expr syntax.Expr) string {
	if ident, ok := readUnparen(expr).(*syntax.Ident); ok {
		return ident.Name
	}
	return ""
}

func readUnparen(expr syntax.Expr) syntax.Expr {
	for {
		p, ok := expr.(*syntax.ParenExpr)
		if !ok {
			return expr
		}
		expr = p.X
	}
}
