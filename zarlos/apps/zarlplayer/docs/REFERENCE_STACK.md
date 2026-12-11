> Design record. The user subsequently authorized a standalone build in `~/src/zarlplayer`, not in the monorepo. See [current implementation status](IMPLEMENTATION.md). Live authentication/testing still requires an explicit user action.

# Reference stack and shared-kit inspection

**Revision:** 0.2 — user confirmed this stack  
**Evidence:** read-only local Bash inspection of `~/src/zarlmono`, branch main, HEAD `a3893f7`; `go.work` was modified and preserved. No Go commands/builds/tests, installations, credential-file reads or source changes.

## 1. Decision and verified declarations
The user explicitly confirmed: **use `charm.land` v2 with the new Ultraviolet stack, like zarlcode**. This resolves the earlier v3 terminology. There is no remaining major-version or source-access blocker.

`~/src/zarlcode` does not exist; the inspected reference is `~/src/zarlmono/zarlcode`.

| Component | Reference declaration |
|---|---|
| App module | `github.com/zarldev/zarlmono/zarlcode` |
| Go | `1.27.0`; workspace `toolchain go1.27.0` |
| Bubble Tea | `charm.land/bubbletea/v2 v2.0.9` |
| Lip Gloss | `charm.land/lipgloss/v2 v2.0.6` |
| Ultraviolet | `v0.0.0-20260812204455-68fa937c71be` |
| ANSI | `github.com/charmbracelet/x/ansi v0.11.8` |
| zkit | declared `v0.22.0`, local `./zkit` selected by go.work |
| Bubbles | root module declares `charm.land/bubbles/v2 v2.1.0` indirectly; not a direct zarlcode requirement |
| SQLite / migrations | zkit declares `modernc.org/sqlite v1.59.0`, `goose/v3 v3.28.0` |
| Root license | MIT |

All listed workspace module manifests were checked. Actual UI imports use `/v2`, `tea.KeyPressMsg`, `View() tea.View` and Ultraviolet screen buffers. This is not the old v1 string-view API. No v3 TUI requirement or replacement appeared in the inspected manifests.

These are declared/source-observed reference pins, not a resolved build graph, runtime provenance or a claim that each is the newest public release. At authorized implementation, resolve/pin a coherent compatible set with the shared workspace. Do not independently upgrade transitive rendering components or invent a v3 migration.

## 2. Reuse map
| Source | Verified responsibility | Proposed boundary |
|---|---|---|
| `zkit/tui/theme` | JSON semantic palette and ANSI color helpers | Reuse theme vocabulary/loader; not a complete layout/widget framework |
| `zkit/zapp` | app lifecycle, signals, panic handling, named/context-aware closers, reverse cleanup and timeout options | Reuse root ownership; configure app-specific deadlines and engine completion |
| `zkit/cache` | generic reader/writer/cache interfaces; memory/file/Redis adapters | Reuse where useful; does not require Valkey or provide all durable freshness semantics |
| `zkit/vault` | Argon2id passphrase-derived master key, AES-256 AEAD, explicit directory/passphrase callback | Candidate encrypted credentials with an owned unlock surface; **not an OS keyring** |
| `zkit/oauth` | Codex/Claude dispatcher and provider flows bound to prefs/vault | Not generic Spotify auth; reuse reviewed contracts/patterns rather than foreign provider URLs/types |
| `zkit/oauth/codex/callback.go` | context-bounded loopback callback, expected-state handling, exchange/persistence, bounded shutdown | Concrete ownership/security reference; Spotify adapter still required |
| `zkit/db/store.go` | modernc SQLite, WAL, one writer + bounded readers, permissions, goose migrations | Infrastructure reference only; hardcodes zarlcode defaults/schema, so not a drop-in music repository |
| `zarlcode/tui/vault_unlock.go` | message-driven masked passphrase/setup confirmation | App-local UI reference; no second concurrent stdin reader/program |
| `zarlcode/tui/terminal_graphics.go` | immutable frame handoff, serialized image output after text, synchronized updates, replay on erase/scroll, alternate-screen cleanup | Directly relevant Ghostty reuse/extraction candidate; app-local today |
| `zarlcode/tui/file_viewer.go` | centered Kitty PNG placements/chunking and fallback | Validate actual cell geometry; current approximate2:1 ratio is not an already-proven player layout |

## 3. Consequences
- G1 source/reference selection is satisfied at design level; executable integration remains future work.
- Reuse shared infrastructure, not zarlcode's product shell, agent-specific database or provider auth wholesale.
- Credential-store choice remains D08: shared encrypted passphrase vault versus an explicit OS-keyring adapter not evidenced in inspected code. Do not imply that keyring support is already supplied.
- Authenticated ciphertext in a dedicated credential store differs from plaintext secrets in ordinary music tables. Namespace/account/purpose binding needs review.
- MIT shared code plus a GPLv3 engine needs a combined-work/distribution review; neither automatic incompatibility nor an automatic whole-monorepo license change should be claimed.
- Existing graphics transport reduces uncertainty, but source inspection is not a new-player visual/performance test.

## 4. Inspected sources
`zarlcode/go.mod`, root `go.mod`/`go.work`, all listed module manifests, `zkit/go.mod`, root `LICENSE`; selected relevant ranges of `zkit/tui/theme/theme.go`, `cache/{doc,cache}.go`, `db/store.go`, `oauth/{doc,login}.go`, `oauth/codex/callback.go`, `vault/vault.go`, `zapp/{doc,zapp}.go`; `zarlcode/tui/{vault_unlock,model,draw,terminal_graphics,file_viewer}.go`; source import searches. No user secret files were read.
