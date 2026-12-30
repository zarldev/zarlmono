# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [zarlcode/v0.27.1] — 2026-12-29

### Fixed

- Pin zarlcode to zkit v0.27.1 so native filesystem tools honor sandbox-off mode.

## [zarlcode/v0.27.0] — 2026-12-27

### Added

- Use typed tool manifests and request policy to check calls at dispatch. Plan and Build can show the same tools. Plan permits inspection, bounded collaboration and saved plan artifacts, but blocks general edits and shell execution.
- Let the root agent switch between Plan and Build during an authorized task. A mode change cannot lift a read-only restriction. `Shift+Tab` remains the manual override.
- Group independent foreground shell checks and related reads in one `call_many` when **program foreground bash** is enabled. A shell entry makes the entire group run in order, not in parallel.
- Configure LiteLLM route protocols and cache markers in the provider editor. Use `--protocol` and `--rate-card` for the initial target without changing saved settings.
- Add `zarlcode quick-ask` for newline-delimited JSON clients. `--capabilities` reports the protocol version; local actions require `--allow-actions`.
- Add durable replay verification, paged transcript append, tool-result handles, cache-policy persistence, session-copy support, and migration 00045.
- Add first-class headless, child, auxiliary, compaction, and independent inference accounting with retry snapshots, recorded evidence, and validation diagnostics.
- Add Google Interactions streaming and continuation support, OpenAI/Codex input-fidelity handling, provider observations, and interrupted-usage capture.
- Add new recovery, persistence acknowledgement, checkpoint-latency, transcript observation, and tool-efficiency diagnostics.
- Add the night-instrument theme and refreshed intro/vault presentation.

### Changed

- Make delegation, child admission, swarm lifecycle, and cleanup ownership explicit and recoverable instead of relying on detached work.
- Keep canonical session transcripts separate from compactable provider context while preserving drafts, interruptions, plans, diffs, tool results, usage, and lifecycle evidence across resume and compaction.
- Align prompts, agent guidance, and workflow documentation with the policy surface, bounded orchestration, ordered batches, and visible verification workflow.
- Extend provider routing and pricing metadata for model capabilities, cache policies, reasoning controls, protocol selection, and child targets.
- Update the documentation site to Astro 7.5.3 and Starlight 0.43.3.

### Fixed

- Preserve actionable checkpoint failure context and classify unavailable session storage as a typed error.
- Prevent stale replay links, stale admissions, duplicate provider accounting, and recovery paths from inventing successful work.
- Bound checkpoint and transcript work by session size and avoid recursive replay-blob copies through SQLite.
- Preserve structured Codex inputs and reject unsupported input parts before credentials are requested.
- Create session exports, logs and files recreated from checkpoints with owner-only permissions on POSIX systems. Existing workspace files retain their modes.
- Attribute judge requests to the model resolved by the provider registry, including its default when no model was supplied or inherited.

### Upgrade notes

- Back up `~/.zarlcode/state.db`, credential-vault files, and workspace session data before upgrading or downgrading. This release adds SQLite migration 00045 and new durable replay, accounting, and observation fields.
- Build from source with Go 1.27.5 or later. Binary installations do not require a Go toolchain.
- Review the [safety and workspace access guide](https://zarldev.github.io/zarlmono/zarlcode-safety/), [sessions and transcripts guide](https://zarldev.github.io/zarlmono/sessions-transcripts/), and [provider setup guide](https://zarldev.github.io/zarlmono/zarlcode-providers/) before enabling new execution or routing policies.

## [zkit/v0.27.2] — 2026-12-30

### Fixed

- Keep display guidance separate from structured tool results and raw history, including when a `program` emits only selected fields from a nested call.

### Changed

- Report the failure stage, call counts, available byte counts and recovery status in `program` diagnostics without including scripts, arguments, output or receipt IDs.
- Update dependencies including chromedp, Google Gen AI, SQLite and `golang.org/x/crypto`.

## [zkit/v0.27.1] — 2026-12-28

### Fixed

- Make native filesystem tools honor sandbox-off mode, allowing host paths consistently with direct Bash while retaining workspace confinement when sandboxing is enabled.

## [zkit/v0.27.0] — 2026-12-27

### Added and changed

- Add typed tool manifests, capability and usage metadata, policy evaluation, ordered program batches, read tracking, nested output handling, and settled-effect accounting.
- Add typed computer rendering, a latest-frame control loop and an optional X11 backend for host-selected windows. This does not expose a new model-facing desktop tool.
- Update Google GenAI to v1.83.0 while retaining Gemini v1beta routing, strict Interactions response validation and opaque LiteLLM aliases. Reject whitespace in native model paths before dispatch.
- Avoid panics on non-comparable enum values and preserve exact JSON number comparisons in either operand order.
- Add runner metadata and provider observations, compaction and auxiliary accounting, child-task lifecycle ownership, retry snapshots, and durable inference evidence.
- Add Google Interactions, OpenAI/Codex input-fidelity support, new model capability and pricing metadata, route/cache policy handling, and interrupted usage preservation.
- Add durable tool-result handles, replay-writer verification, paged transcript support, checkpoint progress, and migration 00045.

### Upgrade notes

- zkit v0.27.0 requires Go 1.27.5 or later. Review the [tool manifest](https://zarldev.github.io/zarlmono/tools/#tool-manifests) and [provider](https://zarldev.github.io/zarlmono/providers/) contracts when updating a host. Applications using an injected Gemini client for Interactions must select `v1beta` explicitly.

## [Unreleased]

### workspace and other modules

- Add opt-in SWE-bench static experiments and bounded one-round harness refinement, with isolated probes, private evidence receipts, score-blind projections and no automatic promotion of generated guidance.
- Add a scripted swarm experiment example and report-only code-risk tooling; strengthen repository-local link confinement against symlink escape.
- Refresh scripted swarm board reads when a newer observation arrives before the next response, preventing a stale page from ending an otherwise ready evidence chain.
- Align examples and swebench-eval with the separately published zkit and zarlcode v0.23.0 modules; tidy their standalone dependency graphs without adding downstream release tags.
- Update the documentation site to Astro 7.5.3 and Starlight 0.42.7, with patched transitive dependencies. Building the site requires Node >=22.23.4.
- Extract the zarlos helper from the monorepo workspace and install tasks. It is not part of the zkit or zarlcode release artifacts; examples and swebench-eval also retain their own release lifecycles.

## [zarlcode/v0.26.0] — 2026-12-18

- Resume the workspace's active conversation first with `--continue`, even if another session is newer. Avoid scanning the full session list when the active conversation opens successfully.
- Keep unsent text and image-only drafts through manual compaction and shutdown recovery. Retry a failed save without requesting another summary.
- Improve startup and timeline responsiveness in long sessions. Wait for cancelled work to finish before closing resources it still uses.
- Count nested tool calls in session totals and avoid counting provider usage twice when replaying saved results.
- Set a trusted LiteLLM gateway per workspace with `Ctrl+S` → Providers → LiteLLM → `e`. Restart to apply the address. The LiteLLM key remains global.
- Start new configurations with `openai-codex/gpt-6.3-astra` at high reasoning effort. Existing model selections are unchanged.
- Choose Gemini 4 Carbon, Neon or Hydrogen and Claude Fable 5.2 in the model picker without changing provider defaults or saved selections.
- Submit one new turn to a settled exact checkpoint from Go with `engine.OpenContinuation`, without starting the TUI.

## [zkit/v0.26.0] — 2026-12-18

- Accept a LiteLLM gateway root with a reverse-proxy prefix in `backends.BuildConfig.BaseURL`. Reject URLs containing credentials, a query, or a fragment.
- Verify long session histories in bounded pages while checking the chain across page boundaries.
- Preserve usage and pricing observations for interrupted provider calls and distinguish cancellation from a completed stream.
- Add context and standard API rates for Gemini 4 Carbon, Neon, Hydrogen and Claude Fable 5.2. Include cache reads and Fable writes with known lifetimes in registry estimates. Accept `xhigh` thinking on Neon.
- Preserve large integers and exact decimals through structured tool dispatch and replay. Raw `ToolParameters` now carry `json.Number` rather than `float64`; use `Int`, `Float`, or typed `DecodeArgs` instead of direct float assertions.

## [zarlcode/v0.25.0] — 2026-12-13

- Save and resume Codex sessions after a tool returns an empty string, such as a read past the end of a file. Preserve the original result and continue to reject missing or mismatched tool replies.
- Keep indexed tool-shaped examples as assistant text across consecutive session saves.
- Resume ordinary Gemini and Vertex sessions with ordered native text, thought signatures and tool calls intact. This does not enable exact rewind for Google providers.

## [zkit/v0.25.0] — 2026-12-12

- Select `gpt-6.3-astra` with OpenAI or Codex without changing the default model. Use reasoning efforts from low through max.
- Estimate OpenAI standard token charges for GPT-6.3 Astra, including cached input and the long-context tier above 272,000 prompt tokens. Codex subscriptions remain unmetered.
- Route LiteLLM aliases through explicitly selected protocols and cache policies. Resolve model capabilities and estimate token costs from cached model metadata.
- Persist route settings and provider accounting in SQLite. Schema migrations 36–44 require a compatible build to reopen the database.
- Keep indexed and native provider text out of the runner's tool-call fallback. A JSON example in a response no longer dispatches a synthetic call when the provider supplied native output.

## [zarlcode/v0.24.0] — 2026-12-07

- Search saved sessions across workspaces, see which workspace owns a result, and keep the selection and caret stable while editing.
- Preserve a newer draft when confirming a stale delete. Clear only the matching active session, and reject rename or pin actions that would overwrite another writer's change.
- Preserve non-UTF-8 message bytes when saving and reopening ordinary sessions. This prevents new data loss; it cannot recover bytes already replaced by an older save.

## [zkit/v0.24.0] — 2026-12-07

- List session summaries across workspaces and read a saved session with its content version in one operation.
- Atomically delete an unchanged session and clear its matching workspace selection. Rename and pin operations can now check workspace ownership and reject stale metadata without rejecting unrelated draft edits.

## [zarlcode/v0.23.0] — 2026-11-01

### added

- Add recorded foreground swarm activations with terminal start/stop control, durable BEFORE checkpoints and settled conversation history.
- Account for swarm root, child, planner, judge and compactor inference through the shared scope, without double-counting task-local totals. Report compactor usage separately from the active model's context occupancy and prices.
- Add asynchronous inspector snapshots and cached prompt layout, together with terminal performance and usage diagnostics that distinguish missing usage from reported zero.
- Add shared workspace/app/global appearance selection, live preview, reset-to-inherit and the `ansi-bbs` default, while retaining explicit legacy theme preferences.
- Add Podman Compose support for managed SearXNG, including rootless setups. Initial runtime selection falls back when the Docker Compose availability probe fails; subsequent operations retain the recorded owner and startup requires a valid JSON search response.

### changed

- Reuse shared terminal chrome and image helpers, and reduce repeated transcript copying, queued-output work and redraw overhead while retaining original visible output.
- Keep recorded session cache routes stable across turns and resume without reusing execution task identities.
- Use the owned pursuit supervisor for headless attempts and independently bounded Git observations; dependency cleanup waits for owned attempts and probes to finish.
- Refresh terminal dependencies, including Bubble Tea 2.1.0, and use the shared ChromeDP v0.21 browser implementation.
- Change the unconfigured exploration and judge model default from `deepseek-v4-flash` to `deepseek-flash`. Explicit saved selections remain authoritative.

### fixed

- Cancel and drain advisory inspection before ordinary, queued or swarm foreground admission, retaining the first pending request and rejecting stale session or generation results.
- Cancel separately dispatched recorded swarm work when its owner closes, and durably settle unsuccessful activations without inventing success.
- Restore provider/model selection atomically with the active session; prevent model inheritance across unrelated provider scopes and stale target changes during checkpoint admission.
- Reset unknown restored-target context budgets instead of inheriting an unrelated larger window; respect explicit endpoint and registry context limits for root and child routes.
- Preserve provider-native replay, Google continuation data and original transcript bytes through compaction, autosave, export and resume.
- Surface SearXNG engine failures and availability diagnostics rather than presenting degraded searches as unqualified success; preserve customized service manifests and upgrade only the exact previous bundled manifest for SELinux.

### upgrade notes

- Requires **zkit v0.23.0**. Source consumers must use that published dependency rather than combining the new application with an older shared library.
- Shared appearance choices use the user-config `zarl/appearance.db`. Shared workspace and app choices override the corresponding legacy theme preference; a legacy global theme still acts at app scope and takes precedence over a shared global choice. Reading defaults does not create the database. Reset-to-inherit also removes the matching legacy theme key, never credentials or unrelated settings.
- Managed SearXNG remembers its Compose runtime under `~/.zarlcode/services/`; later stop/log operations use that owner rather than silently switching engines. These lifecycle changes do not automatically install or restart a host service during upgrade.
- Keep backups of session state, credential-vault files and appearance data before upgrading or downgrading; do not assume older binaries understand newly persisted replay and diagnostic fields.
- This remains a terminal release. Experimental desktop/workbench code is excluded, and no new Plan-mode shell permission is introduced.

## [zkit/v0.23.0] — 2026-10-31

### added

- Add explicit `agent/inference` accounts and scopes for lazy provider-invocation admission, invocation-count caps, reported-token soft thresholds, aggregate usage and settlement on success, failure, cancellation or early stop. Unscoped calls remain outside the account.
- Add a one-use `pursue.Supervisor` with registration-before-launch, Stop/Join, owned polling and detached late-attempt results, while retaining the standalone Drive contract.
- Add compaction inference metadata and `CompactionSettled` events, including failure-time usage, with explicit attribution separate from runner task totals.
- Add `runner.WithAdditionalToolGate` for intersecting inherited tool restrictions without changing the replacement behavior of `WithToolGate`.
- Add reusable `tui/appearance`, `tui/chrome` and `tui/termimage` packages for scoped appearance, consistent terminal framing and bounded image presentation.
- Add reasoning-token usage subtotals and a presence flag; expose supported provider thinking, verbosity, parallel-tool and prompt-cache controls without treating missing usage as zero.

### changed

- Reserve asynchronous spawn capacity and cancellation ownership before planner or resolver work, atomically transfer preparation to a child, and include preparations in parent/group drain and completion readiness.
- Preserve complete recent tool exchanges during pressure compaction, along with native continuation/action boundaries and canonical observations. Host-generated excerpts remain request-only projections.
- Migrate browser sessions, fetch extraction and workspace consumers to ChromeDP v0.21's typed action APIs.
- Update the provider dependency graph to OpenAI Go v3.89.0 and Google Gen AI v1.76.0 while retaining the validated Anthropic v1.80.0 / jsonschema v0.14.0 pair.
- Refresh model capabilities, context-window and billing-route metadata; improve Google media validation/output handling and provider quota/reset reporting.

### fixed

- Prevent planner, requested or authored child modes from widening an ancestor's mode or arbitrary tool gate, in synchronous and asynchronous delegation.
- Retain pending automatic-completion evidence until admission, distinguish receiving enrollment from lifetime binding, and preserve useful results across timeout settlement.
- Keep failed or cancelled compactor usage observable, avoid false provider attempts when inference admission is denied, and preserve per-task usage semantics under aggregate accounting.
- Surface SearXNG engine and partial-search diagnostics; render numeric and Boolean program-schema enums as valid JSON without changing bounded-wave budgets or whole-batch policy checks.
- Keep secret-redaction behavior compatible while avoiding unnecessary regular-expression passes on ordinary ASCII output.

### upgrade notes

- **Source compatibility:** `runner.CompactionSink` (and therefore `runner.EventSink`) now includes `OnCompactionSettled(context.Context, runner.CompactionSettled)`. Explicit sink implementations must handle it or deliberately embed `runner.NopSink`; adapters that consume compaction usage should forward it rather than silently discard it.
- `llm.Usage.ReasoningTokens` is part of completion usage, not an additional token total. Check `ReasoningTokensReported` before interpreting zero; aggregate token limits are based on reported usage, not a hard cost or pre-reserved token budget.
- A supervisor Join deadline bounds the caller's wait, not the lifetime of unfinished work. Keep dependencies alive until the owner has joined; arbitrary external watchers remain externally owned.
- Direct ChromeDP callers must adapt to the selected v0.21 API. Upgrade the shared library before repinning application and example modules, and verify those consumers outside `go.work`.

## [zarlcode/v0.22.0] — 2026-10-23

### added

- Add default-off, bounded memory-only recovery for oversized `program` final emissions, with guarded receipt paging and Settings → Tools control.
- Allow computer-tool exposure to be disabled independently without granting remote tools the reserved host names.

### changed

- Keep Plan/Build tool definitions stable while preserving dispatch-time restrictions, and deduplicate shared prompt guidance.
- Revoke retained output on successful conversation replacement or accepted shutdown; preserve it across turns, children, mode changes and compaction.
- Require explicit source provenance before local release preparation, preserving current upstream fixes during reconciliation.

### fixed

- Preserve a bounded recovery recipe through tiered compaction so retained middle and tail facts remain discoverable without replaying tools.
- Correct oversized plan guidance to start with a non-empty chunk before appending.

## [zkit/v0.22.0] — 2026-10-23

### added

- Add optional final-emission retention and `program_output_read`: 1 MiB per result, 8 MiB aggregate, 32 results, 15-minute expiry, opaque receipts and bounded UTF-8-safe JSON pages.
- Add metadata-only agent status inspection that does not observe a terminal summary or acknowledge completion delivery.

### changed

- Preserve bounded head/tail excerpts and recovery reference text during tiered compaction without changing default pressure thresholds or native replay boundaries.
- Reduce repeated tool-description text while retaining argument shapes, enum values and offset guidance.

### fixed

- Keep recovery failures and pages free of original completion admission references; revoke stale read/write capabilities on owner closure.
- Document and test exact plan reconstruction using a non-empty first chunk.

## [zarlcode/v0.21.1] — 2026-10-21

### fixed

- Make browser startup cancellable during caller cancellation and shutdown, retain ownership through cleanup, and report errors closing an unpublished session.
- Bound default spawn-target construction without recursively expanding targets before tasks can run.
- Honor cancellation during catalog, instruction and prompt discovery, and avoid blocking on special files encountered during discovery.
- Preserve the latest draft during shutdown while respecting protected recovery input and session-deletion barriers.
- Remove the unstyled reserved row above the composer without moving the input, status or styled separator; retain transcript-owned trailing padding.
- Recover from a missing terminal event after turn execution returns: clear stale working activity, preserve interrupted content and queued input, and report an unknown outcome without inventing a successful completion.

### upgrade notes

- Requires zkit v0.21.1. Publish and verify that module before publishing this consumer release.
- Agent, skill and hook definitions are limited to 1 MiB each. Oversized definitions are reported as errors instead of parsing or executing a truncated prefix.

## [zkit/v0.21.1] — 2026-10-20

### fixed

- Cancel pending MCP connection setup during registry shutdown, revoke active calls before draining, and join concurrently disconnecting clients.
- Preserve caller cancellation when reading MCP HTTP error bodies and reject cancelled stdio writes before admitting them to the shared stream.
- Terminate owned subprocess groups during MCP stdio cleanup and Claude Code or dynamic-tool cancellation, including descendants holding inherited pipes.

## [zarlcode/v0.21.0] — 2026-10-19

### added

- Added separate plan/build model routes and speed controls, with coordinated runtime target changes and persisted preferences.
- Added deferred MCP tool discovery and explicit activation, with validated session-selection restoration rather than restoration of connection authority.
- Added Codex image generation into new workspace files, with optional workspace reference images.

### changed

- Refreshed conversation surfaces, assistant segment boundaries, readable tool input/output, live output previews and tool drawers.
- Restored every plan step and its full wrapped description in the independently scrollable sidebar. Ctrl+P now provides a progress overview, selectable step outline, focused detail reading and active/unfinished-step navigation, while retaining responsive saved-plan previews and quiet lowercase controls.
- Added a neutral trailing transcript-content row after the final entry and tool calls, separate from existing composer spacing; it scrolls with history and is excluded from copied text.
- Added richer cache-creation and cost accounting, and inspection-only records of prepared request controls.
- Updated built-in model routes, reasoning defaults and execution/delegation limits. Explicit saved preferences continue to take precedence.

### fixed

- Isolated sudo askpass helpers and sockets in private per-instance runtime directories outside the checkout, preventing repository symlink overwrites and cross-instance cleanup collisions.

### upgrade notes

- Requires the corresponding zkit v0.21.0 release. Publish zkit and wait for public Go proxy availability before updating the consumer dependency pin and publishing zarlcode.
- The new defaults disable the static shell guard and kernel shell sandbox, enable sudo askpass, and increase execution/delegation limits. Review these security and usage implications before adopting the defaults; saved explicit selections are not rewritten.
- Back up the state database together with its credential-vault files before upgrade if rollback may be needed. Migration `00035` adds persisted MCP activation hints; newly written control/history fields may not be readable by older binaries. Reverting the binary alone is not a supported rollback procedure.

## [zkit/v0.21.0] — 2026-10-19

### added

- Added discovery-first MCP negotiation, notification/session handling, explicitly approved loopback HTTP connections and server origin policy.
- Added deferred MCP exposure with metadata search and exact-definition tool activation/deactivation. Persisted selections do not grant endpoint, credential or approval authority.
- Added bounded live tool-output events, prepared-request control observations, and an optional image-generation provider interface with Codex support.
- Added in-process findings-board and goal-scoped swarm primitives. These APIs do not provide restart durability or remote delivery.

### changed

- Improved provider cache-creation/TTL usage and cost accounting, model metadata, reasoning/service-tier controls, structured output, continuation and stream termination handling.
- Kept canonical history separate from model-context compaction and attributed historical assistant excerpts to the host.
- Migrated the OpenAI SDK dependency from `/v2` to `/v3`, and refreshed provider SDKs while retaining the compatible Anthropic v1.80.0 / JSON Schema v0.14.0 pair.

### migration notes

- Custom `runner.ToolSink` and composite `runner.EventSink` implementations must implement `OnToolOutput(context.Context, runner.ToolOutputProgress)` or embed an appropriate `runner.NopSink`.
- Migration `00035_session_mcp_activations.sql` adds `sessions.mcp_activations_json`; session checkpoint branches preserve those activation hints.
- New replay control kinds and history fields require consumers to account for the expanded contracts. Back up databases before upgrade and do not assume older binaries can read newly written history.

## [zarlcode/v0.20.1] — 2026-09-23

### Fixed

- Restored durable first-turn dispatch, queued input, save retry, and ordinary resume for custom and other provider routes that do not support exact rewind. Exact checkpoint validation remains restricted to qualified routes.
- Replaced the fresh macOS interactive startup failure with explicit, remembered workspace consent to run without the Linux-only shell sandbox. Declining exits without changing settings; explicit sandbox-on requests and Linux startup still fail closed, and headless runs require an explicit opt-out.
- Reject unsupported provider switches in exact-checkpoint conversations before changing the live target or saved selection, with guidance to start a new conversation. Mixed ordinary history is never silently promoted to exact replay.
- Made the watched-provider panic regression fixture deterministic instead of racing a successful early-stop cancellation against the expected panic.

### Verification

- Added encrypted custom-provider save/restart coverage that rebuilds the registry, adapter, credentials and session from disk against a local test endpoint.
- Added native macOS startup CI covering explicit sandbox consent, decline, remembered preferences and credential restart, alongside existing Linux checks.

### Upgrade notes

- This patch keeps zkit at v0.20.0 and introduces no new database migrations. Existing backups remain useful; do not delete state to work around the v0.20.0 dispatch error.
- macOS still has no kernel shell sandbox. Interactive consent explicitly permits unconfined execution for one workspace; headless use requires a saved opt-out or `ZARLCODE_SANDBOX=0`.

## [zarlcode/v0.20.0] — 2026-09-23

### Added

- Added durable conversation checkpoints, rewind preview and branching, and saved-session recovery backed by canonical replay history.
- Added automatic child-result delivery for supported receiving providers, with parent-scoped routing and explicit status/await rereads still available.
- Added multimodal tool-result rendering and replay, terminal image support, richer web-tool output, and draft attachment recovery.
- Added offline, read-only `zarlcode doctor` checks for the running binary, home layout, state database file, and credential-vault presence with actionable status and exit codes.

### Changed

- Separated provider-attempt usage, live activity, event settlement, and durable session commits so cancellation, queued work, and save status remain distinguishable.
- Made Plan/Build transitions and provider/model changes coordinated runtime operations, preserving active-child and session ownership.
- Promoted the deterministic PTY onboarding, encrypted-credential, restart, unlock, resize, and shutdown walkthrough to a required CI golden workflow.
- Adopted the redesigned project website with a single documentation/deployment root, corrected usage and safety guides, and required whole-site browser, link, and accessibility checks.
- Refreshed compatible dependencies while preserving the validated Anthropic SDK/JSON Schema pair.

### Fixed

- Preserved raw tool results, attachments, reasoning, provider continuation, and child-result provenance across save, resume, compaction, and checkpoint replay.
- Hardened session save-conflict recovery, independent-writer detection, rewind activation, queued-turn reservations, OAuth cancellation, and shutdown settlement.
- Made Escape and Ctrl+C at the startup credential-unlock prompt exit cleanly instead of continuing with locked credentials, and covered the path in the PTY golden workflow.

### Migration notes

- Back up `~/.zarlcode/state.db` together with its credential-vault files before first launch if rollback may be required. Opening the database applies migrations `00029`–`00034`, including the Go-based `00031` tool-history schema repair; rollback to an older binary requires restoring the backup.
- Conversation rewind branches recorded history; it is not a rollback of external tool side effects or workspace files.

## [zkit/v0.20.0] — 2026-09-23

### Added

- Added durable session checkpoints and branches, canonical replay and model-context storage, pinned history capture, and tool-output history with execution provenance.
- Added parent-scoped automatic child-result admission through typed runner inputs, preserving host-observation provenance across history capture, compaction, and provider replay.
- Added provider-attempt usage and timing events, request/dispatch timing, and multimodal tool-result attachments across supported provider adapters.

### Changed

- Runner event callbacks now receive the publishing operation's context, with explicit input-admission and provider-attempt settlement events.
- Independent read-only tools now run concurrently by default, while writes and other non-read calls remain ordered barriers; settled results retain original call order.
- Simplified controlled provider construction to concrete return values and moved required-key validation to the provider registry boundary.
- Separated SQLite writer and reader ownership and strengthened transactional session/history persistence.
- Refreshed compatible dependencies while preserving the validated Anthropic SDK/JSON Schema pair.

### Fixed

- Joined cancelled and timed-out tool executions before returning, retained partial failure output, and prevented cross-parent reads from consuming another parent's automatic child result.
- Preserved tool attachments, raw arguments, provider-native continuation, and observation identity through compaction and replay.
- Corrected rooted glob traversal, workspace lifecycle handling, and conditional repair of historical tool-output schemas.

### Migration notes

- Update custom runner sinks to accept `context.Context` and implement the new input and provider-attempt callbacks, or embed `runner.NopSink` when ignoring those events is intentional.
- OpenAI, Anthropic, Claude Code, DeepSeek, llama.cpp, and Ollama `NewProvider` constructors now return only a concrete provider pointer; remove the obsolete constructor error handling and validate external configuration at its boundary. Google provider construction still returns an error.
- `WithToolConcurrency(1)` retains sequential tool dispatch. Omit the option for the new read-only parallel default; explicit values above one continue to opt into broader parallel dispatch.
- Back up application databases before applying migrations `00029`–`00034`; migration `00031` is registered in Go and intentionally has no SQL file. Restore the backup when reverting to an older binary.

## [zarlcode/v0.19.0] — 2026-09-06

### Added

- Added passphrase credential-protection controls with `keys protect status|on|off`, interactive unlock and migration flows, and fail-closed non-interactive startup.
- Added runtime browser and environment controls, direct Agent activity access from the `Ctrl+K` palette, and OpenAI Codex `gpt-6-astra` model selection with low through max reasoning effort.

### Changed

- Strengthened transcript save, reopen, resume, export, crash recovery, conflict handling, and workspace ownership while preserving exact tool-result and nested sub-agent identity.
- Persisted MCP endpoint, token, and authentication intent atomically, and reject connections when required authentication cannot be established.
- Refined Settings into individually headed panes with clearer navigation, save feedback, provider/model editing, and credential state.
- Hardened release validation and deterministic artifact, checksum, provenance, and Homebrew publication checks.
- Pinned the standalone zarlcode module to `zkit/v0.19.0`.

### Fixed

- Prevented stalled sudo askpass socket I/O from blocking cancellation and shutdown.
- Prevented tool output from crossing session boundaries, divergent transcript conflict retries, foreign-workspace recovery, and unsupported stored transcript or credential representations.

### Migration notes

- Back up `~/.zarlcode/state.db` together with `~/.zarlcode/master.kdf` before first launch if rollback or credential recovery may be required. Opening the database applies migrations `00027` and `00028`; older binaries require restoring the backup.
- Passphrase protection is now the default. Existing plaintext credential rows remain unavailable until an interactive unlock migrates them atomically; headless startup never prompts and leaves protected credentials locked.
- Legacy `master.key` vaults and version-1 encrypted credential rows are retained but unavailable until the affected credential is explicitly re-entered.

## [zkit/v0.19.0] — 2026-09-06

### Added

- Added passphrase-derived credential protection with database-wide policy controls, transactional migration of stored provider and MCP credentials, and fail-closed handling for locked or unsupported credential formats.
- Added provider-native continuation and reasoning state across runner and compaction boundaries, plus the OpenAI Codex `gpt-6-astra` preset with its 1,050,000-token context window and reasoning-effort variants.
- Added durable transcript format and workspace ownership metadata, explicit MCP authentication intent, bounded dynamic MCP connections, and embedded compaction, handover, and delegation prompt contracts.

### Changed

- Provider construction now resolves credentials only from explicit `BuildConfig` values or a caller-supplied settings service; environment-variable credential fallback is no longer available.
- Runner event delivery now preserves exact model, tool-execution, task, and session identity while enforcing cancellation-aware shutdown and session boundaries.
- Require Go 1.27.0.

### Fixed

- Allowed `agent_await` without `task_id` to return the sole unread terminal sub-agent result while retaining explicit selection when tasks are ambiguous.
- Hardened atomic filesystem and cache writes, HTTP retries and protocol limits, in-memory message delivery, MCP shutdown, and transcript conflict recovery.

### Migration notes

- Consumers must supply provider credentials through `BuildConfig.APIKey` or a settings service. Back up application state before applying schema migrations `00027` and `00028`; legacy `master.key` vaults and version-1 encrypted credential rows require explicit credential re-entry.

## [zkit/v0.18.0] — 2026-09-02

### Added

- Added canonical session transcript persistence with ordered typed entries, monotonic revisions, checksums, atomic SQLite reads and writes, strict integrity validation, interrupted-lifecycle recovery, and cascade deletion.
- Added repository-managed SQLC `v1.31.1`; regenerate committed database code with `cd zkit/db && go tool sqlc generate` after query or migration changes.

### Changed

- Separated renderer-independent transcript history from compactable provider context, and propagated task/turn ownership through plan and diff events.
- Tightened context, plan, and Tea sink ownership: compactor and event handoffs are cloned, and the sink now owns and joins its pump goroutine on shutdown.
- Normalized session storage from `history_json` to `context_json`; session queries explicitly omit the retired `tool_trace_json` column so normalized and mixed historical schemas can be read safely.

### Fixed

- Fixed session resume after migration when the local database no longer contains `tool_trace_json`.
- Fixed transcript payload and revision validation so malformed or contradictory updates fail atomically.

## [zarlcode/v0.18.0] — 2026-09-02

### Added

- Added a canonical, renderer-independent transcript for user/assistant text, reasoning, tools, diffs, plans, skills, compaction notices, and nested sub-agent lifecycle events.
- Added durable composer drafts, transcript-backed Markdown export, richer saved-session search/rename/pin/delete controls, command-palette and clipboard actions, terminal notifications, and best-effort sleep inhibition.

### Changed

- Resume verifies transcript revision, checksum, ordering, parent links, and lifecycle states, recovers interrupted entries, then rebuilds the TUI from canonical records. Provider context remains separately compactable.
- Transcript persistence uses immediate semantic-boundary writes, debounced streaming updates, and save/delete barriers.

### Fixed

- Fixed resumed sessions losing tool activity and other rich timeline state by restoring directly from canonical transcript entries.
- Fixed session creation followed by resume against normalized databases that do not expose `tool_trace_json`.

### Removed

- Removed the legacy history/tool-trace reconstruction path. Sessions with missing, empty, or corrupt canonical transcripts are rejected rather than resumed with partial reconstructed history.

### Migration notes

- Opening an existing state database applies migrations `00025` and `00026`. Back up `~/.zarlcode/state.db` before first launch if binary rollback may be required; older binaries cannot open the newer schema without restoring that backup.

## [swebench-eval/v0.4.0] — 2026-09-02

### Added

- Added verified re-drive controls with optional prior-thread carryover, official verifier feedback, and persisted `verified`, `attempts`, and ordered `attempt_verdicts` telemetry.
- Added `sweeval -version` with release ldflags, module metadata, and VCS fallbacks.

### Changed

- Reports distinguish final grader resolution from in-run verified success and label evaluator errors, resolved/unresolved scoring, verified attempts, and unverified attempts deterministically.
- Historical rows with zero/empty verification fields mean telemetry was not recorded; they do not represent a newly verified failure.

### Fixed

- Fixed result loading so persisted verification telemetry round-trips through `ListResultsForRun`.

### Migration notes

- Migration `00004` adds verification telemetry with backward-compatible defaults. Downgrading removes those columns and their recorded data.

## [examples/v0.5.0] — 2026-09-02

### Added

- Added deterministic runnable examples for application-owned HITL/workflow checkpoint-resume, local MCP discovery/calls/notifications, dynamic tool lifecycle, skill discovery, notification drain, Linux Landlock sandboxing, and JSONL runner/workflow tracing.
- Added a feature-to-example coverage matrix linking every advertised major capability to runnable code and deeper documentation.

### Changed

- Corrected example commands and clarified which examples need providers, browsers, external services, or Linux Landlock.

## [zkit/v0.17.0] — 2026-09-01

### Changed

- Published the provider, runner, tool, workspace-coordination, preferences, cache, MCP, and lifecycle contracts required by the zarlcode conformance release.
- Migrated zkit-owned tests to external black-box packages and tightened cancellation, redaction, deterministic concurrency, and process ownership coverage.

## [zarlcode/v0.17.0] — 2026-09-01

### Changed

- Pins the standalone zarlcode module to zkit/v0.17.0 so published builds include the conformance, lifecycle, persistence, provider, and black-box testing changes.
- Supersedes the unpublished zarlcode/v0.16.0 tag, whose standalone build correctly rejected the stale zkit/v0.16.0 dependency.

## [zarlcode/v0.16.0] — 2026-09-01

### Changed

- Completed a repository-wide design and style conformance pass across all Go modules.
- Migrated owned tests to external black-box packages and enforced the policy in CI.
- Unified session and draft persistence ordering, surfaced preference persistence errors, and restored grouped tool-call rendering when resuming conversations.
- Tightened context propagation, goroutine/process ownership, queue cancellation, cache health checks, and evaluation driver validation.
- Expanded release, provider wire-contract, MCP cancellation/redaction, and deterministic concurrency coverage.

### Fixed

- Prevented stale draft, clear, and full-session writes from racing during session transitions and shutdown.
- Fixed restored conversations rendering each tool call as a separate assistant message instead of one tool collection.
- Removed unmanaged background shell execution and joined evaluation/example server goroutines.

## [zarlcode/v0.15.0] — 2026-08-28
`zarlcode/v0.15.0`

### Added

- Added opt-in sub-agent delegation settings, bounded iteration/depth/fan-out/concurrency/runtime controls, asynchronous spawn lifecycle tools, agent activity, and task ownership tracking.
- Added plan-aware delegation, responsive working-set/process views, local service controls, sudo askpass handling, and persistent provider/model discovery states.

### Changed

- Reworked the terminal UI around open full-screen utility surfaces, standardized context/body/footer modal regions, scrollable Help and Plan panes, clearer settings scope/editing/theme states, and compact narrow-terminal navigation.
- Unified transcript, composer, dashboard, sidebar, status, picker, provider, file, diff, inspector, history, and plan visual grammar with explicit semantic state labels.

### Fixed

- Recovered sub-agent panics into terminal task results, hardened shutdown ownership, bounded metadata/model lookups, enforced workspace sandbox modes, and made numeric resource validation actionable.
- Preserved selection, active context, and close/back actions across utility surfaces and pickers at constrained terminal sizes.

## [zkit/v0.16.0] — 2026-08-28
`zkit/v0.16.0`

### Added

- Added explicit spawn enablement, lifecycle ownership, asynchronous start/list/await/cancel support, per-profile iteration limits, fan-out/concurrency/runtime budgets, and panic-safe child execution.
- Added sandbox work modes, task-ID propagation/ownership checks, coordinated application cleanup, and model metadata timeout controls.

### Changed

- Delegation now composes guardrails, profiles, recursion, planner routing, task scopes, and runtime budgets through one owned task group with deterministic shutdown.

### Fixed

- Prevented leaked child tasks and goroutines during cancellation, shutdown, panic, and terminal races; strengthened await/list snapshots and ownership validation.
- Made the Linux default-policy smoke test independent of user Git signing configuration.

## [zarlcode/v0.14.0] — 2026-08-26
`zarlcode/v0.14.0`

### Added

- Added a configurable `spawn_await_timeout` setting for bounded sub-agent waits.

### Fixed

- Named agents now honor the host-configured spawn iteration budget instead of silently stopping at a lower profile value.
- Agent lifecycle tools recover an omitted task receipt when the target is unambiguous and bounded waits return a running snapshot without cancelling work.
- The synthetic `program` boundary now traverses production guardrails while nested calls remain guarded exactly once.

## [zkit/v0.15.0] — 2026-08-26
`zkit/v0.15.0`

### Changed

- Decompose guardrails can exclude managed control-plane wrappers from retry and delegation accounting.

### Fixed

- Agent await distinguishes polling timeouts from parent cancellation and deadlines, resolves completion races, and reports explicit cancellation successfully.
- Program validates Starlark before execution and gives corrective guidance for invalid escape sequences.
- Agent lifecycle task selection and typed failure handling now remain consistent across await, status, stop, and list operations.

## [zarlcode/v0.13.0] — 2026-08-24
`zarlcode/v0.13.0`

### Fixed

- Model selection remains responsive by rendering models.dev context, capability, and pricing metadata exclusively from the warmed in-memory snapshot, with static metadata as the cold-start fallback.

## [zkit/v0.14.0] — 2026-08-24
`zkit/v0.14.0`

### Added

- Added non-blocking, in-memory-only models.dev lookups and cached provider metadata resolvers for latency-sensitive render paths.

## [zkit/v0.13.0] — 2026-08-24
`zkit/v0.13.0`

### Added

- Added variadic initial values to `zsync.NewSet` and `zsync.NewQueue`.
- Added independent snapshots for `zsync.Map` and `zsync.Queue`.
- Added atomic batch updates with `Set.AddAll`, `Set.RemoveAll`, and `Queue.PushMany`.

## [zarlcode/v0.12.0] — 2026-08-23
`zarlcode/v0.12.0`

### Changed

- Standardized agent configuration on canonical functional options.
- Configured spawn iteration budgets now take precedence over model-supplied values.

## [zkit/v0.12.0] — 2026-08-23
`zkit/v0.12.0`

### Changed

- Centralized `zapp` default initialization and removed redundant defensive checks.
- Standardized agent functional options on `options.Option[T]`.
- Configured spawn iteration budgets now take precedence over model-supplied values.

## [zarlcode/v0.11.0] — 2026-08-21
`zarlcode/v0.11.0`

### Added

- Added a full-screen transcript reader with user-turn navigation, search, stable line selection, range copy, and whole-message copy.
- Typing `@` in the composer now opens fuzzy workspace-file selection and attaches the selected text file to the next prompt.
- Added a dedicated agent activity screen showing delegated-agent status, task details, output, and elapsed time.
- The cockpit now reports separate live elapsed times for the current turn and current iteration.

### Changed

- Directory listings and previews in the file viewer now run asynchronously, cancel obsolete work, and discard stale results.
- Web-search provider changes apply to the live runner when settings close, without restarting Zarlcode.
- Interactive startup now renders before MCP and provider probes complete while holding the first prompt until the runtime is ready.
- Codex OAuth selections are validated against the account's live model catalogue; unavailable persisted models are replaced with a supported selection.

### Fixed

- Fixed a fatal recursive provider-error parser panic that could crash Zarlcode as soon as a conversation started and flood the terminal with stack output.
- Fixed conversation history disappearing or scrolling incorrectly after terminal resizes and display-scale changes.
- Fixed nested agent disclosure rendering and alignment of the collapsed `[+] agents` row with conversation content.
- Provider errors using top-level `detail` or `message` fields now render as concise user-facing errors.
- File previews reject symlinks escaping the workspace and bound image bytes and decoded pixel counts.

## [zkit/v0.11.1] — 2026-08-21
`zkit/v0.11.1`

### Changed

- models.dev metadata snapshots are retained in memory, stale snapshots remain available during refresh failures, and failed refreshes use retry backoff instead of blocking or repeatedly contacting the upstream service.
- Updated root tooling to golangci-lint v2.13.1 and adapted logging, message-bus, formatting, and provider code to its current analysis and dependency APIs.

### Fixed

- Codex response-stream terminal error handling consistently uses the provider error finish reason and preserves error events without duplicated literals.

## [zkit/v0.11.0] — 2026-08-19
`zkit/v0.11.0`

### Added

- `agent_spawn` now launches turn-owned sub-agents asynchronously and returns a task receipt immediately; `agent_status`, `agent_await`, `agent_stop`, and `list_agent_tasks` provide explicit inspection, joining, cancellation, and listing.
- Generated agent task states and workspace access levels make lifecycle and concurrency policy explicit.

### Changed

- Raised the minimum Go toolchain to 1.27.
- Root, named, and recursive agents share one turn-owned task group and workspace coordinator. Read-only children may overlap; implement children and conflicting parent writes are exclusive.
- Parent completion is held while child tasks are running or terminal summaries remain unread; turn shutdown cancels and joins all owned children.
- `zkit/docstore` redesigned around explicit `Record[Value]` identities: concrete `MemoryStore`/`MongoStore`, snapshot cloning at every boundary, and `ErrNotFound`/`ErrConflict`/`ErrInvalidRecord` replace the generic `Store[T]`, fluent `Query`, metadata side channel, and `ID()`/`SetID()` mutation ceremony.
- `zkit/ai/tools/dynamic.Catalog` is now one serialized owner: a single mutex covers store I/O and the in-memory snapshot, `RemoveContext(ctx, name) error` is idempotent, and the detached `Load`/`Add`/`Remove` background-context APIs are removed.
- `zkit/cache` returns `ctx.Err()` directly and no longer exposes `ErrCanceled`.
- `zkit/agent/checkpoint` exposes `checkpoint.ErrNotFound` with contextual wrapping across backends.

### Removed

- `zkit/filesystem` producer-wide interfaces and the SeaweedFS adapter; `OpenFile` returns `io.ReadWriteCloser` and capability interfaces live in consuming packages (`zlog.FileSystem`).
- `zkit/agent/trace` removed entirely (no production consumers; its exporter sink used detached `context.Background()`).
- `zkit/agent/sandbox.Policy.WithExecPath` and `zkit/agent/diffrecorder.Classifier.WithOverride` removed; callers use local launch-policy helpers.

## [zarlcode/v0.10.0] — 2026-08-19
`zarlcode/v0.10.0`

### Changed

- Raised the minimum Go toolchain to 1.27.
- Public catalogue/action names follow one grammar: `list_agents` / `agent_spawn`, `list_skills` / `skill_load` / `skill_create`, and `list_instructions` / `instruction_load`.
- `zarlcode/engine.NewSettings` is a pure composition seam (no context, I/O, logging, or goroutines); `OpenSettings` owns acquisition, migrations, registry reload, warm startup, and cleanup, with `Close` cancelling and joining the warm worker.
- Conversation execution uses one serialized transition, replacing the duplicated `runSpec`/`runSpecWithSetup` paths with coherent repaired-history and partial-terminal-history commits.
- Examples no-op cleanup returns removed; live provider assembly centralized in `examples/internal/exampleclient`.

## [zkit/v0.10.0] — 2026-08-18
`zkit/v0.10.0`

### Added

- Runner finalization warnings can fire before a context deadline, giving wall-clock-bounded coding tasks a last chance to commit useful work.
- Shell mutation analysis now identifies unscoped repository rewrites and additional interpreter execution tunnels used by unattended integrity guardrails.

### Changed

- Read-before-write distinguishes file creation from existing-file mutation across write, append, edit, and patch operations.
- Read-only shell commands and pipelines are allowed; mutation, redirect, opaque-interpreter, verify-mode, and test-fixture protections remain behavior-based.
- Plan-first permits behaviorally read-only shell inspection while continuing to gate workspace-changing commands.
- Tool mutation metadata and write-target extraction now classify process termination, patch paths, destinations, and safe output devices consistently.

## [zarlcode/v0.9.0] — 2026-08-18
`zarlcode/v0.9.0`

### Changed

- PLAN mode retains plan persistence and structured updates while exposing programmatic reads, computer observation, MCP/process inspection, and other read-only investigation tools.
- Programmatic read/search tools are enabled by default, with the direct read/search surface restored when explicitly disabled.
- Skill creation and process-control tools advertise mutation semantics so explore and verify sub-agents cannot change durable state through metadata gaps.

## [swebench-eval/v0.3.0] — 2026-08-18
`swebench-eval/v0.3.0`

### Added

- `--zarlcode-deadline-grace` forwards a wall-clock finalization warning window into the shared zarlcode runner configuration.

## [zkit/v0.9.1] — 2026-08-18
`zkit/v0.9.1`

### Added

- `coderunner.Tuning.IterationTimeout` allows consumers with slow-prefill local models to override the shared five-minute per-iteration wall-clock backstop while retaining the default when unset.

## [zkit/v0.9.0] — 2026-08-18
`zkit/v0.9.0`

### Added

- Code retrieval now labels and deterministically orders definition, test, and reference evidence so coding agents can assemble implementation context with fewer follow-up reads.
- Hashline edit failures now return bounded current-anchor windows for direct stale-edit recovery.
- Standard Go generated-file markers are detected: reads explain generator ownership, while edit and append tools refuse direct mutation before writing.
- Executive and handover compaction can preserve mechanical verification state and bounded unresolved tool failures in addition to plans, working files, and tool usage.

### Changed

- `grep` JSON output is now an object carrying query inputs, match count, truncation state, `max_results`, and `hits`, rather than a bare hit array.
- Read and retrieval truncation messages now identify the exact continuation controls (`offset`, `limit`, `max_files`, or `max_bytes_per_chunk`).
- Explicit invalid `agent_spawn.mode` values return a typed validation failure instead of silently falling back to the unrestricted implement mode.
- Tool-source wrappers forward task lifecycle cleanup so memo and guardrail state is released through composed source chains.

## [zarlcode/v0.8.0] — 2026-08-18
`zarlcode/v0.8.0`

### Added

- Reads and `retrieve_code` results now identify nearest applicable nested `AGENTS.md` / `CLAUDE.md` guidance without eagerly injecting instruction bodies into every request.
- Build-mode completion is evidence-aware: code changes without fresh verification receive one precise correction, failed checks are named, later edits stale earlier checks, and documentation-only changes remain unaffected.
- Executive and handover compaction now receive bounded session working files, tool counts, latest verification status, and unresolved failures from engine-owned operational state.
- Added architecture guidance documenting capability composition, inspection parity, reversible registration, and reconstructable model-visible state.

### Changed

- Incomplete structured-plan correction is prioritized before the one-shot verification correction at completion.
- Interactive, headless, programmatic, diff-recording, guidance, and mode-filter source layers now preserve task cleanup semantics.

## [swebench-eval/v0.2.0] — 2026-08-18
`swebench-eval/v0.2.0`

### Added

- Added `--zarlcode-stream-idle` to configure the maximum gap between provider stream chunks for slow-prefill local models.
- Added `--zarlcode-iteration-timeout` to configure the per-iteration wall-clock backstop independently of the stream-idle watchdog.

### Changed

- The in-process zarlcode driver passes configured stream-idle and iteration-timeout durations through shared `coderunner.Tuning`, keeping eval stall detection aligned with interactive zarlcode behavior.

## [zkit/v0.8.0] — 2026-07-31
`zkit/v0.8.0`

### Added

- `zkit/vault` now provides a versioned wrapped-DEK composition with bounded Argon2id headers, stable header/wrapped-key/envelope persistence encoding, explicit associated data, password rotation by DEK rewrapping, and close-to-wipe backend sessions.
- Wrapped-DEK tests cover wrong passwords, tampering, cross-record substitution, password rotation, closed sessions, malformed persistence, and unsupported versions.


## [zkit/v0.7.0] — 2026-07-30
`zkit/v0.7.0`

### Added

- zlog now supports independent JSON, plain-text, and console formats for file and stdout destinations through `WithFileFormat` and `WithStdoutFormat`.

### Changed

- zlog files default to structured JSON, while stdout defaults to terminal-aware console output. Console formatting never writes ANSI colour into files, and redirected stdout is uncoloured.
- `WithJSONOutput` remains available as a deprecated compatibility option, mapping to destination-specific formats.

## [zarlcode/v0.7.0] — 2026-07-30
`zarlcode/v0.7.0`

### Added

- zarlcode can create reusable Agent Skills through the new BUILD-mode `skill_create` tool. Skills use the portable `<name>/SKILL.md` package layout, become available in the live catalog immediately, and remain compatible with existing flat markdown skills.
- zarlcode transcript browse mode now supports visual line selection with `v`, keyboard range extension, and `y` clipboard copy. Copied text strips ANSI styling and timeline rails.

### Changed

- zarlcode materialises canonical user and workspace extension directories at launch so agents, skills, tools, and hooks have discoverable homes.
- zarlcode now depends on zkit v0.7.0.

## [zkit/v0.6.1] — 2026-07-29
`zkit/v0.6.1`

### Fixed

- Chrome-backed renderer integration tests are now explicit opt-ins via `ZKIT_CHROME_INTEGRATION=1`, so the generic full-module race job does not depend on launching Chromium under peak CI load.
- Renderer shutdown now waits for Chrome to exit before deleting its profile tree, preventing intermittent `directory not empty` cleanup failures.

## [zkit/v0.6.0] — 2026-07-25
`zkit/v0.6.0`

### Added

- Added `zsync.Set.AddIfAbsent`, an atomic insertion operation that reports which concurrent caller inserted a value.

### Changed

- `web_fetch` now reuses one tool-owned Chrome process across browser fallback requests, with isolated tabs, bounded concurrency, caller-aware cancellation, and deterministic lifecycle cleanup.

## [zarlcode/v0.6.3] — 2026-07-24
`zarlcode/v0.6.3`

### Added

- Shell policy gains an `off` mode: it drops the static shell guardrail from the chain entirely, so no bash command is parsed or blocked. A deliberate high-trust opt-in beyond `lenient`, which keeps the guardrail and only steps aside the ergonomic `cd`/redirect steers.

### Changed

- Picks up zkit v0.5.3 for the exported `NameShellPolicy` guardrail handle.

## [zkit/v0.5.3] — 2026-07-24
`zkit/v0.5.3`

### Added

- Exported the `NameShellPolicy` guardrail name constant, and `ShellGuardrail.Name()` now returns it, so consumers can drop the static shell guardrail via `Deps.Disabled` without a hardcoded string — matching `NameImprovementLoop`/`NameSkillHint`.

## [zarlcode/v0.6.2] — 2026-07-23
`zarlcode/v0.6.2`

### Changed

- Picks up zkit v0.5.2: the hashline `edit` tool no longer merges inserted text into a neighbouring line, and no longer shreds a range edit that shares its start with an insert.

## [zkit/v0.5.2] — 2026-07-23
`zkit/v0.5.2`

### Fixed

- The hashline `edit` tool keeps inserted text on lines of its own. An insert splices zero bytes, so — unlike a replace — it borrows no line terminator from what it displaces: an `insert_before`/`insert_after` whose `new_string` omitted the trailing newline fused onto the following line, and an `insert_after` on a final line with no newline fused onto the anchor line. The terminator now matches the file's own LF/CRLF, and a file with no final newline stays that way. This is the case v0.5.1 recorded as unaffected.
- A batch `edit` no longer corrupts a range edit that resolves to the same splice start as an insert (`insert_before` on the first line of a replaced range). Splices run from the tail, and the insert could go down first, shifting the bytes under the range's end offset so that splice landed mid-file — dropping the inserted text and resurrecting part of the replaced range. The wider range is now applied first. The fresh-anchor window returned by `edit` takes the same ordering, so it no longer reports shifted line numbers for that case.

## [zarlcode/v0.6.1] — 2026-07-22
`zarlcode/v0.6.1`

### Changed

- Picks up zkit v0.5.1: `grep`/`head` (and the grep family) run in bash again, the Anthropic static prompt prefix is cached with a 1-hour TTL, and hashline edits keep replaced lines newline-terminated.

## [zkit/v0.5.1] — 2026-07-22
`zkit/v0.5.1`

### Changed

- The shell policy no longer treats the grep family (`grep`/`egrep`/`fgrep`/`rg`/`ripgrep`/`ag`) or `head` as shell read-discovery helpers, so they run in bash — grep is routinely used to filter the output of real commands (`go test ./... | grep FAIL`), where blocking it was pure friction. `cat`/`sed`/`find`/`ls`/`tail` stay steered toward the workspace tools.
- The Anthropic static prompt prefix (tools + system) is cached with a 1-hour TTL so it survives the multi-minute idle gaps between turns, instead of being evicted at the 5-minute default and re-warmed at write pricing on resume. The rolling last-message breakpoint keeps the 5-minute default.

### Fixed

- The hashline `edit` tool keeps a replaced line newline-terminated when `new_string` omits the trailing newline, instead of silently un-terminating the line (merging it with the next) or dropping the file's final newline. Deletes and inserts are unaffected; files with no final newline are left alone.

## [zarlcode/v0.6.0] — 2026-07-22
`zarlcode/v0.6.0`

### Added

- Every guardrail is now configurable in Settings: test-edit (off/advisory/strict), improvement-loop, skill-hints, and shell-policy (auto/strict/lenient).
- Inline model picker in the providers settings panel — asynchronous model fetch, selection, and persist/switch without leaving the panel.
- Configurable response timeout: how long to wait with no output from the model before cancelling an iteration (default 90s; 0 falls back to the default).
- Manual compaction mode: turn off automatic compaction and get a cockpit warning when the context nears the compaction trigger, compacting on demand instead.
- Configurable per-task `agent_spawn` fan-out cap to bound a model that keeps firing sub-agents (default 8; 0 removes the cap).
- Handover compaction engine: clears the whole conversation and reseeds the model from a self-contained handover document written to `.zarlcode/handovers/`.
- Narrative VHS workflow demo and refreshed getting-started/docs.

### Changed

- Codex requests now carry a stable per-task `prompt_cache_key` so all iterations of a task share a cache route.

## [zkit/v0.5.0] — 2026-07-22
`zkit/v0.5.0`

### Added

- The hashline `edit` result returns fresh line/hash anchors around each edited region, so the model can chain further edits to a file without re-reading it.
- Anthropic provider caches the conversation prefix via a rolling ephemeral cache breakpoint on the last message, so large tool results are served from cache across turns rather than reprocessed each iteration.
- Codex Responses provider honours a `prompt_cache_key` request option for prefix-cache routing.
- Configurable stream-idle ("no response") timeout through `coderunner.Tuning.StreamIdle` (zero keeps the shared 90s default).
- Per-task `agent_spawn` fan-out cap in `StandardFanoutLimits` (default 8) so a task cannot fan out sub-agents unbounded.
- `compact` handover engine: collapses the whole conversation to a self-contained handover document and reseeds from it, with an injected writer for persistence.
- Exported guardrail name constants (`NameImprovementLoop`, `NameSkillHint`) so consumers can drop those guardrails via `Deps.Disabled` without hardcoded strings.

## [zarlcode/v0.5.1] — 2026-07-20
`zarlcode/v0.5.1`

### Fixed

- Browser-backed `computer_*` tool sessions now use the application context instead of the per-tool dispatch context, so a session created by `computer_observe` can be reused by later `computer_act` / `computer_observe` calls.

## [zarlcode/v0.5.0] — 2026-07-20
`zarlcode/v0.5.0`

### Added

- Immutable embedded prompt core with additive `~/.zarlcode/preferences.md` guidance and explicit `~/.zarlcode/prompt.override.md` full BUILD-mode overrides.
- Conservative migration handling for legacy `~/.zarlcode/prompt.md` files, including known shipped-seed detection.
- Prompt inspector metadata for active source, preferences source, resolution mode, and rendered prompt size.
- Golden rendered-prompt coverage plus resolver/materialisation/runtime-inspector regression tests.

### Changed

- `zarlcode init` no longer materialises the embedded system prompt into `~/.zarlcode/prompt.md` for new installs.
- Runtime prompt dispatch and inspector rendering now share the same resolved prompt path.
- Prompt rendering now gates tool-authoring and tool-registration guidance separately.
- Plan/build prompt text was tightened around durable preferences, plan persistence order, and tool capability claims.

### Fixed

- Existing users with untouched generated prompt copies now receive shipped prompt fixes again.
- Inspector output no longer diverges from the next provider request when prompt overrides/preferences exist.
- Stale prompt prose was corrected, including the plan-mode keybinding claim, a malformed `agent_spawn` sentence, and a concatenated markdown heading.

## [zkit/v0.4.0] — 2026-07-15
`zkit/v0.4.0`

### Added

- Provider-neutral `program` tool support for bounded, read-only Starlark fan-out over existing guarded tool sources.
- Programmatic read policy wiring for coderunner, including explicit allowlists for read/search/catalogue tools and bounded `call`, `call_many`, and `emit` execution.
- OpenAI Responses API request/stream handling, model plan metadata, endpoint kind, reasoning effort, and token-limit support.
- Session message-count storage migration and query plumbing.

### Changed

- Runner and guardrail event/context accounting now carries richer task/tool metadata for fan-out and context-breakdown reporting.
- Structured tool results normalize cleanly through programmatic execution while preserving typed result rendering for callers.
- OpenAI and Codex model metadata and request construction were refreshed for current endpoint capabilities.

### Fixed

- Hashline parsing and rendering edge cases are covered with broader tests.
- Dynamic MCP/computer tool registration now handles registry errors explicitly.

## [zarlcode/v0.4.0] — 2026-07-15
`zarlcode/v0.4.0`

### Added

- Opt-in `programmatic_tools` setting that exposes a portable `program` tool for read/search/catalogue fan-out while keeping edit/write/bash actions direct.
- Prompt guidance and tool-roster filtering for programmatic read/search workflows.
- Compact TUI rendering for program results, including call summaries and known structured-result summaries instead of raw wrapper JSON.
- Resume/session restoration UI and persistence improvements for continuing prior work.

### Changed

- Cockpit, model switching, runtime catalog, and session restore flows were tightened around live provider/model state.
- Conversation persistence now records additional session metadata for restore/resume views.

### Fixed

- Tool rendering no longer displays the entire program script or raw `{Output, Stats}` wrapper in the conversation trail.
- Settings, inspector, and launch flows handle updated tool/provider state more consistently.

## [zarlai/v0.4.0] — 2026-07-15

`zarlai/v0.4.0`

### Fixed

- Tool registration now propagates or logs zkit registry validation errors instead of ignoring them.
- Module dependency pin updated for the matching zkit release so standalone zarlai builds use the stricter registry API.

## [examples/v0.4.0] — 2026-07-15
`examples/v0.4.0`

### Changed

- Example harnesses now handle tool-registration errors explicitly for the stricter lint configuration.
- Example module dependency pin updated for the matching zkit release.

## [zkit/v0.3.1] — 2026-07-10

`zkit/v0.3.1`

### Added

- Typed workflow node IDs, tool-call IDs, and background process IDs to make shared agent/runtime boundaries harder to misuse.
- Validation helpers and constructors for tool effects, LLM response formats, and dynamic MCP connection specs.
- OpenAI/Codex model metadata updates, including GPT-5.6 family defaults and max reasoning effort support.

### Changed

- First-party tool schemas now preserve enum-backed argument types for plan and computer-use tools.
- OpenAI-compatible and Anthropic model discovery now follows paginated provider responses.

### Fixed

- Downstream zarlcode, swebench-eval, and examples call sites now use the stronger zkit ID and enum types.


## [zkit/v0.3.0] — 2026-07-08

`zkit/v0.3.0`

### Added

- Computer-use agent primitives, browser-backed observation/action flows, and computer action/observation tools for agent tool registries.
- Multimodal image media helpers and provider conversion support for image-capable model requests.
- Atomic batch support for anchored hashline edits so related same-file changes can be applied in one verified write.

### Changed

- Model metadata and capability plumbing now carries multimodal and computer-use hints through provider integrations.
- Read-before-write guardrails account for prior successful writes/edits when validating follow-up file edits.
- `golangci-lint` is pinned as a Go tool for reproducible lint checks.

### Fixed

- Browser computer backend cleanup and lint fixes across computer-use tooling.

## [zarlcode/v0.2.0] — 2026-07-08

`zarlcode/v0.2.0`

### Added

- Image attachment support in the TUI composer, transcript flow, and file viewer.
- Browser computer backend wiring for live agent runs.
- Multimodal prompt/context support for providers that accept images.

### Changed

- Editing guidance now prefers cohesive range or batch edits over many tiny adjacent edits.

### Fixed

- TUI layout and live-run plumbing fixes for multimodal/computer-use flows.

## [examples/v0.2.0] — 2026-07-08

`examples/v0.2.0`

### Added

- Computer-use Wikipedia quiz example with browser automation and LLM-generated questions.

### Changed

- Example lint/build flow now uses the repo-pinned lint tool.

## [v0.2.1] — 2026-06-29

`zkit/v0.2.1`

### Added

- Deterministic Go code-understanding helpers: syntax-aware `file_map`, lexical `retrieve_code`, and shared `sourcecode` parsing utilities for callers that need structured source context without embeddings or LSP.
- `models.dev` model metadata integration for context-window and pricing hints.
- Typed tool adapters (`NewTyped`, typed `DecodeArgs`, and effect derivation hooks) so tool implementations can keep typed business logic at the boundary.
- Typed retrieval metadata filters with equality predicates, plus vector-store/qdrant filter plumbing.

### Changed

- Tool argument decoding is now generic and shared across code, dynamic, fetch, search, and zarlcode catalog/instruction tools.
- LLM chat-template kwargs stay typed longer instead of round-tripping through unstructured maps.

### Fixed

- Claude Code inline tool-call leakage is guarded before it reaches the transcript.
- Read-before-write guardrails now treat a prior successful write/edit as established context for follow-up edits to the same file.
- Test and lint cleanup across the CI-covered modules.

## [v0.1.3] — 2026-06-29

`examples/v0.1.3`

### Changed

- Updated example tools to show the latest typed API patterns: `tools.SchemaFor`, generic `tools.DecodeArgs`, typed result structs, and `tools.NewTyped` for new tool adapters.
- Removed hand-written `map[string]any` JSON Schema trees from example tool definitions where the arguments are statically shaped.

## [v0.1.6] — 2026-06-29

`zarlcode/v0.1.6`

### Added

- Lazy instruction-loading tools so agents can discover workspace guidance without eagerly flooding context.
- TUI and headless wiring for the new code-understanding helpers and `models.dev` model metadata.
- Optional local service management for the bundled SearXNG `web_search` Docker Compose service from settings.
- Opt-in Go pprof/runtime metrics and execution tracing flags for profiling zarlcode runs.

### Changed

- Removed the `zarlcode serve` llama-server wrapper; zarlcode now configures model endpoints but leaves local model server lifecycle to Ollama, llama.cpp, LM Studio, or another OpenAI-compatible server.

### Fixed

- Release-dispatch now grants `actions: write`, allowing its follow-up `gh workflow run release.yml` publisher dispatch to succeed under `GITHUB_TOKEN`.

## [v0.2.0] — 2026-06-27

`zkit/v0.2.0`

### Added

- New agent subsystems: `workflow` (graph executor for multi-node flows), `retrieval` (chunking, embedding, and vector-store search), `hitl` (human-in-the-loop review and steering), `checkpoint` (run state store), and `trace` (JSONL event exporter).
- LLM provider rate-limit classification across anthropic, openai, openai-codex, google, and claude-code, surfacing reset/retry timing to the runner.

### Fixed

- Malformed tool-call JSON emitted as text (transposed or missing brackets) is now recovered by a balanced-bracket fast path in `toolparse`, and a runner guardrail re-prompts the model for anything unrecoverable — instead of the call leaking into the transcript as prose.

## [v0.1.5] — 2026-06-27

`zarlcode/v0.1.5`

### Changed

- Bumped the `zkit` dependency to `v0.2.0`, picking up the malformed tool-call recovery and provider rate-limit handling.

### Added

- TUI rate-limit display showing provider reset/retry state.

## [v0.1.0] — 2025-XX-XX

### Initial release

First public release of `zarlmono` — the Zarldev monorepo.

#### Modules

| Module | Tag | What it is |
|---|---|---|
| `zkit` | `zkit/v0.1.0` | Shared library: agent runner, LLM providers, tool system, guardrails, compaction, MCP, cache, filesystem, HTTP/RPC, logging, notifications, sync primitives |
| `zarlcode` | `zarlcode/v0.1.0` | Terminal coding agent / TUI — plan first, execute second, rewind anytime |
| `zarlai` | — | Smart-home/multimodal assistant (excluded from standard CI; CGO deps) |
| `swebench-eval` | `swebench-eval/v0.1.0` | SWE-bench evaluation driver |
| `examples` | — | Deterministic harness demos (not a consumer module) |

#### zarlcode

- **Plan/Build modes** — `Shift+Tab` toggles read-only Plan (investigation) and full Build (execute) modes
- **Session persistence** — sessions saved to `~/.zarlcode/state.db`; resume with `-continue`
- **Headless mode** — `--headless --prompt-file task.md` for CI, scripts, eval harnesses
- **Self-upgrade** — `zarlcode upgrade` downloads and replaces the binary
- **Release pipeline** — `task zarlcode:release VERSION=vX.Y.Z` tags and pushes
- **Settings system** — workspace/global scope, promote (Ctrl+G), inline save feedback, storage inspector
- **Provider support** — anthropic, openai, deepseek, gemini, google-vertex, llamacpp, ollama, claude-code (OAuth), openai-codex (OAuth)
- **File tools** — read, write, edit, grep, glob — workspace-bounded and tracked
- **Shell tools** — foreground (600s max) and background modes with guardrail policies
- **MCP servers** — stdio and HTTP transports; tools register on the flat tool list
- **Sub-agents** — parallel dispatch with mode enforcement (explore/verify/implement)
- **Compaction** — structural, summary, and executive strategies for long sessions
- **Skills** — hot-reloadable capability guides from workspace/home/source-tree directories
- **Theme system** — palette, JSON loader, live-preview gallery in settings

#### zkit (shared library)

- **Agent runner** — `think → call tools → observe → repeat` loop with streaming, compaction, truncation, steering
- **LLM providers** — OpenAI, Anthropic, Google Gemini, DeepSeek, llama.cpp, Ollama, Claude Code (OAuth), OpenAI Codex (OAuth)
- **Tool system** — typed handlers with reflected JSON Schema, registry, MCP bridge, code tools, fetch, search, dynamic registration
- **Guardrails** — pre/post tool-call validation, shell policy, fan-out caps, schema validation
- **Compaction** — structural trimming, LLM summaries, adaptive pressure handling
- **Stability tiers** — core/stable, shared/stable-ish, beta/evolving, experimental/volatile (documented in `zkit/README.md`)
- **Infrastructure** — cache, docstore, filesystem, messagebus, vectorstore, skills, notifications, sync primitives

#### swebench-eval

- Standalone SWE-bench evaluation driver that shares the same agent assembly as `zarlcode` via `zkit/agent/coderunner`

#### Bug fixes

- Fixed claudecode inline `<assistant_tool_calls>` emitted as text ([#1])
- Fixed recovery interceptor panic propagation
- Fixed golangci-lint exclusion rules across all modules
- Added gosec G101/G204 exclusions for specific files
- Fixed cache_prompt gating to llama.cpp backends only

#### Documentation

- Comprehensive AGENTS.md files in all major packages
- zkit README with package map, stability tiers, dependency policy
- Contributing guide with workflow, style, and gotchas
- Documentation site (Astro Starlight → GitHub Pages)

---

## [v0.1.4] — 2026-06-25

### Fixed

- `zarlcode upgrade` now ignores and clears legacy local source path configuration, falling back to GitHub release upgrades instead of requiring a source checkout.

## [v0.1.3] — 2026-06-24

### Added

- File viewer image previews for PNG, JPEG, and GIF files.
- Ghostty/Kitty terminal-graphics image rendering when supported, with ANSI block fallback elsewhere.

### Fixed

- Provider startup/runtime errors now surface as user-visible notices instead of silently failing.
- Release-dispatch follow-up verification and zarlcode packaging behavior.

## [v0.1.2] — 2025-06-21

### Added

- **go install support** — all `replace` directives stripped from submodule `go.mod` files; `go.work` handles local resolution, module proxy handles remote installs. `go install github.com/zarldev/zarlmono/zarlcode/cmd@v0.1.2` works.

### Changed

- **Dependency pinning** — all modules pin internal dependencies to published versions (`zkit v0.1.2`, `zarlcode v0.1.2`) instead of pseudo-versions with `replace` directives.
- **Release pipeline** — builds output to `dist/` to avoid directory conflicts; Windows dropped from cross-compile matrix (Unix syscall deps).

### Fixed

- CI: `go build ./...` in zarlcode excludes `./cmd` (main package output conflicts with `cmd/` directory)
- Release pipeline: YAML syntax errors resolved, all 4 platforms publish correctly
- Upgrade source: defaults to `zarldev/zarlmono` (was a local path)

## [v0.1.1] — 2025-06-21

### Fixed

- Release pipeline artifacts published to GitHub Releases for linux/{amd64,arm64} + darwin/{amd64,arm64}
- `zarlcode upgrade` works from GitHub Releases
- CI pipeline passes all 10 checks

### Changed

- Release matrix: 4 platforms (dropped windows/amd64 — Unix syscall dependencies)

## [v0.1.0] — 2025-06-18

### Added

- Initial public release of the Zarldev monorepo

[v0.1.4]: https://github.com/zarldev/zarlmono/releases/tag/zarlcode/v0.1.4
[v0.1.3]: https://github.com/zarldev/zarlmono/releases/tag/zarlcode/v0.1.3
[v0.1.2]: https://github.com/zarldev/zarlmono/releases/tag/zarlcode/v0.1.2
[v0.1.1]: https://github.com/zarldev/zarlmono/releases/tag/zarlcode/v0.1.1
[v0.1.0]: https://github.com/zarldev/zarlmono/releases/tag/zarlcode/v0.1.0
