---
title: Documentation
description: Guides and reference for zarlcode, the zkit Go toolkit, and the applications built with it.
---

Use **zarlcode** to work on a codebase from your terminal, or use **zkit** to build an agent into your own Go application. These docs cover setup, daily workflows, customization, runtime behavior, and the boundaries of agent execution.

These guides follow `main`. Run `zarlcode --version` and compare it with the
[Changelog](https://github.com/zarldev/zarlmono/blob/main/CHANGELOG.md) to see
which changes are still **Unreleased**. For published binaries, see
[GitHub Releases](https://github.com/zarldev/zarlmono/releases).

## Choose a starting point

- **I want to use the coding agent.** [Install and configure zarlcode](/zarlmono/zarlcode-onboarding/), then [plan, build, and review a change](/zarlmono/zarlcode-workflow/).
- **I want to build an agent in Go.** Follow the [zkit quickstart](/zarlmono/getting-started/), then use the [architecture map](/zarlmono/architecture/) to choose the packages you need.
- **I want to understand what runs on my machine.** Read [Safety and workspace access](/zarlmono/zarlcode-safety/) before enabling tools or handing off a task.
- **I want to understand the harness.** Start with the [application and runtime layers](/zarlmono/#architecture), then follow [a task through the model–tool loop](/zarlmono/toolkit/#architecture) and its [extension points](/zarlmono/toolkit/#extension-points).
- **Something is not working.** Start with [Troubleshooting](/zarlmono/troubleshooting/) for provider, credential, session, and automation checks.

## Use zarlcode

### Setup and configuration

- [CLI overview](/zarlmono/zarlcode/) — installation options and the main capabilities of the terminal application.
- [Install and first run](/zarlmono/zarlcode-onboarding/) — launch in a workspace, select a local or hosted model, and complete provider setup.
- [Providers and credentials](/zarlmono/zarlcode-providers/) — model selection, the global credential vault, and global versus workspace settings.

### Work on a codebase

- [Your first workflow](/zarlmono/zarlcode-workflow/) — investigate in Plan mode, switch to Build, run checks, inspect the diff, and resume later.
- [Interface guide](/zarlmono/zarlcode-interface/) — timeline, cockpit, working set, file viewer, model picker, sub-agents, and keyboard shortcuts.
- [Sessions and transcripts](/zarlmono/sessions-transcripts/) — local persistence, interruption recovery, compaction, export, and deletion.
- [Automation and CLI](/zarlmono/zarlcode-automation/) — headless tasks, named-agent launch options, initialization, diagnostics, and updates.

### Customize and control execution

- [Files and workspace resources](/zarlmono/zarlcode-interface/#the-file-viewer) — inspect the files, skills, agents, and hooks visible to the session.
- [Sub-agent tasks](/zarlmono/spawn/) — named profiles, work modes, task lifecycle, and workspace coordination. This is the shared runtime reference; the [TUI guide](/zarlmono/zarlcode-interface/#sub-agents) covers the task panel.
- [MCP connections](/zarlmono/tool-ecosystem/#mcp-connections) — external tool discovery, connection policy, and name-collision boundaries.
- [Web search services](/zarlmono/tool-ecosystem/#search--web_search) — SearXNG and Brave backends, including where to configure them in zarlcode.
- [Safety and workspace access](/zarlmono/zarlcode-safety/) — user privileges, Plan mode, shell execution, network integrations, and rollback.

## Build with zkit

### Create an agent

- [Toolkit and runtime design](/zarlmono/toolkit/) — how the runner calls models, executes tools, stores history, and checks results, plus the Go interfaces you can implement.
- [Quickstart](/zarlmono/getting-started/) — a complete minimal agent with a provider, typed tool, and runner.
- [Architecture](/zarlmono/architecture/) — what each package does, its dependencies, and how to use it in an application.
- [Runnable examples](/zarlmono/examples/) — small programs demonstrating individual features, including scripted modes that run without a model.

### Models and tools

- [LLM providers](/zarlmono/providers/) — adapters, backend registration, chat templates, recovery, and conformance tests.
- [Tool system](/zarlmono/tools/) — [tool manifests](/zarlmono/tools/#tool-manifests), typed arguments, schemas, registry behavior, effects and output formats.
- [Code tools](/zarlmono/code-tools/) — workspace operations, [ordered foreground checks](/zarlmono/code-tools/#ordered-foreground-checks), managed processes, planning and web tools.
- [Tool ecosystem](/zarlmono/tool-ecosystem/) — typed tool construction, runtime tools, MCP, fetching, and search.

### Runtime, state, and verification

- [Runner](/zarlmono/runner/) — construction, results, streaming events, prompt sources, and terminal conditions.
- [Turn lifecycle](/zarlmono/turn-lifecycle/) — follow a zarlcode turn through execution, event application, durable saving, recovery, and shutdown, with implementation and test links.
- [Sub-agent tasks](/zarlmono/spawn/) — delegation, cancellation, iteration caps, and task ownership.
- [Compaction](/zarlmono/compaction/) — structural, tiered, and model-assisted approaches to fitting history into a context budget.
- [Shared infrastructure](/zarlmono/shared-infra/) — retrieval, indexing, workflows, checkpoints, human review, and local session storage.
- [Verified completion](/zarlmono/pursue/) — check whether a task succeeded and retry with feedback when it did not.

### Safety and package reference

- [Guardrails](/zarlmono/guardrails/) — schema validation, shell policy and optional post-edit verification.
- [Sandboxing](/zarlmono/sandboxing/) — the distinction between static shell checks and kernel-enforced confinement, including platform limitations.
- [Foundation packages](/zarlmono/foundation/) — supporting packages for configuration, credentials, infrastructure, and applications.

A library capability is not automatically enabled in every application. Consult the application guide for its configured behavior; consult the zkit reference when assembling your own runtime.

## Examples and evaluation

- [Feature coverage](/zarlmono/feature-coverage/) — find an example that exercises a particular capability.
- [SWE-bench evaluation](/zarlmono/swebench-eval/) — the evaluation driver, its zkit dependencies, build commands, and re-drive telemetry.

Use the documentation search for a command, package or feature name. Run `zarlcode --help` for launch flags. See the [automation guide](/zarlmono/zarlcode-automation/) for subcommands, which do not all support `--help`.
