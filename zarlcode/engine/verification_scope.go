package engine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

const (
	goExtension     = ".go"
	pythonExtension = ".py"
	jsExtension     = ".js"
	pytestTool      = "pytest"
	goBuildTool     = "go build"
	nodeCheckTool   = "node --check"
)

// A check describes the targets of a completed process, not test coverage or
// permission to execute anything. Reject unknown syntax rather than treating
// a successful wrapper, pipeline or fallback as a successful verification.
type verificationCheck struct {
	command string
	tool    string
	dir     string
	targets []string
}

// IsVerificationCommand reports whether the shell command describes a known,
// statically scoped verification. It neither expands nor executes shell words.
func IsVerificationCommand(command string) bool {
	_, ok := parseVerification(command)
	return ok
}

func literalCommand(command string, stmt *syntax.Stmt) ([]string, string) {
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 || stmt.Background || stmt.Negated || stmt.Coprocess || len(stmt.Redirs) != 0 {
		return nil, ""
	}
	args := make([]string, 0, len(call.Args))
	for _, word := range call.Args {
		arg := word.Lit()
		if arg == "" && len(word.Parts) == 1 {
			switch part := word.Parts[0].(type) {
			case *syntax.SglQuoted:
				if !part.Dollar {
					arg = part.Value
				}
			case *syntax.DblQuoted:
				if !part.Dollar {
					arg = (&syntax.Word{Parts: part.Parts}).Lit()
				}
			}
		}
		if arg == "" || strings.ContainsAny(arg, "\\\n\r") {
			return nil, ""
		}
		args = append(args, arg)
	}
	// Preserve quoting but keep leading environment assignments out of prompts.
	return args, command[call.Args[0].Pos().Offset():call.Args[len(call.Args)-1].End().Offset()]
}

func parseVerification(command string) (verificationCheck, bool) {
	var check verificationCheck
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) != 1 {
		return check, false
	}
	stmt := file.Stmts[0]
	check.dir = "."
	if chain, ok := stmt.Cmd.(*syntax.BinaryCmd); ok {
		cd, prefix := literalCommand(command, chain.X)
		if chain.Op != syntax.AndStmt || stmt.Background || stmt.Negated || len(cd) != 2 || cd[0] != "cd" || strings.HasPrefix(cd[1], "-") || !staticTarget(cd[1]) {
			return check, false
		}
		check.dir = filepath.Clean(cd[1])
		check.command = prefix + " && "
		stmt = chain.Y
	}
	args, display := literalCommand(command, stmt)
	if len(args) == 0 {
		return check, false
	}
	check.command += display
	if args[0] == "go" && len(args) > 3 && args[1] == "-C" {
		if !staticTarget(args[2]) {
			return check, false
		}
		check.dir = filepath.Join(check.dir, args[2])
		args = append(args[:1], args[3:]...)
	}
	if !filepath.IsLocal(check.dir) {
		return check, false
	}
	ok := check.parseTargets(args)
	return check, ok
}

func (c *verificationCheck) parseTargets(args []string) bool {
	name := args[0]
	args = args[1:]
	if (name == "python" || name == "python3") && len(args) >= 2 && args[0] == "-m" && args[1] == pytestTool {
		name, args = pytestTool, args[2:]
	}
	if name != pytestTool {
		if len(args) == 0 {
			return false
		}
		name, args = name+" "+args[0], args[1:]
	}
	c.tool = name
	var goTool bool
	switch name {
	case "go test", "go vet", goBuildTool:
		goTool = true
		if len(args) >= 2 && args[0] == "-C" {
			if !staticTarget(args[1]) {
				return false
			}
			c.dir = filepath.Join(c.dir, args[1])
			args = args[2:]
		}
	case "golangci-lint run":
		goTool = true
		if len(args) == 0 {
			args = []string{"./..."}
		}
	case "go tool":
		if len(args) != 2 || args[0] != "task" || (args[1] != "check" && args[1] != "lint" && args[1] != "race") {
			return false
		}
		args = nil
	case nodeCheckTool:
		if len(args) != 1 || strings.HasPrefix(args[0], "-") {
			return false
		}
	case pytestTool, "node --test":
	case "npm test", "cargo test", "cargo check":
		if len(args) != 0 {
			return false
		}
	default:
		return false
	}
	c.targets = verificationTargets(args, goTool)
	return len(c.targets) > 0
}

func staticTarget(arg string) bool {
	return filepath.IsLocal(arg) && !strings.ContainsAny(arg, "*?[]{}~")
}

func verificationTargets(args []string, goTool bool) []string {
	var targets []string
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if strings.HasPrefix(arg, "-") {
			flag, _, inline := strings.Cut(arg, "=")
			switch flag {
			case "-v", "-q", "-race", "-short", "-cover", "-json", "-x":
			case "-run", "-count", "-timeout", "-tags", "-p", "-mod", "-vet", "-k":
				if !inline {
					if len(args) == 0 {
						return nil
					}
					args = args[1:]
				}
			default:
				return nil
			}
			continue
		}
		if !staticTarget(arg) {
			return nil
		}
		if goTool && arg != "." && !strings.HasPrefix(arg, "./") && !strings.HasSuffix(arg, goExtension) {
			return nil
		}
		targets = append(targets, arg)
	}
	if len(targets) == 0 {
		return []string{"."}
	}
	return targets
}

func (c verificationCheck) matchesLanguage(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	switch c.tool {
	case "node --test", nodeCheckTool, "npm test":
		return ext == jsExtension || ext == ".jsx" || ext == ".ts" || ext == ".tsx"
	case "cargo test", "cargo check":
		return ext == ".rs"
	case pytestTool:
		return ext == pythonExtension
	default:
		return ext == goExtension && (c.tool != goBuildTool || !strings.HasSuffix(path, "_test.go"))
	}
}

func (c verificationCheck) covers(path string, root *os.Root) bool {
	if !c.matchesLanguage(path) || !filepath.IsLocal(path) {
		return false
	}
	for _, target := range c.targets {
		base, recursive := strings.CutSuffix(target, "/...")
		base = filepath.Join(c.dir, base)
		if filepath.Clean(path) == base {
			return true
		}
		if c.tool == nodeCheckTool {
			continue
		}
		if strings.EqualFold(filepath.Ext(path), goExtension) && c.tool != "go tool" {
			if !recursive {
				if filepath.Dir(path) == base {
					return true
				}
				continue
			}
			if !sameGoModule(root, base, filepath.Dir(path)) {
				continue
			}
		}
		if rel, err := filepath.Rel(base, path); err == nil && filepath.IsLocal(rel) {
			return true
		}
	}
	return false
}

// A recursive Go package pattern does not descend into other modules. Only
// consult metadata through the live workspace's rooted handle, never the
// harness process's working directory. Standalone evidence is lexical only.
func sameGoModule(root *os.Root, base, dir string) bool {
	if root == nil {
		return true
	}
	for dir != base && dir != "." {
		if _, err := root.Stat(filepath.Join(dir, "go.mod")); !errors.Is(err, os.ErrNotExist) {
			return false
		}
		dir = filepath.Dir(dir)
	}
	return dir == base
}
