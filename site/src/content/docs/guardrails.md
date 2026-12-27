---
title: Guardrails
description: Middleware on tool dispatch — each one targets a failure mode observed in real agent runs, and most of them nudge rather than block.
---

The runner consumes tools through a `ToolSource`.
`guardrails.NewGuardedSource(inner, guards...)` wraps the source so
every dispatch flows through a middleware chain. A guardrail can reject
an invalid call before dispatch or annotate its result with an advisory
for the model's next turn. JSON repair happens separately, before schema
validation.

Two principles:

- **Advisory over prescriptive.** Most guardrails append soft hints
  rather than block — the model keeps its agency, the original error
  stays primary, and escalation to rejection happens only after
  repeated failure.
- **Per-task state, no globals.** Stateful guardrails key their
  buckets by task ID from ctx and drop them when the task ends.

The production chain is composed by `sourcechain.New` through `coderunner.GuardedSource`: schema first, optional plan-first, then `guardrails.PostSchemaGuardrails(deps)` in its fixed order. Optional read-before-write and test-edit slots, configured verifiers, and consumer-supplied extras change the roster. Guards run in registration order; later ones see the output of earlier ones. A guard may reject *before* dispatch, annotate a result *after*, or both.

[Tool manifests](/zarlmono/tools/#tool-manifests) limit what `program` can request; they do not replace dispatch checks. An [ordered shell group](/zarlmono/code-tools/#ordered-foreground-checks) is preflighted before execution, then each command passes through the guarded tool. This is not a transaction: a later denial does not undo earlier effects.

## The roster
### Schema — validate before dispatch

The schema guardrail validates decoded tool-call arguments against the tool's current `ToolSpec.Parameters` before dispatch. Missing required fields, wrong types and out-of-enum values produce validation errors. It does **not** rename keys or coerce strings to integers. [Raw JSON repair](/zarlmono/tools/#json-repair) happens separately at the provider/decoder boundary; a decoded but schema-invalid call is rejected.

### Shell policy — don't erase the world

Filters `bash` invocations: known-destructive patterns are rejected,
non-portable shell features draw a warning, absolute paths escaping
the workspace get flagged. Not a sandbox and not exhaustive — that's
what [kernel confinement](/zarlmono/code-tools/#sandboxing) is for —
just the cheap first line.

### Skill hint — discover then read

When the conversation touches a capability the workspace has a
[skill](https://github.com/zarldev/zarlmono/tree/main/zkit/skills)
for, inject a hint to go read it. Purely a nudge.

### Decompose — break repetition

Catches the stuck-agent signature: the **same call signature three
times** draws an advisory ("you've tried this exact call 3 times —
consider a different approach or delegate"), the **same tool four
times** regardless of args draws a tool-level hint, and continued
identical failures escalate to rejection. With an optional judge
model wired, the advisory includes a recovery recommendation.
Signature canonicalisation is shared with the memo cache, so "same
call" means semantically identical arguments, not byte equality.

### Fan-out — exploration budgets

Per-tool call budgets per task. At the limit, a validation nudge
names the better move ("you've read 30 files — if you're mapping a
directory, delegate to agent_spawn"); past it, continued rejection
so the cap can't be brute-forced. The spawn budget exists because
large models discover fan-out and immediately rate-limit themselves
into the ground.

### Test edit — advisory or strict

Editing a test file can append an advisory or be refused, depending on
which optional slot the host configures. `NewTestEditAdvisory` only
annotates; `NewTestEditStrict` rejects the edit outright. Interactive
and headless consumers can select different policies.

### Improvement — configured verifiers after edits

The improvement guardrail checks touched packages after code-modifying calls when the host supplies language `Verifier` values. Standard guardrail dependencies do **not** enable a language verifier by default. A caller may configure `&guardrails.GoVerifier{}` for `go vet` and `&guardrails.GoTestVerifier{}` for `go test`; neither is implied by a read manifest or the chain itself. Failures return validation results the model can act on. Verification is scoped to touched packages rather than the whole module. Implement `Verifier` (`Extensions`, `Verify`) to add a language.

## The chain, assembled

`coderunner.GuardedSource` composes `sourcechain.New` over the supplied pipeline and base source. Schema validation is always first; optional plan-first follows, then shell policy, skill hint, decompose, fan-out, optional read-before-write, optional test edit, improvement, and configured extras. A host chooses the optional slots and verifiers through `guardrails.Deps`:

```go
deps := coderunner.StandardGuardrailDeps(workspaceRoot, guardrails.NewTestEditAdvisory())
deps.SkillLookup = skillLookup
deps.Verifiers = []guardrails.Verifier{&guardrails.GoVerifier{}} // opt in to Go vet
source, names, err := coderunner.GuardedSource(registry, deps, sourcechain.Pipeline{})
if err != nil {
    return err
}
_ = names // guardrail names for observability
r := runner.New(client, runner.WithTools(source))
```

To merge several tool domains — built-in tools, `new_tool`-authored
dynamic tools, MCP-connected tools — under one guarded surface, the
runner reads them through
[`sourcechain`](/zarlmono/foundation/#agent-infrastructure), which
resolves a tool name across sources at dispatch time. The guardrail
chain wraps whatever source it's given, composite or not.

The chain is policy only — telemetry belongs in the runner's
`EventSink`, which sees every call and result at the edge regardless
of what the chain decided. Production consumers assemble the
standard chain through `zkit/agent/coderunner`, so the interactive
TUI and the eval harness can't drift apart.