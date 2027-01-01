package engine

import (
	"context"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/agent/tools/program"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

// CompletionEvidence records mutation and verification ordering across tool calls.
type CompletionEvidence struct {
	mu   sync.Mutex
	root *os.Root // borrowed from the live workspace for the duration of this turn

	sequence            uint64
	lastMutation        uint64
	lastVerification    uint64
	verificationPassed  bool
	verificationCommand string
	verified            map[string]bool // one entry per mutated path; reset only by a relevant effect
}

// CompletionEvidenceSnapshot is an immutable view of completion evidence.
type CompletionEvidenceSnapshot struct {
	LastMutation        uint64
	LastVerification    uint64
	VerificationPassed  bool
	VerificationCommand string
	MutatedPaths        []string
	// UnverifiedPaths lists changed code with no subsequent passing check in scope.
	UnverifiedPaths []string
}

// NewCompletionEvidence returns empty completion evidence.
func NewCompletionEvidence() *CompletionEvidence {
	return &CompletionEvidence{verified: make(map[string]bool)}
}

// Record adds the observable effects of one dispatched tool call.
func (e *CompletionEvidence) Record(call tools.ToolCall, result *tools.ToolResult, dispatchErr error) {
	e.record(call, result, dispatchErr, false)
}

func (e *CompletionEvidence) record(call tools.ToolCall, result *tools.ToolResult, dispatchErr error, delegated bool) {
	if e == nil || dispatchErr != nil || result == nil {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	// Program effects are already ordered by nested call sequence. The outer
	// program can succeed after a failed child or fail after a committed edit.
	for _, effect := range result.Effects {
		e.sequence++
		switch effect.Kind {
		case tools.EffectFile:
			if effect.File != nil && (result.Success || call.ToolName == program.ToolName) {
				e.recordMutation(*effect.File)
			}
		case tools.EffectProcess:
			if effect.Process != nil {
				if check, ok := processCheck(call, *effect.Process); ok {
					// A failed check is quoted in the parent's correction. Share the
					// recognized tool, not child-provided arguments or command text.
					if delegated {
						check.command = check.tool
					}
					e.recordCheck(check, result.Success && effect.Process.ExitCode == 0 && !effect.Process.TimedOut)
				}
			}
		}
	}
}

func (e *CompletionEvidence) recordMutation(effect tools.FileEffect) {
	switch effect.Op {
	case tools.FileCreate, tools.FileModify, tools.FileAppend, tools.FileDelete, tools.FileRename:
		e.lastMutation = e.sequence
		for _, path := range []string{effect.Path, effect.FromPath} {
			if path != "" {
				if e.root != nil && filepath.IsAbs(path) {
					if rel, err := filepath.Rel(e.root.Name(), path); err == nil && filepath.IsLocal(rel) {
						path = rel
					}
				}
				e.verified[filepath.ToSlash(filepath.Clean(path))] = false
			}
		}
	}
}

func processCheck(call tools.ToolCall, effect tools.ProcessEffect) (verificationCheck, bool) {
	if effect.Background || effect.AutoBackgrounded {
		return verificationCheck{}, false
	}
	switch call.ToolName {
	case code.ToolNameBash:
		return parseVerification(call.Arguments.String("command", ""))
	case program.ToolName:
		return parseVerification(effect.Command)
	default:
		return verificationCheck{}, false
	}
}

func (e *CompletionEvidence) recordCheck(check verificationCheck, passed bool) {
	e.lastVerification = e.sequence
	e.verificationPassed = passed
	e.verificationCommand = check.command
	for path := range e.verified {
		if check.covers(path, e.root) {
			e.verified[path] = passed
		}
	}
}

// Snapshot returns the current completion evidence.
func (e *CompletionEvidence) Snapshot() CompletionEvidenceSnapshot {
	if e == nil {
		return CompletionEvidenceSnapshot{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	paths := slices.Sorted(maps.Keys(e.verified))
	var pending []string
	for _, path := range paths {
		if !e.verified[path] && verifiableCode(path) {
			pending = append(pending, path)
		}
	}
	return CompletionEvidenceSnapshot{
		LastMutation:        e.lastMutation,
		LastVerification:    e.lastVerification,
		VerificationPassed:  e.verificationPassed,
		VerificationCommand: e.verificationCommand,
		MutatedPaths:        paths,
		UnverifiedPaths:     pending,
	}
}

func verifiableCode(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case goExtension, ".c", ".cc", ".cpp", ".h", ".hpp", ".java", jsExtension, ".jsx", pythonExtension, ".rs", ".ts", ".tsx":
		return true
	}
	return false
}

type evidenceSource struct {
	inner    tools.Source
	evidence *CompletionEvidence
}

// WithCompletionEvidence wraps a source and records its dispatched tool effects.
func WithCompletionEvidence(inner tools.Source, evidence *CompletionEvidence) tools.Source {
	return &evidenceSource{inner: inner, evidence: evidence}
}

func (s *evidenceSource) Tools(ctx context.Context) iter.Seq[tools.Tool] {
	return s.inner.Tools(ctx)
}

func (s *evidenceSource) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	result, err := s.inner.Execute(ctx, call)
	s.evidence.record(call, result, err, taskscope.DepthFrom(ctx) > 0)
	return result, err
}

func (s *evidenceSource) ForgetTask(id taskscope.ID) {
	if forgetter, ok := s.inner.(interface{ ForgetTask(taskscope.ID) }); ok {
		forgetter.ForgetTask(id)
	}
}
