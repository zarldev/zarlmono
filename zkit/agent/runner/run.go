package runner

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/zarldev/zarlmono/zkit/agent/compact"
	"github.com/zarldev/zarlmono/zkit/agent/inference"
	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/llm/repair"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

// Run executes a task to completion or terminal condition. The loop is:
//
//  1. Plant the current depth on ctx so spawn-agent can read it.
//  2. Yield to ConversationLock if active.
//  3. Drain the Steerer for any queued user-side messages.
//  4. Build messages: [system?, ...spec.Context, user prompt + accumulated tool results].
//  5. Stream Provider.Complete; publish chunks as LLM events.
//  6. Extract structured tool calls; fall back to ParseFromText if none.
//  7. Dispatch each call through the tool registry. Append results
//     to the message history.
//  8. Terminate when the model emits no more tool calls, when ctx
//     is cancelled, on max iterations, or on a provider error.
//
// The runner is safe to reuse across concurrent Runs — internal state
// (provider, registries) is read-only during a run; per-task state
// (message history, accumulated state) is local to this method.
func (r *Runner) Run(ctx context.Context, spec TaskSpec) TaskResult {
	start := time.Now()

	// Validate + normalise spec. Every terminal condition — including
	// invalid input and setup failure — is encoded in the returned
	// TaskResult (Reason + Err); Run has no separate error channel, so a
	// consumer reads one place and the harness needs no precedence rules.
	if spec.ID == "" {
		spec.ID = taskscope.ID(uuid.NewString())
	}
	if !r.claimTaskID(spec.ID) {
		r.publishSetupFailed(ctx, spec, start, ErrTaskIDActive)
		return TaskResult{ID: spec.ID, Reason: TerminalError, Err: ErrTaskIDActive}
	}
	defer r.releaseTaskID(spec.ID)
	if spec.MaxIterations < 0 {
		// Publish the paired Started/Ended bookend like every other terminal
		// path — a consumer that reacts only to the event stream (zarlcode's
		// conversation wrapper discards TaskResult.Err) must not see the turn
		// vanish silently. publishSetupFailed reads spec, not planted ctx.
		r.publishSetupFailed(ctx, spec, start, ErrInvalidIterations)
		return TaskResult{ID: spec.ID, Reason: TerminalError, Err: ErrInvalidIterations}
	}

	// Plant the current depth on ctx so spawn-agent (or other tools
	// that grow into the same need) can read it without a back-channel.
	// TaskID is planted alongside so wrappers (MemoSource, budget
	// enforcers) can bucket per-task state.
	ctx = taskscope.WithDepth(ctx, spec.Depth)
	ctx = taskscope.WithID(ctx, spec.ID)
	defer r.forgetTask(spec.ID)

	maxIter := cmp.Or(spec.MaxIterations, r.maxIterations)

	// Initial messages: optional system prompt + spec.Context + user prompt.
	initialPreparationStart := time.Now()
	messages, err := r.initialMessages(ctx, spec)
	initialPreparationDuration := time.Since(initialPreparationStart)
	if err != nil {
		r.publishSetupFailed(ctx, spec, start, err)
		return TaskResult{ID: spec.ID, Reason: TerminalError, Err: err, Duration: time.Since(start),
			Timing: TaskTiming{RequestPreparationDuration: initialPreparationDuration}}
	}

	r.publishConversationStarted(ctx, spec)

	// All mutable per-run state — history, usage accounting, recovery
	// budgets, request policy — lives on one taskRun value (see
	// taskrun.go); the terminal exits and the stream-error ladder are its
	// methods, so the loop body stays the only writer.
	t := &taskRun{
		r:        r,
		spec:     spec,
		start:    start,
		maxIter:  maxIter,
		messages: messages,
		thinking: spec.Thinking,
		timing:   TaskTiming{RequestPreparationDuration: initialPreparationDuration},
	}
	t.historyOffset = len(messages)
	if spec.Prompt != "" || len(spec.Attachments) != 0 {
		t.historyOffset--
	}
	if r.historySink != nil && spec.Depth == 0 {
		t.historyOverrides = make(map[int]ReplayMessage)
	}
iterations:
	for iter := range maxIter {
		t.iter = iter
		if err := context.Cause(ctx); err != nil {
			return t.cancelled(ctx, fmt.Errorf("%w: %w", ErrCancelled, err))
		}
		// Yield to real-time conversation if applicable. The lock
		// uses sync.Cond + context.AfterFunc; no polling, immediate
		// resume on Release.
		if r.convLock != nil {
			if err := r.convLock.Wait(ctx); err != nil {
				return t.cancelled(ctx, fmt.Errorf("%w: %w", ErrCancelled, err))
			}
		}

		// Steerer hook: drain any user messages queued by an
		// interactive harness between iterations and inject them
		// into history before shaping the next request. AppendSeq
		// goes straight from the iter.Seq into the message slice
		// without an intermediate buffer; the post-append slice
		// suffix is what we publish.
		t.drainSteered(ctx)

		// Mode/control changes can join children. Apply them before taking ready
		// observations so their outcomes enter this same captured request.
		controlStart := time.Now()
		controlErr := t.refreshPrompt(ctx)
		controlDuration := time.Since(controlStart)
		t.timing.RequestPreparationDuration += controlDuration
		if controlErr != nil {
			return t.errored(ctx, controlErr)
		}
		if err := context.Cause(ctx); err != nil {
			return t.cancelled(ctx, err)
		}
		if err := t.admitReady(ctx); err != nil {
			return t.errored(ctx, err)
		}

		// Finalize-warn hook: when remaining iterations drop into the
		// configured threshold window, inject a one-shot "wrap up"
		// user message so the model has explicit warning that the cap
		// is close. Ordered between steerer (user-side priority wins)
		// and compactor (compaction sees the augmented history).
		// Sits inside the loop body so a Run that aborts early (via
		// ctx cancel or stream error) before reaching the threshold
		// never injects.
		finalizeNudge := t.finalizeNudge(ctx)

		// Auto-compaction policy: skips iter 0, applies the token-pressure
		// force-path + Prober gate, and trims history when warranted. A
		// non-nil error is the terminal ErrCompact failure. See autocompact.go.
		if cerr := t.maybeCompact(ctx); cerr != nil {
			return t.errored(ctx, cerr)
		}

		preparationStart := time.Now()
		req, err := t.prepareRequest(ctx, finalizeNudge)
		preparationDuration := time.Since(preparationStart)
		t.timing.RequestPreparationDuration += preparationDuration
		preparationDuration += controlDuration
		if err != nil {
			return t.errored(ctx, err)
		}
		if iter == 0 {
			preparationDuration += initialPreparationDuration
		}
		// Per-iteration ctx so we can bail cleanly on
		// iterationTimeout / streamIdleTimeout without killing the
		// outer Run ctx (the caller may want to keep going on the
		// next iteration). When both timeouts are 0, this is just
		// ctx — no-op wrapper.
		iterCtx, cancelIter := iterationContext(ctx, r.timeouts.iteration)
		streamCtx, cancelStream := context.WithCancelCause(iterCtx)
		var sr streamResult
		call := inference.Call{Operation: inference.OperationRunner, Provider: r.providerName, Model: r.modelName}
		if r.rateCard != nil {
			call.RateCard = new(r.rateCard.Clone())
		}
		admissionErr := r.inference.Invoke(streamCtx, call, r.client, req, func(stream llm.CompletionStream) {
			t.attempt++
			stream = withStreamIdle(cancelStream, r.timeouts.streamIdle, stream)
			// Drain synchronously; the idle wrapper joins its watchdog on return.
			sr = t.drainStream(ctx, streamCtx, cancelStream, stream)
			sr.rateCard = call.RateCard
		})
		cancelIter()
		if admissionErr != nil {
			return t.errored(ctx, admissionErr)
		}
		toolCalls := sr.toolCalls
		toolCallOrder := sr.toolCallOrder
		streamErr := sr.err
		// t.lastUsage tracks the most recent usage across the whole Run
		// (the next iteration's token-pressure compaction reads it), so
		// only update it when this stream actually carried usage —
		// otherwise retain the prior iteration's value. iterUsage is this
		// iteration's contribution (nil when the provider omitted usage),
		// folded into totalUsage exactly once below.
		iterUsage := sr.usage
		if iterUsage != nil {
			t.lastUsage = iterUsage
		}
		// Consumption belongs to the attempt, including failed or retried streams.
		t.totalUsage = addUsage(t.totalUsage, iterUsage)
		t.settleAttempt(streamCtx, sr)

		if streamErr != nil {
			outputs, captureErr := t.recordUndispatchedCalls(ctx, toolCalls, toolCallOrder, streamErr)
			captureErr = errors.Join(captureErr, t.recordInterruptedHistory(ctx, sr, outputs))
			if captureErr != nil {
				return t.errored(ctx, errors.Join(streamErr, captureErr))
			}
			if terminal := t.recoverStreamErr(ctx, streamErr, sr.accepted); terminal != nil {
				return *terminal
			}
			continue // retry — recovery may have appended a corrective turn
		}
		// Stream succeeded — clear the soft-recovery budgets so a later
		// failure in the same task gets the full retry/recovery allowance
		// (a stream that produced output means the gateway is healthy and
		// the model isn't wedged in reasoning).
		t.resetStreamRecovery()

		assistantContent := strings.TrimSpace(sr.content)

		// Native output has provider-defined replay order. A call inferred
		// from visible text has no position in that order and would make
		// the completed turn impossible to checkpoint.
		clean := assistantContent
		if len(toolCalls) == 0 && sr.contentOutputIndex == nil && len(sr.continuationItems) == 0 && clean != "" {
			toolCallOrder, clean = appendTextToolCalls(clean, toolCalls, toolCallOrder)
		}
		// Keep dispatch/audit input separate from repaired provider context.
		rawToolCalls := make(map[string]llm.ToolCall, len(toolCalls))
		for id, call := range toolCalls {
			rawToolCalls[id] = call.Clone()
		}
		repairHistoryToolArgs(toolCalls)
		t.finalContent = clean

		// Append the assistant message (text + tool calls) to history.
		// Content and ReasoningContent stay disjoint — providers route
		// reasoning to the out-of-band Thinking channel and the runner
		// stores it under ReasoningContent so per-provider history
		// serializers (Inline / Field / Strip) can reshape it for the
		// next request without re-parsing the visible body.
		// Retain streamed bytes: trimming here contradicts native text blocks
		// retained in ContinuationItems. Presentation/quality checks use clean.
		assistantMsg := llm.Message{
			Role:               llm.RoleAssistant,
			Content:            sr.content,
			ContentOutputIndex: sr.contentOutputIndex,
			ReasoningContent:   sr.thinking,
			ContinuationItems:  sr.continuationItems,
		}
		if len(toolCallOrder) > 0 {
			assistantMsg.ToolCalls = make([]llm.ToolCall, 0, len(toolCallOrder))
			for _, id := range toolCallOrder {
				assistantMsg.ToolCalls = append(assistantMsg.ToolCalls, *toolCalls[id])
			}
		}
		t.messages = append(t.messages, assistantMsg)
		if r.historySink != nil && spec.Depth == 0 {
			record := ReplayMessage{Message: assistantMsg.Clone()}
			for _, id := range toolCallOrder {
				record.RawToolCalls = append(record.RawToolCalls, rawToolCalls[id].Clone())
			}
			t.historyOverrides[len(t.messages)-1] = record
		}

		if len(toolCalls) == 0 {
			if result, done := t.completeNoToolTurn(ctx, clean, iterUsage, preparationDuration); done {
				return result
			}
			continue iterations
		}

		// Dispatch tool calls. Registry tools may run in parallel up to
		// r.toolConcurrency, but their results are reassembled in the
		// original toolCallOrder so the LLM sees tool messages in the
		// order it emitted them.
		// Establish the initiating observation before nested outcomes can append.
		if err := t.flushHistory(ctx); err != nil {
			return t.errored(ctx, err)
		}
		dispatchStart := time.Now()
		t.singleCall = len(toolCallOrder) == 1
		dispatched := t.dispatchBatch(ctx, rawToolCalls, toolCallOrder)
		dispatchDuration := time.Since(dispatchStart)
		t.timing.ToolDispatchDuration += dispatchDuration
		var captureErr error
		var admissionReferences []tools.AdmissionReference
		for _, id := range toolCallOrder {
			tc := toolCalls[id]
			d := dispatched[id]
			if errors.Is(d.err, ErrToolHistory) || errors.Is(d.err, ErrReplayHistory) {
				captureErr = errors.Join(captureErr, d.err)
			}
			// Completion-gate bookkeeping: a successful mutating tool call
			// is the "real work happened" signal. Gated on completionGate
			// being installed so the spec lookup is skipped entirely on the
			// default path.
			if r.completionGate != nil && d.rawResult != nil && r.toolMutates(ctx, tc.Function.Name, d.rawResult) {
				t.st.mutatingCalls++
			}
			text, retained := r.inputResultText(d.result, tc.Function.Name)
			if r.toolOutputSink != nil {
				success, terminalError, kind := classifyToolOutput(d.result)
				out := ToolOutput{
					ExecutionID: d.executionID,
					TaskID:      string(spec.ID), Attempt: t.attempt, Dispatched: new(d.dispatched),
					Parts:      resultParts(d.rawResult),
					ToolCallID: tc.ID,
					ToolName:   tc.Function.Name,
					Args:       rawToolCalls[id].Function.Arguments,
					Parameters: tools.CloneParameters(d.parameters),
					Output:     rawToolResultText(d.rawResult),
					Success:    success,
					Error:      terminalError,
					Kind:       kind,
					Effects:    resultEffects(d.rawResult),
				}
				var err error
				text, err = recordModelResult(ctx, r.toolOutputSink, out, text, retained, d.result)
				if err != nil {
					captureErr = errors.Join(captureErr, fmt.Errorf("%w: %w", ErrToolHistory, err))
				}
			}
			// Keep display annotations visible even if the payload was shortened
			// or replaced with a recovery preview.
			text = appendDisplayAnnotations(text, d.result)
			message := llm.Message{
				Role:       llm.RoleTool,
				Content:    text,
				ToolCallID: tc.ID,
			}
			if d.result != nil && d.result.Success {
				message.Parts = d.result.Parts
			}
			// Retain an owned snapshot; attachment bytes never enter text truncation.
			t.messages = append(t.messages, message.Clone())
			t.recordToolHistory(message, d, tc, rawToolCalls[id].Function.Arguments)
			if retained && d.result != nil {
				admissionReferences = append(admissionReferences, d.result.AdmissionReferences...)
			}
		}
		t.totalToolCalls += len(toolCallOrder)
		if captureErr != nil {
			return t.errored(ctx, captureErr)
		}
		if err := t.admitInputs(ctx, admissionReferences, nil); err != nil {
			return t.errored(ctx, err)
		}
		// Persist progress after dispatch so a SIGKILL on the outer
		// ctx during the *next* iteration's LLM call still leaves a
		// row reflecting "we got to iter N with M tool calls" — the
		// information needed to distinguish "agent never started" from
		// "agent worked hard, just ran out of time".
		if r.progressUpdater != nil {
			r.progressUpdater(ctx, iter+1, t.totalToolCalls)
		}
		// Usage=occupancy, Delta=this iteration's own usage — see
		// IterationCompleted. The compaction gate (compact.PressureGated)
		// reads occupancy, which never goes nil mid-Run even when this
		// turn's provider dropped usage.
		r.publishIterationCompleted(ctx, spec, iter, iterUsage, t.lastUsage, t.messages, t.toolSurface, preparationDuration, dispatchDuration)
		if uo, ok := r.compactor.(compact.UsageObserver); ok {
			uo.ObserveUsage(t.lastUsage)
		}
		if err := t.settleBatch(ctx); err != nil {
			return t.errored(ctx, err)
		}
	}

	// Loop exited without terminal condition.
	return t.maxedOut(ctx)
}

// Release per-task state on every exit, including setup failure and cancellation.
func (r *Runner) forgetTask(id taskscope.ID) {
	if r.batchGuard != nil {
		defer r.batchGuard.ForgetTask(id)
	}
	if tf, ok := r.tools.(interface{ ForgetTask(taskscope.ID) }); ok {
		tf.ForgetTask(id)
	}
}

// upstreamToolCallJSONRecoveryMessage is the corrective user turn injected
// when the upstream LLM server rejects the model's tool-call arguments as
// malformed JSON before any chunk reaches our dispatch-side repair. It
// gives the model one targeted chance to re-emit with valid escaping.
// thinkingBudgetRecoveryMessage is the corrective user turn injected when
// an iteration is cut for running past the thinking-only budget — minutes
// of reasoning with nothing to show. It forces the model out of the
// reasoning loop and onto a concrete next action.
const thinkingBudgetRecoveryMessage = "Your previous turn spent its entire thinking budget without producing any answer or tool call. " +
	"Take a concrete action permitted by the current workflow, or give your final answer if you have enough evidence. " +
	"Do not open another long chain of thought — commit to a step with what you already know."

const upstreamToolCallJSONRecoveryMessage = "Your previous response was rejected by the LLM server because the tool-call arguments JSON was malformed " +
	"(common cause: literal newlines or unescaped quotes inside a string value). " +
	"Re-emit the same tool call with valid JSON: escape newlines as \\n, escape quotes as \\\", " +
	"and keep multi-line code strings on a single JSON line. Try again now."

// repairHistoryToolArgs keeps malformed JSON out of the next request when
// repair succeeds. Leave valid arguments intact: decoding into any and then
// re-encoding can round numbers and invalidate signed provider continuations.
func repairHistoryToolArgs(toolCalls map[string]*llm.ToolCall) {
	for _, tc := range toolCalls {
		raw := []byte(tc.Function.Arguments)
		if len(raw) == 0 || json.Valid(raw) {
			continue
		}
		var repaired json.RawMessage
		if err := repair.Unmarshal(raw, &repaired); err == nil {
			tc.Function.Arguments = string(repaired)
		}
	}
}

// appendTextToolCalls is the no-structured-calls fallback: when the model
// wrote its tool calls as text rather than structured tool_call objects,
// ParseFromText extracts them. Parsed calls are added to the toolCalls map
// and appended to order; the returned order and the remaining non-tool text
// (the visible content with the tool syntax stripped) replace the caller's
// locals. When nothing parses, order and clean come back unchanged.
func appendTextToolCalls(clean string, toolCalls map[string]*llm.ToolCall, order []string) ([]string, string) {
	fallback, remaining := tools.ParseFromText(clean)
	if len(fallback) == 0 {
		return order, clean
	}
	for _, fc := range fallback {
		id := uuid.NewString()
		argBytes, _ := json.Marshal(fc.Arguments)
		toolCalls[id] = &llm.ToolCall{
			ID:   id,
			Type: "function",
			Function: llm.ToolCallFunction{
				Name:      string(fc.Name),
				Arguments: string(argBytes),
			},
		}
		order = append(order, id)
	}
	return order, remaining
}

// addUsage folds add into base and returns the new accumulator.
// The returned *llm.Usage is always a fresh allocation — the input
// pointers are never mutated — so a chunk pointer reuse on the
// provider side can't mutate prior totals retroactively. Either
// argument may be nil — nil means "no contribution" rather than
// "zero contribution" (the latter would still imply a successful
// usage-bearing iteration). When add is nil, base itself is returned
// untouched (no allocation); when base is nil, add is copied.
func addUsage(base, add *llm.Usage) *llm.Usage {
	if add == nil {
		return base
	}
	if base == nil {
		copied := *add
		return &copied
	}
	acc := *base
	acc.PromptTokens += add.PromptTokens
	acc.CompletionTokens += add.CompletionTokens
	acc.TotalTokens += add.TotalTokens
	acc.CachedTokens += add.CachedTokens
	acc.CacheCreationTokens += add.CacheCreationTokens
	acc.CacheCreation5mTokens += add.CacheCreation5mTokens
	acc.CacheCreation1hTokens += add.CacheCreation1hTokens
	acc.ReasoningTokensReported = base.ReasoningTokensReported && add.ReasoningTokensReported
	if acc.ReasoningTokensReported {
		acc.ReasoningTokens += add.ReasoningTokens
	} else {
		acc.ReasoningTokens = 0
	}
	return &acc
}

// systemPromptFrom returns the content of the leading system message,
// or "" when there is none. The system message is preserved at index 0
// of the live history across every compaction engine (Summary/Executive
// carry the leading slice verbatim, Tiered pins head=1, Structural never
// trims a system role), so reading messages[0] at a terminal site
// recovers the exact prompt the run used without threading it through
// every builder signature.
func systemPromptFrom(messages []llm.Message) string {
	if len(messages) > 0 && messages[0].Role == llm.RoleSystem {
		return messages[0].Content
	}
	return ""
}

// stripSystem returns messages without any leading system message.
// REPL callers re-apply the system prompt each turn from the
// PromptSource, so persisting it would double it up; everything
// else (user / assistant / tool) is what carries the conversation
// forward. Clones so the caller's slice is independent of the
// runner's internal history.
func stripSystem(msgs []llm.Message) []llm.Message {
	if len(msgs) > 0 && msgs[0].Role == llm.RoleSystem {
		return slices.Clone(msgs[1:])
	}
	return slices.Clone(msgs)
}

// initialMessages assembles the message history a fresh task starts
// with: optional system prompt + spec.Context + user prompt. The
// system prompt comes from the installed PromptSource (nil = no
// system message).
func (r *Runner) initialMessages(ctx context.Context, spec TaskSpec) ([]llm.Message, error) {
	var msgs []llm.Message

	if r.cataloguePrompt != nil {
		// Reserve a stable history slot. The first iteration renders it after admission.
		msgs = append(msgs, llm.Message{Role: llm.RoleSystem})
	} else if r.prompt != nil {
		system, err := r.prompt.System(ctx, spec.PromptVars)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrPromptRender, err)
		}
		if system != "" || r.iterationPrompt {
			msgs = append(msgs, llm.Message{Role: llm.RoleSystem, Content: system})
		}
	}

	msgs = append(msgs, spec.Context...)

	if spec.Prompt != "" || len(spec.Attachments) > 0 {
		msg := llm.Message{Role: llm.RoleUser, Content: spec.Prompt}
		if len(spec.Attachments) > 0 {
			msg.Parts = make([]llm.ContentPart, 0, 1+len(spec.Attachments))
			if spec.Prompt != "" {
				msg.Parts = append(msg.Parts, llm.TextPart(spec.Prompt))
			}
			msg.Parts = append(msg.Parts, spec.Attachments...)
		}
		msgs = append(msgs, msg)
	}
	return msgs, nil
}

// Never replace a recovery page with another handle or count a preview as
// delivery of a completion admission.
func recordModelResult(ctx context.Context, sink ToolOutputSink, out ToolOutput, text string, retained bool, result *tools.ToolResult) (string, error) {
	if model, ok := sink.(ModelOutputSink); ok && retained && result != nil && len(result.AdmissionReferences) == 0 && result.Metadata["recovery_read"] != true {
		return model.RecordModelOutput(ctx, out, text)
	}
	return text, sink.Record(ctx, out)
}

// rawToolResultText preserves complete result data for audit storage, without
// the provider-context serialization cap or failure-data omission.
func rawToolResultText(result *tools.ToolResult) string {
	if result == nil || result.Data == nil {
		return ""
	}
	var data string
	switch v := result.Data.(type) {
	case string:
		data = v
	default:
		b, err := json.Marshal(v)
		if err != nil {
			data = fmt.Sprint(v)
		} else {
			data = string(b)
		}
	}
	return data
}

func fullToolResultText(result *tools.ToolResult) string {
	if result == nil {
		return ""
	}
	if !result.Success {
		if result.Error != "" {
			return "ERROR: " + result.Error + toolErrorHint(result.Err)
		}
		return "ERROR: tool reported failure"
	}
	if result.Data == nil {
		return "ok"
	}
	return formatToolData(result.Data)
}

func toolErrorHint(err *tools.Error) string {
	if err == nil {
		return ""
	}
	switch err.Kind {
	case tools.Kinds.VALIDATION:
		return " | check the tool schema and fix the argument"
	case tools.Kinds.PERMISSION:
		return " | try a non-mutating tool or ask for access"
	case tools.Kinds.TRANSIENT:
		return " | retry once or verify state"
	case tools.Kinds.BUDGET:
		return " | reduce scope, avoid deep reads, or delegate via agent_spawn"
	case tools.Kinds.FATAL:
		return " | cannot recover — stop retrying and explain the issue"
	case tools.Kinds.STALE:
		return " | perform a fresh read of the target area, then retry with fresh hashes"
	default:
		return ""
	}
}

// appendDisplayAnnotations leaves the payload and any recovery record intact.
func appendDisplayAnnotations(body string, result *tools.ToolResult) string {
	if result == nil || !result.Success || len(result.DisplayAnnotations) == 0 {
		return body
	}
	annotation := DefaultTruncator{}.Truncate(strings.Join(result.DisplayAnnotations, "\n"), "")
	if body == "" {
		return annotation
	}
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return body + "\n" + annotation
}

// formatToolData renders a tool result's structured Data as text: a
// string verbatim, a fmt.Stringer via String() (typed results like grep's
// GrepResult supply their model-facing text this way; the structured
// value still rides the event), anything else as capped JSON. Shared by
// the message text (toolResultText, which truncates on top) and the
// ToolCompleted event's FormattedResult so the two can't diverge — and a
// nested map renders as JSON rather than fmt.Sprint's Go syntax.
func formatToolData(data any) string {
	switch v := data.(type) {
	case nil:
		return ""
	case string:
		return v
	case fmt.Stringer:
		return v.String()
	default:
		return marshalCapped(v)
	}
}

// marshalCappedLimit is the byte ceiling on JSON-encoded tool result
// payloads BEFORE the Truncator's own trim. A 4 MiB cap covers
// realistic non-string tool returns (large list_files trees, full
// search result sets) and is far above the Truncator's default 50
// KiB tail-trim — Truncator gets a bounded input to slice down to
// the conversation limit. Earlier shape did json.Marshal(v) which
// allocates the whole tree before any trimming; a runaway tool that
// returned a 500 MB nested struct would force a 500 MB allocation
// before the runner could shrink it. The new path streams the
// encoder into a [cappedWriter] and stops the moment we cross the
// cap — bounded parent allocation regardless of result shape.
const marshalCappedLimit = 4 * 1024 * 1024

// marshalCapped renders v as JSON, capped at [marshalCappedLimit].
// On encode error, falls back to fmt.Sprint (which the truncator
// will tail-trim anyway).
func marshalCapped(v any) string {
	w := &cappedBytesWriter{limit: marshalCappedLimit}
	enc := json.NewEncoder(w)
	if err := enc.Encode(v); err != nil && !errors.Is(err, errCapReached) {
		// Unexpected encode failure (not a cap hit) — fall back to
		// Sprintf. cappedBytesWriter swallows everything past the
		// cap so the Sprintf isn't itself a memory hazard for
		// well-behaved values.
		return fmt.Sprint(v)
	}
	s := w.string()
	// json.Encoder.Encode appends a trailing newline; the Truncator
	// is line-aware and a stray empty trailing line is just noise.
	return strings.TrimRight(s, "\n")
}

// errCapReached is returned by [cappedBytesWriter.Write] once the
// cap has been hit. json.Encoder propagates the error up to the
// caller; we recognise it as the cap signal and treat the partial
// buffer as the result.
var errCapReached = errors.New("runner: marshal cap reached")

// cappedBytesWriter is an io.Writer that buffers up to limit bytes
// and returns [errCapReached] once full. Subsequent writes are
// dropped — the encoder will see the error and unwind, but the
// caller has the partial bytes available via [string].
type cappedBytesWriter struct {
	buf   []byte
	limit int // max bytes buffered; named limit, not cap, to avoid shadowing the builtin
}

func (w *cappedBytesWriter) Write(p []byte) (int, error) {
	remaining := w.limit - len(w.buf)
	if remaining <= 0 {
		return len(p), errCapReached
	}
	if len(p) <= remaining {
		w.buf = append(w.buf, p...)
		return len(p), nil
	}
	w.buf = append(w.buf, p[:remaining]...)
	return len(p), errCapReached
}

func (r *Runner) claimTaskID(id taskscope.ID) bool {
	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	if _, exists := r.activeIDs[id]; exists {
		return false
	}
	r.activeIDs[id] = struct{}{}
	return true
}

func (r *Runner) releaseTaskID(id taskscope.ID) {
	r.activeMu.Lock()
	delete(r.activeIDs, id)
	r.activeMu.Unlock()
}

func (w *cappedBytesWriter) string() string { return string(w.buf) }
