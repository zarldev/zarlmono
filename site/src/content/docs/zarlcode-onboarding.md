---
title: First run and onboarding
description: Launch zarlcode in your workspace, connect a hosted account or local model, and choose your defaults.
---

zarlcode is designed to start **in the workspace you want to work on**. Normal
first use is interactive: launch the TUI first, then make choices there.

## Install and launch

```bash
brew install zarldev/tap/zarlcode

cd /path/to/your/workspace
zarlcode
```

From a source checkout with Go 1.27.5 (the version in the root `go.mod`), use
`go tool task zarlcode` or `go run ./zarlcode/cmd`. The `go install` package
currently produces a binary named `cmd`, so use a release, Homebrew, or the
task from a checkout instead.

On an ordinary launch, zarlcode creates its local home and workspace state as needed.
You do not need to run `zarlcode init` or set a credential with a CLI command before
opening the app.

## The first-run screen

When no usable provider is selected, zarlcode opens its first-run setup screen instead of
the normal session picker. Setup never makes a model request.

With no provider selected, the development build starts with **OpenAI Codex** and
`gpt-6.3-astra` at high reasoning effort. Upgrading does not replace a saved model.
If your account does not offer Astra, choose a model you have access to instead.

- **`Ctrl+S` → Providers** lets you sign in to Codex or choose a different provider.
- **`Enter`** accepts the selection once the provider is ready.
- **`Ctrl+C`** leaves setup without accepting the selection.

The first choice becomes your global default. You can change the model for one
workspace later with **`Ctrl+E`**.

### Use a local model instead

Start your model server first. In **Providers**, choose Ollama or llama.cpp, or add
an OpenAI-compatible endpoint for a server such as LM Studio. Select a model the
server offers. zarlcode connects to the server; it does not start it.

![Choosing a local model during first-run setup](/zarlmono/zarlcode-onboarding-local.gif)

## Configure a cloud provider from the TUI

Press **`Ctrl+S`**, choose **Providers**, then add or select the provider you want to
use. The panel supports API-key providers, OAuth sign-in where the provider offers it,
and custom OpenAI-compatible endpoints. After selecting a provider, use **`Ctrl+E`**
to choose a model.

The first time you save a secret, zarlcode guides you through passphrase protection for
the local credential vault. The passphrase protects credentials; it is not requested
when you use a local provider without saving a secret. See
[Providers and credentials](/zarlmono/zarlcode-providers/) for the full storage,
unlock, and backup model.

![Saving a provider key through the TUI](/zarlmono/zarlcode-onboarding-provider.gif)

After setup, type a task in the composer and press `Enter`. Sessions open in Build
mode; use **`Shift+Tab`** before an inspect-only investigation or plan-only request.
The agent may switch workflows for an authorized implementation when `set_mode`
is available, without gaining new authority. See [Your first workflow](/zarlmono/zarlcode-workflow/)
for the loop and [Safety and workspace access](/zarlmono/zarlcode-safety/) for mode rules.

If you have already configured zarlcode, launch opens the usual intro screen: enter a
new task or select a saved local session to resume. [Sessions and transcripts](/zarlmono/sessions-transcripts/)
explains what is retained.

> Automation, credential subcommands, launch flags, and headless operation are
> supported, but are deliberately not required for first use. See
> [Automation and CLI](/zarlmono/zarlcode-automation/) when you need them.
