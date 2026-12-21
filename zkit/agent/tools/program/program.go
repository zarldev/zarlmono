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
	Script string `json:"script" doc:"Starlark using call/call_many and one final emit(value)."`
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
	foregroundBash bool
}

// WithForegroundBash permits a single managed foreground call to the host's
// guarded bash tool. The host must supply the local tool, not a remote alias.
func WithForegroundBash() options.Option[Source] {
	return func(s *Source) { s.foregroundBash = true }
}

// NewSource returns a source that exposes program alongside inner's tools.
func NewSource(inner tools.Source, opts ...options.Option[Source]) (*Source, error) {
	if inner == nil {
		return nil, errors.New("program source: inner source is nil")
	}
	s := &Source{inner: inner, exposure: directOnly, limits: defaultLimits()}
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

func (s *Source) permissions(spec tools.ToolSpec) tools.Exposure {
	access := s.exposure(spec)
	if spec.Name == code.ToolNameBash {
		access.Call = s.foregroundBash && spec.AffectsWorkspace && spec.Access() == tools.WorkspaceAccesses.WRITE
		access.Batch = false
	}
	return access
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
			exposure := s.permissions(spec)
			if exposure.Call {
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
		return s.inner.Execute(ctx, call)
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

const programDescription = `Bounded Starlark over hidden read/search/catalogue tools; shell/mutation stay direct.
call(name,args={}) -> {ok,data,error}; call_many([{"name":name,"args":args},...]) -> ordered results; emit(value) once.
Use exact JSON names below; ? means optional. data is structured, not direct rendering. Preserve errors, paths, anchors, guidance and truncation; omit echoed inputs.
Read example:
  r = call("read", {"path": "main.go", "limit": 80})
  emit("main.go\n" + r["data"] if r["ok"] else r)
Grep data: Hits=[{file,line,text}], Truncated. Keep both; max_results defaults to 100.
No imports, I/O, shell, mutation, MCP, spawn or recursion.`

func (t programTool) Definition() tools.ToolSpec {
	description := nestedToolDescription(t.allowed)
	if t.source.foregroundBash {
		description = strings.Replace(description, "shell/mutation stay direct.", "bash(command, timeout_seconds=0) is guarded, single-call and foreground only. No background requests.", 1)
		description = strings.Replace(description, "I/O, shell, mutation", "independent I/O, mutation", 1)
	}
	return tools.ToolSpec{
		Name:             ToolName,
		Description:      description,
		Parameters:       tools.SchemaFor[Args](),
		AffectsWorkspace: t.source.foregroundBash,
		DispatchBarrier:  t.source.foregroundBash,
	}
}

func nestedToolDescription(specs []tools.ToolSpec) string {
	if len(specs) == 0 {
		return programDescription
	}
	slices.SortFunc(specs, func(a, b tools.ToolSpec) int {
		return strings.Compare(a.Name.String(), b.Name.String())
	})
	var b strings.Builder
	b.WriteString(programDescription)
	b.WriteString("\n\nInner tool signatures:")
	for _, spec := range specs {
		fmt.Fprintf(&b, "\n- %s(%s)", spec.Name, schemaSignature(spec.Parameters))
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
		return failure(call.ID, errObj, metadata.SetError(errObj).SetExecutionTime(time.Since(started))), nil
	}

	if parseErr := validateScript(args.Script); parseErr != nil {
		metadata.SetError(parseErr)
		return failure(call.ID, parseErr, metadata.SetExecutionTime(time.Since(started))), nil
	}
	runner := newRunner(ctx, t.source, call.ID, started)
	output, references, stats, runErr := runner.run(args.Script)
	metadata["nested_events"] = true
	metadata["tool_calls"] = stats.ToolCalls
	metadata["parallel_batches"] = stats.ParallelBatches
	metadata["execution_steps"] = stats.ExecutionSteps
	if runner.recoveryRead {
		metadata["recovery_read"] = true
	}
	metadata.SetExecutionTime(stats.Duration)
	if runErr != nil {
		metadata.SetError(runErr)
		result := failure(call.ID, runErr, metadata)
		result.Effects = runner.orderedEffects()
		return result, nil
	}
	return &tools.ToolResult{
		ToolCallID:          call.ID,
		Success:             true,
		Data:                Result{Output: output, Stats: stats},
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
		exposure := s.permissions(spec)
		if !exposure.Call {
			return tools.Permission(op, fmt.Sprintf("tool %q is not allowed from program", name))
		}
		if nc.Batch && (!exposure.Batch || spec.ChangesWorkspace() || spec.Access() == tools.WorkspaceAccesses.WRITE || spec.DispatchBarrier || name == "bash") {
			return tools.Permission(op, fmt.Sprintf("tool %q is not allowed in call_many", name))
		}
		if name == code.ToolNameBash {
			if taskscope.DepthFrom(ctx) != 0 || taskscope.WorkModeFrom(ctx).IsValid() {
				return tools.Permission(op, "nested bash is unavailable to delegated tasks")
			}
			return code.CheckForegroundBash(nc.Args)
		}
		return nil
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

func newBuiltin(name string, fn func(*starlark.Thread, starlark.Tuple, []starlark.Tuple) (starlark.Value, error)) *starlark.Builtin {
	return starlark.NewBuiltin(name, func(thread *starlark.Thread, _ *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
		return fn(thread, args, kwargs)
	})
}
