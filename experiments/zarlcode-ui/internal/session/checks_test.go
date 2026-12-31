package session_test

import (
	"encoding/json"
	"testing"

	"github.com/zarldev/zarlmono/experiments/zarlcode-ui/internal/session"
)

func TestCheckCommandRecognizesStoredShellInput(t *testing.T) {
	for _, command := range []string{
		"go test ./...", "go vet ./...", "GOWORK=off go -C desktop test ./...",
		"cargo test --lib", "pytest -k 'a or b'", "python3 -m pytest", "npm test -- --watch=false",
	} {
		t.Run(command, func(t *testing.T) {
			input, err := json.Marshal(map[string]string{"command": command})
			if err != nil {
				t.Fatal(err)
			}
			check, ok := (session.Call{Name: "shell", Input: string(input)}).Check()
			if !ok || check.Command != command || check.Status != "running" {
				t.Fatalf("got %v, %t", check, ok)
			}
		})
	}
}

func TestCheckCommandRejectsNonChecksAndAmbiguousShell(t *testing.T) {
	for _, tt := range []struct {
		name, tool, input string
	}{
		{"not shell", "read", `{"command":"go test"}`},
		{"not JSON", "bash", `go test`},
		{"truncated", "bash", `{"command":"go test`},
		{"not string", "bash", `{"command":["go","test"]}`},
		{"invalid background", "bash", `{"command":"go test","background":"true"}`},
		{"description only", "bash", `{"description":"go test","command":"make notes"}`},
		{"echo", "bash", `{"command":"echo 'go test ./...'"}`},
		{"shell test builtin", "bash", `{"command":"test -f file"}`},
		{"wrong verb", "bash", `{"command":"npm run start -- test"}`},
		{"negated", "bash", `{"command":"! go test"}`},
		{"pipeline", "bash", `{"command":"go test | tee log"}`},
		{"masked failure", "bash", `{"command":"go test || true"}`},
		{"sequence", "bash", `{"command":"go test; echo PASS"}`},
		{"asynchronous", "bash", `{"command":"go test &"}`},
		{"wrapper", "bash", `{"command":"bash -c 'go test'"}`},
		{"substitution", "bash", `{"command":"go test \"$(echo ./...)\""}`},
		{"wildcard before go verb", "bash", `{"command":"go -C * test"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			call := session.Call{Name: tt.tool, Input: tt.input, Hint: "go test", Output: "PASS\n[exit 0]", Exit: "exit 0", Done: true}
			if check, ok := call.Check(); ok {
				t.Fatalf("unexpected check: %v", check)
			}
		})
	}
}

func TestCheckStatusUsesOnlyRecordedProcessEvidence(t *testing.T) {
	for _, tt := range []struct {
		name, exit, process, failure, want string
		done, background                   bool
	}{
		{name: "still running", exit: "exit 0", want: "running"},
		{name: "unknown", done: true, want: "exit unknown"},
		{name: "not an exit", done: true, exit: "PASS", want: "exit unknown"},
		{name: "zero exit", done: true, exit: "exit 0", want: "exit 0"},
		{name: "nonzero exit", done: true, exit: "exit 7", want: "exit 7"},
		{name: "timeout", done: true, exit: "timed out", want: "timed out"},
		{name: "tool failure", done: true, failure: "permission denied", exit: "exit 0", want: "tool failed · exit unknown"},
		{name: "requested background", done: true, background: true, exit: "exit 0", want: "background · exit unknown"},
		{name: "managed process", done: true, process: "p-1", exit: "exit 0", want: "background · exit unknown"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			call := session.Call{
				Name: "bash", Input: `{"command":"go test"}`, Done: tt.done, Exit: tt.exit,
				Process: tt.process, Failure: tt.failure, Output: "PASS\n[exit 0]",
			}
			if tt.background {
				call.Input = `{"command":"go test","background":true}`
			}
			if check, ok := call.Check(); !ok || check.Status != tt.want {
				t.Fatalf("got %v, %t; want %q", check, ok, tt.want)
			}
		})
	}
}
