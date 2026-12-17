---
title: Providers and credentials
description: Configure providers in the zarlcode TUI and understand local credential storage, vault protection, and settings scope.
---

Provider setup belongs in the TUI for normal use. Start zarlcode in the target workspace,
then press **`Ctrl+S`** and select **Providers**. From there you can add or select an API
key provider, sign in with supported OAuth flows, or configure a custom OpenAI-compatible
endpoint. Use **`Ctrl+E`** to select a provider/model pair during a session.

## Providers and models

zarlcode supports hosted providers including Anthropic, OpenAI, DeepSeek, Gemini, and
Google Vertex, plus local and OpenAI-compatible endpoints such as Ollama and llama.cpp.
It configures those endpoints but does not run the local server for you.

The Providers panel can fetch and select available models for the active provider. Model
selection from the picker is workspace-scoped, so one repository can use a different
model than another without changing every workspace.

### Choosing Gemini 4 or Claude Fable 5.2

Press **`Ctrl+E`** and choose the provider that matches your account:

- **Gemini** (Developer API): select `gemini-4-carbon`, `gemini-4-neon`, or
  `gemini-4-hydrogen`. Carbon and Neon require a paid tier. If a new project
  cannot use Argon, choose Carbon or Neon explicitly.
- **Google Vertex**: check the model ID in your project and region. The Gemini
  picker list does not establish Vertex availability.
- **Anthropic** (API key): select `claude-fable-5-2`. With **Claude Code**
  (OAuth), choose that full ID to pin 5.2 if your account or gateway serves it.
  The `fable` alias can resolve to a different version.

The Gemini and Anthropic provider defaults remain `gemini-3.8-flash` and
`claude-sonnet-5-5`. Adding these choices does not change saved selections.

## Connect a LiteLLM gateway

Use the built-in **LiteLLM** provider for gateway aliases. The workspace endpoint
editor is new on `main`. If you do not see it, check your installed version against
the [changelog](https://github.com/zarldev/zarlmono/blob/main/CHANGELOG.md).

**Check the destination first.** The gateway address applies to this workspace,
but the LiteLLM key is global. The selected gateway receives that key and your
model requests. Use only a gateway you trust.

1. In the target workspace, open **`Ctrl+S` → Providers**. Highlight **LiteLLM**
   and press **`e`** to edit the address. **`Enter`** on the provider row edits the key instead.
2. Press **`Ctrl+U`** to clear the field. Enter the gateway root, for example
   `https://gateway.example.com/proxy`. Keep any reverse-proxy prefix. Leave off
   `/v1/chat/completions` and other API paths; zarlcode removes a trailing `/v1`.
3. Press **`Enter`** to save, then restart zarlcode in the same workspace.
4. If needed, set the key on the LiteLLM row. Use **`Ctrl+E`** to select LiteLLM
   and a model alias your gateway serves.

To remove the workspace override, reopen the address editor, clear the field,
save it empty and restart. This does not remove the key.

## Credential vault

Credentials live locally in `~/.zarlcode/state.db`. Passphrase encryption is the default:
the **first secret you save** creates and protects the vault. Fresh local-only startup
does not create an unused vault.

Later interactive launches ask you to unlock stored credentials before they are used.
You can leave the unlock screen with `Esc` or `Ctrl+C`; that exits rather than continuing
with locked credentials. Headless operation never prompts, so a headless task that needs
a locked stored credential fails closed.

There is no passphrase recovery and no environment-variable passphrase fallback. Back up
`state.db` together with `master.kdf`, and keep the passphrase separately. Older
random-key `master.key` credential data is unsupported: re-enter those credentials so
they can be stored with passphrase protection. zarlcode does not convert or delete those
rows automatically.

Plaintext credential storage is an explicit advanced opt-out, not a first-run choice.
Use the automation reference only when you understand that trade-off.

## Global defaults and workspace settings

The first-run wizard saves its provider/model defaults globally. Settings changed later
from the settings pane are normally scoped to the current workspace, which lets a project
override the default. Focus a workspace setting and press **`p`** to promote it to the
global default; promotion moves the value instead of maintaining two divergent copies.

Provider keys and completed OAuth credentials are global. The settings panel also exposes
the effective scope so you can see whether a value comes from this workspace or from the
global default.

## Command-line management

`zarlcode keys` remains available for non-TUI setup and operations. It can list masked
keys, set a provider key, begin supported OAuth flows, and report or change vault
protection. It is an advanced interface: the normal path is still `zarlcode` followed by
`Ctrl+S`.

See [Automation and CLI](/zarlmono/zarlcode-automation/) for command-line examples and
headless limitations. See the [interface guide](/zarlmono/zarlcode-interface/) for the
provider and model controls in context.
