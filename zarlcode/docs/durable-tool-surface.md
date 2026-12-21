# Program surface and durable result boundaries

Baseline: `9ca3a968d9ee15704d916f77322c760ea85b9878` (main, release 0.26.0). The original `chore/workspace-split` tree and capability prototypes are not the integration base. Upstream already orders registry tools and nested signatures, hides nested reads from the direct roster, and preserves immutable output history. Adapt independent exposure from the prototype. Exclude its broad nested denylist and background-capable shell: `BashTool` can automatically background a command even when `background` is false. A native foreground policy requires enforcement at that boundary, not just an argument check.

## Current roster

`engine/live_tools.go` registers standard tools, optional clusters, catalogue and instructions, then combines local and remote sources. `source_composite.go` keeps primary order and first-name precedence. Mode filtering checks execution, not enumeration. The guarded source under `program` owns nested execution. The synthetic program boundary has its own guard. Spawn registration happens late, so inventory the final resolved snapshot, not only the initial registry.

| When program is enabled | Direct | Nested single / batch |
|---|---|---|
| Standard read, grep, ls, glob, file_map, retrieve_code | no | yes / yes |
| list_agents, list_skills, list_instructions when registered | no | yes / yes |
| web_search and web_fetch when enabled and available | no | yes / yes; not assumed deterministic |
| Workspace edits, shell and process management, planning artifacts | when registered | no / no |
| Computer, delegation, MCP, mode transitions, program, unknown names | when registered | no / no |
| program_output_read | recovery setting | no / no |
| result_get | not registered by default | not admitted by default |

Reclassification as a workspace writer or barrier excludes a read from the nested roster. Batch admission also rejects these flags independently of host policy, before launching any worker. This is not a transactional guarantee for later dispatch-time failures. `tools.DescribeSurface` takes the resolved specs, exposure function and host versions. Use a new authority version on policy changes; never reuse its fingerprint as proof of permission or freshness.

## Opt-in capture path

`engine.CaptureResultContext` is an alternative to recording the same output through the legacy sink, not an additional write. Pass only authorized model-safe text. The store appends immutable history and attaches a random handle within the same transaction before updating the latest projection. Migration 45 contains no output bodies. Failed, undispatched or ineligible records have no dereferenceable token. Deleting a handle leaves history intact. Expiry prevents access; it is not data deletion.

An embedding host must separately register `engine.NewResultGetTool` behind its configured guards and authorize every page with current workspace, session, task and versioned identity. `result_get(handle, offset=0, limit=8192)` goes through `call`, its budgets and observer. It returns a page, never an execution or a new completion admission. The host must retain the original call/result IDs and evidence when replacing text. The tiered compactor recognizes the recovery footer but does not follow it. Neither the default live runner nor old memory-only `program_output_read` receipts gain durable access.

## Live runner options (off by default)

- `engine.WithProgramForegroundBash()` allows `bash(command, timeout_seconds=0)` and `call("bash", ...)` through the same guarded local bash tool. Program declares exclusive workspace access and a dispatch barrier. Plan, delegated tasks, batches, managed background flags, auto-background patterns and asynchronous shell syntax cannot start nested bash. This is not OS containment: a foreground executable can itself start subprocesses. Keep sandbox, approval and command policies enabled.
- `engine.WithDurableProgramResults(authorize)` requires `WithToolOutputSink`, a session pinned with `WithToolOutputSession`, and the same authorized root task. The host callback receives the operation context and returns a nonempty policy/source revision or an error. Change that revision when access, schema or source semantics change. The guarded `result_get` tool checks authority on every page. New tasks, delegated calls and Plan mode cannot inherit a handle. A database reopen does not extend a handle's 15-minute lifetime or restore a task identity.
- Successful program emissions over 1 KiB may be shortened only when the original audit envelope is at most 1 MiB and its emitted projection exactly matches the model text. Raw stats, truncated/redacted data, attachments, effects, completion admissions and recovery pages are not substituted. `LiveRunner.ProgramResultSavings()` reports committed handle count and saved model text bytes. A missing reference never triggers a replay.

In the interactive CLI, open **Ctrl+S → tools → Surface → program foreground bash**. This requires **programmatic tools**. The setting defaults to off, takes effect on the next turn, and follows the usual workspace override and global promotion (`p`) rules. Durable result retention remains a separate embedding option.
