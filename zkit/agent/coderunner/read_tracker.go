package coderunner

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"sync"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

// readTracker never stores or returns tool results. Only a fresh, authorized
// observation can count toward a loop or establish read-before-write evidence.
type readTracker struct {
	tools.Source
	reads         []tools.ToolName
	ledger        runner.TaskCallLedger
	batchTracking bool
	mu            sync.Mutex
	seen          map[taskscope.ID]map[string]readObservation
}

type readObservation struct {
	digest [sha256.Size]byte
	count  int
}

func newReadTracker(source tools.Source, reads []tools.ToolName, ledger runner.TaskCallLedger) *readTracker {
	return &readTracker{Source: source, reads: slices.Clone(reads), ledger: ledger, seen: make(map[taskscope.ID]map[string]readObservation)}
}

func (s *readTracker) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	result, err := s.Source.Execute(ctx, call)
	if err != nil || result == nil || !result.Success {
		return result, err
	}
	for tool := range s.Tools(ctx) {
		spec := tool.Definition()
		if spec.Name != call.ToolName {
			continue
		}
		switch {
		case spec.ChangesWorkspace():
			if !s.batchTracking {
				s.clear(taskscope.IDFrom(ctx))
			}
		case spec.Manifest.TracksRead() || slices.Contains(s.reads, spec.Name):
			if !s.batchTracking && s.duplicate(ctx, call, result) {
				return tools.Failure(call.ID, tools.Validation("read", fmt.Sprintf("duplicate call: %q returned the same result repeatedly; use the prior observation or narrow the request", call.ToolName))), nil
			}
		default:
			return result, nil
		}
		if s.ledger != nil {
			s.ledger.RecordSuccessfulPureCall(ctx, call.ToolName, call.Arguments)
		}
		break
	}
	return result, nil
}

// Compare fresh output, not just arguments: files and permissions can change
// independently of this task. Never suppress effects, attachments or admissions.
func (s *readTracker) duplicate(ctx context.Context, call tools.ToolCall, result *tools.ToolResult) bool {
	if len(result.Effects) != 0 || len(result.Parts) != 0 || len(result.AdmissionReferences) != 0 {
		return false
	}
	body, err := json.Marshal(result.Data)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(body)
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(tools.CallSignature(call))))
	id := taskscope.IDFrom(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen[id] == nil {
		s.seen[id] = make(map[string]readObservation)
	}
	if _, found := s.seen[id][key]; !found && len(s.seen[id]) >= windowSize*batchLimit {
		clear(s.seen[id])
	}
	entry := s.seen[id][key]
	if entry.digest != digest {
		entry = readObservation{digest: digest}
	}
	entry.count++
	s.seen[id][key] = entry
	return entry.count >= 3
}

func (s *readTracker) clear(id taskscope.ID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.seen, id)
}

func (s *readTracker) ForgetTask(id taskscope.ID) {
	s.clear(id)
	if s.ledger != nil {
		s.ledger.ForgetTask(id)
	}
	if inner, ok := s.Source.(interface{ ForgetTask(taskscope.ID) }); ok {
		inner.ForgetTask(id)
	}
}
