> Design record. The user subsequently authorized a standalone build in `~/src/zarlplayer`, not in the monorepo. See [current implementation status](IMPLEMENTATION.md). Live authentication/testing still requires an explicit user action.

# Personal Player — decisions and acceptance gates

**Revision:** 0.4 — reference stack confirmed by the user  
**Status:** design proposal; no application implementation or live authentication authorized

## Document set
- [PRD](PRD.md)
- [Top-level architecture](ARCHITECTURE.md)
- [UI/UX](UI_UX.md)
- [Authentication](AUTHENTICATION.md)
- [Reference-stack evidence](REFERENCE_STACK.md)
- [Playback-engine research](ENGINE_REVIEW.md)

These are consolidated design artifacts under `.zarlcode/plans/`. Canonical application directory and name are not selected. Earlier sketches and requests for a different TUI major are superseded by the decisions below.

## 1. Confirmed requirements
1. Build a **new personal player**, not a spotify_player port, clone or feature-parity remake.
2. Use **zarlcode's newer `charm.land` v2 + Ultraviolet stack**, together with the actual zarlmono shared kit. The user explicitly clarified this; there is no unresolved v3 requirement.
3. Foreground-owned integrated local audio. Another Spotify app must not be required to initiate ordinary playback. The TUI must remain running; quit/fatal UI failure stops owned audio. No detached daemon.
4. Preserve valued information density and the refined keyboard workflow.
5. Header: `ARTWORK | SONG DETAILS | SPECTRUM`, horizontally adjacent, then one full-width progress bar below all three. Browsing content beneath it.
6. F4 is a separate centered-artwork experience.
7. Local SQLite/image cache, existing data remains usable during **automatic** refresh, fewer actual API calls for weekly playlists. Not manual-only freshness.
8. Playback basics first. MilkDrop/projectM and a generalized extension framework are deferred.
9. Discuss/review the product and architecture before building.

## 2. Agreed TUI baseline — G1 satisfied at design level
The inspected local reference is `~/src/zarlmono/zarlcode` (not the nonexistent `~/src/zarlcode`), monorepo main at inspected HEAD `a3893f7`:

| Component | Reference declaration |
|---|---|
| Bubble Tea | `charm.land/bubbletea/v2 v2.0.9` |
| Lip Gloss | `charm.land/lipgloss/v2 v2.0.6` |
| Ultraviolet | `v0.0.0-20260812204455-68fa937c71be` |
| ANSI | `github.com/charmbracelet/x/ansi v0.11.8` |
| zkit | declared `v0.22.0`, local `./zkit` selected by go.work |
| Go | `1.27.0`, workspace toolchain `go1.27.0` |

Use this source-grounded API/rendering lineage rather than old v1 examples or fabricated v3 paths. These are initial reference pins, not a ban on later deliberate, tested compatible updates. No dependency installation, resolved-module check or build has occurred. Source inspection and the user's major/stack choice are complete; executable integration belongs to later implementation verification.

## 3. Recommended defaults — all still awaiting approval or adjustment
| ID | Proposal | Status |
|---|---|---|
| D01 | Restore last location and last-track metadata paused; no autoplay/output claim on launch | Proposed user-facing choice |
| D02 | Enter/l opens containers; selecting a track plays immediately in context. Explicit queued additions survive context replacement and play after the selected current track | Proposed user-facing choice |
| D03 | SQLite + image files + bounded in-process caches; omit Valkey initially | Engineering recommendation; not an approved exclusion |
| D04 | Dense compact library overview + focused detail/search/queue pages; `/` local filter and `s` explicit-submit remote search | Proposed user-facing choice |
| D05 | F4 cover-first, actual artwork centered above a quiet metadata/progress footer; restore prior focus/scroll | Proposed composition; centered F4 itself is confirmed |
| D06 | Local PulseAudio/PipeWire output controls first; `d` selects local output. Remote Spotify-device control deferred | Proposed scope + engine feasibility |
| D07 | Explicit weekly classification; known update-window scheduling, otherwise proposed once/day version checks for active/pinned weekly lists. Full items only when changed/missing | Policy proposal; metadata checks are not free |
| D08 | Reuse the inspected encrypted passphrase vault with deliberate unlock UX, or choose an explicit OS-keyring adapter. No plaintext fallback. Quit retains approved credentials/cache; explicit logout removes secrets and account-private references | Security/UX proposal; store and logout choices need review |

D07 does not claim weekly playlists change daily. It proposes cheap fallback revalidation when the update schedule is unknown; a strict weekly window is another deliberate freshness tradeoff. D08 does not claim zkit already provides an OS keyring—it provides a passphrase vault.

Keep supported existing key meanings, especially `f` acting on the **playing** track and `a` on the **selected** item. Do not silently retarget them. Features do not enter MVP merely because an old shortcut existed.

## 4. Remaining technical gates
### G2 — embedded playback and auth proof
Candidate go-librespot `bd3fa7407eb1ab595295446e1be50cb9663e69cb` offers low-level sessions/player controls, not a complete embedded context/queue player. A separately authorized spike must prove local initiation without another app, account binding, credential persistence/reuse, actual audio, controls and owned shutdown. Engine-specific pairing is not a universal official Web API grant. No live login is authorized merely by accepting this design.

### G3 — licensing, native dependencies and spectrum
The inspected shared repository is MIT; the candidate engine is GPLv3 and has native codec/CGO requirements. Review combined-work distribution obligations and packaging. No automatic monorepo-wide license change is implied. Validate the local audio backend and real PCM seam; no hidden helper daemon or fabricated spectrum. Basic playback comes before spectrum polish.

### G4 — product/UX sign-off
Review the MVP, wireframes and **D01–D08**. Main listening choices: paused startup; track/context/explicit-queue semantics; everyday/F4 composition; local output versus remote-device scope. Also review weekly-check cadence and credential unlock/logout privacy.

## 5. Falsifiable acceptance matrix for the later build
| Scenario | Expected result |
|---|---|
| Fresh weekly cache:20 opens +3 restarts |0 playlist metadata/items dispatches; auth/audio traffic counted separately |
| Due unchanged version, concurrent viewers |1 coalesced supported version check,0 item pages |
| Changed version with P missing pages |Only required pages; reuse embedded data; validate the generation. Normally2 metadata checks +P pages for multipart non-version-bound responses, not redundant first-page downloads |
| Mid-fetch mutation/truncation/unavailable entries |No partial publication; preserve source positions/duplicates and old complete data; bounded rescheduling |
| Failure after observing a new version |Retry compares against active complete version, not observed-but-unpublished version |
| Refresh while listening |Browsing updates atomically; active queue/context does not silently reorder |
| Long/seconds/HTTP-date Retry-After and restart |0 early dispatch; never shorten server delay with a convenience clamp |
| Missing deadline/repeated5xx |Bounded shared admission/backoff; no view-owned retry, reauth or identity rotation |
| One waiter leaves shared work |Other consumers still receive the result; cancel only when unowned |
| Queue overload |Strict caps; no unslotted priority bypass or silent loss of distinct mutations |
| Account switch with late results |No cross-account publication/credentials |
| Progress animation |Local engine events/position,0 Web API requests solely for frames |
| Play without another Spotify client |Real local audio from the foreground app, no daemon/transfer prerequisite |
| Rapid commands and old events |Only current playback generation affects state |
| Auth denial/invalid state/timeout/cancel |Strict validation, bounded owned listener/polling, no secrets logged |
| Refresh concurrency/rotation/revocation |Single-flight renewal and deliberate reauth only when warranted |
| Locked/unavailable secret store |Explicit safe state, no plaintext downgrade |
| Header/F4/Unicode/tiny/resize |Correct actual visible layout/pixels, progress beneath all three regions, clean focus/graphics |
| Image/PCM overload |Input/audio remain responsive; bounded work/drop/fallback |
| Quit/fatal UI error while work is blocked |Audio stops; workers/session/DB/terminal close; no detached playback |
| Second instance |Clear refusal/report, no doubled scheduler/audio owner |

Performance budgets in the PRD are proposals to benchmark, not measured claims.

## 6. Authorization and verification
Authorized now: documentation, source review and design discussion. Not yet authorized: app scaffolding, dependency changes/installations, live sign-in/API testing, client-ID changes, stopping the active player or deploying unfinished patches.

Verification to date: source/config/official-document reads, focused subagent reviews, parent review and successful read-only Bash inspection of the actual reference. No new-player executable test/build/auth ran. Earlier Rust artwork/cache/throttling changes remain staged and undeployed; they are unrelated to this new product's implementation.

Next: approve/adapt D01–D08 and scope a G2/G3 feasibility spike, then separately authorize implementation. G1 no longer needs clarification or workspace access.
