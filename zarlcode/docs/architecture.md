# zarlcode architecture

This document records the extension rules for zarlcode. New behavior should attach to one of these seams before changing the live loop.

## Runtime composition

A turn is assembled from a workspace, run target, instruction snapshot, catalog snapshot, tool registry, guardrail pipeline, prompt stack, and event sink. `LiveRunner.source` is the composition point. The same assembly is used by interactive runs, headless runs, and `Inspect`, so a tool or policy must be registered there rather than in a TUI-only path.

The registry is the runtime capability graph. Built-in tools, MCP tools, computer tools, dynamic tools, and workspace-authored catalog tools all become `tools.Tool` values. Tool names are the stable consumer-facing identifiers; provider tags group replaceable sources. Dynamic providers must not shadow built-ins, and cleanup must unregister the provider's tools when the source is removed.

A local `ToolSpec.Manifest` describes eligible uses, not permission to execute a call. The host narrows it against the registry and task scope. The runner builds the prompt and direct definitions from the same catalogue for each request. `program` describes its allowed inner calls; remote and dynamic tools do not become nested calls by sharing a local name. See [the tool surface and inspector](durable-tool-surface.md).

`set_mode` queues a root workflow change for the next request boundary. Later calls in that batch are refused. A manual override can supersede the request. Plan and Build can advertise the same schemas because dispatch checks the current mode and request authority. `update_plan` changes progress, not permissions.

## Extension seams

| Goal | Seam | Durable or live |
|---|---|---|
| Add a model provider | `engine.BuildProvider` and provider registration | live settings |
| Add a model-facing capability | `tools.Tool` plus registration in `LiveRunner.source` | live per turn |
| Add an external tool source | MCP or `dynamic.Registrar`, tagged with a provider | catalog + live registry |
| Change tool policy | `sourcechain.Pipeline` / guardrail or `engine.modeFilteredSource` | live per turn |
| Add workspace-authored behavior | `catalog` entry, skill, agent, or hook | files + live snapshot |
| Add model-visible context | log it through the runner/session event path, then derive the prompt from that record | durable |
| Add UI | consume runner events and render session state; do not put policy in Bubble Tea handlers | live |
| Add a human command | CLI/TUI command path, without manufacturing a model turn | live |

A capability is complete only when its provider, registration/definition, and consumer are present. For example, an MCP server is not merely a connection dialog: its discovered tools must be registered, governed by the same guardrails, visible to inspection, and removed on disconnect.

## Invariants

- **Model-visible means reconstructable.** Anything included in a model request must come from the prompt assembly inputs or a recorded session/tool event. Do not inject hidden mutable state in a provider or TUI callback.
- **Inspection is a preview.** `LiveRunner.Inspect` uses the same assembly as a live request but does not send one. Settings, mode and available tools can change before dispatch. For recorded turns, compare the stored request controls rather than treating the preview as proof of a past request.
- **Registration is reversible.** A dynamic or external source owns its provider tag and unregisters all of its tools on removal. Registrations must not leak across turns or sessions.
- **Policy wraps capabilities.** Plan/build mode, sandboxing, hooks, and guardrails wrap the shared source. Individual tools must not grow consumer-specific policy forks.
- **Snapshots cross boundaries.** Catalogs, tool lists, prompt inputs, and UI events are copied or immutable snapshots. A reload replaces a snapshot atomically; malformed entries are reported without discarding valid entries.
- **Profiles are composition, not forks.** Settings and explicit run targets should select capability clusters and policies. Do not create a second agent loop for a different surface.

## Session persistence

The [turn lifecycle guide](turn-lifecycle.md) connects submission, runtime
admission, child drain, event application, durable settlement, rewind, and
shutdown, with links to the owning implementation and contract tests.

The visible timeline and the provider-facing context have different ownership:

- `transcript.Thread` is the canonical, renderer-independent session record. Typed
  events update it before the TUI projects entries into timeline widgets.
- `engine.ContextCache` owns the `[]llm.Message` history sent to providers. Compaction
  may replace this history without changing the canonical transcript.
- `zkit/db` persists transcript metadata plus ordered entries under one revision and
  checksum. Reads and writes use SQLite transactions so metadata and rows are observed
  atomically.

Resume validates the canonical transcript, recovers interrupted lifecycle entries, and
then rebuilds the timeline. Missing or corrupt canonical transcripts are errors; model
context is not used to synthesize user-visible history. Markdown export also renders the
canonical thread directly rather than scraping the TUI.

Transcript event persistence is explicit: semantic boundaries use immediate writes,
streaming text uses a debounce, and queue barriers flush saves before shutdown or delete.
Deletion cascades transcript rows and prevents stale queued saves from recreating the
session.

## Composition checklist

Before adding a capability:

1. Name the service/provider and its consumer-side interface, if a seam is required.
2. Decide whether its state is durable session data, workspace configuration, or live turn state.
3. Register it in `LiveRunner.source`; apply the shared policy pipeline.
4. Make it appear in `Inspect` and in the TUI/headless event path where relevant.
5. Define cleanup and collision behavior for external or dynamic registrations.
6. Add focused tests for the observable contract, including reload, cancellation, and snapshot behavior where applicable.

These rules are adapted from DeepSeek Harness's plugin tree, capability seams, reversible effects, profile composition, and logged session model, while retaining zarlcode's Go ownership and consumer-side interface conventions.
