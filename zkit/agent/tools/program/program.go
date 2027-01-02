// Package program executes structured batches or bounded Starlark scripts
// over the same allowlisted inner tool source.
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

// Args selects either a structured batch or a bounded Starlark script.
type Args struct {
	Calls  []BatchCall `json:"calls,omitempty" doc:"Preferred: independent batch."`
	Script string      `json:"script,omitempty" doc:"Instead: Starlark for logic; emit once."`
}

// BatchCall uses the same name and arguments as one call_many entry.
type BatchCall struct {
	Name tools.ToolName       `json:"name"`
	Args tools.ToolParameters `json:"args,omitempty"`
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
	Timeout            time.Duration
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
ONE program invocation; results stay in input order. Script: call(name,args={}), call_many(calls); check ok. ? optional.
`

const grepGuidance = "Grep data: Hits=[{file,line,text}], Truncated. Preserve errors, paths, anchors, guidance and truncation.\n"

func (t programTool) Definition() tools.ToolSpec {
	writes := slices.ContainsFunc(t.allowed, func(spec tools.ToolSpec) bool { return spec.Manifest.Effect != "" })
	description := nestedToolDescription(t.allowed, writes, t.source.limits.MaxToolCalls)
	params := tools.SchemaFor[Args]()
	var names []string
	for _, spec := range t.allowed {
		m := spec.Manifest
		if m.Batch || (m.Effect == tools.EffectProcess && m.Call) {
			names = append(names, spec.Name.String())
		}
	}
	if len(names) == 0 {
		delete(params.Properties, "calls")
		params.Required = []string{"script"}
	} else {
		slices.Sort(names)
		fields := params.Properties["calls"].Items.Properties
		name := fields["name"]
		for _, n := range names {
			name.Enum = append(name.Enum, n)
		}
		fields["name"] = name
	}
	return tools.ToolSpec{
		Manifest:         tools.DirectManifest(tools.ToolKinds.INTERPRETER, tools.ToolKinds.ORCHESTRATION),
		Name:             ToolName,
		Description:      description,
		Parameters:       params,
		AffectsWorkspace: writes,
		DispatchBarrier:  writes,
	}
}

func nestedToolDescription(specs []tools.ToolSpec, writes bool, maxCalls int) string {
	intro := `type(x)=='dict', not isinstance; lo <= x and x <= hi; raw r'\.go$'.`
	limits := "No imports, I/O, shell, mutation, MCP, spawn or recursion."
	if writes {
		limits = "No imports, independent I/O, MCP, spawn or recursion."
	}
	if len(specs) == 0 {
		return intro + programBody + limits
	}
	specs = slices.Clone(specs)
	slices.SortFunc(specs, func(a, b tools.ToolSpec) int {
		return strings.Compare(a.Name.String(), b.Name.String())
	})
	var b strings.Builder
	b.WriteString(intro + programBody)
	var grep, shell bool
	for _, spec := range specs {
		switch spec.Name {
		case code.ToolNameGrep:
			grep = spec.Manifest.Batch
		case code.ToolNameBash:
			shell = spec.Manifest.Effect == tools.EffectProcess && spec.Manifest.Allows(tools.ToolUsages.SINGLE)
		}
	}
	if shell {
		b.WriteString("Bash: require [exit 0] and no timeout.\n")
	}
	if grep {
		b.WriteString(grepGuidance)
	}
	fmt.Fprintf(&b, "Max %d calls. %s", maxCalls, limits)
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
		if name == argOffset && property.Description != "" {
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

	hasScript := strings.TrimSpace(args.Script) != ""
	if hasScript == (args.Calls != nil) || (!hasScript && len(args.Calls) == 0) {
		errObj := tools.Validation(op, "provide either nonempty calls or a script, not both")
		result := failure(call.ID, errObj, metadata.SetError(errObj).SetExecutionTime(time.Since(started)))
		result.ProgramFailure.Stage = tools.ProgramFailureStages.CALLVALIDATION
		return result, nil
	}
	if hasScript {
		if parseErr := validateScript(args.Script); parseErr != nil {
			metadata.SetError(parseErr)
			result := failure(call.ID, parseErr, metadata.SetExecutionTime(time.Since(started)))
			result.ProgramFailure.Stage = tools.ProgramFailureStages.PARSE
			return result, nil
		}
	}
	runner := newRunner(ctx, t.source, call.ID, started)
	output, references, stats, runErr := runner.run(args)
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
	switch {
	case strings.Contains(message, "got for, want"):
		message += `; use [expr for x in items] or pass structured calls instead of a script`
	case strings.Contains(message, "invalid escape sequence"):
		message += `; Starlark strings only accept supported escapes—use a raw string such as r"..." for regex patterns, or double the backslash in a quoted string`
	case strings.Contains(message, "does not associate with"):
		message += `; split chained comparisons with and, e.g. lo <= x and x <= hi`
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
