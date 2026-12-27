---
title: Code tools
description: The workspace-scoped toolset a coding agent actually needs, including a process manager for long-running commands.
---

`zkit/ai/tools/code` ships workspace coding tools. Mutations are rooted to
the workspace; reads are rooted by default and can be explicitly opted into
unrestricted paths. Shell commands start at the workspace root. Two more tools
live in sibling packages: [`web_fetch`](#web_fetch-and-web_search)
(`zkit/ai/tools/fetch`) and [`web_search`](#web_fetch-and-web_search)
(`zkit/ai/tools/search`).

| Tool | Notes |
|---|---|
| `read` | File reads with offset/limit + stable line hashes for anchored edits. Read-only; not automatically memoized. |
| `write` | **Creates only — refuses to overwrite.** Existing files are rejected with a validation error naming `edit` as the recovery path. |
| `write_append` | Optional append-only tool; `coderunner.RegisterStandardTools` does **not** register it. Hosts can add it explicitly for chunked files. |
| `edit` | Line/hash anchored edits from `read` output. Anchors usually survive line-number shifts from earlier edits; stale-anchor failures tell the model to re-read and retry with fresh anchors. |
| `grep` | Workspace-rooted search with glob filtering; not automatically cached. |
| `glob` | Workspace path enumeration by glob pattern. Returns labelled or JSON output. |
| `ls` | Structured single-level directory listing; not automatically cached. |
| `file_map` | Bounded repository file overview, optionally including tests. |
| `retrieve_code` | Search and retrieve relevant code chunks within a bounded result set. |
| `bash` | Shell execution; foreground returns inline, while managed background needs a process manager and returns a process ID. |
| `bash_output` | Read accumulated stdout/stderr from a background process, with cursor-based polling. |
| `stop_process` | Terminate a background process (SIGTERM with grace, then SIGKILL). |
| `list_processes` | Inventory of tracked processes — running and recently exited. |
| `save_plan` | Persist a plan-mode artifact to `.zarlcode/plans/<name>.md`. Scaffolds the plan file. |
| `save_plan_append` | Append chunks to a plan file — the structural partner to `write_append` for plan documents. |
| `update_plan` | Update the live structured plan rendered in the TUI plan pane. Drives step tracking (pending → in_progress → completed). |

`coderunner.RegisterStandardTools` registers `file_map` and `retrieve_code` alongside the core reads, writes, shell and plan archive tools. `write_append` is opt-in, and UI-specific tools such as `update_plan` are registered by their host. Read-only classification controls scheduling; caching requires a separate `runner.MemoSource` wrapper.

## Why write refuses to overwrite

This is a runtime invariant, not prompt guidance: the tool
*physically cannot* clobber an existing file, so a model whose
instinct is "rewrite the whole file" is forced through the
read → edit loop instead. Small-model benchmark runs show the
refusal fires on a substantial fraction of exercises and
consistently improves correctness — wholesale rewrites of existing
files are rarely the right move and frequently destroy code the
model never read.

## bash and the process manager

`bash` doesn't just exec and block — that would wedge the loop the
first time the model starts a dev server.

1. Short-lived foreground commands run synchronously and return output inline. Check the final `[exit 0]` and absence of timeout; a returned tool result alone does not prove command success.
2. With a process manager, direct `background: true` requests and recognized long-running commands return a process ID. `program` admits only foreground shell calls when the host enables them; background jobs stay direct. A foreground timeout is not a successful launch.
3. `bash_output(id)` reads the buffer; `stop_process(id)` terminates (SIGTERM, then SIGKILL after grace); `list_processes` is the inventory.

The host owns the process manager. On shutdown, call `pm.KillAll(ctx)` to stop tracked jobs. Use a cleanup context that is still live; a foreground timeout does not turn a command into a managed job.

## Ordered foreground checks

In zarlcode, programmatic tools are on by default. **Program foreground bash** and **program edit** are separate settings, both off by default. Find them in **Ctrl+S → tools → Surface**. They apply to the interactive root task in Build, not to delegated or headless tasks.

With foreground bash enabled, group independent checks in one `program` invocation. Use one `call_many` entry per command and include related reads when available:

```python
rs = call_many([
    {'name': 'bash', 'args': {'command': 'git status --short'}},
    {'name': 'read', 'args': {'path': 'go.mod', 'limit': 10}},
    {'name': 'bash', 'args': {'command': 'git rev-parse HEAD'}},
])
emit(rs)  # inspect every bash entry for ok, final [exit 0], and no timeout
```

Read-only groups can run concurrently. A shell entry makes the whole list run in input order. Each entry still needs permission, and a nonzero exit need not stop later calls. Inspect **each** command's status, not only the last entry. When one operation depends on another, use separate calls and require `ok`, a final `[exit 0]` and no timeout in `data` before continuing. Keep background jobs direct and edits out of batches. See [tool manifests](/zarlmono/tools/#tool-manifests).

## Sandboxing

Shell execution composes with `zkit/agent/sandbox`: kernel-enforced
confinement via a Landlock filesystem allow-list plus an optional
empty network namespace. The sandbox is enforced by the kernel, not
by string-matching the command — `bash` runs whatever it runs, and
the kernel says no to anything outside the allow-list. (Linux only;
on other platforms the policy guardrail below is the only line of
defence.)

The [shell-policy guardrail](/zarlmono/guardrails/) is the advisory
layer in front of this: it rejects the obviously destructive
patterns before they execute, sandbox or not.

## The plan system

Three tools form a plan persistence and display pipeline:

- **`save_plan`** creates `.zarlcode/plans/<name>.md` — a markdown
  artifact the user can revisit, edit, or share. Writes are locked to
  the plans directory.
- **`save_plan_append`** appends chunks to plans beyond the single-call content cap; unlike ordinary code-file append, it is included in the standard registration.
- **`update_plan`** feeds the TUI's structured plan pane: an ordered
  list of steps each in `pending`, `in_progress`, or `completed`
  state. The plan pane renders live as the agent works.

Together they let the agent produce a plan in PLAN mode, then track
execution step-by-step in BUILD mode — all visible to the user through
the TUI without reading raw tool output.

## web_fetch and web_search

These live in sibling packages under `zkit/ai/tools/` rather than
`code/` because they aren't workspace-scoped, but they register into
the same registry:

- **`web_fetch`** (`zkit/ai/tools/fetch`) — HTTP GET with automatic
  chromedp fallback for JavaScript-heavy pages. SSRF protection via
  transport-level IP dial guard. Capped output (200k chars).
- **`web_search`** (`zkit/ai/tools/search`) — uses one stable tool
  contract with selectable SearXNG and Brave Search API backends. Both return
  the same labelled or JSON output. Default 10 results, hard cap 25. SearXNG
  remains the self-hosted default; Brave avoids scraper throttling through its
  independent licensed index.