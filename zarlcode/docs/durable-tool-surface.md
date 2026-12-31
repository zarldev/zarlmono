# Program surface and durable result boundaries

## Self-describing declarations

Each local definition owns `ToolSpec.Manifest` (`zkit/ai/tools`). It declares typed kinds, direct and nested visibility, single-call and parallel-batch eligibility, serial/root-only constraints, accepted effects, history/reuse/replay policy, and any narrower Starlark signature or example. `call_many` can also schedule permitted foreground bash as guarded single calls, never as parallel work. These permissions come from the host, not a provider, a matching name or plain JSON.

`program.NewManifest` binds declarations to registered local tools and intersects them with the host features and `KindFilter`. `All` is intersection, `Any` is union, `Exclude` vetoes and `Uses` requires every requested usage. Filter the resolved surface, not the direct roster, to include hidden reads. For example:

```go
reads := inspection.Surface.Filter(tools.KindFilter{
    All: []tools.ToolKind{tools.ToolKinds.FILESYSTEM, tools.ToolKinds.INSPECTION},
    Any: []tools.ToolKind{tools.ToolKinds.SEARCH, tools.ToolKinds.ANCHORED},
    Exclude: []tools.ToolKind{tools.ToolKinds.MUTATION},
    Uses: []tools.ToolUsage{tools.ToolUsages.NESTED, tools.ToolUsages.BATCH},
})
```

In the interactive inspector (**Ctrl+O → tools**), press **m** for the manifest and **f** to cycle filters. Each entry shows kinds, usage, workspace access, schema and description byte counts. Plan-blocked entries remain visible because mode is enforced during dispatch. Run `go test -C zarlcode ./engine -run '^TestManifestInventory$' -count=1 -v` to reproduce the fixture report for the four opt-in combinations. Optional providers, background processes and MCP connections change actual rosters.

## Resolving a request

After workflow transitions settle, `tools.ResolveCatalogue` takes a task-scoped snapshot. The runner uses the direct definitions in provider order for both the request and its prompt, and the effective nested definitions for interpreter guidance. Inspection takes its own preview through the same resolver. The preview is not the previous request: deferred MCP activation, delegation gates, or updated settings can change it. Dispatch rechecks the current gate and workflow before inner hooks. A matching name, prompt or old snapshot is never authorization.

Explore retains the read-only interpreter when borrowing a parent runner; it does not inherit root-only nested edits or shell. Verify gets direct Bash only with an installed mode-aware sandbox. A sandbox preference alone, or a static shell policy alone, is not sufficient. Dynamic binaries are excluded from both restricted modes. Plan separately limits execution even when the tool schema stays visible.

The performance view counts outer calls, nested calls, typed program batches and singletons, explicit truncations and successful recovery reads. Repeated read requests compare the tool name and arguments within one root turn, **not** result contents. They are not cache hits or proof of wasted work. Program stats coverage excludes failures without typed stats. Local filesystem and catalogue reads participate in fresh-result loop detection; network, dynamic and historical tools do not opt in just by being called reads.

## Current roster

`engine/live_tools.go` registers standard tools, optional clusters, catalogue and instructions, then combines local and remote sources. `source_composite.go` keeps primary order and first-name precedence. Mode filtering checks execution, not enumeration. The guarded source under `program` owns nested execution. The synthetic program boundary has its own guard. Spawn registration happens late, so inventory the final resolved snapshot, not only the initial registry.

| When program is enabled | Direct | Nested single / batch |
|---|---|---|
| Standard read, grep, ls, glob, file_map, retrieve_code | no | yes / yes |
| list_agents, list_skills, list_instructions when registered | no | yes / yes |
| web_search and web_fetch when enabled and available | no | yes / yes; not assumed deterministic |
| bash | yes | foreground opt-in / no |
| hashline edit, create-only write | yes | when permitted in interactive root Build / no |
| append, patch, unanchored edits | when registered | no / no |
| bash_output, list_processes, stop_process | with process manager | no / no |
| save_plan, save_plan_append, update_plan, set_mode | when registered | no / no |
| skill_load, skill_create, instruction_load, image_generate | when registered | no / no |
| computer_observe, computer_act | with computer support | no / no |
| agent_spawn, agent_status, agent_await, agent_stop, list_agent_tasks | within delegation policy | no / no |
| board_post, board_list, board_read | collaboration only | no / no |
| mcp_list, mcp_connect, mcp_disconnect, tool_search, tool_activate, tool_deactivate | with MCP support | no / no |
| remote MCP definitions, compiled binaries and dynamic registration tools | when registered | no / no |
| program | yes | no recursion |
| program_output_read | recovery setting | no / no |
| result_get | durable host option | yes with host authorization / no |

Reclassification as a workspace writer or barrier excludes a read from the nested roster. Batch admission also rejects these flags independently of host policy, before launching any worker. This is not a transactional guarantee for later dispatch-time failures. `tools.DescribeSurface` takes the resolved specs, exposure function and host versions. Use a new authority version on policy changes; never reuse its fingerprint as proof of permission or freshness.

## Opt-in capture path

`engine.CaptureResultContext` is an alternative to recording the same output through the legacy sink, not an additional write. Pass only authorized model-safe text. The store appends immutable history and attaches a random handle within the same transaction before updating the latest projection. Migration 45 contains no output bodies. Failed, undispatched or ineligible records have no dereferenceable token. Deleting a handle leaves history intact. Expiry prevents access; it is not data deletion.

An embedding host must separately register `engine.NewResultGetTool` behind its configured guards and authorize every page with current workspace, session, task and versioned identity. `result_get(handle, offset=0, limit=8192)` goes through `call`, its budgets and observer. It returns a page, never an execution or a new completion admission. The host must retain the original call/result IDs and evidence when replacing text. The tiered compactor recognizes the recovery footer but does not follow it. Neither the default live runner nor old memory-only `program_output_read` receipts gain durable access.

## Live runner options (off by default)

- `engine.WithProgramForegroundBash()` permits `bash(command, timeout_seconds=0)`, `call("bash", ...)`, and ordered `call_many` entries through the same guarded local bash tool in interactive root Build. Program declares exclusive workspace access and a dispatch barrier. Plan, delegated tasks, managed background flags, auto-background patterns and asynchronous shell syntax cannot start nested bash. This is not OS containment: a foreground executable can itself start subprocesses. Keep sandbox, approval and command policies enabled.
- `engine.WithDurableProgramResults(authorize)` requires `WithToolOutputSink`, a session pinned with `WithToolOutputSession`, and the same authorized root task. The host callback receives the operation context and returns a nonempty policy/source revision or an error. Change that revision when access, schema or source semantics change. The guarded `result_get` tool checks authority on every page. New tasks, delegated calls and Plan mode cannot inherit a handle. A database reopen does not extend a handle's 15-minute lifetime or restore a task identity.
- Successful program emissions over 1 KiB may be shortened only when the original audit envelope is at most 1 MiB and its emitted projection exactly matches the model text. Raw stats, truncated/redacted data, attachments, effects, completion admissions and recovery pages are not substituted. `LiveRunner.ProgramResultSavings()` reports committed handle count and saved model text bytes. A missing reference never triggers a replay.

Open **Ctrl+S → tools → Surface**. With `programmatic tools` enabled, interactive root Build scripts can use `call("write", {"path": path, "content": text})` for new files and `call("edit", args)` with fresh read anchors for existing files. Each call follows the direct tool’s permissions and guardrails. Neither is allowed in `call_many`. The old `program_edit` setting is ignored. `program foreground bash` remains opt-in. After an error, inspect actual effects before retrying. A sequence is not a transaction.

```python
# Independent checks: one foreground command per entry, with related reads.
rs = call_many([{'name': 'bash', 'args': {'command': 'git status --short'}},
                {'name': 'read', 'args': {'path': 'go.mod', 'limit': 10}},
                {'name': 'bash', 'args': {'command': 'git rev-parse HEAD'}}])
emit([r['data'] if r['ok'] and r['name'] == 'bash' and
      r['data'].strip().endswith('[exit 0]') and 'timeout' not in r['data'] else r for r in rs])
```

Read-only batches can run in parallel. With foreground bash enabled, a `bash` entry makes the entire `call_many` list run in input order, including reads. Batch admission and call budgets are checked before dispatch. Each command still has its own guards and result. A nonzero exit does not stop the list. For dependent work, use separate calls and check `ok`, a final `[exit 0]` and no timeout in `data`. Edits, background jobs and delegated shells are not eligible.

### Check model routing, not just tool execution

In a disposable Git checkout with a commit and a `go.mod`, enable foreground bash and ask:

> Check the branch, current commit, working tree status and Go version required by go.mod for my release.

With the same model and settings, repeat under `-prompt-profile compact` and `-prompt-profile standard` in fresh, resumed and compacted sessions. Compare the first investigation after any required planning step. Look for one `program` invocation containing a `call_many` with separate Git checks and a file lookup. Inspect the emitted script and nested calls, not `parallel_batches`: ordered groups correctly count as zero parallel batches. Record repeated results separately from tests that supply a script.

Check the controls too: Plan must not execute shell, disabled or delegated sessions must not nest it, background work stays direct, and a success-dependent second command must wait for a checked first result. Compare recorded Build system and tool-definition digests across restart when available; identical controls are deduplicated.

## Cache boundaries

Live guarded reads always dispatch. The loop tracker holds only digests and counts, not result bodies. Historical reads are explicit, scoped and non-executing. The semantic fingerprint incorporates the canonical kinds, uses, signature, scope, policy and schema, excluding volatile examples. The exact provider-facing roster can change when wording changes even without a semantic identity change. A stable session route is not proof of a provider hit. `RosterBytes` is pre-provider JSON, not billed tokens; count the extra requests when measuring recovery. In an offline 8 KiB fixture, preview-only reduced cumulative JSON by 6,513 bytes, while asking for a 128-byte page added approximately 11.5 KiB relative to inline output. This is workload-dependent and not a pricing claim.
