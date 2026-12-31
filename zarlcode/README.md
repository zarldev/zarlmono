# zarlcode

```

                              ________  ________  ________  _____     ________  ________   _______  _______
                             ╱        ╲╱        ╲╱        ╲╱     ╲   ╱        ╲╱        ╲_╱       ╲╱       ╲
                            ╱-        ╱    ╱    ╱     ╱   ╱      ╱  ╱      ___╱     ╱   ╱     ╱   ╱       _╱
                           ╱        _╱         ╱        _╱      ╱__╱         ╱         ╱         ╱       _╱
                           ╲________╱╲___╱____╱╲____╱___╱╲________╱╲________╱╲________╱╲________╱╲_______╱
```

**zarlcode is a local, inspectable terminal coding-agent workbench.**

Run zarlcode from the repository you want to work on. The TUI shows model turns, tool calls and diffs, and lets you switch providers or resume a session. Per-user state lives under `~/.zarlcode/`. Saved Markdown plans live in the workspace under `.zarlcode/plans/`.

Built on [`zkit`](../zkit/), the reusable Go agent toolkit in this repo.

![zarlcode in action](https://zarldev.github.io/zarlmono/zarlcode-hero2.gif)

## Install

```bash
# Homebrew installs the binary as zarlcode
brew install zarldev/tap/zarlcode

# Or build from the monorepo root with Go 1.27.5 or later
go tool task zarlcode
```

> Note: `go install github.com/zarldev/zarlmono/zarlcode/cmd@latest` currently
> builds a binary named `cmd` because the CLI package directory is `cmd`. Use
> Homebrew, GitHub release archives, or `go tool task zarlcode` from a checkout
> until the public Go-install path is renamed or wrapped.

## First three minutes

### API-backed provider

```bash
zarlcode init
zarlcode keys set <provider> <key>   # anthropic, openai, gemini, deepseek, ...
zarlcode                            # run from the repository you want to work on
```

For OAuth-backed product surfaces, use the provider-specific flow instead:

```bash
zarlcode keys oauth claude-code
zarlcode keys oauth openai-codex
```

On an interactive first run with no explicit provider, zarlcode opens the setup
screen. The default target is `openai-codex/gpt-6.3-astra` with high reasoning;
connect your Codex account or use `Ctrl+S` to choose another provider/model.
When the selected provider is usable, `Enter` accepts it without making a model
request. Credentials remain encrypted, and headless runs never enter the wizard.

Application defaults are shared by runtime resolution and Settings. Saved
workspace preferences still override global preferences, which override these
defaults; upgrading does not rewrite saved settings.

| Setting | Default |
| --- | --- |
| Main / child iterations | 900 / 300; explore and verify 80 |
| Concurrent children / spawn depth | 20 / 1 |
| Child wait, maximum wait, lifetime / response idle timeout | 600 seconds each |
| Discovery / spawn fanout caps | 80 each |
| Parallel `program` calls | 16 |
| Tool result cap before spilling | 512 KiB / 3,500 lines |
| Context reserve | 5,120 tokens |
| Delegation / plan-first / decompose judge | On |
| Shell policy / kernel sandbox / read-before-write | Off |
| Sudo askpass / notification sounds | On / all |

Compaction and implementation children default to `openai-codex/gpt-6-sol`;
verification children use `openai-codex/gpt-6-luna`; exploration children and the
judge use `deepseek/deepseek-flash`. These routes require the corresponding
credentials. Provider-construction failures fall back to the active provider for
compaction/judging, or normal planner/parent routing for children; authentication
or model-access errors discovered during a request still surface as run errors.
Codex model availability depends on account access and rollout. Saved GPT-5.6
selections are preserved; upgrading these defaults does not migrate preferences.
Select `(active)` to inherit the active target explicitly, or clear an override to restore inherited
settings/defaults. Local themes, agent profiles, endpoints, and paths are not copied
into application defaults.

Sudo askpass permits an interactive password prompt, not automatic privilege
grants. Credential encryption remains enabled. macOS still requires explicit
consent for unconfined shell execution, and headless runs keep strict test-edit
protection regardless of the interactive test-edit setting.

See [CLI subcommands](#cli-subcommands) for credential operations. Credentials are encrypted with
a passphrase and stored globally by default; workspace settings can still select
different providers or models per repo. Fresh local-only startup does not create an
unused vault; the first credential write creates it. Later interactive startup prompts
to unlock stored credentials. Headless startup never prompts, while local/no-key
providers and ordinary settings remain usable.
There is no passphrase recovery or environment-variable fallback. Use
`zarlcode keys protect off` only as an explicit plaintext-storage opt-out.

### Local or OpenAI-compatible provider

zarlcode configures model endpoints but does not start model servers. Start Ollama, llama.cpp, LM Studio, or another OpenAI-compatible server yourself, then launch zarlcode and select or add the provider in **Settings → Providers** (`Ctrl+S`) or the model picker (`Ctrl+E`). Do not assume zero-config local inference unless you have already tested the server and model outside zarlcode.

For the built-in **LiteLLM** provider, open **Settings → Providers**, highlight **LiteLLM**, and press **`e`**. Press **Ctrl+U** to clear the field, enter the trusted gateway root (e.g. `https://gateway.example.com/proxy`), then press **Enter** and restart zarlcode. The endpoint is saved for this workspace. A trailing `/v1` is removed automatically; save a blank field to reset the override. The native adapter adds its own protocol paths and sends your existing LiteLLM key to this gateway. Set the key separately with **Enter** on the provider row.

### The loop to try first

1. New sessions start in **Build**. For a review first, press `Shift+Tab` to enter **Plan** and ask: “Read the code and propose the smallest safe change. Do not implement it yet.”
2. When ready, ask the agent to implement the proposal. It can return to **Build** for authorized work, or you can switch manually with `Shift+Tab`.
3. Watch tool calls, command output, changed files, and diffs in the timeline and working set.
4. Press `Ctrl+E` to switch provider/model without leaving the session.
5. Quit and resume later with `zarlcode -continue` from the same workspace.
6. For eval-like or scripted work, run the same task headlessly:

```bash
zarlcode --headless --prompt-file task.md
```

The workflow demo shows that full loop: Plan mode, model switching, Build, diff inspection, and a headless follow-up.

![zarlcode workflow demo: plan, switch model, build, inspect diff, and run headless](https://zarldev.github.io/zarlmono/zarlcode-workflow-demo.gif)

## Why use it

zarlcode is built around a simple loop: inspect the workspace, make the change,
show the evidence, and keep the whole run recoverable.

**Plan** allows inspection, bounded collaboration and saving plan artifacts, but not general file edits or shell execution. **Build** permits work subject to the current policy. The same tools can remain visible in both modes: permission is checked when a call runs.

For an authorized implementation, the root agent can use `set_mode` to investigate in Plan and return to Build on the next model request. It cannot lift an inherited read-only restriction. `update_plan` changes the progress checklist, not the workflow.

With programmatic tools enabled (the default), `program` groups related lookups. In interactive root Build, it also accepts permitted `edit` and `write` calls one at a time. **Program foreground bash** remains opt-in. A permitted shell entry in `call_many` runs the whole group in order. Check each command before running anything that depends on it. See [tool permissions and examples](docs/durable-tool-surface.md).

The TUI is there to keep the run legible. Tool calls, command output, diffs,
sub-agent results, context pressure, and changed files are visible while the
model works, instead of disappearing into a log stream.

Quality-of-life state is local too: composer drafts survive an early quit, saved sessions can be searched, pinned, renamed, or deleted from the intro screen, and `Ctrl+K` provides a searchable command palette. Active turns best-effort prevent system sleep, while configurable terminal bells can notify you when work completes.

Sessions are local and resumable. Provider keys live in the local vault,
workspace settings can override global defaults, and `zarlcode -continue` tries
this workspace's active session first. To pick a different conversation, launch
without flags and search the session list with `/`. Resuming restores saved text
and image drafts without sending them. If manual compaction finishes but cannot
save, [retry the save](https://zarldev.github.io/zarlmono/troubleshooting/#a-compaction-save-fails)
instead of asking the model to summarize again.

The visible timeline is backed by a canonical, renderer-independent transcript in
`~/.zarlcode/state.db`. Provider-facing model context is stored separately and may be
compacted without rewriting the transcript, so resume and Markdown export keep earlier
visible prompts, tool calls, diffs, plans, and sub-agent events. See the
[Sessions and transcripts guide](https://zarldev.github.io/zarlmono/sessions-transcripts/).

Model switching and headless runs are especially useful for open-LLM and eval-heavy work: compare providers on the same repository state, keep the session inspectable, and re-run focused prompts without turning the TUI into a black box.

## Common commands

```bash
zarlcode                               # launch interactive TUI
zarlcode -continue                     # resume the active workspace session
zarlcode --headless --prompt-file t.md # run one task without the TUI
zarlcode keys list                     # list provider names, not key values
zarlcode doctor                        # run offline, read-only readiness checks
zarlcode upgrade                       # self-update from GitHub Releases
```

### Diagnose local setup

`zarlcode doctor` checks the running binary, home layout, state database file, and
credential-vault presence. It is deliberately offline and read-only: it does not
open or migrate the database, unlock credentials, contact providers, or check for
updates. Missing first-run state is reported as guidance; invalid existing paths
produce a non-zero exit status.

## Performance profiling

Profiling is opt-in so normal TUI runs stay quiet:

```bash
zarlcode -pprof 127.0.0.1:6060
zarlcode -trace /tmp/zarlcode.trace --headless --prompt-text "profile this task"
```

With `-pprof`, standard Go pprof endpoints are available under
`http://127.0.0.1:6060/debug/pprof/`, including CPU profiles and short execution
traces:

```bash
go tool pprof http://127.0.0.1:6060/debug/pprof/profile?seconds=30
go tool trace 'http://127.0.0.1:6060/debug/pprof/trace?seconds=5'
curl http://127.0.0.1:6060/debug/metrics/runtime
```

`/debug/metrics/runtime` exports a JSON snapshot of `runtime/metrics` so memory,
GC, scheduler, goroutine, and mutex counters can be scraped during longer runs.
The `-trace` flag writes a full Go execution trace until zarlcode exits; inspect
it with `go tool trace /tmp/zarlcode.trace`.

## What it can do

### Work in the repo

zarlcode uses workspace-scoped tools for file reads, anchored edits, search, and
shell commands. Long-running commands are tracked as background processes, so a
dev server or slow test run does not freeze the session. Output is capped in the
conversation and spooled to disk when it gets large.

### Reach outside the repo when asked

`web_search` uses a selectable backend: a local SearXNG instance by default, or
the Brave Search API for a licensed independent index that avoids upstream scraper
rate limits. Configure both from **Settings → tools → Services** (`Ctrl+S`): choose
**web search provider**, enter the masked **web search key** for Brave, or set the
SearXNG endpoint and manage the optional local service. Search credentials use the
same local key vault as model-provider keys. `web_fetch` reads page text and can
fall back to a real browser for JavaScript-heavy pages. MCP servers can add extra
tools to the same flat tool list once connected.

The first managed start selects Docker Compose, or rootless Podman with a Compose
provider such as `podman-compose` when Docker Compose is unavailable. The runtime
is recorded so later stop/logs operations cannot silently switch engines.
Service files live under `~/.zarlcode/services/`; the exact previous bundled
manifest is upgraded for SELinux, while genuine customizations are preserved.
Only `127.0.0.1:8080` is published. Use the service dialog to install/start/stop it;
a successful start waits for a valid JSON search response.
For a Podman-managed service, the equivalent stop command is
`podman compose -f ~/.zarlcode/services/docker-compose.yml down`.
This is a local service check, not a check of a custom remote search endpoint.
Search endpoint preferences are persisted settings; `SEARXNG_URL` is not used.

### Keep large tasks manageable

Sub-agents run focused child tasks in fresh context. `agent_spawn` returns a task
receipt immediately so the parent can continue independent work. On supported receiving
providers, completed child results arrive directly as input to the parent model at safe
history boundaries; no `agent_await` call is needed merely to receive them. The result is
evidence from the child's assignment, not a new user instruction. `agent_status` provides
intentional inspection, `agent_await` supports explicit waits/rereads and fallback routes,
and `agent_stop` cancels. See the [sub-agent guide](https://zarldev.github.io/zarlmono/spawn/)
for receiving-provider coverage. All children are owned by the current turn and are
cancelled and joined during shutdown. Workspace leases allow concurrent read-only children
while preventing conflicting shared-tree writes. Long sessions compact provider-facing
model context when it gets tight without rewriting the canonical transcript. Skills and
agent profiles let a workspace carry its own operating notes without baking them into
the binary.
In **Settings → limits → Sub-agents**, first enable delegation to expose `agent_spawn` and its lifecycle tools to the model. Profile pickers then route unnamed explore, verify, and implement tasks to discovered agents, allowing cheap exploration and stronger implementation models. The same section has per-mode iteration budgets, a simultaneous-child cap, and unresolved-routing policy (`planner`, `parent`, or `error`). Explicit `agent` arguments still win.

Dynamic tool authoring also exists, but it is opt-in rather than part of the
default TUI surface.

### Browser-backed `web_fetch`

`web_fetch` tries a plain HTTP GET first. It launches Chrome/Chromium through
chromedp only when you pass `use_browser: true` or when the HTTP response looks
like an empty JavaScript app shell.

Browser mode needs a Chrome/Chromium executable that the zarlcode process can
start. If auto-detection cannot find the right browser, open settings with
`Ctrl+S`, edit **integrations → chrome path**, and set an absolute path such as:

```text
/snap/bin/chromium
/usr/bin/chromium
/usr/bin/google-chrome
```

Leave the row blank to use auto-detection. Settings edited in the pane are saved
for the current workspace; workspace values override global values. To make the
current value the global default, focus the row and press `p`. Use the
storage inspector to check workspace/global/effective values when a stale global
path keeps reappearing.

WSL note: zarlcode runs as a Linux process under WSL. Prefer a Linux
Chrome/Chromium installed inside WSL (Snap Chromium works when snapd is usable;
Google Chrome's `.deb` is another reliable option). A Windows path such as
`/mnt/c/Program Files/Google/Chrome/Application/chrome.exe` may exist but fail to
start under chromedp because Chrome is launched with Linux profile/cache paths.

Common fixes for browser fallback warnings:

- `no Chrome/Chromium browser binary found`: install Chromium/Chrome or set
  **chrome path** explicitly.
- `chrome binary not found at configured path`: update or clear the configured
  path.
- `permission denied` / snap metadata errors: try a non-snap Chrome/Chromium or
  adjust the local snap/WSL environment.
- Browser warnings while HTTP content is still returned: the fast HTTP path
  succeeded, but the optional browser fallback failed; fix Chrome setup only if
  you need rendered JavaScript content.

## TUI

Keyboard-driven, mouse-aware. The timeline shows streaming responses, tool calls (expandable with `Enter`), diffs, and thinking blocks. A cockpit pane tracks tokens, compaction events, and active tools in real time.

### Appearance

`Ctrl+T` previews themes; `Esc` cancels, `Tab` chooses workspace/app/global
scope, `Enter` saves at that scope, and `r` removes that scope's override to
inherit. **Settings → appearance** offers the same scopes in its live-preview
gallery. Both show the effective theme and source; legacy explicit zarlcode
preferences remain valid, but a shared choice at the same scope wins. Without
an override the shared `ansi-bbs` theme is used, with no appearance database
created on read. A reset removes only the matching legacy theme preference,
not credentials or other settings.

Family selections live in the shared user-config `zarl/appearance.db`; the palette
catalogue and custom theme files remain in the existing theme system. Inherited
choices refresh on the owned UI heartbeat, without preference reads in drawing.
The original Slant Relief intro uses shared logo framing, while working screens
retain their compact layout and live spinner/activity, tok/s and elapsed time.
`ZARLCODE_ASCII=1` and `NO_COLOR` affect common chrome only, not every legacy
renderer or media surface. No terminal/desktop font or account data is changed.

### Keybindings

#### Compose (default mode)

| Key | Action |
|-----|--------|
| `Enter` | Submit prompt |
| `Shift+Enter` | Insert newline |
| `Shift+Tab` | Toggle Plan ↔ Build mode |
| `Tab` | Enter transcript browse mode |
| `Esc` | Stop running turn |
| `Ctrl+C` | Quit |
| `Ctrl+Q` | Clear context |
| `Ctrl+K` | Open searchable command palette |
| `Ctrl+N` | Name or rename this session |
| `Ctrl+Shift+C` | Copy latest assistant response |
| `Ctrl+L` | Expand context dashboard |
| `Ctrl+F` / `Ctrl+W` | Open file viewer / working set |
| `Ctrl+E` / `Ctrl+P` | Open model picker / plan pane |
| `PgUp` / `PgDn` | Page transcript |

#### Global overlays (work from any mode)

| Key | Action |
|-----|--------|
| `Ctrl+F` | File viewer — browse the workspace tree |
| `Ctrl+E` | Model quick picker — switch provider/model |
| `Ctrl+S` | Settings — edit persisted prefs |
| `Ctrl+T` | Theme picker |
| `Ctrl+P` | Plan pane — structured step list with status tracking |
| `Ctrl+G` | Help — full key reference |
| `Ctrl+W` | Working set pane — files, turns, and tracked processes |
| `Ctrl+Y` | Execution tray — steer a live run |
| `Ctrl+O` | Inspector — drill into tool calls and results |
| `Ctrl+H` | Tool history — full output of captured tool calls |

#### Browse mode (`Tab` to enter)

| Key | Action |
|-----|--------|
| `↑` `↓` / `j` `k` | Move cursor |
| `Enter` / `Space` | Expand/collapse item |
| `g` / `Home` | Jump to top |
| `End` | Jump to bottom |
| `Esc` / `i` | Return to compose |
| `v`, then `y` | Select transcript lines and copy clean text |

#### Mouse

| Gesture | Action |
|---------|--------|
| Scroll wheel | Line-scroll transcript |
| Click `[+]` / `[-]` | Expand/collapse groups, thinking blocks, diffs |
| Click right gutter | Jump timeline position |

## Headless mode

Run a task to completion without the TUI — useful for CI, scripts, and eval harnesses:

```bash
zarlcode --headless --prompt-file task.md          # Read prompt from file
zarlcode --headless --prompt-text "fix the build"  # Inline prompt
zarlcode --headless --max-iter 20 --prompt-file task.md  # Override iteration cap
```

Exit codes: 0 = completed, 1 = max iterations / cancelled, 2 = error, 4 = bad invocation. Summary goes to stderr; final answer to stdout. Headless runs are recorded in `state.db` alongside interactive sessions.

For Go callers, [`engine.OpenContinuation`](engine/continuation.go) accepts a
session ID and a matching target for one new turn from a settled exact checkpoint.
This is separate from running a one-shot CLI task. See the
[continuation lifecycle](https://zarldev.github.io/zarlmono/turn-lifecycle/#continue-a-saved-session-in-go).

## Prompt customization

zarlcode keeps its shipped operating contract embedded in the binary so upgrades can
fix tool-use rules, plan/build behavior, and safety guidance for every normal run.
Use these files under `~/.zarlcode` for customization:

| File | Effect |
|------|--------|
| `preferences.md` | Additive, literal per-user guidance appended to BUILD, PLAN, and named sub-agent prompts. Use this for durable preferences such as response style or testing habits. |
| `prompt.override.md` | Advanced full replacement for the BUILD-mode system prompt. It skips `preferences.md` for BUILD turns and can miss future shipped prompt fixes. |
| `prompt.md` | Legacy file. The current resolver does not load or delete it. Migrate any guidance you still want to use. |

Workspace instruction files such as `AGENTS.md` and `CLAUDE.md` are still appended
per workspace after global preferences. Prompt files are re-read for each turn, and
the inspector previews the prompt sources and rendered instructions for the
current settings. A mode or tool change can alter the next request.

To migrate an old `prompt.md`, move personal guidance into `preferences.md`. If you
really want a complete BUILD-mode replacement, copy or rename it to
`prompt.override.md`; otherwise leave generated seed files in place and zarlcode will
ignore them without deleting user content.

## CLI subcommands

| Command | What it does |
|---------|-------------|
| `zarlcode init` | Create missing `skills/`, `tools/` and `hooks/` directories under `~/.zarlcode/`. This does not initialize the current workspace or open the database. |
| `zarlcode doctor` | Check the local installation and state paths offline without opening or migrating the database. |
| `zarlcode keys` | Manage credentials: `list`, `set`, `delete` (alias `rm`), `oauth`, `protect status/on/off`. |
| `zarlcode quick-ask` | Exchange newline-delimited JSON with a client. Use `--capabilities` to query the protocol or `--allow-actions` to opt into the local action helper. |
| `zarlcode upgrade` | Self-upgrade — download and replace the zarlcode binary |
| `zarlcode --askpass` | Internal: sudo `SUDO_ASKPASS` shim used when `sudo_askpass` is enabled |

Run `zarlcode --help` for launch flags and `zarlcode --version` for the installed version. `--prompt-text` works interactively or with `--headless`; do not combine it with `--prompt-file`. Headless runs support `--max-iter` and `--report-file`.

`--prompt-profile` selects `compact` (default) or `standard` for the embedded Build prompt. `--protocol` and `--rate-card` apply to the initial target only and do not change saved settings. For supported LiteLLM protocols, rate-card constraints, `--env`, `--agent`, `--continue`, `--trace` and `--pprof`, see the [automation guide](https://zarldev.github.io/zarlmono/zarlcode-automation/).

## Module structure

```
zarlcode/
├── cmd/           # ~10-line entry point — calls zarlcode.Main()
├── tui/           # Bubble Tea UI: timeline, cockpit, dialogs, composer, theming
├── engine/        # TUI-to-runner bridge: LiveRunner, headless mode, settings
├── catalog/       # Agent and skill catalogue (load, scaffold, validate)
├── cli/           # Operational subcommands: init, keys, upgrade, --askpass
├── hooks/         # Workspace lifecycle hooks (OnToolResult, OnCompaction)
├── instructions/  # Workspace instruction loading (AGENTS.md, CLAUDE.md, etc.)
├── prompts/       # System prompt templates (system.md, plan.md, init.md)
├── transcript/    # Canonical session events, validation, recovery, and Markdown export
├── services/      # Optional local service lifecycle helpers (for example bundled web_search)
├── home/          # Materialises ~/.zarlcode/ on first run
└── version/       # Build-time version stamp (Version, Commit, Date)
```

## Build and test

From the repository root:

```bash
go tool task zarlcode              # Build and install to ~/.local/bin/zarlcode
go test -C zarlcode ./...          # Run tests
go test -C zarlcode -race ./...    # With race detector
go run ./zarlcode/cmd              # Run from source
```

## Architecture and extension points

See [`docs/architecture.md`](docs/architecture.md) for the rules governing runtime composition, reversible tool registration, capability seams, inspection parity, and model-visible session state. New capabilities should extend the shared `LiveRunner` source and policy pipeline rather than fork the agent loop or hide behavior in the TUI.

The [turn lifecycle guide](docs/turn-lifecycle.md) traces submission through child
drain, event application, durable saving, recovery, rewind, and shutdown. It links
each boundary to its owner and existing tests.

DeepSeek Harness is a useful reference for this design: its plugin tree, provider-tagged reversible effects, explicit composition profiles, and logged session model reinforce patterns already present in zarlcode's tool registry, MCP/dynamic tools, catalog snapshots, guardrails, `Inspect`, and resumable sessions.

- [`AGENTS.md`](AGENTS.md) — Implementation notes: TUI, settings/prefs, storage
- [`zkit/README.md`](../zkit/README.md) — Shared substrate (agent runner, LLM providers, tools, MCP)

## Trust boundaries

zarlcode executes shell commands, mutates files, and spawns subprocesses based on model output. Guardrails and shell policies are applied via `zkit/agent/guardrails`, but it runs with your user's privileges. Review tool calls in the timeline before continuing when uncertain.

## License

MIT — see [LICENSE](../LICENSE).

