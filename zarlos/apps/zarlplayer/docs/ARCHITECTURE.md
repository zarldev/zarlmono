> Design record. The user subsequently authorized a standalone build in `~/src/zarlplayer`, not in the monorepo. See [current implementation status](IMPLEMENTATION.md). Live authentication/testing still requires an explicit user action.

# ARCHITECTURE — Personal Music Player

**Revision:** 0.4 — Charm v2 + Ultraviolet confirmed  
**Status:** design-only; no app implementation or live authentication authorized  
**Related:** [PRD](PRD.md) · [UI/UX](UI_UX.md) · [Auth](AUTHENTICATION.md) · [Decisions](DECISIONS.md) · [Reference stack](REFERENCE_STACK.md) · [Engine review](ENGINE_REVIEW.md)

## 1. Product and architecture intent
A new player tailored to the user, not a port or feature-parity remake. It owns local audio in one foreground TUI lifecycle. Another Spotify app must not be required to initiate ordinary playback; quitting/fatal UI failure stops owned audio. No detached daemon.

The agreed header is `ARTWORK | SONG DETAILS | SPECTRUM` with full-width progress below all three; F4 is separate centered artwork. Preserve keyboard workflow and density, keep cached data visible during automatic refresh, and reduce actual requests. MilkDrop/projectM and a general plugin framework are deferred.

## 2. Agreed reference stack — G1 satisfied
**User confirmed the newer `charm.land` v2 + Ultraviolet stack used by zarlcode.** There is no remaining v3 requirement or source-access blocker.

Inspected reference: `/home/bruno/src/zarlmono/zarlcode`, monorepo main at `a3893f7`; `go.work` modifications were preserved. `~/src/zarlcode` does not exist.

| Component | Inspected declaration |
|---|---|
| Bubble Tea | `charm.land/bubbletea/v2 v2.0.9` |
| Lip Gloss | `charm.land/lipgloss/v2 v2.0.6` |
| Ultraviolet | `v0.0.0-20260812204455-68fa937c71be` |
| ANSI | `github.com/charmbracelet/x/ansi v0.11.8` |
| zkit | app declares `v0.22.0`, workspace selects local `./zkit` |
| Go | `1.27.0`, workspace toolchain `go1.27.0` |
| SQLite / migrations | zkit declares `modernc.org/sqlite v1.59.0`, `goose/v3 v3.28.0` |
| Root license | MIT |

Actual imports use `View() tea.View`, `tea.KeyPressMsg` and Ultraviolet screen buffers. Use this lineage, not old v1 examples or fabricated v3 module paths. The table is source evidence and an initial compatibility reference, not a runtime/resolved-build claim or a claim that every pin is the latest public release. Resolve/pin deliberate compatible updates with the shared workspace during authorized implementation.

## 3. Concrete reuse map
- **`zkit/tui/theme`:** JSON-driven semantic color/ANSI helpers. Reuse palette/loader; not a whole shared widget/layout system.
- **`zkit/zapp`:** root lifecycle, signals, panic boundary, named/context-aware closers, reverse cleanup and timeout options. Configure player-specific deadlines; default30s is not the proposed normal shutdown target.
- **`zkit/cache`:** small interfaces and memory/file/Redis adapters. A Redis adapter does not require Valkey or solve durable stale-while-refresh semantics.
- **`zkit/vault`:** Argon2id passphrase-derived key and AES-256 AEAD with explicit directory/passphrase source. Candidate encrypted credential store; not an OS keyring.
- **`zkit/oauth`:** Codex/Claude-specific flows. Reuse reviewed callback/ownership patterns, not foreign provider URLs/scopes/account formats.
- **`zkit/db`:** modernc/WAL/one-writer/bounded-reader/permissions/goose pattern. Do not use unchanged as the player repository: default paths and migrations are zarlcode-specific.
- **`zarlcode/tui/terminal_graphics.go`:** app-local serialized Kitty/Ghostty transport, immutable frame handoff, graphics after text, synchronized updates, replay on erase/scroll, cleanup on exit. Reuse/extract deliberately with regression tests.
- **`file_viewer.go`:** centered PNG placement/chunking/fallback reference; validate actual cell metrics rather than assume its approximate2:1 geometry is sufficient.
- **`vault_unlock.go`:** app-local masked message-driven unlock reference, not a second concurrent terminal reader.

See [inspection evidence](REFERENCE_STACK.md). Shared-kit reuse does not mean importing zarlcode's application shell, database schema or product behavior wholesale.

## 4. System shape and proposed boundaries
```text
Terminal events/replies
          |
Charm v2 + Ultraviolet UI/shared theme <── immutable messages/snapshots
(sole terminal I/O owner)                              ^
          | intents                                   |
Application use cases + account/session generations
          |
   ┌──────┴────────────┬──────────────────────┐
Playback controller   Library repository    Artwork service
   |                   |                     |
Engine adapter        SQLite snapshots      Image files + LRU
   |                   ^                     ^
Owned local engine    Refresh coordinator ────┘
   |                   |
PulseAudio/PipeWire    Bounded metadata scheduler
   |                   |
Audio output          Spotify data adapter
   └─ nonblocking PCM tap → spectrum worker → UI snapshot

Credential broker + encrypted vault/approved store
zapp/root context owns workers, engine, DB and terminal shutdown
```

Rendering performs no I/O. Workers never directly mutate UI state. Results carry account/request/view/playback generation identities where relevant. Late results cannot overwrite a new account, query or track.

Conceptual application packages (not existing files or permission to scaffold):
- `internal/app`: composition, instance lock, configuration and lifecycle.
- `internal/ui`: pages/focus/overlays/header/F4 and shared-theme/graphics integration.
- `internal/music`: domain IDs/snapshots, no terminal/network types.
- `internal/playback`: ordered commands, intended context/queue, acknowledgements and engine adapter.
- `internal/library`, `internal/storage`: local queries, player-owned schema/transactions and generation publication.
- `internal/refresh`, `internal/provider/spotify`: eligibility/coalescing/priorities, transport/paging/error mapping.
- `internal/auth`: setup, credential broker/store adapter and account binding.
- `internal/artwork`: fetch/validate/decode/cache/encode, no terminal ownership.

Extract shared seams only where justified; never migrate or reuse the user's zarlcode state database as a music database.

## 5. Playback controller and candidate engine
**Candidate only:** go-librespot at `bd3fa7407eb1ab595295446e1be50cb9663e69cb`. Source exposes reusable sessions, low-level controls and events, not a ready context/queue facade. Higher-level daemon orchestration is not a drop-in embedded single-process product. See [engine review](ENGINE_REVIEW.md).

The controller owns intended context/queue semantics; the engine owns actual audible state. Serialize commands and distinguish pending from acknowledged success. Commands cover load/play/pause/stop/next/previous/seek/volume/mute/queue/repeat/shuffle/output. Do not replay ambiguous non-idempotent commands automatically.

Use native events and a bounded local position ticker/query for progress, not Web API polling. Reject stale-generation events after rapid selection changes. A background library refresh may update display metadata but must not silently reorder active playback. D02 defines queue/context behavior.

Recommended first audio slice: direct PulseAudio output on the PipeWire desktop. Spectrum is a nonblocking consumer; the candidate has no public custom-output factory, so validate a small output seam or in-process pipe/sink path and its latency/flush behavior. No fake animation or helper daemon. Prove basic audio before visual polish.

Engine source is GPLv3 and includes native codec/CGO requirements; shared-kit root is MIT. Review combined distribution obligations and packaging. This is neither automatically incompatible nor an automatic monorepo-wide license change. Engine auth/account compatibility, actual local initiation and shutdown remain G2/G3 gates.

## 6. Durable cache and repository
SQLite is the browsing source for complete local data; network work refreshes it. Memory caches hold hot snapshots/encoded art, filesystem blobs hold bounded content-addressed images. D03 recommends no Valkey server initially. Use a per-data-directory instance lock to avoid duplicated playback/schedulers.

Logical records: accounts and non-secret credential bindings; playlists with active/previous generation and refresh policy; staging/complete generations with version/totals/validation; ordered entries preserving duplicates/unavailable positions; account/market/locale-scoped metadata as needed; private likes/follows/pins/queue/session state; refresh eligibility/errors; provider cooldown observations; image hashes/dimensions/bytes/account references; approved preferences.

Presence, freshness, eligibility, retention and identity are separate. Failure changes error/eligibility, not last-success freshness or the active generation. Becoming stale never deletes useful data. Protect active/pinned references during capacity eviction. Private playlist artwork can be personal data.

### Automatic snapshot refresh
1. Serve active complete local data immediately.
2. Fresh/ineligible resources make no immediate playlist dispatch. Persist deadlines across restart.
3. Coalesce a due account/resource version check; reuse valid embedded item pages.
4. Compare with the **active complete version**, not an observed-but-unpublished one. Unchanged version advances validation with zero item pages.
5. Stage changed/missing contents with supported pagination. Preserve positions/duplicates/unavailable items; playable count may differ from provider total.
6. Validate completeness and, when pages are not version-bound, recheck the version after paging. Mismatch/incomplete data causes bounded rescheduling, never partial publication or immediate endless retry.
7. Atomically switch the active pointer; keep a bounded previous generation and clean staging separately.
8. Re-resolve selection by entry/occurrence with a predictable fallback; leave the playing context order alone.

If version guarantees are unavailable, document/test the adapter fallback honestly. Metadata checks are still API calls.

## 7. Scheduling policy — proposals, not provider quota claims
- D07: explicit weekly classification; known update-window schedule, or proposed low-frequency version-check fallback for active/pinned weekly lists. No name-based guessing or per-open full fetch.
- Ordinary visible playlists: proposed15-minute validation; library/liked index30–60 minutes; mostly static metadata day-scale. Cached startup/lazy pages, not eager account sweeps.
- Remote search: explicit submit, optional short in-memory exact-query reuse, no persistent search history by default.
- Initially one active metadata request per authenticated Web API identity/service scope; bounded backlog and low-priority background work. Images use a separate small budget (initially four).
- One retry authority per operation. Coalescing includes account/client/query/page identity. A departing view detaches; shared work is canceled only when no owner remains.
-429 honors seconds/HTTP-date Retry-After as a lower bound plus nonnegative jitter. Missing/invalid header gets conservative bounded backoff. No reauth/client-ID switch or independent loop per view.
- Strict concurrency caps even for high priority. Preserve ordered mutations; no ambiguous replay or silent 'newest wins' loss of distinct actions.
- Explicit connect/request/whole-operation deadlines and measured background budgets.

Metadata throttling must not unnecessarily stop healthy native audio. Force refresh bypasses local freshness, never provider cooldown. Use monotonic time while running and persist server/wall-clock observations; never shorten a long Retry-After via a convenient clamp. On clock anomalies, conservatively delay/pause background work with diagnostics.

## 8. Terminal/image ownership
Use the zarlcode serialized output pattern: publish immutable graphics frames and append images after text through the owned writer. Replay after erase/scroll; clear on view/alternate-screen exit. No worker writes stdout or inserts graphics into styled text blindly.

Fetch/validate/decode/encode outside the render loop. Keys include image hash, protocol, pixel geometry and cell metrics. Compact artwork reserves its column; F4 centers actual encoded extent. Explicit invalidation on resize/track/view changes; bounded decoded dimensions and safe corrupt/unsupported fallback. Any terminal capability query is bounded and routed through the one input owner.

## 9. Authentication and credentials
See [Auth](AUTHENTICATION.md). Model playback-ready and library-ready separately. One setup experience may require distinct grants; do not promise a universal token before proving compatibility. No default ncspot fallback or rotating client identities.

D08 selects shared encrypted passphrase vault versus an explicit OS-keyring adapter. The inspected kit does not supply an evidenced OS keyring or generic Spotify OAuth. Secrets may be authenticated ciphertext in a purpose-specific store, never plaintext in ordinary music tables/logs. Use a TUI-owned unlock surface, not a competing terminal prompt. Audit/redact dependency logs too.

Trusted stored account identity can allow cached browsing without profile reads every launch. New/unknown/mismatched identity cannot inherit another user's cache. Quit differs from logout; no automatic import of another application's credentials.

## 10. Lifecycle and observability
Use zkit/zapp root ownership. Startup: instance lock → safe logging/config/DB → account-bound local view → owned auth/engine/services → UI. D01 proposes paused launch.

Shutdown: reject commands → stop audio promptly while draining engine events → cancel/join workers/session/engine → bounded writes/rollback → graphics cleanup/terminal restoration → close DB/lock/logs. Register reverse-order closers accordingly. Fire-and-forget upstream Close needs observable adapter completion. Fatal UI failure follows the same stop-audio path. SIGKILL cannot run terminal cleanup, but no independent player should survive because none exists.

Count dispatches separately from UI intents: memory/SQLite/image hits, coalescing, version checks/pages, retries/cooldowns, bytes, queue depth, key latency and audio/visual drops. Redact all tokens/codes/session material/search text. No API requests merely to paint progress or open fresh local content.

## 11. Validation and remaining gates
- **G1 satisfied at design level:** actual reference inspected and user chose Charm v2 + Ultraviolet. Future resolved-dependency/build validation is still required.
- **G2:** separately authorized embedded-engine/auth/account spike proving real local initiation, controls, queue feasibility and shutdown.
- **G3:** license/native decoder/output/PCM/distribution review.
- **G4:** approval/adaptation of MVP, D01–D08 and UX wireframes.

Later tests: domain/control/focus, SQLite transactions/identity/crash recovery, fake-clock request counts/cooldown, Ghostty/PTTY actual pixels/input/resize/quit, and explicitly authorized live auth/audio smoke tests. No new application build/test/auth has run in this design phase.

RIFF v14 is useful cache/coalescing research, not a blueprint: singleton and paginated stale behavior differ, memory lacks TTL and overflow can run unslotted. Source: https://github.com/Diegovsky/riff/tree/v14/crates/riff-api/src. The full acceptance matrix is in [Decisions](DECISIONS.md).
