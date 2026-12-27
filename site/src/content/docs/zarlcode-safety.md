---
title: Safety and workspace access
description: Understand zarlcode's user-privilege boundary, Plan mode, workspace tools, shell policy, and external integrations.
---

zarlcode runs with **your user privileges**. It is a local coding agent, not an isolated
hosted service: Build mode can edit workspace files and run processes. Treat a model's
requests as suggestions to review, particularly in an unfamiliar repository.

## Plan and Build are workflows, not permission grants

New sessions open in **Build**. For a review, press `Shift+Tab` to enter **Plan**
and say what you want reviewed. Plan allows inspection, bounded collaboration and
saving proposals under `.zarlcode/plans/`, but blocks shell commands and general
workspace edits. Review the proposal or progress checklist with `Ctrl+P`.

“Review only” instructs the agent not to implement changes. It is not a technical
lock. Hosts embedding zarlcode can use `engine.WithReadOnlyTasks()` to enforce a
read-only restriction that neither automatic nor manual mode changes can lift.

For an authorized implementation, switch back with `Shift+Tab`. When `set_mode` is
offered, the agent may enter Plan for substantial investigation and then return
to Build automatically at the next model-request boundary, without another user
turn or approval for the workflow transition. It calls `set_mode` alone with a
short reason; later calls in that same batch are refused. At most four actual
mode changes are allowed per root task. A small task may stay in Build. A mode
switch does not authorize implementation of an explicit inspect-only request,
expand task scope, or relax sandbox and policy restrictions.

Plan and Build advertise stable tool schemas, but dispatch enforces the active
mode and request policy. Seeing a tool name or a completed `update_plan` checklist
is not permission to run it. These are workflow guardrails, not a substitute
for reviewing tool activity and diffs in the timeline and working set.

## Workspace tools and shell commands

The coding tools operate relative to the workspace you launched from. File reads, edits,
searches, and directory listing are routed through the agent tool system; each shell
command is tracked so it can be inspected or stopped instead of disappearing into terminal
scrollback.

Open **`Ctrl+W`** to inspect changed files, diffs, and tracked processes. The working set
can roll a file or turn back to its recorded checkpoint. Use `Ctrl+F` to see the files,
skills, agents, and hooks that are visible to the session.

Shell policy and process guardrails apply to Build-mode commands. On supported Linux
systems, sandboxing can additionally confine shell execution with Landlock. It is a
useful layer, not a guarantee that removes the need for a suitably scoped user account or
review.

## Network, MCP, and sub-agents

Web tools, MCP servers, and other external integrations can access systems beyond the
workspace according to their own configuration and credentials. Confirm which MCP servers
and tools are enabled before giving a task authority over sensitive systems.

Sub-agents are separate runs owned by the parent task. They make focused research or
verification easier to inspect, but they share the same trust boundary. Overlapping
workspace operations wait in fair arrival order rather than racing; disjoint paths
can proceed concurrently. Plan-mode children remain read-only and do not gain
Build authority from their parent.

For the implementation detail behind these controls, see [The tool system](/zarlmono/tools/),
[Guardrails](/zarlmono/guardrails/), and [Sandboxing](/zarlmono/sandboxing/).

## Policy, manifests, and ordered execution

The host uses [tool manifests](/zarlmono/tools/#tool-manifests) to describe local
capabilities and applies the current mode, task scope, and policy at dispatch.
A visible tool may still be denied. Plan permits inspection and dedicated plan
artifacts, not arbitrary workspace edits or shell execution.

In interactive Build, **program foreground bash** opts the root task into [ordered foreground checks](/zarlmono/code-tools/#ordered-foreground-checks). A `bash` entry in `call_many` makes every entry run in order. Background processes, MCP tools, dynamic tools and delegation stay outside the interpreter. A child does not inherit the root's nested shell permission.

A manifest is not an operating-system sandbox. Review the commands and servers you enable, and isolate untrusted repositories or models from sensitive files and credentials.

The visible working set now includes policy-relevant tool activity, child ownership, tracked
processes, and recovery evidence. Treat a denied operation as useful diagnostic information:
change the policy or request a narrower operation rather than bypassing the tool surface.
