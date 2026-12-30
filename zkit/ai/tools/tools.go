package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/zarldev/zarlmono/zkit/ai/llm"
	"github.com/zarldev/zarlmono/zkit/internal/argnum"
)

// ToolName is a typed identifier for a tool.
type ToolName string

// ToolCallID identifies one model-requested tool invocation.
type ToolCallID string

// String returns the string representation.
func (id ToolCallID) String() string { return string(id) }

// String returns the string representation.
func (n ToolName) String() string { return string(n) }

// GuardrailName is a typed identifier for a guardrail's host policy.
type GuardrailName string

// String returns the value of the guardrail name.
func (n GuardrailName) String() string { return string(n) }

// Canonical guardrail names shared by manifests and guardrail implementations.
const (
	GuardrailNameDecompose GuardrailName = "decompose"
)

// Iterable is the read side of a tool source: a cheap, read-only snapshot of
// the tools currently visible to a single runner iteration. Implementations
// must not perform I/O, block on work, mutate state, or hold a lock that an
// in-flight Execute call could need. The ctx carries request-scoped values
// such as task depth; use it only to decide visibility, not to trigger work.
type Iterable interface {
	Tools(ctx context.Context) iter.Seq[Tool]
}

// Executor dispatches a tool call. Implementations translate the call's name
// and arguments into a concrete tool invocation; transport details are theirs
// to own.
type Executor interface {
	Execute(ctx context.Context, c ToolCall) (*ToolResult, error)
}

// Source is the canonical live tool source contract: enumerate visible tools
// and execute calls against them.
type Source interface {
	Iterable
	Executor
}

// Common tool name constants used by default registries and examples.
const (
	ToolNameWebSearch ToolName = "web_search"
	ToolNameWebFetch  ToolName = "web_fetch"
)

// ToolParameters are raw model-provided arguments at the tool dispatch
// boundary. Structured runner dispatch supplies json.Number numeric leaves
// recursively, preserving exact decimal values instead of float64 rounding.
// Direct float64 assertions are not compatible with that raw-map contract.
// Prefer DecodeArgs or New in tool implementations so business
// logic receives a typed argument struct.
type ToolParameters map[string]any

// String returns the value at key as a string, or defaultValue if missing.
func (tp ToolParameters) String(key, defaultValue string) string {
	if val, ok := tp[key].(string); ok {
		return val
	}
	return defaultValue
}

// CloneParameters returns a recursively independent copy of tool parameters.
func CloneParameters(parameters ToolParameters) ToolParameters {
	if parameters == nil {
		return nil
	}
	cloned := make(ToolParameters, len(parameters))
	for key, value := range parameters {
		cloned[key] = cloneParameterValue(value)
	}
	return cloned
}

func cloneParameterValue(value any) any {
	switch value := value.(type) {
	case map[string]any:
		cloned := make(map[string]any, len(value))
		for key, nested := range value {
			cloned[key] = cloneParameterValue(nested)
		}
		return cloned
	case []any:
		cloned := make([]any, len(value))
		for i, nested := range value {
			cloned[i] = cloneParameterValue(nested)
		}
		return cloned
	default:
		return value
	}
}

// Int returns the value at key as an int, or defaultValue if missing or
// unconvertible. json.Number truncates exactly toward zero, with machine-int
// range checking; malformed or out-of-range Numbers return defaultValue.
func (tp ToolParameters) Int(key string, defaultValue int) int {
	switch val := tp[key].(type) {
	case int:
		return val
	case json.Number:
		if decimal, ok := argnum.Parse(string(val)); ok {
			if number, ok := decimal.Integer(strconv.IntSize, false, true); ok {
				i, _ := strconv.Atoi(number)
				return i
			}
		}
	case float64:
		return int(val)
	case string:
		if i, err := strconv.Atoi(val); err == nil {
			return i
		}
	}
	return defaultValue
}

// Bool returns the value at key as a bool, or defaultValue if missing.
func (tp ToolParameters) Bool(key string, defaultValue bool) bool {
	if val, ok := tp[key].(bool); ok {
		return val
	}
	return defaultValue
}

// Float returns the value at key as a float64, or defaultValue if
// missing or unconvertible. json.Number must have valid JSON number syntax;
// parse errors and float64 overflow return defaultValue.
func (tp ToolParameters) Float(key string, defaultValue float64) float64 {
	switch val := tp[key].(type) {
	case json.Number:
		if _, ok := argnum.Parse(string(val)); ok {
			if f, err := strconv.ParseFloat(string(val), 64); err == nil {
				return f
			}
		}
	case float64:
		return val
	case int:
		return float64(val)
	case string:
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			return f
		}
	}
	return defaultValue
}

// Slice returns the value at key as a []string. Each element is
// stringified — strings pass through, anything else uses
// fmt.Sprint. Missing or wrong-shape entries return nil so callers
// can treat them the same as the zero value.
func (tp ToolParameters) Slice(key string) []string {
	if raw, ok := tp[key].([]any); ok {
		out := make([]string, 0, len(raw))
		for _, v := range raw {
			if s, ok := v.(string); ok {
				out = append(out, s)
				continue
			}
			out = append(out, fmt.Sprint(v))
		}
		return out
	}
	// Already-typed slice? Unusual via JSON but support it for callers
	// that build ToolParameters by hand.
	if direct, ok := tp[key].([]string); ok {
		return direct
	}
	return nil
}

// Map returns the value at key as a map[string]string. Values are
// stringified — strings pass through, anything else uses fmt.Sprint.
// Missing or wrong-shape entries return nil.
func (tp ToolParameters) Map(key string) map[string]string {
	if raw, ok := tp[key].(map[string]any); ok {
		out := make(map[string]string, len(raw))
		for k, v := range raw {
			if s, ok := v.(string); ok {
				out[k] = s
				continue
			}
			out[k] = fmt.Sprint(v)
		}
		return out
	}
	if direct, ok := tp[key].(map[string]string); ok {
		return direct
	}
	return nil
}

// ToolMetadata carries result metadata (timing, error info, cache state).
type ToolMetadata map[string]any

// NewToolMetadata creates ToolMetadata pre-populated with the tool name.
func NewToolMetadata(toolName ToolName) ToolMetadata {
	metadata := make(ToolMetadata)
	metadata["tool_name"] = toolName.String()
	return metadata
}

// SetExecutionTime records execution duration in the metadata.
func (tm ToolMetadata) SetExecutionTime(duration time.Duration) ToolMetadata {
	tm["execution_time"] = duration.String()
	tm["execution_time_ms"] = duration.Milliseconds()
	return tm
}

// SetError records an error in the metadata.
func (tm ToolMetadata) SetError(err error) ToolMetadata {
	if err != nil {
		tm["error"] = err.Error()
		tm["has_error"] = true
	}
	return tm
}

// SetCacheHit records cache hit status.
func (tm ToolMetadata) SetCacheHit(hit bool) ToolMetadata {
	tm["cache_hit"] = hit
	return tm
}
func safeWorkspaceScopePaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		path = strings.TrimSpace(path)
		if path == "" || filepath.IsAbs(path) || filepath.VolumeName(path) != "" {
			return nil
		}
		clean := filepath.Clean(path)
		if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return nil
		}
		out = append(out, filepath.ToSlash(clean))
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func patchWorkspaceScopePaths(patch string) []string {
	const (
		addPrefix    = "*** Add File: "
		updatePrefix = "*** Update File: "
		deletePrefix = "*** Delete File: "
		movePrefix   = "*** Move to: "
	)
	if !strings.HasPrefix(patch, "*** Begin Patch\n") || !strings.HasSuffix(strings.TrimSpace(patch), "*** End Patch") {
		return nil
	}
	paths := make([]string, 0)
	for line := range strings.SplitSeq(patch, "\n") {
		for _, prefix := range []string{addPrefix, updatePrefix, deletePrefix, movePrefix} {
			if after, ok := strings.CutPrefix(line, prefix); ok {
				paths = append(paths, after)
				break
			}
		}
	}
	return safeWorkspaceScopePaths(paths)
}

// SetToolInfo records the tool name and any expression context.
func (tm ToolMetadata) SetToolInfo(toolName ToolName, expression string) ToolMetadata {
	tm["tool_name"] = toolName.String()
	if expression != "" {
		tm["expression"] = expression
	}
	return tm
}

// EffectKind classifies a post-action effect emitted by a tool. Effects
// are control-plane facts for guardrails, harnesses, audit views, and eval
// reporting; they are not automatically rendered into the LLM transcript.
type EffectKind string

const (
	// EffectFile records a filesystem effect inside the tool workspace.
	EffectFile EffectKind = "file"
	// EffectProcess records a process effect, usually from the bash tool.
	EffectProcess EffectKind = "process"
)

// FileOp is the concrete filesystem operation a file effect represents.
type FileOp string

// The recognised file operations. Rename is the only one that populates
// FileEffect.FromPath alongside Path.
const (
	FileRead   FileOp = "read"
	FileCreate FileOp = "create"
	FileModify FileOp = "modify"
	FileAppend FileOp = "append"
	FileDelete FileOp = "delete"
	FileRename FileOp = "rename"
)

// Effect is one post-action fact produced by a tool. The Kind field
// selects which optional payload is populated. Pointer payloads are used
// because nil is meaningful: a file effect has no process payload, and a
// process effect has no file payload.
type Effect struct {
	Kind    EffectKind     `json:"kind"`
	File    *FileEffect    `json:"file,omitempty"`
	Process *ProcessEffect `json:"process,omitempty"`
}

// FileEffect describes a filesystem action. Paths are workspace-relative.
type FileEffect struct {
	Path       string `json:"path,omitempty"`
	FromPath   string `json:"from_path,omitempty"`
	Op         FileOp `json:"op,omitempty"`
	BytesAfter int64  `json:"bytes_after,omitempty"`
}

// ProcessEffect describes a process launched by a tool. File effects caused
// by that process are intentionally out of scope for the first pass; callers
// can derive those separately with snapshot/diff wrappers when needed.
type ProcessEffect struct {
	Command          string `json:"command,omitempty"`
	ExitCode         int    `json:"exit_code,omitempty"`
	Background       bool   `json:"background,omitempty"`
	ProcessID        string `json:"process_id,omitempty"`
	PID              int    `json:"pid,omitempty"`
	TimedOut         bool   `json:"timed_out,omitempty"`
	OutputTruncated  bool   `json:"output_truncated,omitempty"`
	AutoBackgrounded bool   `json:"auto_backgrounded,omitempty"`
}

// NewFileEffect returns a file effect for op/path.
func NewFileEffect(op FileOp, path string) Effect {
	return Effect{Kind: EffectFile, File: &FileEffect{Path: path, Op: op}}
}

// NewProcessEffect returns a process effect for command/exitCode.
func NewProcessEffect(command string, exitCode int) Effect {
	return Effect{Kind: EffectProcess, Process: &ProcessEffect{Command: command, ExitCode: exitCode}}
}

// Validate reports whether e has exactly the payload selected by Kind.
func (e Effect) Validate() error {
	switch e.Kind {
	case EffectFile:
		if e.File == nil || e.Process != nil {
			return fmt.Errorf("effect %q requires file payload only", e.Kind)
		}
	case EffectProcess:
		if e.Process == nil || e.File != nil {
			return fmt.Errorf("effect %q requires process payload only", e.Kind)
		}
	default:
		return fmt.Errorf("effect kind %q is invalid", e.Kind)
	}
	return nil
}

// IsFile reports whether e is a valid file effect.
func (e Effect) IsFile() bool { return e.Validate() == nil && e.Kind == EffectFile }

// IsProcess reports whether e is a valid process effect.
func (e Effect) IsProcess() bool { return e.Validate() == nil && e.Kind == EffectProcess }

// ToolCallStatus is the lifecycle state of a tool call.
type ToolCallStatus string

// The tool-call lifecycle states, in order: a call is created Pending,
// marked Executing at dispatch, and ends Completed or Failed.
const (
	ToolCallStatusPending   ToolCallStatus = "pending"
	ToolCallStatusExecuting ToolCallStatus = "executing"
	ToolCallStatusCompleted ToolCallStatus = "completed"
	ToolCallStatusFailed    ToolCallStatus = "failed"
)

// String returns the string representation.
func (s ToolCallStatus) String() string { return string(s) }

// ToolCall is a structured tool invocation.
type ToolCall struct {
	ID          ToolCallID     `json:"id"`
	ExecutionID string         `json:"-"`
	ToolName    ToolName       `json:"tool_name"`
	Arguments   ToolParameters `json:"arguments"`
	// RawArguments preserves the original JSON before decoding or repair when available.
	RawArguments string         `json:"raw_arguments,omitempty"`
	Status       ToolCallStatus `json:"status"`
	CreatedAt    time.Time      `json:"created_at"`
	// ReportOutput publishes invocation-only live output snapshots. It is never
	// serialized or retained in model/history tool-call data.
	ReportOutput func(context.Context, ToolOutputUpdate) `json:"-"`
}

// ToolResult is the outcome of executing a tool.
type ToolResult struct {
	ToolCallID ToolCallID `json:"tool_call_id,omitempty"`
	Success    bool       `json:"success"`
	Data       any        `json:"data,omitempty"`
	// Parts supplements Data with model-visible multimodal attachments. Producers
	// must bound attachment sizes and omit their bytes from Data's text projection.
	// Consumers retaining Parts must clone its reference-backed payloads.
	Parts []llm.ContentPart `json:"parts,omitempty"`
	// DisplayAnnotations supplement the rendered result for the model and tool
	// observers. They are not part of Data or exposed to program scripts. Only
	// successful results contribute annotations; producers must bound their size.
	DisplayAnnotations []string `json:"-"`
	Error              string   `json:"error,omitempty"`
	// Err is the typed failure carrying Op / Reason / Wrapped, populated
	// by the failure helpers (failure in zkit/ai/tools/code,
	// failedFromError in zkit/agent/runner). Guardrails should switch on
	// Err when it's non-nil rather than substring-matching Error —
	// errors.AsType and errors.Is both work natively against this field.
	Err        *Error       `json:"err,omitempty"`
	Metadata   ToolMetadata `json:"metadata,omitempty"`
	Effects    []Effect     `json:"effects,omitempty"`
	ExecutedAt time.Time    `json:"executed_at"`
	// AdmissionReferences are trusted host-only identities whose result is
	// represented in this parent-visible output. Wrappers may propagate them
	// only when retaining that output or a recoverable representation. Remote
	// data and model text never populate this field.
	AdmissionReferences []AdmissionReference `json:"-"`
	// ProgramFailure is host-only diagnostic metadata, never part of a tool envelope.
	ProgramFailure ProgramFailure `json:"-"`
}

// AdmissionReference links a locally produced tool result to an owner's pending
// observation. The owning adapter interprets Namespace and ID; the runner only
// forwards references after capturing the corresponding parent-visible output.
type AdmissionReference struct {
	Namespace string
	ID        string
}

// DataAs returns r.Data as T when it already has that dynamic type.
func DataAs[T any](r *ToolResult) (T, bool) {
	var zero T
	if r == nil {
		return zero, false
	}
	v, ok := r.Data.(T)
	return v, ok
}

// AddEffect appends e to r. A nil receiver is ignored so callers can use
// it defensively around optional tool results.
func (r *ToolResult) AddEffect(e Effect) {
	if r == nil {
		return
	}
	r.Effects = append(r.Effects, e)
}

// FileEffects returns every file payload on r, preserving effect order.
// The returned slice is a copy and may be mutated by the caller.
func (r *ToolResult) FileEffects() []FileEffect {
	if r == nil || len(r.Effects) == 0 {
		return nil
	}
	out := make([]FileEffect, 0, len(r.Effects))
	for _, e := range r.Effects {
		if e.Kind != EffectFile || e.File == nil {
			continue
		}
		out = append(out, *e.File)
	}
	return out
}

// ProcessEffects returns every process payload on r, preserving effect
// order. The returned slice is a copy and may be mutated by the caller.
func (r *ToolResult) ProcessEffects() []ProcessEffect {
	if r == nil || len(r.Effects) == 0 {
		return nil
	}
	out := make([]ProcessEffect, 0, len(r.Effects))
	for _, e := range r.Effects {
		if e.Kind != EffectProcess || e.Process == nil {
			continue
		}
		out = append(out, *e.Process)
	}
	return out
}

// WorkspaceScope declares how a tool call's workspace-relative coordination
// paths are derived. Its zero value is conservative workspace-wide scope.
type WorkspaceScope struct {
	kind     WorkspaceScopeKind
	argument string
	fixed    []string
}

// WorkspaceScopeArgument derives one scope from a string tool argument, such
// as "path" or "root". Missing or unsafe values fall back to the workspace root.
func WorkspaceScopeArgument(argument string) WorkspaceScope {
	return WorkspaceScope{kind: WorkspaceScopeKinds.ARGUMENT, argument: strings.TrimSpace(argument)}
}

// WorkspaceScopeFixed declares fixed workspace-relative coordination paths.
// Unsafe fixed declarations fall back to the workspace root at resolution time.
func WorkspaceScopeFixed(paths ...string) WorkspaceScope {
	return WorkspaceScope{kind: WorkspaceScopeKinds.FIXED, fixed: append([]string(nil), paths...)}
}

// WorkspaceScopePatch derives every Add, Update, Delete, and Move destination
// path from a Codex-style patch argument. Malformed or unsafe patches fall back
// to the workspace root.
func WorkspaceScopePatch(argument string) WorkspaceScope {
	return WorkspaceScope{kind: WorkspaceScopeKinds.PATCH, argument: strings.TrimSpace(argument)}
}

// Paths resolves s against call arguments. Nil means conservative workspace-wide
// scope. Returned paths are lexical workspace-relative paths.
func (s WorkspaceScope) Paths(arguments ToolParameters) []string {
	switch s.kind {
	case WorkspaceScopeKinds.ARGUMENT:
		if s.argument == "" {
			return nil
		}
		value := strings.TrimSpace(arguments.String(s.argument, ""))
		if value == "" {
			return nil
		}
		return safeWorkspaceScopePaths([]string{value})
	case WorkspaceScopeKinds.FIXED:
		return safeWorkspaceScopePaths(s.fixed)
	case WorkspaceScopeKinds.PATCH:
		if s.argument == "" {
			return nil
		}
		return patchWorkspaceScopePaths(strings.TrimSpace(arguments.String(s.argument, "")))
	default:
		return nil
	}
}

// ToolSpec is the LLM-facing description of a tool. The Definition() method
// on Tool returns one.
type ToolSpec struct {
	// Manifest is host-owned policy, never accepted from provider or remote JSON.
	Manifest    ToolManifest `json:"-"`
	Name        ToolName     `json:"name"`
	Description string       `json:"description"`
	// Parameters is the tool's input JSON Schema. Typed tools derive it
	// from their Args struct via SchemaFor; tools whose schema comes from
	// an external source (e.g. an MCP server) ingest it via llm.SchemaFromMap,
	// whose Extra field preserves rich features (anyOf, array items,
	// minimum/maximum) so they reach the LLM without a lossy round-trip.
	// The zero Schema means the tool takes no arguments.
	Parameters llm.Schema `json:"parameters"`
	// Mutates declares that a successful call produces a durable FILE edit —
	// write / edit / write_append / apply_patch, or a meta-tool that rewrites
	// the registry. This is the narrow "would show up in a diff / counts as
	// work" signal: the completion gate's empty-patch guard and spawn's verify
	// mode gate on it. A shell tool like bash leaves this false — running a
	// build or test is not a file edit — and declares AffectsWorkspace instead.
	Mutates bool `json:"mutates,omitempty"`
	// WorkspaceAccess is the workspace capability required while the tool runs.
	// NONE means the tool does not access workspace state, READ permits concurrent
	// readers, and WRITE requires exclusive access. Legacy specs derive this
	// conservatively from ChangesWorkspace: changing tools require WRITE; others
	// default to NONE.
	WorkspaceAccess WorkspaceAccess `json:"workspace_access,omitempty"`
	// WorkspaceScope standardizes per-call path inference for coordination. Its
	// zero value covers the whole workspace. It is host-only metadata and is not
	// serialized into provider tool definitions.
	WorkspaceScope WorkspaceScope `json:"-"`
	// DispatchBarrier requires ordered, exclusive dispatch within a runner batch,
	// including when unrestricted concurrency is configured. It is host-only
	// control metadata, not a workspace effect or a provider-selected permission.
	DispatchBarrier bool `json:"-"`
	// AffectsWorkspace declares that executing the tool can change durable
	// state by some means OTHER than a tracked file edit — the canonical case
	// is bash, whose command may write files, mutate git state, or touch the
	// environment. It is the broad "treat conservatively" signal: cache
	// invalidation, plan-first gating, and read-only explore blocking gate on
	// ChangesWorkspace (Mutates OR this), so a file edit need only set Mutates
	// and is still caught. Pure-read tools leave both false.
	AffectsWorkspace bool `json:"affects_workspace,omitempty"`
}

// MarshalJSON omits an unspecified WorkspaceAccess while preserving explicit
// NONE. WorkspaceAccess is a generated struct enum, so omitempty cannot detect
// its invalid zero value without this transport boundary.
func (s ToolSpec) MarshalJSON() ([]byte, error) {
	type toolSpecJSON struct {
		Name             ToolName         `json:"name"`
		Description      string           `json:"description"`
		Parameters       llm.Schema       `json:"parameters"`
		Mutates          bool             `json:"mutates,omitempty"`
		WorkspaceAccess  *WorkspaceAccess `json:"workspace_access,omitempty"`
		AffectsWorkspace bool             `json:"affects_workspace,omitempty"`
	}
	var access *WorkspaceAccess
	if s.WorkspaceAccess.IsValid() {
		value := s.WorkspaceAccess
		access = &value
	}
	return json.Marshal(toolSpecJSON{
		Name:             s.Name,
		Description:      s.Description,
		Parameters:       s.Parameters,
		Mutates:          s.Mutates,
		WorkspaceAccess:  access,
		AffectsWorkspace: s.AffectsWorkspace,
	})
}

// ChangesWorkspace reports whether a successful call could alter durable
// state by any means — a tracked file edit (Mutates) or a side effect like a
// shell command (AffectsWorkspace).
func (s ToolSpec) ChangesWorkspace() bool {
	return s.Mutates || s.AffectsWorkspace
}

// Access reports the workspace capability required by s. An explicit valid
// WorkspaceAccess takes precedence. Legacy specs retain conservative behavior:
// workspace-changing tools require WRITE, and tools without a workspace effect
// require NONE.
func (s ToolSpec) Access() WorkspaceAccess {
	if s.WorkspaceAccess.IsValid() {
		return s.WorkspaceAccess
	}
	if s.ChangesWorkspace() {
		return WorkspaceAccesses.WRITE
	}
	return WorkspaceAccesses.NONE
}

// ReadsWorkspace reports whether s requires workspace read or write access.
func (s ToolSpec) ReadsWorkspace() bool {
	return s.Access() != WorkspaceAccesses.NONE
}

// WritesWorkspace reports whether s requires exclusive workspace write access.
func (s ToolSpec) WritesWorkspace() bool {
	return s.Access() == WorkspaceAccesses.WRITE
}

// ErrInvalidToolName is returned by ValidateToolSpec and registry registration
// when a ToolSpec has an empty or whitespace-only Name.
var ErrInvalidToolName = errors.New("tools: invalid tool name")

// ValidateToolSpec checks that a ToolSpec meets basic invariants:
//   - Name is non-empty after trimming whitespace
//
// Additional provider-specific constraints (name length, character set) should
// be enforced at the provider conversion boundary, not here.
func ValidateToolSpec(spec ToolSpec) error {
	if strings.TrimSpace(string(spec.Name)) == "" {
		return fmt.Errorf("%w: name is empty or whitespace-only", ErrInvalidToolName)
	}
	return nil
}

// ToolPreference captures hints about a tool — enabled, weight for selection,
// optional parameter overrides — used by upstream selectors.
type ToolPreference struct {
	Tool       ToolName       `json:"tool"`
	Enabled    bool           `json:"enabled"`
	Weight     float64        `json:"weight"`
	Parameters ToolParameters `json:"parameters"`
	Reason     string         `json:"reason"`
}

// Tool is the canonical interface every tool implements. Two methods only:
//
//   - Definition: how the tool describes itself to an LLM (name, params schema)
//   - Execute:    runs the tool against a Call and returns a Result
//
// ParseLLMResponse / CreateToolCalls / per-tool plumbing methods that used to
// live on tool implementations have been moved to the Registry — concrete
// tools are pure execution logic.
type Tool interface {
	Definition() ToolSpec
	Execute(ctx context.Context, call ToolCall) (*ToolResult, error)
}

// Registry manages tool registration and lookup. Tools are addressed by
// ToolName. The Version field bumps on every mutation so consumers (e.g.
// spec caches) can invalidate their state lazily.
//
// A Registry can also apply DescriptionStore overrides to its ToolSpecs
// output — operators edit tool descriptions live without code changes.
// The store is set via SetDescriptionStore; for cache invalidation,
// register the Registry as a bumper on the store via store.AddBumper(reg).
//
// Tools may also be tagged with a "provider" — a string identifying
// where they came from (e.g. "obsidian" for tools discovered from an
// MCP server, "homeassistant" for tools synthesized from HA entities).
// Provider grouping lets profile systems whitelist all tools from a
// source without enumerating tool names individually.
type Registry struct {
	mu         sync.RWMutex
	tools      map[ToolName]Tool
	providers  map[ToolName]string // tool name → provider tag
	identities map[ToolName]uint64 // opaque identity of the current registration
	nextID     uint64
	version    int
	specs      []ToolSpec // memoized ToolSpecs output; nil = stale
	descStore  DescriptionStore
}

// NewRegistry creates a registry. Pass tools to register them inline:
//
//	reg := tools.NewRegistry(&myTool{}, &otherTool{})
func NewRegistry(tools ...Tool) *Registry {
	r := &Registry{
		tools:      make(map[ToolName]Tool),
		providers:  make(map[ToolName]string),
		identities: make(map[ToolName]uint64),
	}
	for _, t := range tools {
		if err := r.register(t, ""); err != nil {
			slog.Warn("registry: skipping tool with invalid spec", "name", t.Definition().Name, "error", err)
			continue
		}
	}
	return r
}

// Register adds a tool to the registry. Tools are addressed by their
// Definition().Name; subsequent registrations under the same name
// replace. The tool has no provider tag.
func (r *Registry) Register(tool Tool) error {
	return r.register(tool, "")
}

// RegisterWithProvider adds a tool tagged with a provider name. Useful
// for tools discovered from a third-party source (MCP server, HA
// entity sync, etc.) so profiles can whitelist by provider rather than
// enumerating individual tool names.
func (r *Registry) RegisterWithProvider(tool Tool, provider string) error {
	return r.register(tool, provider)
}

func (r *Registry) register(tool Tool, provider string) error {
	if err := ValidateToolSpec(tool.Definition()); err != nil {
		return err
	}
	name := tool.Definition().Name
	r.mu.Lock()
	r.tools[name] = tool
	r.nextID++
	r.identities[name] = r.nextID
	if provider != "" {
		r.providers[name] = provider
	} else {
		delete(r.providers, name)
	}
	r.version++
	r.invalidateSpecsLocked()
	r.mu.Unlock()
	return nil
}

// RegistrationID returns the opaque identity of the current registration.
// A new identity is assigned on every registration, including replacement.
func (r *Registry) RegistrationID(name ToolName) (uint64, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.identities[name]
	return id, ok
}

// ToolRegistration returns the current implementation and its registration
// identity from one registry snapshot.
func (r *Registry) ToolRegistration(name ToolName) (Tool, uint64, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	if !ok {
		return nil, 0, false
	}
	return tool, r.identities[name], true
}

// Unregister removes a tool by name.
func (r *Registry) Unregister(name ToolName) {
	r.mu.Lock()
	delete(r.tools, name)
	delete(r.providers, name)
	delete(r.identities, name)
	r.version++
	r.invalidateSpecsLocked()
	r.mu.Unlock()
}

// UnregisterProvider removes every tool tagged with the given provider.
// No-op if no tools match.
func (r *Registry) UnregisterProvider(provider string) {
	r.mu.Lock()
	removed := false
	for name, p := range r.providers {
		if p == provider {
			delete(r.tools, name)
			delete(r.identities, name)
			delete(r.providers, name)
			removed = true
		}
	}
	if removed {
		r.version++
		r.invalidateSpecsLocked()
	}
	r.mu.Unlock()
}

// ProviderFor returns the provider tag a tool was registered under, or
// "" if the tool is unregistered or has no provider.
func (r *Registry) ProviderFor(name ToolName) string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.providers[name]
}

// ToolsByProvider returns every tool tagged with the given provider.
func (r *Registry) ToolsByProvider(provider string) []Tool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	var out []Tool
	for name, p := range r.providers {
		if p == provider {
			if t, ok := r.tools[name]; ok {
				out = append(out, t)
			}
		}
	}
	return out
}

// ToolCountForProvider returns the number of tools tagged with the
// given provider.
func (r *Registry) ToolCountForProvider(provider string) int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	count := 0
	for _, p := range r.providers {
		if p == provider {
			count++
		}
	}
	return count
}

// Tool returns a tool by name, or false if not registered.
func (r *Registry) Tool(name ToolName) (Tool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	tool, ok := r.tools[name]
	return tool, ok
}

// Tools returns every registered tool as an iter.Seq. The snapshot is
// taken under the read lock so callers can range over it without
// holding any registry locks themselves. The snapshot is sorted by
// tool name so the yield order is deterministic across calls and
// process restarts — the runner serialises this order straight into
// the request's tool list, and a stable order keeps the request's
// byte prefix identical turn-to-turn (DeepSeek / llama.cpp prefix
// caching only fires on an exact byte-prefix match; map iteration
// order would reshuffle the specs and miss the cache every turn).
func (r *Registry) Tools(ctx context.Context) iter.Seq[Tool] {
	_ = ctx
	r.mu.RLock()
	// Allocates a fresh []Tool snapshot per call (one per runner
	// iteration). Negligible for realistic tool counts; only worth
	// caching behind a generation counter if a profile ever flags it.
	snapshot := make([]Tool, 0, len(r.tools))
	store := r.descStore
	for _, t := range r.tools {
		if store != nil {
			t = applyDescriptionOverride(t, store)
		}
		snapshot = append(snapshot, t)
	}
	r.mu.RUnlock()
	slices.SortFunc(snapshot, func(a, b Tool) int {
		return cmp.Compare(a.Definition().Name, b.Definition().Name)
	})
	return func(yield func(Tool) bool) {
		for _, t := range snapshot {
			if !yield(t) {
				return
			}
		}
	}
}

// Names returns every registered tool name.
func (r *Registry) Names() []ToolName {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ToolName, 0, len(r.tools))
	for n := range r.tools {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

// Len returns the number of registered tools.
func (r *Registry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.tools)
}

// Version returns the monotonically-increasing version, bumped on mutation.
func (r *Registry) Version() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.version
}

// BumpVersion increments the version counter and invalidates the spec
// memo. Satisfies InvalidationBumper so a DescriptionStore can notify
// the Registry when overrides change.
func (r *Registry) BumpVersion() {
	r.mu.Lock()
	r.version++
	r.invalidateSpecsLocked()
	r.mu.Unlock()
}

// SetDescriptionStore installs a DescriptionStore the Registry consults
// when building ToolSpecs. Each spec's Description is overridden by the
// store's entry for that tool name when one exists.
func (r *Registry) SetDescriptionStore(store DescriptionStore) {
	r.mu.Lock()
	r.descStore = store
	r.invalidateSpecsLocked()
	r.mu.Unlock()
}

// ToolSpecs returns the LLM specs for every registered tool, sorted by
// name, with DescriptionStore overrides applied — derived through the
// same path as Tools() so the two views cannot drift. The result is
// memoized until the next registration or description change.
func (r *Registry) ToolSpecs() []ToolSpec {
	r.mu.RLock()
	memo := r.specs
	r.mu.RUnlock()
	if memo != nil {
		return memo
	}

	// Build OUTSIDE the lock: Tools() takes its own RLock (sorted
	// snapshot, overrides applied via applyDescriptionOverride). Two
	// concurrent rebuilds race benignly — same content, last write wins.
	var specs []ToolSpec
	for t := range r.Tools(context.Background()) {
		specs = append(specs, t.Definition())
	}

	r.mu.Lock()
	r.specs = specs
	r.mu.Unlock()
	return specs
}

// ParseCall builds a ToolCall envelope for the named tool. The arguments are
// not interpreted — concrete tools validate their own argument shape during
// Execute. Returns an error if the named tool isn't registered.
func (r *Registry) ParseCall(name ToolName, callID ToolCallID, arguments map[string]any) (ToolCall, error) {
	if _, ok := r.Tool(name); !ok {
		return ToolCall{}, fmt.Errorf("tool not found: %s", name)
	}
	args := ToolParameters{}
	maps.Copy(args, arguments)
	return ToolCall{
		ID:        callID,
		ToolName:  name,
		Arguments: args,
		Status:    ToolCallStatusPending,
		CreatedAt: time.Now(),
	}, nil
}

// Execute dispatches a call to the registered tool. Returns an error if the
// tool isn't registered.
func (r *Registry) Execute(ctx context.Context, call ToolCall) (*ToolResult, error) {
	tool, ok := r.Tool(call.ToolName)
	if !ok {
		return nil, fmt.Errorf("tool not found: %s", call.ToolName)
	}
	return tool.Execute(ctx, call)
}

// invalidateSpecsLocked drops the ToolSpecs memo. Callers must hold r.mu.
func (r *Registry) invalidateSpecsLocked() { r.specs = nil }
