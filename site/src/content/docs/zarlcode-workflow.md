---
title: Your first workflow
description: Plan a workspace change, build it with visible tools, inspect the result, and resume the session later.
---

Once zarlcode is configured, its normal workflow stays in the TUI: ask for a plan,
review it, let the agent build, then inspect the changes before moving on.

## 1. Start from the workspace

```bash
cd /path/to/your/workspace
zarlcode
```

At the intro screen, enter a task such as:

> Find the smallest change that would add validation to this configuration path. Explain the files and tests first.

Press `Enter` to create a session. If a previous session is listed instead, select it
to resume that workspace's work.

## 2. Plan before mutation

Sessions open in **Build** mode. For an inspect-only investigation or explicit
plan-only request, press **`Shift+Tab`** before submitting to enter **Plan** mode.
Plan lets the agent read, search, and prepare a proposal (including saved plan
artifacts), but not run shell commands or edit arbitrary workspace files. Review
the proposed files, checks, and risks in the timeline.

Use **`Ctrl+P`** to revisit the current or saved plans. Ask follow-up questions in the
composer if you want to narrow the scope before any changes happen.

## 3. Build with the run in view

When you authorize implementation and the plan looks right, press **`Shift+Tab`**
to return to **Build** mode and ask the agent to implement it. When `set_mode` is
offered, the agent may switch to Plan for substantial investigation and back to
Build for an already-authorized implementation without another user turn. A
plan-only request remains inspect-only; neither a mode switch nor an `update_plan`
checklist adds permission. Build file and shell tools remain subject to policy.

The timeline shows each model turn, file operation, command, result, diff, and any
sub-agent activity as it happens. Press **`Esc`** to stop an active turn when you need
to take over or revise the request.

![Plan, build, and diff inspection in zarlcode](/zarlmono/zarlcode-workflow-demo.gif)

## 4. Inspect the result

Use the TUI rather than hunting through terminal scrollback:

- **`Ctrl+W`** opens the working set: touched files, turns, and tracked processes. Press
  `Enter` for a diff, `o` to open a file in your editor, or `r` to roll a file or turn
  back to its checkpoint.
- **`Ctrl+F`** opens the read-only file viewer, including discovered skills, agents, and
  hooks.
- **`Ctrl+L`** opens the expanded run dashboard with context, usage, and tool metrics.
- **`Ctrl+E`** opens the model picker without leaving the session.

The full [interface guide](/zarlmono/zarlcode-interface/) documents these surfaces and
all keybindings.

## 5. Quit and resume

Press `Ctrl+C` while idle to quit. zarlcode keeps the session's canonical transcript and
pending composer draft locally. Launching again in the same workspace lets you choose the
session from the intro screen. For the workspace's active session, use
`zarlcode --continue`. Check the restored draft before you send it.

The persisted transcript is separate from compactable model context, so the visible
record, plan updates, diffs, and tool history remain available even when older provider
history has been compacted. Read [Sessions and transcripts](/zarlmono/sessions-transcripts/)
for the retention and export details.

## Work safely

Plan restricts workspace mutation and shell execution; Build has real workspace
and shell access, but the request's authority and policy still apply. Review the
plan and tool activity, especially in unfamiliar repositories or when using an
unfamiliar model. [Safety and workspace access](/zarlmono/zarlcode-safety/) explains
the boundary and transition rules.

For scripts and CI, use the separate [automation reference](/zarlmono/zarlcode-automation/)
rather than changing this interactive workflow.
