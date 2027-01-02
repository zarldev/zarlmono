package program

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
	"golang.org/x/sync/errgroup"

	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
)

const (
	builtinCall      = "call"
	builtinCallMany  = "call_many"
	builtinEmit      = "emit"
	builtinResultGet = "result_get"
	argOffset        = "offset"
)

type nestedCall struct {
	Name     tools.ToolName
	Args     tools.ToolParameters
	Sequence int
	Batch    bool
}

type nestedResult struct {
	OK                  bool                       `json:"ok"`
	Name                tools.ToolName             `json:"name,omitempty"`
	Args                tools.ToolParameters       `json:"args,omitempty"`
	Sequence            int                        `json:"sequence,omitempty"`
	Data                any                        `json:"data"`
	Error               string                     `json:"error"`
	AdmissionReferences []tools.AdmissionReference `json:"-"`
	displayAnnotations  []string
}

type trackedContainer struct {
	Original   []byte
	References []tools.AdmissionReference
}

type runner struct {
	ctx     context.Context
	cancel  context.CancelFunc
	source  *Source
	callID  tools.ToolCallID
	started time.Time
	nextSeq int
	thread  *starlark.Thread

	trackedDicts map[*starlark.Dict]trackedContainer
	trackedLists map[*starlark.List]trackedContainer
	// Collected on the interpreter goroutine after nested calls have joined.
	displayAnnotations []string

	// Only the interpreter records the outer failure; nested workers publish
	// their own diagnoses and update the counters under mu.
	failure tools.ProgramFailure

	mu               sync.Mutex
	toolCalls        int
	attemptedCalls   int
	returnedCalls    int
	parallelBatches  int
	emitted          bool
	output           any
	outputReferences []tools.AdmissionReference
	scriptErr        *tools.Error
	effects          map[int][]tools.Effect
	edited           bool
	recoveryRead     bool
}

func newRunner(ctx context.Context, source *Source, callID tools.ToolCallID, started time.Time) *runner {
	ctx, cancel := context.WithTimeout(ctx, source.limits.Timeout)
	return &runner{
		ctx: ctx, cancel: cancel, source: source, callID: callID, started: started,
		trackedDicts: make(map[*starlark.Dict]trackedContainer),
		trackedLists: make(map[*starlark.List]trackedContainer),
	}
}

func (r *runner) run(args Args) (any, []tools.AdmissionReference, Stats, *tools.Error) {
	defer r.cancel()
	if args.Calls != nil {
		return r.runBatch(args.Calls)
	}
	script := args.Script
	if len(script) > r.source.limits.MaxScriptBytes {
		r.failure = tools.ProgramFailure{Stage: tools.ProgramFailureStages.PARSE, LimitBytes: r.source.limits.MaxScriptBytes}
		return nil, nil, r.stats(), tools.Budget(op, fmt.Sprintf("script exceeds %d bytes", r.source.limits.MaxScriptBytes))
	}
	thread := &starlark.Thread{Name: "program", Load: func(*starlark.Thread, string) (starlark.StringDict, error) {
		return nil, errors.New("load/import is disabled")
	}}
	thread.SetMaxExecutionSteps(r.source.limits.MaxExecutionSteps)
	r.thread = thread
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case <-r.ctx.Done():
			thread.Cancel(r.ctx.Err().Error())
		case <-done:
		}
	}()
	predeclared := starlark.StringDict{
		builtinCall:     r.newBuiltin(builtinCall, tools.ProgramFailureStages.CALLVALIDATION, r.callBuiltin),
		builtinCallMany: r.newBuiltin(builtinCallMany, tools.ProgramFailureStages.CALLVALIDATION, r.callManyBuiltin),
		builtinEmit:     r.newBuiltin(builtinEmit, tools.ProgramFailureStages.EMIT, r.emitBuiltin),
	}
	predeclared["true"] = starlark.True
	predeclared["false"] = starlark.False
	predeclared[builtinResultGet] = r.newBuiltin(builtinResultGet, tools.ProgramFailureStages.CALLVALIDATION, r.resultGetBuiltin)
	if r.source.manifest.Enabled(code.ToolNameBash) {
		predeclared["bash"] = r.newBuiltin("bash", tools.ProgramFailureStages.CALLVALIDATION, r.bashBuiltin)
	}
	_, err := starlark.ExecFileOptions(&syntax.FileOptions{TopLevelControl: true}, thread, "program.star", script, predeclared)
	close(done)
	<-exited
	if err != nil {
		if r.ctx.Err() != nil {
			return nil, nil, r.stats(), contextError(r.ctx.Err())
		}
		if errObj := r.takeScriptError(); errObj != nil {
			return nil, nil, r.stats(), errObj
		}
		message := err.Error()
		switch {
		case strings.Contains(message, "cannot reassign global"):
			message += "; use a fresh variable or move reassignment inside a function"
		case strings.Contains(message, "undefined: isinstance"):
			message += `; use type(x) == "dict" (or "list", "string", "int")`
		}
		return nil, nil, r.stats(), tools.Validation(op, message)
	}
	if r.ctx.Err() != nil {
		return nil, nil, r.stats(), contextError(r.ctx.Err())
	}
	r.mu.Lock()
	emitted, output := r.emitted, r.output
	references := append([]tools.AdmissionReference(nil), r.outputReferences...)
	r.mu.Unlock()
	if !emitted {
		r.failure = tools.ProgramFailure{Stage: tools.ProgramFailureStages.EMIT, LimitBytes: r.source.limits.MaxOutputBytes}
		return nil, nil, r.stats(), tools.Validation(op, "script did not emit a result")
	}
	return output, references, r.stats(), nil
}

func (r *runner) stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	steps := uint64(0)
	if r.thread != nil {
		steps = r.thread.ExecutionSteps()
	}
	return Stats{ToolCalls: r.toolCalls, ParallelBatches: r.parallelBatches, ExecutionSteps: steps, Duration: time.Since(r.started)}
}

func (r *runner) takeScriptError() *tools.Error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.scriptErr
}

func (r *runner) setScriptError(errObj *tools.Error) *tools.Error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.scriptErr = errObj
	return errObj
}

func (r *runner) reserveSequence() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	seq := r.nextSeq
	r.nextSeq++
	return seq
}

func (r *runner) reserveSequences(n int) []int {
	r.mu.Lock()
	defer r.mu.Unlock()
	seqs := make([]int, n)
	for i := range seqs {
		seqs[i] = r.nextSeq
		r.nextSeq++
	}
	return seqs
}

func (r *runner) reserveCalls(n int) *tools.Error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.toolCalls+n > r.source.limits.MaxToolCalls {
		errObj := tools.Budget(op, fmt.Sprintf("tool call budget exceeded: max %d", r.source.limits.MaxToolCalls))
		r.scriptErr = errObj
		return errObj
	}
	r.toolCalls += n
	return nil
}

func (r *runner) callBuiltin(thread *starlark.Thread, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	var argDict *starlark.Dict
	if err := starlark.UnpackArgs(builtinCall, args, kwargs, "name", &name, "args?", &argDict); err != nil {
		return nil, err
	}
	params := tools.ToolParameters{}
	if argDict != nil {
		raw, err := fromStarlark(argDict)
		if err != nil {
			return nil, err
		}
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, errors.New("args must be a string-keyed dictionary")
		}
		params = tools.ToolParameters(m)
	}
	return r.singleCall(tools.ToolName(name), params)
}

func (r *runner) bashBuiltin(_ *starlark.Thread, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var command string
	var timeout int
	if err := starlark.UnpackArgs("bash", args, kwargs, "command", &command, "timeout_seconds?", &timeout); err != nil {
		return nil, err
	}
	params := tools.ToolParameters{"command": command}
	if timeout != 0 {
		params["timeout_seconds"] = timeout
	}
	return r.singleCall(code.ToolNameBash, params)
}

func (r *runner) singleCall(name tools.ToolName, params tools.ToolParameters) (starlark.Value, error) {
	nc := nestedCall{Name: name, Args: params, Sequence: r.reserveSequence()}
	if errObj := r.source.findAllowed(r.ctx, nc); errObj != nil {
		r.executeNested(nc, errObj)
		return nil, r.setScriptError(errObj)
	}
	if errObj := r.reserveCalls(1); errObj != nil {
		r.executeNested(nc, errObj)
		return nil, errObj
	}
	if name == builtinResultGet || name == ToolNameOutputRead {
		r.recoveryRead = true
	}
	res := r.executeNested(nc, nil)
	return r.nestedResultValue(res)
}

// resultGetBuiltin only translates arguments. The guarded source must expose
// result_get and the host must explicitly admit it under the nested policy.
func (r *runner) resultGetBuiltin(thread *starlark.Thread, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var handle string
	var offset, limit int
	if err := starlark.UnpackArgs(builtinResultGet, args, kwargs, "handle", &handle, argOffset+"?", &offset, "limit?", &limit); err != nil {
		return nil, err
	}
	params := starlark.NewDict(3)
	for _, item := range []struct {
		key   string
		value starlark.Value
	}{{"handle", starlark.String(handle)}, {argOffset, starlark.MakeInt(offset)}, {"limit", starlark.MakeInt(limit)}} {
		if err := params.SetKey(starlark.String(item.key), item.value); err != nil {
			return nil, err
		}
	}
	return r.callBuiltin(thread, starlark.Tuple{starlark.String(builtinResultGet), params}, nil)
}

// runBatch skips interpretation. Every returned envelope is delivered intact,
// so admission does not need the script path's projection tracking.
func (r *runner) runBatch(entries []BatchCall) (any, []tools.AdmissionReference, Stats, *tools.Error) {
	limits := r.source.limits
	r.failure.Stage = tools.ProgramFailureStages.CALLVALIDATION
	if len(entries) > limits.MaxToolCalls {
		return nil, nil, r.stats(), tools.Budget(op, fmt.Sprintf("call batch exceeds %d total calls", limits.MaxToolCalls))
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return nil, nil, r.stats(), tools.Validation(op, err.Error())
	}
	if len(encoded) > limits.MaxScriptBytes {
		r.failure.LimitBytes = limits.MaxScriptBytes
		return nil, nil, r.stats(), tools.Budget(op, fmt.Sprintf("calls exceed %d bytes", limits.MaxScriptBytes))
	}
	results, denied := r.dispatchBatch(entries)
	if denied != nil {
		return nil, nil, r.stats(), denied
	}
	if err := r.ctx.Err(); err != nil {
		r.failure.Stage = tools.ProgramFailureStages.DISPATCH
		return nil, nil, r.stats(), contextError(err)
	}
	var refs []tools.AdmissionReference
	for _, result := range results {
		r.collectAnnotations(result)
		refs = append(refs, result.AdmissionReferences...)
	}
	out, diagnosis, err := r.normalizeOutput(results)
	if err != nil {
		r.failure = diagnosis
		if cause := r.takeScriptError(); cause != nil {
			return nil, nil, r.stats(), cause
		}
		return nil, nil, r.stats(), tools.Budget(op, err.Error())
	}
	if err := r.ctx.Err(); err != nil {
		r.failure = diagnosis
		return nil, nil, r.stats(), contextError(err)
	}
	return out, refs, r.stats(), nil
}
func (r *runner) callManyBuiltin(thread *starlark.Thread, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var list *starlark.List
	if err := starlark.UnpackArgs(builtinCallMany, args, kwargs, "calls", &list); err != nil {
		return nil, err
	}
	if list.Len() > r.source.limits.MaxToolCalls {
		return nil, r.setScriptError(tools.Budget(op, fmt.Sprintf("call batch exceeds %d total calls", r.source.limits.MaxToolCalls)))
	}
	entries := make([]BatchCall, 0, list.Len())
	for i := range list.Len() {
		raw, err := fromStarlark(list.Index(i))
		if err != nil {
			return nil, err
		}
		m, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("call_many entry %d must be a dictionary", i)
		}
		name, ok := m["name"].(string)
		if !ok || name == "" {
			return nil, fmt.Errorf("call_many entry %d requires string name", i)
		}
		params := tools.ToolParameters{}
		if rawArgs, ok := m["args"]; ok {
			am, ok := rawArgs.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("call_many entry %d args must be a dictionary", i)
			}
			params = tools.ToolParameters(am)
		}
		entries = append(entries, BatchCall{Name: tools.ToolName(name), Args: params})
	}
	results, denied := r.dispatchBatch(entries)
	if denied != nil {
		return nil, r.setScriptError(denied)
	}
	vals := make([]starlark.Value, 0, len(results))
	for _, res := range results {
		v, err := r.nestedResultValue(res)
		if err != nil {
			return nil, err
		}
		vals = append(vals, v)
	}
	return starlark.NewList(vals), nil
}

// dispatchBatch preflights the entire list before any tool can have effects.
func (r *runner) dispatchBatch(entries []BatchCall) ([]nestedResult, *tools.Error) {
	calls := make([]nestedCall, len(entries))
	seqs := r.reserveSequences(len(entries))
	ordered := false
	for i, entry := range entries {
		if entry.Name == "" {
			return nil, tools.Validation(op, fmt.Sprintf("calls entry %d requires a name", i))
		}
		// Foreground bash is an ordered single call, never a parallel grant.
		shell := r.source.manifest.local[entry.Name].Effect == tools.EffectProcess
		ordered = ordered || shell
		calls[i] = nestedCall{Name: entry.Name, Args: entry.Args, Sequence: seqs[i], Batch: !shell}
	}
	for _, call := range calls {
		if errObj := r.source.findAllowed(r.ctx, call); errObj != nil {
			for _, rejected := range calls {
				r.executeNested(rejected, errObj)
			}
			return nil, errObj
		}
	}
	if errObj := r.reserveCalls(len(calls)); errObj != nil {
		for _, rejected := range calls {
			r.executeNested(rejected, errObj)
		}
		return nil, errObj
	}
	results := make([]nestedResult, len(calls))
	if ordered {
		// Shell commands can change what every later entry observes.
		for i, nc := range calls {
			results[i] = r.executeNested(nc, nil)
		}
	} else {
		r.mu.Lock()
		r.parallelBatches++
		r.mu.Unlock()
		var g errgroup.Group
		g.SetLimit(r.source.limits.MaxParallelCalls)
		for i, nc := range calls {
			g.Go(func() error {
				results[i] = r.executeNested(nc, nil)
				return nil
			})
		}
		if err := g.Wait(); err != nil {
			return nil, contextError(err)
		}
	}
	return results, nil
}

func (r *runner) emitBuiltin(thread *starlark.Thread, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var value starlark.Value
	if err := starlark.UnpackArgs(builtinEmit, args, kwargs, "value", &value); err != nil {
		return nil, err
	}
	raw, err := fromStarlark(value)
	if err != nil {
		return nil, err
	}
	out, diagnosis, err := r.normalizeOutput(raw)
	if err != nil {
		r.failure = diagnosis
		return nil, err
	}
	references := r.emittedReferences(value)
	r.mu.Lock()
	r.emitted = true
	r.output = out
	r.outputReferences = append([]tools.AdmissionReference(nil), references...)
	r.mu.Unlock()
	return starlark.None, nil
}

func (r *runner) executeNested(nc nestedCall, rejected *tools.Error) nestedResult {
	call := tools.ToolCall{
		ID:           tools.ToolCallID(fmt.Sprintf("%s/%d", r.callID, nc.Sequence)),
		ToolName:     nc.Name,
		Arguments:    nc.Args,
		RawArguments: "",
		Status:       tools.ToolCallStatusExecuting,
		CreatedAt:    time.Now(),
	}
	started := time.Now()
	observedCall := call
	observedCall.Arguments = tools.CloneParameters(call.Arguments)
	startedEvent := tools.NestedToolCall{ParentID: r.callID, ChildID: call.ID, Sequence: nc.Sequence, Call: observedCall, Started: started}
	obs := tools.NestedToolObserverFromContext(r.ctx)
	if obs != nil {
		obs.OnNestedToolStarted(r.ctx, startedEvent)
		if binder, ok := obs.(tools.NestedToolCallBinder); ok {
			call = binder.BindNestedToolCall(r.ctx, startedEvent)
			startedEvent.Call = call
			startedEvent.Call.Arguments = tools.CloneParameters(call.Arguments)
		}
	}

	// Nested shell output is deliberately not streamed into the TUI. A program
	// can batch several foreground shells, and each shell publishes cumulative
	// previews; rendering those full snapshots competes with input handling.
	// The completed nested result remains available to the program and parent
	// transcript, while direct bash calls retain their live preview.
	if nc.Name == code.ToolNameBash {
		call.ReportOutput = nil
	}
	var out nestedResult
	var result *tools.ToolResult
	var execErr error
	var kind tools.Kind
	dispatched := false
	diagnosis := tools.ProgramFailure{Stage: tools.ProgramFailureStages.DISPATCH}
	defer func() {
		if obs := tools.NestedToolObserverFromContext(r.ctx); obs != nil {
			if out.OK && kind == tools.Kinds.UNKNOWN && execErr == nil {
				diagnosis = tools.ProgramFailure{}
			}
			obs.OnNestedToolFinished(r.ctx, tools.NestedToolResult{NestedToolCall: startedEvent, Dispatched: &dispatched, Result: result, Err: execErr, Kind: kind, Error: out.Error, Duration: time.Since(started), ProgramFailure: diagnosis})
		}
	}()
	if rejected != nil {
		diagnosis.Stage = tools.ProgramFailureStages.CALLVALIDATION
		execErr = rejected
		kind = rejected.Kind
		out = nestedFailure(nc, rejected.Error())
		return out
	}
	if err := r.ctx.Err(); err != nil {
		errObj := contextError(err)
		execErr = errObj
		kind = errObj.Kind
		out = nestedFailure(nc, errObj.Error())
		return out
	}
	if errObj := r.source.findAllowed(r.ctx, nc); errObj != nil {
		diagnosis.Stage = tools.ProgramFailureStages.CALLVALIDATION
		execErr = errObj
		kind = errObj.Kind
		out = nestedFailure(nc, errObj.Error())
		return out
	}
	callCtx := tools.ContextWithWorkspaceWaitCall(r.ctx, tools.WorkspaceWaitCall{ToolID: call.ID, ToolName: call.ToolName, ParentToolID: r.callID, Sequence: nc.Sequence})
	usage := tools.ToolUsages.SINGLE
	if nc.Batch {
		usage = tools.ToolUsages.BATCH
	}
	callCtx = tools.ContextWithToolUsage(callCtx, usage)
	dispatched = true
	if r.source.manifest.local[nc.Name].Effect == tools.EffectProcess {
		callCtx = code.ForegroundBashContext(callCtx)
	}
	diagnosis.AttemptedCalls = 1
	res, err := r.source.inner.Execute(callCtx, call)
	result, execErr = res, err
	// Capture settled effects before checking cancellation or normalization.
	// The outer observer must not depend on which batch worker returned first.
	r.mu.Lock()
	r.attemptedCalls++
	if res != nil {
		diagnosis.ReturnedCalls = 1
		r.returnedCalls++
	}
	if res != nil && len(res.Effects) != 0 {
		if r.effects == nil {
			r.effects = make(map[int][]tools.Effect)
		}
		r.effects[nc.Sequence] = res.Effects
	}
	r.mu.Unlock()
	if ctxErr := r.ctx.Err(); ctxErr != nil {
		errObj := contextError(ctxErr)
		if r.thread != nil {
			r.thread.Cancel(ctxErr.Error())
		}
		execErr = errObj
		kind = errObj.Kind
		out = nestedFailure(nc, errObj.Error())
		return out
	}
	if err != nil {
		out = nestedFailure(nc, err.Error())
		return out
	}
	if res == nil {
		out = nestedFailure(nc, "tool returned nil result")
		return out
	}
	if res.Err != nil {
		kind = res.Err.Kind
	}
	if res.Success && r.source.manifest.local[nc.Name].Effect == tools.EffectFile && len(res.Effects) != 0 && r.source.manifest.acceptsEffects(nc.Name, res.Effects) {
		// Only serialized file operations can produce this evidence.
		r.edited = true
	}
	if !r.source.manifest.acceptsEffects(nc.Name, res.Effects) {
		out = nestedFailure(nc, "nested tool produced effects")
		return out
	}
	limit := r.source.limits.MaxToolResultBytes
	data, serializedBytes, err := normalizeJSON(res.Data, limit)
	if err != nil {
		diagnosis.Stage = tools.ProgramFailureStages.NESTEDRESULTCONVERSION
		diagnosis.SerializedBytes = serializedBytes
		diagnosis.LimitBytes = limit
		execErr = err
		out = nestedFailure(nc, err.Error())
		return out
	}
	if res.Success {
		out = nestedSuccess(nc, data)
		out.displayAnnotations = slices.Clone(res.DisplayAnnotations)
	} else {
		message := res.Error
		if message == "" {
			message = "tool call failed"
		}
		out = nestedFailure(nc, message)
		// Failed tasks can contain useful partial results. Track their complete
		// envelope just like success; discarded/transformed output is not delivery.
		out.Data = data
	}
	out.AdmissionReferences = append([]tools.AdmissionReference(nil), res.AdmissionReferences...)
	return out
}

// orderedEffects runs after the interpreter and all batch workers have joined.
// Detach the outer record from effects owned by nested observers.
func (r *runner) orderedEffects() []tools.Effect {
	var effects []tools.Effect
	for sequence := range r.nextSeq {
		for _, effect := range r.effects[sequence] {
			if effect.File != nil {
				effect.File = new(*effect.File)
			}
			if effect.Process != nil {
				effect.Process = new(*effect.Process)
			}
			effects = append(effects, effect)
		}
	}
	return effects
}

func nestedSuccess(call nestedCall, data any) nestedResult {
	return nestedResult{OK: true, Name: call.Name, Args: call.Args, Sequence: call.Sequence, Data: data}
}

// Collect guidance in declaration order, after any parallel workers have joined.
func (r *runner) collectAnnotations(res nestedResult) {
	for _, annotation := range res.displayAnnotations {
		if !slices.Contains(r.displayAnnotations, annotation) {
			r.displayAnnotations = append(r.displayAnnotations, annotation)
		}
	}
}

func nestedFailure(call nestedCall, msg string) nestedResult {
	return nestedResult{OK: false, Name: call.Name, Args: call.Args, Sequence: call.Sequence, Error: msg}
}

func (r *runner) nestedResultValue(res nestedResult) (starlark.Value, error) {
	m := map[string]any{"ok": res.OK, "data": res.Data, "error": res.Error}
	if res.Name != "" {
		m["name"] = res.Name.String()
	}
	if len(res.Args) > 0 {
		m["args"] = map[string]any(res.Args)
	}
	envelope, err := toStarlarkDict(m)
	if err != nil {
		r.failure.Stage = tools.ProgramFailureStages.NESTEDRESULTCONVERSION
		return nil, err
	}
	r.collectAnnotations(res)
	if len(res.AdmissionReferences) == 0 {
		return envelope, nil
	}
	r.trackContainer(envelope, res.AdmissionReferences)
	if !res.OK {
		// Partial data without its failure identity is not the full child result.
		return envelope, nil
	}
	data, found, err := envelope.Get(starlark.String("data"))
	if err != nil {
		r.failure.Stage = tools.ProgramFailureStages.NESTEDRESULTCONVERSION
		return nil, err
	}
	if found {
		r.trackContainer(data, res.AdmissionReferences)
	}
	return envelope, nil
}

func (r *runner) trackContainer(value starlark.Value, references []tools.AdmissionReference) {
	original, err := starlarkJSON(value)
	if err != nil {
		return
	}
	tracked := trackedContainer{
		Original:   append([]byte(nil), original...),
		References: append([]tools.AdmissionReference(nil), references...),
	}
	switch value := value.(type) {
	case *starlark.Dict:
		r.trackedDicts[value] = tracked
	case *starlark.List:
		r.trackedLists[value] = tracked
	}
}

func (r *runner) emittedReferences(value starlark.Value) []tools.AdmissionReference {
	seenDicts := make(map[*starlark.Dict]struct{})
	seenLists := make(map[*starlark.List]struct{})
	references := make(map[tools.AdmissionReference]struct{})
	var visit func(starlark.Value)
	visit = func(value starlark.Value) {
		switch value := value.(type) {
		case *starlark.Dict:
			if _, seen := seenDicts[value]; seen {
				return
			}
			seenDicts[value] = struct{}{}
			if tracked, ok := r.trackedDicts[value]; ok && containerUnchanged(value, tracked.Original) {
				for _, reference := range tracked.References {
					references[reference] = struct{}{}
				}
			}
			for _, item := range value.Items() {
				visit(item[0])
				visit(item[1])
			}
		case *starlark.List:
			if _, seen := seenLists[value]; seen {
				return
			}
			seenLists[value] = struct{}{}
			if tracked, ok := r.trackedLists[value]; ok && containerUnchanged(value, tracked.Original) {
				for _, reference := range tracked.References {
					references[reference] = struct{}{}
				}
			}
			for i := range value.Len() {
				visit(value.Index(i))
			}
		case starlark.Tuple:
			for i := range value.Len() {
				visit(value.Index(i))
			}
		}
	}
	visit(value)
	out := make([]tools.AdmissionReference, 0, len(references))
	for reference := range references {
		out = append(out, reference)
	}
	return out
}

func containerUnchanged(value starlark.Value, original []byte) bool {
	current, err := starlarkJSON(value)
	return err == nil && bytes.Equal(current, original)
}

func starlarkJSON(value starlark.Value) ([]byte, error) {
	raw, err := fromStarlark(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(raw)
}
