---
title: Sessions and transcripts
description: How zarlcode keeps the visible timeline durable without coupling it to compactable model context.
---

zarlcode stores sessions locally in `~/.zarlcode/state.db`. A resumable session has two related but deliberately separate representations:

- the **canonical transcript** is the durable, renderer-independent record of what happened;
- the **model context** is the provider-facing message history used for the next completion.

The distinction matters because model context can be compacted, repaired, or reshaped to fit a provider. Those operations must not rewrite the session the user sees.
These are local durability guarantees, not remote backup or cross-device sync. They
apply to successfully committed state; a sudden process or machine failure can still
lose the newest debounced streaming delta, as described below. Keep independent
backups when the session itself matters.

## What the canonical transcript records

The transcript is an ordered stream of typed entries. It preserves:

- user prompts and attachment metadata;
- streamed assistant and reasoning text, including interrupted turns;
- tool calls and terminal results;
- diffs and structured plan updates;
- loaded skills, notices, and compaction markers;
- sub-agent prompts, ownership, lifecycle state, and summaries.

The Bubble Tea timeline is a projection of this data rather than the persistence format. Resume rebuilds the timeline from the canonical entries, and Markdown export renders the same entries directly. UI layout details, ANSI styling, collapsed groups, and scroll position are not persisted as conversation truth.

## Durability during a live turn

Persistence follows the semantic importance of an event:

- submitted prompts, tool completion, plan/diff updates, sub-agent lifecycle changes, and completed turns are persisted immediately;
- streaming assistant and reasoning deltas are debounced to avoid a database write per token;
- save barriers flush queued transcript and session-state work before operations such as shutdown or deletion complete.

A sudden process or machine failure can still lose the newest unflushed streaming delta inside that short debounce window; semantic boundaries and orderly shutdown flush pending work.

Each transcript has a monotonically increasing revision and checksum. Entry updates and transcript metadata commit in one SQLite transaction. Reads also use one transaction so metadata and rows always come from the same snapshot.

Composer drafts are saved separately from the transcript, after a short pause in editing.
A draft can contain just an image. Resuming restores it to the composer without sending
it to the model. An accepted submission clears the draft.

For implementation details, see [Turn lifecycle and settlement](/zarlmono/turn-lifecycle/).
It traces runtime completion, event application, and durable commits separately,
including save failures, queued input, rewind, and shutdown.

## Resume and interruption recovery

Run `zarlcode --continue` in the original workspace to try its **active session** first.
For example, if you reopened an older conversation, it can be active even though
another session was created more recently. To choose a particular conversation,
launch `zarlcode` without flags and select it on the intro screen.

If there is no active session, zarlcode checks other saved sessions in that workspace.
Some errors stop the search. In particular, if a saved rewind branch needs recovery,
zarlcode will not silently switch back to the original conversation.

On resume, zarlcode:

1. loads the session metadata and compactable model context;
2. verifies the canonical transcript revision and checksum;
3. validates entry ordering, parent relationships, and lifecycle states;
4. marks any interrupted assistant, reasoning, tool, or sub-agent work as interrupted;
5. rebuilds the visible timeline and restores plans, diffs, usage data, and any pending draft.

A session without a canonical transcript, or with a corrupt transcript, is rejected instead of being reconstructed from model context. There is intentionally no legacy fallback: model context is not an authoritative user-visible history.

## Compaction does not rewrite history

[Compaction](/zarlmono/compaction/) only changes the model context sent to later provider calls. It may summarize or trim older model messages while keeping tool-call linkage valid.

The canonical transcript remains unchanged, so browsing, resuming, and exporting a session do not lose earlier visible events when context pressure causes compaction.

Manual compaction does not submit your draft. If the summary was created but could
not be saved, [retry the save](/zarlmono/troubleshooting/#a-compaction-save-fails)
instead of requesting a second summary.

## Export and deletion

`/export [path]` renders the canonical transcript as Markdown, independently of the current TUI view. A relative path is resolved against the workspace. Without a path, exports go under `.zarlcode/exports/` and get a numbered suffix if necessary. An explicit path that already exists is rejected.

Exports are **plain text**, not protected by the credential vault. On POSIX systems, zarlcode creates new export directories with mode `0700` and files with `0600`, subject to the process umask. It does not change existing directory permissions. Review the content before sharing or committing it.

Deleting a session removes its transcript entries through SQLite foreign-key cascade along with the rest of that session's persisted state. The persistence queue uses a delete barrier so stale in-flight saves cannot recreate the deleted session.


## Replay integrity and recovery evidence

Recent releases add more than a transcript checksum. On resume, zarlcode verifies transcript
revisions in bounded pages, checks parent and lifecycle relationships, and validates only new
replay links against a proven SQLite writer. Tool results may be stored through durable result
handles rather than copied through recursive history queries. This keeps large sessions
bounded while preserving the visible record.

The canonical transcript also records provider observations, child and auxiliary lifecycle
state, compaction evidence, interruption markers, usage and pricing observations, persistence
acknowledgements, and recovery notices. These records let the TUI, Markdown export, and later
resume distinguish an interrupted or failed operation from a completed one; they are not a
claim that an external provider completed work.

Session state now includes cache-policy and route information needed to restore an exact
checkpoint. A failed checkpoint or unavailable store is surfaced as a typed recovery error,
with the original prompt and actionable context retained. Retry the save or operation from the
visible recovery notice rather than resending a request that may already have reached a
provider.

### Upgrade and backup guidance

Stop zarlcode before copying `~/.zarlcode/state.db` and its SQLite sidecars, or use a consistent SQLite backup. Keep `master.kdf` with the database when credential protection is enabled. Back up workspace plans and exports separately. Migration 00045 adds durable tool-result handles; older binaries may not understand newer replay, accounting or observation records.
