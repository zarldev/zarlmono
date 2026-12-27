---
title: Automation and CLI
description: Use zarlcode's command-line, credentials, diagnostics, and headless surfaces for scripts, CI, and recovery workflows.
---

The normal product journey is interactive: run `zarlcode`, configure providers with
`Ctrl+S`, then work in the TUI. This page is for automation, CI, diagnostics, and cases
where a command-line surface is the better fit.

## Resume and launch options

```bash
zarlcode --continue
zarlcode --agent reviewer
zarlcode --env .env.local
```

`--continue` tries the workspace's active session first. To select a specific session,
run `zarlcode` without flags and choose it on the intro screen. See
[resume and recovery](/zarlmono/sessions-transcripts/#resume-and-interruption-recovery).

`--agent` starts with a named agent profile. `--env` loads an environment file
before zarlcode reads its configuration. The TUI is the default unless you pass
`--headless`.

For Go applications that need to resume an exact checkpoint by session ID, see
[Continue a saved session in Go](/zarlmono/turn-lifecycle/#continue-a-saved-session-in-go).
This is an engine API, not a `--headless` session selector.

## Headless tasks

Use headless mode when a script or CI job needs a one-shot task without an alternate-screen
TUI:

```bash
zarlcode --headless --prompt-text 'Run the focused test suite and report failures.'
zarlcode --headless --prompt-file task.md --max-iter 12
```

Headless runs do not get interactive root Build's nested shell or edit grants. Use the tools advertised for that request. A direct shell tool, when available, does not imply that `program` can run it. See [tool manifests](/zarlmono/tools/#tool-manifests).

`--prompt-text` and `--prompt-file` provide the task and cannot be combined. `--max-iter`
overrides the configured iteration cap (`0` uses the configured default). Headless mode
records lifecycle state locally but **never enters first-run setup, opens a credential-unlock
prompt, or asks for a passphrase**. Configure a usable provider and any required credential
before starting it. A task that requires a locked stored credential fails rather than
waiting for input.

`--prompt-profile compact|standard` selects the embedded Build prompt (compact is the
default; full user overrides still win) for interactive or headless launch. Other launch
controls include `--report-file <path>` (headless JSON report), `--pprof <address>`,
and `--trace <path>`. Run `zarlcode --help` for the installed version's launch flags.

## Runtime protocol and explicit pricing

`--protocol` selects the initial LiteLLM target's protocol for this run. Accepted
values are `chat_completions`, `responses`, `anthropic_messages`, and
`generate_content`. Omit it to keep the adapter default. It is not a persisted
provider setting or a flag for `quick-ask`/`keys`.

`--rate-card <path>` reads an explicit local JSON estimate policy for the initial
target only. The file must match the effective provider, model, exact base URL and
actual selected protocol; it is not a gateway price discovery mechanism. Binding
currently requires a proven LiteLLM selected protocol, so native providers with
unknown actual protocols are rejected. It is not persisted or carried to later
manual target switches. Paths are relative to the launch directory unless absolute;
there is no `~` or environment-variable expansion. An explicitly empty path is an
error. Treat the policy as an estimate, not proof of billing.

## Initialize without launching

```bash
zarlcode init
```

`zarlcode init` creates missing `skills/`, `tools/` and `hooks/` directories under
`~/.zarlcode/`. It does not initialize the current workspace, open the database or
start the TUI. A normal launch prepares both home and workspace directories.

## Credentials outside the TUI

The `keys` subcommands are the advanced alternative to the Providers panel:

```bash
zarlcode keys list
zarlcode keys protect status
```

`keys` also supports `set <provider> <key>`, `delete <provider>` (or `rm`),
`oauth <provider>`, and `protect on|off`. Supply secrets through an appropriately
protected interactive workflow; putting a key on a shell command line can expose it
in shell history or process listings.

Key values are global; `keys list` displays provider names, not secret values. The
first secret write sets up passphrase protection by default. `keys protect status`,
`keys protect on`, and `keys protect off` manage protection; `off` is an explicit
plaintext-storage opt-out. Read [Providers and credentials](/zarlmono/zarlcode-providers/)
first and back up `state.db` with `master.kdf` when protection is enabled.

`keys` has no `--help` handler: consult `zarlcode --help` for launch flags, or use
the command forms above.

## Quick ask for desktop integrations

`zarlcode quick-ask --capabilities` prints `quick-zarl-v3` and exits without reading
a request or opening a provider. `zarlcode quick-ask` reads one JSON object on the
first stdin line with a nonempty `messages` array of `role`/`content` pairs (`user`
or `assistant` roles with present string content), ending in a nonblank user message,
and optional `preferences` (up to 2,000 UTF-8 bytes). It writes newline-delimited JSON
strings, with object frames for activity or a work handoff. Only exit status zero
means a complete answer. It uses the configured provider and is separate from the
TUI/headless launch flags.

Local actions are disabled by default; `zarlcode quick-ask --allow-actions` opts in
to supported local actions for that invocation. Do not use it with untrusted requests.

## Diagnose and update

```bash
zarlcode doctor
zarlcode upgrade
```

`zarlcode doctor` is an offline, read-only readiness check for the running binary, home
layout, state database path, and credential-vault presence. It does not open or migrate
the database, unlock credentials, contact providers, or check for updates. Missing
first-run state is guidance; invalid existing paths return a non-zero status.

`zarlcode upgrade` updates the installed application from GitHub Releases. Do not use it
as a substitute for reviewing a source checkout's own update process.

## More detail

Run `zarlcode --help` for launch flags. Operational subcommands dispatch before
launch flag parsing and do not necessarily accept `--help`. For interactive use, see
[First run and onboarding](/zarlmono/zarlcode-onboarding/) or
[Your first workflow](/zarlmono/zarlcode-workflow/).
