package session

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/zarldev/zarlmono/zarlcode/transcript"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"mvdan.cc/sh/v3/syntax"
)

// Check is a recognized verification command and its recorded process status.
// A zero exit is not evidence of how many tests ran or what they covered.
type Check struct {
	Command string
	Status  string
}

// Check identifies verification calls from their stored shell arguments alone.
// Only recorded process metadata determines their status; output is not evidence
// of an exit code, even when it contains a shell tool's usual footer.
func (call Call) Check() (Check, bool) {
	if call.Name != "bash" && call.Name != "shell" {
		return Check{}, false
	}
	var args code.BashArgs
	if json.Unmarshal([]byte(call.Input), &args) != nil || !checkCommand(args.Command) {
		return Check{}, false
	}
	return Check{Command: transcript.EscapeToolInputControls(strings.TrimSpace(args.Command)), Status: call.checkStatus(args.Background)}, true
}

func (call Call) checkStatus(background bool) string {
	switch {
	case call.SkipReason != "":
		return "skipped"
	case call.Failure != "":
		return "tool failed · exit unknown"
	case background || call.Process != "":
		return "background · exit unknown"
	case !call.Done:
		return "running"
	case call.Exit == "timed out":
		return call.Exit
	}
	if number, ok := strings.CutPrefix(call.Exit, "exit "); ok {
		if _, err := strconv.Atoi(number); err == nil {
			return call.Exit
		}
	}
	return "exit unknown"
}

// Attribute an exit only to a single direct invocation, not to a wrapper,
// pipeline, redirect, negation or shell compound with an ambiguous exit.
func checkCommand(command string) bool {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) != 1 {
		return false
	}
	stmt := file.Stmts[0]
	if stmt.Negated || stmt.Background || stmt.Coprocess || stmt.Disown || len(stmt.Redirs) != 0 {
		return false
	}
	invocation, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || len(invocation.Args) == 0 {
		return false
	}
	for _, assign := range invocation.Assigns {
		if assign.Index != nil || assign.Array != nil {
			return false
		}
	}
	static := true
	syntax.Walk(invocation, func(node syntax.Node) bool {
		switch node.(type) {
		case *syntax.Lit, *syntax.SglQuoted, *syntax.DblQuoted:
		default:
			if _, isWordPart := node.(syntax.WordPart); isWordPart {
				static = false
			}
		}
		return static
	})
	if !static {
		return false
	}
	args := invocation.Args
	switch args[0].Lit() {
	case "go":
		args = args[1:]
		if len(args) >= 3 && args[0].Lit() == "-C" {
			// A glob here can shift the subcommand position after expansion.
			dir := args[1].Lit()
			if dir == "" || strings.ContainsAny(dir, `*?[~\{`) {
				return false
			}
			args = args[2:]
		}
		return len(args) != 0 && (args[0].Lit() == "test" || args[0].Lit() == "vet")
	case "cargo", "npm":
		return len(args) >= 2 && args[1].Lit() == "test"
	case "pytest":
		return true
	case "python", "python3":
		return len(args) >= 3 && args[1].Lit() == "-m" && args[2].Lit() == "pytest"
	default:
		return false
	}
}
