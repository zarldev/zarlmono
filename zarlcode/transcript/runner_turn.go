package transcript

import (
	"fmt"
	"time"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

const defaultAgentName = "agent"

// ConversationStart binds a child to its spawn occurrence, or opens a root
// assistant segment. The submitted prompt belongs to the admission, not the
// provider's (possibly expanded) copy of the prompt.
func ConversationStart(taskID string, depth int, agent, provider, model, prompt, executionID, toolID string) any {
	if depth == 0 {
		return TurnStarted{TurnID: taskID}
	}
	if agent == "" {
		agent = defaultAgentName
	}
	return SubagentStarted{TurnID: taskID, SpawnExecutionID: executionID, SpawnToolID: toolID, AgentName: agent, Provider: provider, Model: model, Prompt: prompt}
}

// ConversationEnd closes only the indicated task. Root completion does not
// imply that children have drained or that the thread can be checkpointed.
func ConversationEnd(taskID string, depth int, reason runner.TerminalReason) any {
	if depth == 0 {
		return TurnFinished{TurnID: taskID}
	}
	status := SubagentCompleted
	switch reason {
	case runner.TerminalError, runner.TerminalMaxIterations:
		status = SubagentFailed
	case runner.TerminalCancelled:
		status = SubagentInterrupted
	}
	return SubagentFinished{TurnID: taskID, Status: status}
}

// TerminalNotice is plain canonical text. Styling belongs to the frontend.
func TerminalNotice(reason runner.TerminalReason, iterations int) string {
	switch reason {
	case runner.TerminalMaxIterations:
		return fmt.Sprintf("⚠ reached the iteration limit (%d) — the turn was cut off before the model finished", iterations)
	case runner.TerminalCancelled:
		return "■ turn cancelled"
	default:
		return ""
	}
}

// SpawnReservation captures a proposed child before the runner supplies its task ID.
func SpawnReservation(executionID, toolID string, parameters map[string]any) SubagentReserved {
	agent, _ := parameters["agent"].(string)
	if agent == "" {
		agent = defaultAgentName
	}
	prompt, _ := parameters["prompt"].(string)
	return SubagentReserved{SpawnExecutionID: executionID, SpawnToolID: toolID, AgentName: agent, Prompt: prompt}
}

// ToolResult records only durable result metadata, never the raw result body.
func ToolResult(executionID, toolID string, duration time.Duration, failed bool, kind tools.Kind, effects []string) ToolFinished {
	var effect string
	if len(effects) != 0 {
		effect = effects[0]
	}
	return ToolFinished{ExecutionID: executionID, ToolID: toolID, Effect: effect, FailureKind: kind.String(), DurationMS: duration.Milliseconds(), Failed: failed}
}
