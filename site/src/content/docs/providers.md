---
title: LLM providers
description: One streaming interface, adapters for the providers that matter, a registry that owns names and keys, and template adapters for wire-format quirks.
---

`zkit/ai/llm` is the provider abstraction. The part the runner
cares about is one method:

```go
Complete(ctx context.Context, req CompletionRequest) CompletionStream
```

`CompletionStream` is a named range-over-function stream. Calling `Complete` only constructs a one-shot invocation: request preparation, token refresh, transport/process setup, I/O, and operational failures begin when it is ranged. Consumption is direct and synchronous, with no chunks channel or producer goroutine.

Normal return/EOF is success. A terminal failure is exactly one zero-chunk error yield followed by return; there is no outer error or `Done` chunk. Finish reason and usage are optional ordinary metadata. Request reference-backed state is borrowed until iteration returns, and yielded reference-backed chunk state only until the callback returns, so retaining consumers clone synchronously. Providers propagate cancellation through setup, reads, decoders, and subprocess cleanup.

`runner.ClientFromProvider` narrows a full provider down to exactly this — and the narrowing is the point: new capabilities go on new interfaces, not on the one the loop depends on.

## Adapters

| Adapter | Auth | Notes |
|---|---|---|
| `openai` | API key | Reference implementation; also the base for every OpenAI-compatible endpoint. |
| `anthropic` | API key | Native SDK; retries 429 with backoff. |
| `google` | API key | Gemini; retries the free tier's tight rate limits. |
| `llamacpp` | none (local) | OpenAI adapter pointed at llama-server, with a stream-friendly HTTP client. |
| `ollama` | none (local) | OpenAI adapter pointed at Ollama. |
| `openaicodex` | OAuth | ChatGPT-subscription backend. Retries 429/5xx honouring Retry-After. |
| `claudecode` | OAuth | Claude-subscription backend. |
| `deepseek` | API key | OpenAI-compatible facade pointed at api.deepseek.com. |
| `litellm` | API key | Gateway adapter with a wire protocol and cache policy per model alias. |

Constructors accept explicit configuration:

```go
openAIProvider := openai.NewProvider(apiKey, openai.WithModel("gpt-5.5"))
localProvider := llamacpp.NewProvider(llamacpp.WithBaseURL("http://127.0.0.1:8081"))
```

These direct constructors return concrete `*Provider` values and assemble trusted,
caller-supplied credentials and configuration. They do not validate a missing key or
resolve configuration from the environment; the caller or configuration registry owns
that boundary. `google.NewProvider` and `google.NewVertexProvider` remain fallible
because they create the `genai.NewClient` SDK client during setup.

With `google.golang.org/genai` v1.83.0, zkit explicitly selects `v1beta` for Gemini API clients it creates. This keeps discovery, GenerateContent and Interactions on the same API version. An injected client retains its configured version; set `HTTPOptions.APIVersion` to `"v1beta"` when using Interactions. Native model paths cannot contain whitespace. LiteLLM deployment aliases are separate from native resource paths and are sent as one escaped segment.

## The backends registry

Hand-rolled `switch name { case "openai": … }` blocks rot. The
`backends` package owns the closed set of provider definitions —
canonical name, constructor, API-key requirements, seed model IDs, live
model-list fetcher, context-window and cost metadata — and builds
providers from names:

```go
reg := backends.NewRegistry() // builtins with explicitly supplied configuration
p, err := reg.BuildWithConfig(ctx, "anthropic", backends.BuildConfig{
	Model: "claude-sonnet-4-6",
	APIKey: configuredAPIKey,
})
```

Credentials come from an explicit `BuildConfig.APIKey`, then the credential
source supplied through `WithSettingsService`. There are no environment-variable
fallbacks for API keys or provider URLs. Zarlcode supplies its database-backed
preference service; protected credentials require an explicitly unlocked vault. The
registry remains fallible, and `BuildWithConfig` rejects a missing required key with
`llm.ErrInvalidAPIKey`.

`WithStore` adds user-defined providers from your storage;
`WithProviderDefinitions` replaces the builtin seed set. Local backends
(llamacpp, ollama) declare no key requirement.

If you find yourself writing a name→constructor switch outside this
package, the registry already does it.

### Gemini 4 and Claude Fable 5.2

The native adapters support streaming, tool calls and multi-turn replay. Preserve
`ContinuationItems` with the assistant message when returning tool results:
displayed reasoning text cannot replace signed provider data.

| Model ID | Context (tokens) | Thinking levels (default in bold) | USD per million tokens: fresh input / output / cache read |
| --- | ---: | --- | --- |
| `gemini-4-carbon` | 1,048,576 | low, **medium**, high | $4 / $20 / $0.20 |
| `gemini-4-neon` | 1,048,576 | low, medium, **high**, xhigh | $3 / $15 / $0.15 |
| `gemini-4-hydrogen` | 1,048,576 | low, medium, **high**, xhigh | $1.50 / $7.50 / $0.075 |
| `claude-fable-5-2` | 1,000,000 | adaptive effort: low, medium, **high**, xhigh, max | $8 / $40 / $0.20 |

**Gemini:** [Google's limits](https://ai.google.dev/gemini-api/docs/thinking)
share one budget between input and output. Leave room for the reply when setting
`MaxTokens`. A single streaming request can generate up to 65,536 tokens.
Non-streaming requests have the same limit except on Carbon (32,768). Background
long decode is not part of this adapter. Set `Options["thinking_level"]` rather
than a numeric budget. Vertex uses the same level validation, but availability
depends on the project and region.

**Fable:** The [Claude API](https://platform.claude.com/docs/en/about-claude/models/overview)
allows up to 128,000 output tokens. Thinking is always adaptive; use
`Options["reasoning_effort"]` to [adjust effort](https://platform.claude.com/docs/en/build-with-claude/effort),
not a token budget. The [Claude Code](https://code.claude.com/docs/en/model-config)
OAuth route uses the CLI's access and context settings.

`ProviderRegistry.EstimateCost` uses standard paid text rates for the direct APIs,
not a billing quote. [Gemini Developer API](https://ai.google.dev/gemini-api/docs/pricing)
cache reads are implicit on these models. [Anthropic](https://platform.claude.com/docs/en/about-claude/pricing)
charges $10 per million five-minute writes and $16 per million one-hour writes for
Fable 5.2. Writes without a reported lifetime leave the estimate incomplete.
These API prices do not apply to Vertex or Claude Code subscriptions.

### LiteLLM routing

For the built-in `litellm` backend, set `backends.BuildConfig.BaseURL` to the
trusted gateway root, including any proxy prefix but not `/v1` or `/v1beta`.
Set `Model` to the gateway alias. An explicit `Protocol` takes precedence over
the saved protocol for that exact alias. With neither, the backend uses Chat
Completions. An unset `CachePolicy` inherits the alias policy.

For the application settings rather than the Go API, see
[Connect a LiteLLM gateway](/zarlmono/zarlcode-providers/#connect-a-litellm-gateway).

## Chat-template adapters

Models disagree about the wire format: where the system prompt
lives, how tool calls are framed, which thinking tag applies.
`zkit/ai/llm/templates` normalises this at the boundary so the
runner stays agnostic — adapters for the major local model families'
envelopes and a passthrough for managed APIs that handle templating
server-side. Wire one with `runner.WithTemplate`.

## Provider-side recovery

Failure handling lives where the failure happens:

- **Rate limits** retry inside the adapters with exponential backoff
  and Retry-After honoured — invisible to the runner, which matters
  when a parent task fans out sub-agents that all hit the same
  backend at once.
- **Server-side tool-JSON rejection** (llama.cpp validates tool-call
  arguments before the runner ever sees them) is recovered in the
  runner with a corrective message — see
  [Runner](/zarlmono/runner/#what-makes-it-survive-real-models).
- **Conformance** is enforced by `zkit/ai/llm/providertest`, a
  shared test suite every adapter runs, so "streams content",
  "accumulates tool-call fragments", and "honours ctx cancellation"
  mean the same thing across providers.

## Conformance testing

`zkit/ai/llm/providertest` supplies shared scenarios and canonical assertions for full laziness, successful EOF and terminal errors, cancellation before and during iteration, downstream early stop, usage/finish metadata, and tool-call fragment accumulation. Each adapter runs the scenarios relevant to its wire protocol; provider-local tests cover transport-specific retry, parsing, and cleanup details. Adding an adapter means selecting the shared scenarios deliberately rather than inventing incompatible streaming semantics.


## Observations, interruption, and accounting

Provider usage is now treated as evidence with an explicit presence state rather than assuming
that a missing usage field means zero. OpenAI, Anthropic, Google, and Codex paths preserve
reported usage when a stream is interrupted, cancelled, or fails after partial output. The
runner and zarlcode record the observation separately from settlement, so a failed request is
not silently presented as a successful completion or charged twice during replay.

Provider observations include finish state, usage, reasoning-token presence, cache activity,
pricing inputs, and protocol details. They are available to the session timeline and durable
transcript for review. Headless, child, auxiliary, and compaction inference each retain their
own evidence and attribution while contributing to aggregate accounting without double-counting
nested work.

## Routing, protocols, and rate cards

Model targets now carry explicit capability, context-window, protocol, cache-policy, and rate
card facts. zarlcode exposes these through the provider and route editors, while zkit callers
can prepare an exact target before dispatch. A saved route is restored with its session rather
than inherited accidentally from an unrelated provider or workspace.

For LiteLLM and other compatible gateways, an explicit protocol and cache policy take
precedence over saved alias defaults. Rate-card estimates remain estimates for paid direct APIs;
they are not billing quotes and do not apply automatically to subscriptions or provider-specific
billing arrangements.

When integrating zkit directly, treat provider observations and accounting records as part of
the runtime contract: preserve them through adapters, forward terminal errors and cancellation,
and distinguish reported zero from unavailable usage. Upgrade the matching zkit and zarlcode
versions together when using the workspace application.