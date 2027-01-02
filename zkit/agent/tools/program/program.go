// Package program exposes a provider-neutral programmatic tool that runs a
// bounded Starlark script over an allowlisted inner tool source.
package program

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"slices"
	"strings"
	"time"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	"github.com/zarldev/zarlmono/zkit/agent/taskscope"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
	"github.com/zarldev/zarlmono/zkit/ai/tools/code"
	"github.com/zarldev/zarlmono/zkit/options"
)

// ToolName is the LLM-visible programmatic tool name.
const ToolName tools.ToolName = "program"

const op = "program"

// Args are the program tool arguments.
type Args struct {
	Script string `json:"script" doc:"Starlark; batch related reads, emit once."`
}

// Result is the structured successful output returned by the program tool.
type Result struct {
	Output any   `json:"output"`
	Stats  Stats `json:"stats"`
}

// String renders only the script's emitted output for model/TUI text paths.
// Execution stats remain available through structured Data and metadata, but
// dumping the wrapper as JSON makes the transcript noisy.
func (r Result) String() string {
	if s, ok := r.Output.(string); ok {
		return s
	}
	b, err := json.Marshal(r.Output)
	if err != nil {
		return fmt.Sprint(r.Output)
	}
	return string(b)
}

// Stats describes bounded interpreter work performed by a program call.
type Stats struct {
	ToolCalls       int           `json:"tool_calls"`
	ParallelBatches int           `json:"parallel_batches"`
	ExecutionSteps  uint64        `json:"execution_steps"`
	Duration        time.Duration `json:"duration"`
}

// Limits bounds one program invocation.
type Limits struct {
	MaxScriptBytes    int
	MaxExecutionSteps uint64
	// MaxToolCalls bounds the whole invocation; batches may run in bounded waves.
	MaxToolCalls int
	// MaxParallelCalls bounds simultaneous calls, independently of batch length.
	MaxParallelCalls   int
	MaxToolResultBytes int
	MaxOutputBytes     int
	// Timeout is the wall-time budget shared by the script and its nested calls.
	Timeout time.Duration
}

// Policy decides whether a currently visible inner tool may be called from a
// program script.
type Policy func(tools.ToolSpec) bool

// Source wraps an inner source with the synthetic program tool.
type Source struct {
	inner          tools.Source
	exposure       func(tools.ToolSpec) tools.Exposure
	limits         Limits
	outputRetainer OutputRetainer
	manifest       Manifest
}

// WithForegroundBash permits ordered call_many entries and single calls to the host's
// guarded bash tool. The host must supply the local tool, not a remote alias.
func WithForegroundBash() options.Option[Source] {
	return func(s *Source) {
		spec := tools.ToolSpec{Name: code.ToolNameBash, AffectsWorkspace: true, Manifest: code.BashManifest()}
		s.manifest = Manifest{local: map[tools.ToolName]Capability{code.ToolNameBash: (Features{ForegroundBash: true}).Classify(spec)}}
	}
}

// NewSource returns a source that exposes program alongside inner's tools.
func NewSource(inner tools.Source, opts ...options.Option[Source]) (*Source, error) {
	if inner == nil {
		return nil, errors.New("program source: inner source is nil")
	}
	s := &Source{inner: inner, limits: defaultLimits()}
	for _, opt := range opts {
		opt(s)
	}
	limits, err := normalizeLimits(s.limits)
	if err != nil {
		return nil, err
	}
	s.limits = limits
	return s, nil
}

func (s *Source) permissions(ctx context.Context, spec tools.ToolSpec) Capability {
	c := s.manifest.Resolve(spec)
	// Compatibility for hosts supplying their own read policy. Such policies
	// cannot enable shell, file mutation or recursive execution.
	if s.manifest.local == nil && s.exposure != nil && spec.Name != ToolName && spec.Name != code.ToolNameBash && spec.Name != code.ToolNameEdit && !spec.Manifest.Matches(blockedKinds) {
		c.Exposure = s.exposure(spec)
		c.Nested = c.Call || c.Batch
		c = c.restrict(spec)
	}
	if gate := tools.ToolGateFrom(ctx); c.Nested && gate != nil && !gate(spec) {
		return Capability{}
	}
	if c.RootOnly && (taskscope.DepthFrom(ctx) != 0 || taskscope.WorkModeFrom(ctx).IsValid()) {
		c.Nested, c.Call, c.Batch = false, false, false
	}
	return c
}

// WithPolicy preserves the original behavior of hiding admitted tools from the direct roster.
func WithPolicy(policy Policy) options.Option[Source] {
	if policy == nil {
		return WithExposure(directOnly)
	}
	return WithExposure(func(spec tools.ToolSpec) tools.Exposure {
		allowed := policy(spec)
		return tools.Exposure{Direct: !allowed, Call: allowed, Batch: allowed}
	})
}

// WithExposure separates direct advertisement from single and batch admission.
// It never replaces the inner source's authority check.
func WithExposure(exposure func(tools.ToolSpec) tools.Exposure) options.Option[Source] {
	return func(s *Source) { s.exposure = exposure }
}

// OutputRetainer accepts validated serialized JSON and returns a recovery receipt.
// Implementations copy bytes and bind receipts to a host-owned conversation scope.
// Errors must not include output content. The source borrows this capability;
// its owner must revoke it when the conversation activation ends.
type OutputRetainer interface {
	Retain(context.Context, []byte) (string, error)
}

// WithOutputRetainer enables recovery of oversized final emissions. The host
// must expose a guarded program_output_read tool for the same receipt scope.
// Omitting this option preserves ordinary overflow behavior and tool schemas.
func WithOutputRetainer(retainer OutputRetainer) options.Option[Source] {
	return func(s *Source) { s.outputRetainer = retainer }
}

// WithLimits sets invocation limits. Zero fields receive documented defaults.
func WithLimits(limits Limits) options.Option[Source] {
	return func(s *Source) { s.limits = limits }
}

// Tools yields inner tools and then the synthetic program tool unless inner
// already exposes that name.
func (s *Source) Tools(ctx context.Context) iter.Seq[tools.Tool] {
	return func(yield func(tools.Tool) bool) {
		hasProgram := false
		allowed := []tools.ToolSpec{}
		for tool := range s.inner.Tools(ctx) {
			spec := tool.Definition()
			if spec.Name == ToolName {
				hasProgram = true
				continue
			}
			exposure := s.permissions(ctx, spec)
			if exposure.Nested {
				spec.Manifest = exposure.ToolManifest
				allowed = append(allowed, spec)
			}
			if !exposure.Direct {
				continue
			}
			if !yield(tool) {
				return
			}
		}
		if hasProgram {
			return
		}
		_ = yield(programTool{source: s, allowed: allowed})
	}
}

// Execute runs program calls and delegates all other calls to the inner source.
func (s *Source) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	if call.ToolName != ToolName {
		for tool := range s.inner.Tools(ctx) {
			if tool.Definition().Name != call.ToolName {
				continue
			}
			if !s.permissions(ctx, tool.Definition()).Direct {
				return nil, tools.Permission(call.ToolName.String(), "tool is available only through program")
			}
			return s.inner.Execute(ctx, call)
		}
		return nil, tools.NotFound(call.ToolName.String(), "tool not found")
	}
	return programTool{source: s}.Execute(ctx, call)
}

// ForgetTask forwards task lifecycle cleanup to the inner source.
func (s *Source) ForgetTask(id taskscope.ID) {
	if forgetter, ok := s.inner.(interface{ ForgetTask(taskscope.ID) }); ok {
		forgetter.ForgetTask(id)
	}
}

type programTool struct {
	source  *Source
	allowed []tools.ToolSpec
}

// NestedDefinitions returns the effective, task-scoped declarations used for
// this interpreter's description. Callers borrow the read-only slice.
func (t programTool) NestedDefinitions() []tools.ToolSpec { return t.allowed }

const programBody = `
ONE program invocation. call_many: parallel reads; results stay in input order. call(name,args={}): check ok before data; keep errors. ? optional.
`

const lookupExample = `Mixed batch example:
rs=call_many([{'name':'read','args':{'path':'main.go','limit':20}},{'name':'grep','args':{'pattern':r'type\s+Config\b','max_results':8}},{'name':'read','args':{'path':'config.go','limit':20}}])
emit([r if not r['ok'] else r['args']['path']+'\n'+r['data'] if r['name']=='read' else
{'at':[[h['file'],h['line']] for h in (r['data']['Hits'] or [])],'Truncated':r['data']['Truncated']} for r in rs])
`

const grepGuidance = `Grep data: Hits=[{file,line,text}], Truncated. Regex: r'\s+'.
`

func (t programTool) Definition() tools.ToolSpec {
	writes := slices.ContainsFunc(t.allowed, func(spec tools.ToolSpec) bool { return spec.Manifest.Effect != "" })
	description := nestedToolDescription(t.allowed, writes, t.source.limits)
	return tools.ToolSpec{
		Manifest:         tools.DirectManifest(tools.ToolKinds.INTERPRETER, tools.ToolKinds.ORCHESTRATION),
		Name:             ToolName,
		Description:      description,
		Parameters:       tools.SchemaFor[Args](),
		AffectsWorkspace: writes,
		DispatchBarrier:  writes,
	}
}

func nestedToolDescription(specs []tools.ToolSpec, writes bool, limits Limits) string {
	intro := "Bounded Starlark."
	restrictions := "No imports, I/O, shell, mutation, MCP, spawn or recursion."
	if writes {
		restrictions = "No imports, independent I/O, MCP, spawn or recursion."
	}
	budget := fmt.Sprintf("Max %d calls; %gs shared wall time.", limits.MaxToolCalls, limits.Timeout.Seconds())
	if len(specs) == 0 {
		return intro + programBody + budget + " " + restrictions
	}
	specs = slices.Clone(specs)
	slices.SortFunc(specs, func(a, b tools.ToolSpec) int {
		return strings.Compare(a.Name.String(), b.Name.String())
	})
	var b strings.Builder
	b.WriteString(intro + programBody)
	var read, grep, shell bool
	for _, spec := range specs {
		switch spec.Name {
		case code.ToolNameRead:
			read = spec.Manifest.Batch
		case code.ToolNameGrep:
			grep = spec.Manifest.Batch
		case code.ToolNameBash:
			shell = spec.Manifest.Effect == tools.EffectProcess && spec.Manifest.Allows(tools.ToolUsages.SINGLE)
		}
	}
	switch {
	case shell && limits.MaxToolCalls >= 2:
		b.WriteString("Batch short independent checks, one entry per command.\nOrdered batch example:\n")
		b.WriteString(`rs=call_many([{'name':'bash','args':{'command':'pwd'}},`)
		if read && limits.MaxToolCalls >= 3 {
			b.WriteString(`{'name':'read','args':{'path':'go.mod','limit':10}},`)
		}
		b.WriteString(`{'name':'bash','args':{'command':'git --version'}}])
emit([r['data'] if r['ok'] and r['name']=='bash' and r['data'].strip().endswith('[exit 0]') and 'timeout' not in r['data'] else r for r in rs])
`)
	case read && grep && limits.MaxToolCalls >= 3:
		b.WriteString(lookupExample)
	}
	if grep {
		b.WriteString(grepGuidance)
	}
	b.WriteString(budget)
	if shell {
		b.WriteString(" Use standalone bash for long checks.")
	}
	b.WriteString(" " + restrictions)
	b.WriteString("\n\nInner tool signatures:")
	for _, spec := range specs {
		m := spec.Manifest
		sig := m.Signature
		if sig == "" {
			sig = schemaSignature(spec.Parameters)
		}
		fmt.Fprintf(&b, "\n- %s(%s)", spec.Name, sig)
		switch {
		case m.Effect == tools.EffectProcess:
			b.WriteString(" [sequential; call_many runs the entire list in order]")
		case m.Serial:
			b.WriteString(" [sequential; use call, not call_many]")
		case !m.Batch:
			b.WriteString(" [call only]")
		case !m.Call:
			b.WriteString(" [call_many only]")
		}
		if m.Example != "" {
			b.WriteString(" " + m.Example)
		}
	}
	return b.String()
}

func schemaSignature(schema llm.Schema) string {
	required := make(map[string]struct{}, len(schema.Required))
	for _, name := range schema.Required {
		required[name] = struct{}{}
	}
	names := make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		names = append(names, name)
	}
	slices.Sort(names)
	fields := make([]string, 0, len(names))
	for _, name := range names {
		field := name
		if _, ok := required[name]; !ok {
			field += "?"
		}
		property := schema.Properties[name]
		typeName := property.Type
		if typeName == "" {
			typeName = "value"
		}
		if len(property.Enum) > 0 {
			if encoded, err := json.Marshal(property.Enum); err == nil {
				typeName = string(encoded)
			}
		}
		field += ": " + typeName
		if value, ok := property.Extra["default"]; ok {
			if encoded, err := json.Marshal(value); err == nil {
				field += " = " + string(encoded)
			}
		}
		if name == "offset" && property.Description != "" {
			field += " (" + property.Description + ")"
		}
		fields = append(fields, field)
	}
	return strings.Join(fields, ", ")
}

func (t programTool) Execute(ctx context.Context, call tools.ToolCall) (*tools.ToolResult, error) {
	started := time.Now()
	metadata := tools.NewToolMetadata(ToolName)

	args, decodeErr := tools.DecodeArgs[Args](call.Arguments)
	if decodeErr != nil {
		errObj := tools.Validation(op, decodeErr.Error())
		result := failure(call.ID, errObj, metadata.SetError(errObj).SetExecutionTime(time.Since(started)))
		result.ProgramFailure.Stage = tools.ProgramFailureStages.CALLVALIDATION
		return result, nil
	}

	if parseErr := validateScript(args.Script); parseErr != nil {
		metadata.SetError(parseErr)
		result := failure(call.ID, parseErr, metadata.SetExecutionTime(time.Since(started)))
		result.ProgramFailure.Stage = tools.ProgramFailureStages.PARSE
		return result, nil
	}
	runner := newRunner(ctx, t.source, call.ID, started)
	output, references, stats, runErr := runner.run(args.Script)
	metadata["nested_events"] = true
	metadata["tool_calls"] = stats.ToolCalls
	metadata["parallel_batches"] = stats.ParallelBatches
	metadata["execution_steps"] = stats.ExecutionSteps
	if runner.edited {
		metadata["nested_file_edit"] = true
	}
	if runner.recoveryRead {
		metadata["recovery_read"] = true
	}
	metadata.SetExecutionTime(stats.Duration)
	if runErr != nil {
		metadata.SetError(runErr)
		result := failure(call.ID, runErr, metadata)
		result.ProgramFailure = runner.failure
		if !result.ProgramFailure.Stage.IsValid() {
			result.ProgramFailure.Stage = tools.ProgramFailureStages.SCRIPTEVALUATION
		}
		result.ProgramFailure.AttemptedCalls = runner.attemptedCalls
		result.ProgramFailure.ReturnedCalls = runner.returnedCalls
		result.Effects = runner.orderedEffects()
		return result, nil
	}
	return &tools.ToolResult{
		ToolCallID:          call.ID,
		Success:             true,
		Data:                Result{Output: output, Stats: stats},
		DisplayAnnotations:  runner.displayAnnotations,
		Metadata:            metadata,
		ExecutedAt:          time.Now(),
		Effects:             runner.orderedEffects(),
		AdmissionReferences: append([]tools.AdmissionReference(nil), references...),
	}, nil
}

func validateScript(script string) *tools.Error {
	_, err := syntax.LegacyFileOptions().Parse("program.star", script, 0)
	if err == nil {
		return nil
	}
	message := err.Error()
	if strings.Contains(message, "invalid escape sequence") {
		message += `; Starlark strings only accept supported escapes—use a raw string such as r"..." for regex patterns, or double the backslash in a quoted string`
	}
	return tools.Validation(op, message)
}

func failure(id tools.ToolCallID, errObj *tools.Error, metadata tools.ToolMetadata) *tools.ToolResult {
	return &tools.ToolResult{ToolCallID: id, Success: false, Error: errObj.Error(), Err: errObj, Metadata: metadata, ExecutedAt: time.Now()}
}

func directOnly(tools.ToolSpec) tools.Exposure { return tools.Exposure{Direct: true} }

func (s *Source) findAllowed(ctx context.Context, nc nestedCall) *tools.Error {
	name := nc.Name
	if name == ToolName {
		return tools.Permission(op, "program cannot call itself")
	}
	for tool := range s.inner.Tools(ctx) {
		spec := tool.Definition()
		if spec.Name != name {
			continue
		}
		return s.permissions(ctx, spec).admit(ctx, nc)
	}
	return tools.NotFound(op, fmt.Sprintf("tool %q is not visible", name))
}

// preflightNested checks the shared ceiling, not the time remaining: explicit
// shell timeouts are ceilings, not reservations. The runner's context still
// bounds the combined actual runtime.
func (s *Source) preflightNested(ctx context.Context, nc nestedCall) *tools.Error {
	if err := s.findAllowed(ctx, nc); err != nil {
		return err
	}
	if s.manifest.local[nc.Name].Effect != tools.EffectProcess {
		return nil
	}
	if _, explicit := nc.Args["timeout_seconds"]; !explicit {
		return nil
	}
	args, err := tools.DecodeArgs[code.BashArgs](nc.Args)
	if err != nil {
		return tools.Validation(op, "invalid bash timeout_seconds")
	}
	if int64(args.TimeoutSeconds) > int64(s.limits.Timeout/time.Second) {
		return tools.Budget(op, fmt.Sprintf("bash timeout_seconds=%d exceeds the shared program budget of %gs; use standalone bash for long checks", args.TimeoutSeconds, s.limits.Timeout.Seconds()))
	}
	return nil
}

func contextError(err error) *tools.Error {
	if errors.Is(err, context.Canceled) {
		return tools.Transient(op, err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return tools.Budget(op, context.DeadlineExceeded.Error())
	}
	return tools.Fatal(op, err)
}

func (r *runner) newBuiltin(name string, stage tools.ProgramFailureStage, fn func(*starlark.Thread, starlark.Tuple, []starlark.Tuple) (starlark.Value, error)) *starlark.Builtin {
	return starlark.NewBuiltin(name, func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		value, err := fn(thread, args, kwargs)
		if err != nil && !r.failure.Stage.IsValid() {
			r.failure.Stage = stage
			if stage == tools.ProgramFailureStages.EMIT {
				r.failure.LimitBytes = r.source.limits.MaxOutputBytes
			}
		}
		return value, err
	})
}
