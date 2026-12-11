> Design record. The user subsequently authorized a standalone build in `~/src/zarlplayer`, not in the monorepo. See [current implementation status](IMPLEMENTATION.md). Live authentication/testing still requires an explicit user action.

# PRD — Personal Music Player

**Revision:** 0.4 — agreed Charm v2 + Ultraviolet baseline  
**Status:** design review; not application-build authorization  
**Working name / target application directory:** undecided  
**Related:** [Architecture](ARCHITECTURE.md) · [UI/UX](UI_UX.md) · [Authentication](AUTHENTICATION.md) · [Decisions](DECISIONS.md) · [Reference stack](REFERENCE_STACK.md)

## 1. Product
A new personal, keyboard-first Spotify player tailored to Bruno, not a port, clone or feature-parity remake of spotify_player. Preserve the expressly valued information density and refined keyboard workflow. Existing players are references for lessons, not requirements for this application's screens, features, internals or authentication.

Finding music, starting playback and managing what plays next must remain usable when background updates fail. Already-fetched weekly playlists should not be downloaded repeatedly because the user opens them or restarts the app.

## 2. Confirmed requirements
| ID | Requirement |
|---|---|
| C01 | Complete product/architecture/UX discussion before building. |
| C02 | Go, the actual zarlmono shared kit, and **zarlcode's newer `charm.land` v2 + Ultraviolet stack**. The user explicitly clarified this; no v3 migration or major-version clarification remains. |
| C03 | Integrated local audio owned by the foreground TUI; no other Spotify app required to initiate ordinary playback. |
| C04 | TUI remains running for playback. Quit/fatal UI failure stops owned audio; no detached daemon. |
| C05 | Preserve useful information density and the established keyboard workflow. |
| C06 | Header top row is **ARTWORK | SONG DETAILS | SPECTRUM**; one **full-width progress bar beneath all three**; browsing content below. |
| C07 | F4 separate centered artwork: actual rendered image, preserved aspect ratio and clean return to browsing. |
| C08 | SQLite and cached images; old playlist data stays visible during **automatic** refresh and transient failures, not manual-only freshness. |
| C09 | Reduce actual API calls. Fresh cached weekly playlists are not refetched on repeated opens/restarts. |
| C10 | Playback basics first. MilkDrop/projectM is a future extension. |

Inspected reference declarations: Bubble Tea v2.0.9, Lip Gloss v2.0.6, Ultraviolet `68fa937c71be`, zkit declared v0.22.0/local workspace, Go1.27.0. These are initial source-grounded compatibility references, not claims of latest public versions or completed build verification. Deliberate compatible updates can be evaluated during authorized implementation.

Valkey was suggested but not selected; omitting an extra server initially remains a recommendation.

## 3. Goals and non-goals
Goals: usable local browsing without API success; truthful native playback state; quiet automatic refresh; separate auth/library/audio/connectivity states; artwork/spectrum that never block input/audio; measurable reliability and request counts.

Not initial scope: feature/screen parity, rewriting Spotify protocols/DRM, quota bypass/client-ID rotation, offline audio downloads, a daemon/cloud sync, MilkDrop/projectM/plugin framework, lyrics providers, recommendations and advanced playlist editing. Do not migrate the entire shared kit or reuse zarlcode's application database just for this app.

## 4. Proposed MVP — awaiting review
1. **Setup:** deliberate sign-in/reauthorization, encrypted credentials, canonical account binding and separate playback/library capabilities.
2. **Local playback:** play/pause, next/previous, seek, volume/mute, shuffle/repeat, track-ended progression, output/auth/network error recovery and clean quit.
3. **Library:** playlists with explicit weekly pins, albums/artists/liked tracks and readable detail lists, subject to real provider permissions. Old data remains during refresh.
4. **Finding music:** zero-network local filter and explicit-submit remote search; no default request per keystroke.
5. **Queue:** distinguish context remainder from explicit additions; play next/append/remove explicit entries/play now without silent clearing.
6. **Presentation:** agreed header, real-audio spectrum, compact artwork, F4, responsive layouts and safe fallbacks. Build basic playback first; spectrum is a consumer, not an audio-readiness prerequisite.
7. **Actions/help:** clear-target like/unlike and selected-item actions; contextual help and quiet diagnostics.

Deferred unless the user changes scope: remote Spotify-device control, playlist create/edit/reorder, Browse/recommendation expansion, lyrics, crossfade tuning, rich notifications and graphical settings. Media keys/MPRIS are a follow-on candidate, not required to prove the first audio slice. Old shortcuts do not force unsupported screens into MVP.

## 5. Proposed defaults D01–D08
All remain proposals, not inferred approvals. See [Decisions](DECISIONS.md).
- **D01:** restore last screen/selection and last-track metadata paused; no autoplay/output claim.
- **D02:** Enter/l opens containers; selected track plays immediately in context. New context replaces old remainder but retains explicit queued additions.
- **D03:** SQLite + local images + bounded in-process caches; no Valkey initially.
- **D04:** dense overview/focused pages; `/` local filter, `s` explicit-submit Spotify search.
- **D05:** cover-first F4 centered above a quiet metadata/progress footer; restore previous focus/scroll.
- **D06:** local PipeWire/PulseAudio controls first; `d` local output; remote Spotify-device controls later.
- **D07:** explicit weekly classification and known update-window scheduling, or proposed low-frequency version checks for active/pinned weekly lists (once/day if schedule unknown); full items only on change/miss.
- **D08:** shared encrypted passphrase vault with deliberate unlock UX, or an explicit OS-keyring adapter. No plaintext fallback. Quit retains approved data; logout removes secrets/private references under the reviewed policy.

## 6. Principal journeys
**Launch:** restore safe account-bound local data and approved credentials without eager full-library fetch or unexplained browser prompts. Unknown/mismatched identity never inherits another account's cache. Paused under D01.

**Open weekly playlist:** show the active complete local generation; fresh means0 playlist metadata/items calls. Navigation/restart do not reset freshness. Due updates are automatic/coalesced/cooldown-aware.

**Update:** keep the previous generation during validation/paging; publish only a complete consistent replacement. Preserve selected entry where possible; do not reorder the active playback context.

**Listen/queue:** selecting a track has one defined effect. Explicit additions are visible separately from context remainder. Native engine state/local position drives progress, not Web API polling.

**Service failure:** retain cached contents; distinguish quota, permission, auth, output and network errors. No endless spinner, blank screen, repeated retry toasts or promise that logging in again fixes429s.

**Uncached content:** bounded responsive fetch; honest no-local-copy/unavailable state. Metadata caching is not offline audio and does not guarantee every track remains playable.

**Artwork/resize:** reserved geometry avoids jumps; F4 centers actual pixels. Corrupt/missing art, unsupported graphics, long Unicode labels and tiny windows have deliberate fallback behavior.

**Quit:** stop owned audio promptly, cancel/join workers, close storage and restore terminal. No invisible player remains.

## 7. Acceptance criteria
| ID | Expected result |
|---|---|
| A01 |20 opens +3 restarts of fresh weekly cache:0 playlist metadata/items dispatches; auth/audio separately counted |
| A02 | Due unchanged version with concurrent viewers:1 coalesced supported check,0 item pages |
| A03 | Changed version staged/validated before atomic publication; partial failure keeps old complete data |
| A04 | Reads coalesce;429 blocks early dispatch/identity switching; long Retry-After survives restart without shortening |
| A05 | Automatic refresh resumes when eligible; force refresh never overrides provider cooldown |
| A06 | Account changes/late callbacks do not cross-publish data or credentials |
| A07 | Actual local audio/controls without another Spotify client; agreed queue semantics |
| A08 | Input/audio stay responsive during network/images/spectrum work |
| A09 | Actual header/F4 output/pixels, Unicode/focus/resize/cleanup tested in PTY/Ghostty, not rectangles alone |
| A10 | Quit/fatal UI error/handled termination leave no owned audio/worker/process; SIGKILL cannot run cleanup but no detached player exists |
| A11 | Credential expiry/revocation prompts deliberate reauth; network/403/429 do not blindly discard credentials or launch browser loops |

Proposed, unmeasured budgets on a defined target desktop/dataset: usable cached view ≤1s cold/250ms warm after necessary user authorization/unlock; key feedback p95≤50ms; local control feedback≤100ms excluding network/audio startup; ordinary shutdown≤2s. Validate before acceptance, without trading audio correctness for visuals.

## 8. Delivery order after separate authorization
1. Review G2/G3 engine/auth/license/native constraints; G1 reference choice/source inspection is complete.
2. Authorize a minimal embedded audio/auth spike: local content initiation, audible playback, controls, safe credential reuse and quit. Fixture UI is not proof of a playable product.
3. Durable cache/scheduler with deterministic generation/request-count tests.
4. Approved library/search/queue workflows and header/F4/spectrum.
5. Live account/API access, performance, terminal/lifecycle and packaging validation before daily replacement.

## 9. Status
The actual reference was successfully inspected read-only and the user confirmed Charm v2 + Ultraviolet. Useful kit parts are verified; OAuth/database layers remain provider/application-specific, not universal drop-ins. Engine selection remains provisional with auth/account, orchestration, GPL/native dependency, PCM and shutdown gates. D01–D08 and product name/location need review. No new app code, dependency installation, build or live login has occurred for this design.
