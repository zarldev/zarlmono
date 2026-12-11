<div align="center">

# zarlmono

**The Go monorepo — zarlcode / zkit / zarlOS**

[![ci](https://github.com/zarldev/zarlmono/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/zarldev/zarlmono/actions/workflows/ci.yml)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8.svg)](https://go.dev/)
[![license MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![docs](https://img.shields.io/badge/docs-zarldev.github.io%2Fzarlmono-8B5CF6)](https://zarldev.github.io/zarlmono)

</div>

<div align="center">

![zarlcode in action](https://zarldev.github.io/zarlmono/zarlcode-hero2.gif)

</div>

---

## What's here

| Asset | Module | What it does |
|---|---|---|
| **zarlcode** | [`zarlcode/`](zarlcode/) | Terminal coding-agent TUI/CLI — plan, build, switch models, resume sessions, inspect diffs, verify. |
| **zkit** | [`zkit/`](zkit/) | The Go agent substrate: streaming runner, tool registry, LLM providers, guardrails, compaction, MCP, sandboxing, vault. |
| **zarlOS** | [`zarlos/`](zarlos/) | OS tools and applications: system helper, WhatsApp chat, and music player; separate Go modules sharing zkit. |
| **swebench-eval** | [`swebench-eval/`](swebench-eval/) | SWE-bench evaluation driver on the same coding-agent assembly. |
| **examples** | [`examples/`](examples/) | Deterministic and provider-backed harnesses that isolate individual patterns; many offer no-LLM scripted modes. |

---

## Try zarlcode

```bash
# Homebrew
brew install zarldev/tap/zarlcode

# or build from source
cd zarlmono && go tool task zarlcode

# first run
zarlcode init
zarlcode keys set anthropic "$ANTHROPIC_API_KEY"
zarlcode
```

```bash
zarlcode                               # interactive TUI
zarlcode -continue                     # resume the last session
zarlcode --headless --prompt-file t.md # one-shot for scripts/CI
zarlcode keys list                     # show provider keys (masked)
zarlcode doctor                        # check local readiness without changing state
zarlcode upgrade                       # self-update from GitHub Releases
```

### Credential storage

Provider keys are stored in `~/.zarlcode/state.db` and encrypted with a
passphrase by default. Interactive startup prompts to unlock stored credentials;
headless and other non-interactive runs never prompt and fail closed when a locked
credential is required. There is no passphrase recovery or environment-variable
fallback. `zarlcode keys protect off` is an explicit plaintext-storage opt-out.
Back up `state.db` together with `master.kdf` while protection is enabled. See the
[credential storage guide](https://zarldev.github.io/zarlmono/zarlcode/#credential-storage)
for migration, backup, and failure-handling details.

Supported providers: **Anthropic**, **OpenAI**, **DeepSeek**, **Gemini**, **Vertex AI**, **llama.cpp**, **Ollama**, plus OAuth-backed **Claude Code** and **OpenAI Codex** surfaces.

> [!NOTE]
> zarlcode configures model endpoints but doesn't start model servers. Run Ollama, llama.cpp, LM Studio, or another OpenAI-compatible server yourself for local inference.

---

## At a glance

| Mode | Tools | Use case |
|---|---|---|
| **Plan** | Read-only | Investigate the codebase, propose a strategy — no edits, no shell. |
| **Build** | Full tool surface | Read, edit, patch, bash, web, MCP, plans, sub-agents — subject to guardrails. |

The TUI streams everything live: model output, tool calls, command results, diffs, plan state, and the file-change log. Sessions persist locally — `zarlcode -continue` picks up right where you left off. Canonical transcripts remain separate from compactable provider context, so compaction does not remove earlier timeline or export content.

See the [interface tour](https://zarldev.github.io/zarlmono/zarlcode-interface/) →

---

## Use zkit in your own Go app

```bash
go get github.com/zarldev/zarlmono/zkit@latest
```

A minimal agent is just a provider, a tool registry, and the runner:

<!-- quickstart:begin -->
```go
package main

import (
	"context"
	"fmt"
	"log"
	"os"

	"github.com/zarldev/zarlmono/zkit/agent/runner"
	"github.com/zarldev/zarlmono/zkit/ai/llm/anthropic"
	"github.com/zarldev/zarlmono/zkit/ai/tools"
)

type weatherArgs struct {
	City string `json:"city" doc:"City to report the weather for"`
}

func newWeatherTool() tools.Tool {
	return tools.New(tools.ToolSpec{
		Name:        "weather",
		Description: "Report the weather for a city.",
		Parameters:  tools.SchemaFor[weatherArgs](),
	}, func(_ context.Context, args weatherArgs) (string, error) {
		return args.City + ": sunny, 21C", nil
	})
}

func main() {
	apiKey := os.Getenv("ANTHROPIC_API_KEY")
	if apiKey == "" {
		log.Fatal("ANTHROPIC_API_KEY not set")
	}
	prov := anthropic.NewProvider(apiKey)

	r := runner.New(runner.ClientFromProvider(prov),
		runner.WithTools(tools.NewRegistry(newWeatherTool())),
		runner.WithMaxIterations(8),
	)

	res := r.Run(context.Background(), runner.TaskSpec{Prompt: "What is the weather in Oslo?"})
	if res.Err != nil {
		log.Fatal(res.Err)
	}
	if res.Reason != runner.TerminalCompleted {
		log.Fatalf("agent stopped: %s", res.Reason)
	}
	fmt.Println(res.FinalContent)
}
```
<!-- quickstart:end -->

Swap `anthropic` for `openai`, `gemini`, `deepseek`, `ollama`, or `llamacpp` — the runner stays the same. To run without a key or network:

```bash
go run -C examples ./shared_infra
go run -C examples ./releasegate -scripted
```

Add guardrails, compaction, sandboxing, retrieval, and verified completion as options when you need them.

---

## zkit building blocks

| Layer | Package | Docs |
|---|---|---|
| Runner | [`zkit/agent/runner`](zkit/agent/runner/) | [Streaming tool-calling loop](https://zarldev.github.io/zarlmono/runner/) |
| Tools | [`zkit/ai/tools`](zkit/ai/tools/) | [Registry, schemas, effects, MCP](https://zarldev.github.io/zarlmono/tools/) |
| Guardrails | [`zkit/agent/guardrails`](zkit/agent/guardrails/) | [Schema repair, shell policy, caps, verifier feedback](https://zarldev.github.io/zarlmono/guardrails/) |
| Compaction | [`zkit/agent/compact`](zkit/agent/compact/) | [Keeping long sessions inside context](https://zarldev.github.io/zarlmono/compaction/) |
| MCP | [`zkit/mcp`](zkit/mcp/) | Model Context Protocol client/server |
| Vault | [`zkit/vault`](zkit/vault/) | Encrypted credential storage |
| Vector store | [`zkit/vectorstore`](zkit/vectorstore/) | Embedding + retrieval |
| Docstore | [`zkit/docstore`](zkit/docstore/) | Document storage layer |
| zhttp | [`zkit/zhttp`](zkit/zhttp/) | HTTP client foundation |

[Architecture overview →](https://zarldev.github.io/zarlmono/architecture/)

---

## Repository layout

```
zarlcode/       --- Coding-agent TUI & CLI
zkit/           --- Reusable agent libraries
swebench-eval/  --- SWE-bench evaluation driver
examples/       --- Deterministic and provider-backed harnesses
site/           --- Astro/Starlight docs site
```

---

## Build & test

```bash
go tool task check          # build, vet, tests, and repository policy checks
go tool task lint           # golangci-lint across CI-covered modules
go tool task race           # zkit, zarlcode engine/TUI, and evaluation race suites
```

```bash
go tool task zarlcode              # build+install to ~/.local/bin
zarlcode

go run ./zarlcode/cmd              # run from source
go run ./zarlcode/cmd -continue    # resume last session
```

---

## Trust boundaries

zarlcode and zkit code tools can execute processes, mutate files, fetch web pages, connect to MCP servers, and call external LLM APIs. Guardrails and sandboxing reduce risk but don't turn your user account into a disposable sandbox. Review tool calls when using powerful models or unfamiliar workspaces.

---

## Community

- [Docs site](https://zarldev.github.io/zarlmono)
- [zarlcode README](zarlcode/README.md)
- [zkit README](zkit/README.md)
- [CONTRIBUTING.md](CONTRIBUTING.md)
- [CHANGELOG.md](CHANGELOG.md)
- [Security policy](SECURITY.md)

---

<div align="center">

MIT — [LICENSE](LICENSE)

</div>
