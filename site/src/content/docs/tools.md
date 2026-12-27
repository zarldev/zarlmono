---
title: The tool system
description: A two-method interface, a registry, reflection-generated schemas, and the JSON repair small models force you to write.
---

`zkit/ai/tools` is the dispatch layer between "the model emitted a
tool call" and "Go code ran". It is deliberately small.

## Tool manifests

`ToolSpec.Parameters` tells a model how to call a tool. `ToolSpec.Manifest` tells the host what the local tool does, how it may be exposed and which execution modes it supports. An unclassified tool does not automatically become a nested tool.

- `tools.DirectManifest` keeps a tool outside the `program` interpreter.
- `tools.ReadManifest` declares an inspection tool eligible for single calls and parallel read batches. Declare workspace access and scope separately.
- `tools.ExclusiveManifest` describes an effect that needs an explicit host grant. A foreground shell command can participate in an [ordered group](/zarlmono/code-tools/#ordered-foreground-checks) without getting permission to run concurrently. Anchored edits remain single calls.

The host narrows these declarations against the local registry, active mode and task scope. Tool input schemas remain stable; policy changes which tools and nested calls are exposed or admitted, not their argument shapes. The runner renders its prompt and provider tools from the same filtered catalogue. Models receive direct definitions and the allowed inner signatures in `program`'s description, not the internal manifest itself. Check the current roster rather than relying on earlier turns.

## The interface

```go
type Tool interface {
	Definition() ToolSpec                                  // name, description, JSON Schema
	Execute(ctx context.Context, call ToolCall) (*ToolResult, error)
}
```

`tools.New` implements this interface for you. `ToolSpec.Parameters` is
the input JSON Schema sent to the LLM. The adapter packages handler results
with the following low-level helpers, which are also available to custom
dispatch adapters:

```go
import "github.com/zarldev/zarlmono/zkit/ai/tools/code"

// It worked.
tools.Success(call.ID, data)

// Model's fault — fix and retry.
tools.Failure(call.ID, tools.Validation(code.ToolNameLs, "path is required"))

// World's fault — may succeed later.
tools.Failure(call.ID, tools.Transient(code.ToolNameLs, err))
```

The distinction matters downstream: validation failures produce
corrective messages the model can act on; transient failures tell
guardrails and harnesses not to blame the model.
## The registry

```go
reg := tools.NewRegistry()
reg.Register(myTool)                          // built-in
reg.RegisterWithProvider(mcpTool, "obsidian") // grouped under a provider
```

`Registry` is keyed by tool name — last registration wins, which is
how lifecycle tools are guaranteed to beat a same-named impostor
(register them last). Provider tagging lets a dynamic registrar
clear and restore *its* tools without touching built-ins, and lets a
consumer whitelist "every tool from provider X" without enumerating
names.

The runner consumes the registry through the `ToolSource` interface
and re-snapshots it **every iteration** — register a tool mid-task
and it's callable on the next turn.

## Typed arguments and schemas

Hand-writing nested `map[string]any` schema trees gets old fast, and manual
`call.Arguments["field"]` extraction is easy to get subtly wrong. For statically
shaped tools, define args and result structs, derive the input schema by
reflection, and keep the raw argument map at the dispatch boundary:

```go
type LsArgs struct {
	Path       string `json:"path" doc:"directory to list"`
	ShowHidden bool   `json:"show_hidden"`
}

type LsResult struct {
	Entries []string `json:"entries"`
	Count   int      `json:"count"`
}

tool := tools.New(
	tools.ToolSpec{
		Name:        "ls",
		Description: "List a directory.",
		Parameters:  tools.SchemaFor[LsArgs](),
	},
	func(ctx context.Context, args LsArgs) (LsResult, error) {
		return listDirectory(ctx, args)
	},
)
```

`tools.New` decodes model arguments with `tools.DecodeArgs[Args]`, which
round-trips through the JSON repairer before invoking your handler. The handler
returns a typed result that becomes `ToolResult.Data`; if it returns a
`*tools.Error`, the adapter emits a failed tool result the model can act on.

Typed decoding checks field types, not domain rules such as a nonempty path.
Return a classified error from the handler when input violates those rules:

```go
if args.Path == "" {
	return LsResult{}, tools.Validation("ls", "path is required")
}
```

Keep `map[string]any` only for genuinely dynamic JSON payloads or schema
transport from external systems.
## JSON repair

Small models routinely emit tool-call JSON that strict parsers
reject: literal newlines inside string values, trailing commas,
single quotes, unquoted keys, and missing closers when `max_tokens`
truncates mid-object — including mid-*string*, the most common cut.

`zkit/ai/llm/repair` handles malformed raw JSON at the provider/decoder boundary with a least-invasive cascade; it is not the schema guardrail. Once arguments are decoded into a map, the [schema guardrail](/zarlmono/guardrails/#schema--validate-before-dispatch) validates them against `ToolSpec.Parameters` before dispatch, rejecting missing required fields, wrong types and invalid enum values rather than repairing field names. The test corpus covers repair ordering.

## Fallback extraction from text

Some models — especially sub-32B local ones — emit tool calls as
*text* when they're unsure about the function-calling envelope:
`<tool_call>` tags, fenced JSON blocks, or model-family-specific
envelopes. When the structured tool-call stream is empty and the
content matches one of those patterns, the fallback extractor pulls
the call out and feeds it through the same dispatch path. Without
this, a model that "narrates" its tool call gets a shrug instead of
a result.

## Caching pure tools

`runner.MemoSource` is a separate wrapper for hosts that opt into memoization. A read manifest describes scheduling, not permission to reuse an old result. Live guarded reads in zarlcode run again; retrieving a historical result is a distinct operation that does not rerun its tool.

## Tool effects

When a tool mutates the world, consumers downstream need to know
*what changed*. `ToolResult.Effects` is a typed, serialisable record:

```go
// file mutation
fileEffect := tools.NewFileEffect(tools.FileModify, "internal/foo/bar.go")
fileEffect.File.BytesAfter = 4200

// process lifecycle
processEffect := tools.Effect{
	Kind: tools.EffectProcess,
	Process: &tools.ProcessEffect{Command: "go build ./...", PID: 8921, Background: true},
}
```

Guardrails read effects to decide whether to trigger verifiers.
The `diffrecorder` package reads them to build per-turn diffs for
eval harnesses. Tools that don't produce effects declare `nil` —
still a valid result.

Typed tools can derive effects from their typed result without giving up the
`New` adapter:

```go
tool := tools.New(spec, writeFile,
	tools.WithTypedEffects(func(r WriteResult) []tools.Effect {
		return []tools.Effect{tools.NewFileEffect(tools.FileModify, r.Path)}
	}),
)
```

## Output formats

Tools that return structured data (`web_search`, `bash_output`,
`glob`, `ls`, `grep`, `list_processes`, `list_agent_tasks`, and `mcp_list`)
accept an `output` parameter with two modes:

- **`labeled`** (default) — human-readable, one result per line
  with headers. What the model reads in the conversation.
- **`json`** — a typed JSON array for programmatic consumption.

The model picks the format that fits the task. A code agent reading
paths typically wants `json`; a conversational assistant explaining
results wants `labeled`.

## Tool preferences

`ToolPreference` carries hints for upstream selectors that decide
which tools ship on a given turn:

```go
tools.ToolPreference{
    Tool:       "web_search",
    Enabled:    true,
    Weight:     0.8,
    Parameters: tools.ToolParameters{"max_results": 10},
}
```

This is a separate value for application-defined selectors, not a field on
`ToolSpec`. `Parameters` remains a map because overrides can target any tool's
argument schema.

## Description overrides

`tools.DescriptionStore` lets an admin or application layer
replace a tool's description at runtime without code changes.
The store is versioned: when descriptions change, a bumper
invalidates downstream caches (rendered prompts, embedding
indices). `MemoryDescriptionStore` is the in-memory default;
persistent stores back it with SQLite.

## Dynamic tools and MCP

The agent can extend its own tool surface at runtime. Three tools
in `zkit/ai/tools/dynamic` make this possible:

- **`new_tool`** — scaffold, compile, and register a Go tool from
  typed pieces (name, description, args fields, handler body).
  One call; the template + build + registration pipeline runs
  automatically.
- **`unregister_tool`** — remove a dynamic tool from the registry.
- **`mcp_connect`** / **`mcp_disconnect`** / **`mcp_list`** —
  connect to Model Context Protocol servers over stdio or HTTP,
  discover their tools, and register them under each connection's namespace.
  MCP-pushed notifications flow into the runner's steer
  queue as untrusted data.

All dynamic tools register under the `"dynamic"` provider tag.
The `Registrar` wires a persistent `Catalog` (write-through over
SQLite) to the live `Registry` — tools survive restarts, and
reconnection re-registers them.