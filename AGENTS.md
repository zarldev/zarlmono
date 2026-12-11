# AGENTS.md

Compact, repo-wide context only. Module/package detail belongs in nested `AGENTS.md` files and must be loaded when working in those subtrees.

## Baseline and verification provenance

- Before substantive edits, after a handover or workspace-change notice, and before build/install/release, record the absolute worktree root, branch, HEAD, dirty status, current upstream tip, and other worktrees. Verify upstream freshness; if unavailable, say it is unverified.
- Compare intended changes against current upstream before implementing. A dirty or stale checkout is source evidence, not an integration baseline. Preserve user work and use an owned clean worktree for reconciliation; never overwrite newer upstream fixes with old files.
- Give delegated tasks the exact worktree and baseline. Keep a per-change disposition: already upstream, superseded, port/adapt, or excluded. Do not port code merely because earlier work produced it.
- Test results belong to the source state actually tested. Recheck affected tests after edits or baseline movement; never transfer verification across worktrees by assertion. Before release, require a clean candidate and revalidate upstream immediately before publication.
- Use `go tool task release-source-check BASE=<verified-upstream-sha> CANDIDATE=<verified-candidate-sha>` to reject stale, dirty, or unrelated local candidates. It does not replace the live remote-tip checks in release-dispatch.

## Monorepo boundaries

`go.work` joins eight Go modules: `.` (tooling only), `examples/`, `swebench-eval/`, `zarlcode/`, `zkit/`, `zarlos/`, `zarlos/apps/zarlchat/`, and `zarlos/apps/zarlplayer/`.

| Path | Purpose |
|---|---|
| `zkit/` | Shared runner, tools, providers, guardrails, compaction, MCP, options, and foundation packages. |
| `zarlcode/` | Terminal coding-agent TUI/CLI built on `zkit`. |
| `zarlos/` | OS tools and application suite; system helper in `cmd/zarlos/`, separate chat/player modules in `apps/`. |
| `swebench-eval/` | SWE-bench evaluation driver. |
| `examples/` | Runnable harness examples. |

- `./...` does not cross module boundaries. Use task targets or `go test -C <module> ...`.
- Read the owning nested `AGENTS.md` before changing a subtree.
- Local internal-module replacements belong in `go.work`, not committed module `go.mod` files.

## Repository commands

```bash
go tool task check   # build, vet, test CI-covered modules
go tool task lint    # strict root golangci-lint configuration
go tool task race    # zkit, zarlcode engine/TUI, evaluation, and zarlOS race suites
```

Root check/lint cover `examples`, `zkit`, `zarlcode`, `swebench-eval`, and all three zarlOS modules. `go tool task zarlos:check` verifies the suite independently; the player requires native audio/codec development libraries (see `zarlos/README.md`).

## Go skill policy

For substantive Go work, load repository-local [go-style](.zarlcode/skills/go-style/SKILL.md), the single normative Go skill and topic index. Load only the focused owner implicated by the change:

- [go-errors](.zarlcode/skills/go-errors/SKILL.md): semantic identities, diagnostics, translation, logging.
- [go-concurrency](.zarlcode/skills/go-concurrency/SKILL.md): goroutines, synchronization, cancellation, shutdown.
- [go-testing](.zarlcode/skills/go-testing/SKILL.md): external-package tests, fixtures, contracts, race checks.
- [go-data](.zarlcode/skills/go-data/SKILL.md): repositories, databases, migrations, transactions; SQLC mechanics are an on-demand reference.
- [go-connectrpc](.zarlcode/skills/go-connectrpc/SKILL.md): Protobuf, Buf, handlers, streaming where adopted.
- [go-zkit](.zarlcode/skills/go-zkit/SKILL.md): reusable library development and current package APIs.
- [agent-tool-security](.zarlcode/skills/agent-tool-security/SKILL.md): model-selected execution, filesystem/network boundaries, MCP, sandboxing, and secrets.

Design/naming and construction examples are linked reference documents under `go-style`, not universally loaded skills. These eight skills supplement this file and do not override owning module/package `AGENTS.md` requirements. Select zarlmono as the workspace to discover this repository-local set; a session rooted at its parent uses the parent's catalogue instead.

## Delegation policy

Repository-local profiles are the canonical delegated roles:

- [researcher](.zarlcode/agents/researcher.md): read-only architecture, ownership, and API investigation.
- [tester](.zarlcode/agents/tester.md): reproduction and verification without file edits.
- [reviewer](.zarlcode/agents/reviewer.md): independent correctness, lifecycle, compatibility, and security review.
- [git](.zarlcode/agents/git.md): explicitly requested Git inspection and operations while preserving user work.

The parent agent owns planning, implementation, integration, and final reporting. Delegated agents load the same applicable `AGENTS.md` hierarchy; their bodies define role behavior rather than duplicating repository policy.

## Universal Go and repository invariants

- Go/tool versions come from root `go.mod` and `go.work`; Task is invoked as `go tool task ...`.
- Root `.golangci.yaml` is authoritative. Verify changes with `golangci-lint config verify`.
- Use `zkit/options.Option[T]` for functional options. Avoid circular `zkit` dependencies; `zkit/options` is the universal exception.
- Constructors return concrete types; define small interfaces in consuming packages.
- Store map and slice elements as values when nil is not a valid domain state. Do not use pointer-valued collections or take element addresses merely to make mutation convenient. Keep synchronized state with its owner; read, modify, and write back value entries under that owner's lock.
- Before implementing a design, inspect its concrete types and ownership against these rules. Verify map/slice element representations, cancellation, and wait paths before editing; a prose claim of style compliance is not verification.
- Controlled construction is not an input boundary: composition roots create and pass known-valid dependencies and domain values; constructors assemble them directly and options assign directly.
- Do not add nil checks, typed-nil reflection, option guards, input repair, or impossible error returns for dependencies/values whose creation and flow the repository controls. Such checks are a call-stack reasoning smell, not robustness.
- Parse and validate only genuinely untrusted external representations (HTTP, config, storage, messages) at their entry boundary, convert them to semantic domain types, and pass those valid types inward.
- Exported symbols need behavior-specific documentation.
- Wrap errors with concise context and `%w`; avoid “failed to”, “unable to”, and “could not”.
- All tests must be black-box tests in external `*_test` packages (for example, `package tools_test`). Do not add package-internal tests or new `*_internal_test.go` coverage; expose the smallest behavior-specific public seam instead.
- Every goroutine needs an owner, stop condition, and wait path.
- Enums are generated by `goenums`; edit the source `*_enum.go`/`enums.go`, run `go generate`, and never edit `*_enums.go` directly.

## Dependency invariant

`github.com/anthropics/anthropic-sdk-go` and `github.com/invopop/jsonschema`
must be upgraded as a compatible pair in every affected module. The current
validated pair is Anthropic `v1.80.0` with JSON Schema `v0.14.0`. After a broad
dependency update, align and tidy each affected module:

```bash
go get github.com/anthropics/anthropic-sdk-go@v1.80.0 github.com/invopop/jsonschema@v0.14.0
go mod tidy
```

## Prohibitions

- Never discard workspace changes with `git checkout --`, `git restore`, or `git revert` without explicit user confirmation.
- Never run `go get -u ./...` without verifying that Anthropic and `jsonschema` resolve to a compatible pair in every affected module.
- Do not remove provider registration side-effect imports as “unused”; provider packages deliberately register through `init()`.
