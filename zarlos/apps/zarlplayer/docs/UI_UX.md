> Design record. The user subsequently authorized a standalone build in `~/src/zarlplayer`, not in the monorepo. See [current implementation status](IMPLEMENTATION.md). Live authentication/testing still requires an explicit user action.

# UI / UX — Personal Music Player

**Revision:** 0.3 — aligned with confirmed Charm v2 + Ultraviolet stack  
**Status:** experience proposal; recommended defaults still need review  
**Related:** [PRD](PRD.md) · [Architecture](ARCHITECTURE.md) · [Authentication](AUTHENTICATION.md) · [Decisions](DECISIONS.md) · [Reference stack](REFERENCE_STACK.md)

## 1. Settled product direction
This is a new personal player, not a clone or port. Preserve the information density and keyboard workflow the user liked. Foreground TUI owns local audio, no other Spotify app initiates ordinary playback, and quit stops audio. No daemon.

The following header/artwork composition is a historical proposal, not the current screen layout; see [README — Keyboard](../README.md#keyboard) for current controls. Normal header is **ARTWORK | SONG DETAILS | SPECTRUM**, horizontally adjacent, followed by one full-width progress bar **below all three**. Fullscreen centered artwork is separately proposed. Cached content stays usable during automatic refresh. MilkDrop/projectM is deferred; playback basics come first.

Use zarlcode's actual **`charm.land` v2 + Ultraviolet** rendering/input stack and appropriate shared-kit components. The user confirmed this after local inspection. No unresolved v3 requirement remains. D01–D08 below/in the decision document remain proposals, not implied approvals.

## 2. Experience principles
- Local content first; network work is background status, not a prerequisite for seeing saved music.
- One obvious focus target, consistent Back/Escape, no action on invisible selection.
- Selected-item and playing-track actions are distinct and labeled.
- Preparing is not playing; paused is not disconnected; refresh backoff is not an audio failure.
- Stable content: images/status/refresh do not move unrelated rows or clear useful data.
- Quiet aggregated feedback, not a toast per worker/retry.
- Input/audio take precedence over rendering and spectrum work.

## 3. Consistent normal header
```text
┌─────────────┬────────────────────────────────┬─────────────────────┐
│             │ Song title                     │                     │
│   ARTWORK   │ Artist · Album                 │      SPECTRUM       │
│             │ Playing · output · volume      │                     │
│             │ Shuffle / repeat / liked state │                     │
├─────────────┴────────────────────────────────┴─────────────────────┤
│ 01:24 ━━━━━━━━━━━━━━━━━━━●──────────────────────────────── 04:10   │
├───────────────────────────────────────────────────────────────────┤
│ Main browsing content                                             │
└───────────────────────────────────────────────────────────────────┘
```

Confirmed geometry; metadata fields/proportions remain proposed. Reserve artwork space before loading. Measure Unicode display width and truncate rather than wrap into the progress row. Header height remains stable within a size class. Idle/missing-art states retain deliberate structure. Paused/unavailable PCM is quiet/flat, never fabricated motion. Unknown duration is explicit and unsupported seeking disabled. Engine events/local position drive progress, not API calls per frame.

Responsive proposal (thresholds to validate):
- Roughly100+ columns: full three regions and dense lists.
-80–99: same order, reduced art/spectrum widths and lower-priority columns hidden.
-60–79: preserve three roles only while readable; otherwise collapse spectrum first without moving progress inside details.
- Too small: compact truthful now-playing/minimum-size feedback with core controls/quit available; no overflow, panic or blank screen.

Reuse shared theme semantics and zarlcode's actual Ultraviolet composition/serialized graphics patterns where appropriate. Its app-local widgets and approximate2:1 image-cell geometry are references to adapt/test, not already validated player components.

## 4. Proposed screen inventory
In this historical screen proposal, normal pages share the header and fullscreen artwork deliberately replaces browsing.

### Library overview — D04
A dense compact overview with explicit weekly pins and quick access to playlists/albums/artists/liked tracks. No requirement to copy the old pane arrangement.
```text
[consistent playback header]
┌ Library ──────────────────────────────────────────────────────────┐
│ Pinned weekly              Saved playlists                        │
│ > Discover Weekly          ...                                    │
│   Release Radar            ...                                    │
│                                                                   │
│ Albums                     Artists                    Liked tracks│
│ ...                        ...                        Open →      │
├───────────────────────────────────────────────────────────────────┤
│ / Filter   s Search   a Actions   ? Help              Cached · ...│
└───────────────────────────────────────────────────────────────────┘
```
Pins are user-selected, never guessed from names. Narrow layout becomes a sectioned list with the same actions. Exact emphasis and arrangement need user review.

### Playlist / album detail
```text
[consistent playback header]
┌ Discover Weekly ──────────────────────────────────────────────────┐
│ 30 tracks · last checked Tue · updating in background              │
│   #  Title                         Artist                 Time    │
│ > 1  Selected track                ...                    03:42   │
│ ▶ 2  Playing track                 ...                    04:10   │
│   3  ...                                                          │
├───────────────────────────────────────────────────────────────────┤
│ Enter Play   a Selected actions   / Filter                         │
└───────────────────────────────────────────────────────────────────┘
```
Selection and playing markers differ without relying solely on color. Preserve playlist ordering/duplicates/unavailable positions. Refresh leaves the table visible and stable. Re-resolve selected entry after an atomic update; if gone, choose a predictable nearest surviving position and notify quietly. Active playback order is not changed by library refresh.

### Artist and liked views
Use the same list/action vocabulary. Artist metadata/albums/top tracks are read-only in proposed MVP. Liked view uses normal play/filter behavior. Permission/unsupported-endpoint failures are not mislabeled as an empty library.

### Search — D04
```text
[consistent playback header]
┌ Search Spotify ───────────────────────────────────────────────────┐
│ Query: [ typing here…                         ] Enter to search   │
│ Tracks    Albums    Artists    Playlists                           │
│                                                                   │
│ Results / previous submitted results                              │
├───────────────────────────────────────────────────────────────────┤
│ Enter Submit   Esc Back                                            │
└───────────────────────────────────────────────────────────────────┘
```
`s` opens remote text input; Enter submits. Typing alone makes zero API calls. Track query generation; old responses never overwrite new results. Retain previously submitted results with an honest label while editing/loading. `/` is a separate local filter over stored data, with zero network calls. No persistent query history by default.

### Queue — D02
```text
[consistent playback header]
┌ Queue ────────────────────────────────────────────────────────────┐
│ Playing now: ...                                                  │
│ Your additions — after current track                              │
│ > ...                                                            │
│   ...                                                            │
│ Then continue: Discover Weekly                                   │
│   ...                                                            │
├───────────────────────────────────────────────────────────────────┤
│ a Queue actions   Esc Back                                        │
└───────────────────────────────────────────────────────────────────┘
```
Separate explicit additions from context remainder. Initial actions: Play next, Append, Play now, Remove explicit addition, Clear explicit additions. No invisible queue replacement. Context editing/arbitrary reorder can wait.

## 5. Listening behavior — proposed defaults
**D01 launch:** restore last location/focus/scroll and last-track metadata/position paused; no automatic sound/output claim. Missing saved location falls back to Library. Engine acknowledgement determines actual readiness.

**D02 Enter/context/queue:**
- Enter/l on a container navigates, never starts music.
- On a track, play that entry immediately in the visible context.
- New context replaces old remainder, but retains explicit queued additions: current selected track → explicit additions → new context remainder. Show retained count where useful.
- Play next inserts immediately after current; Append adds to the explicit queue tail. Define repeated insertion order in tests.
- Play now from Queue consumes/jumps to chosen entry without silently deleting unrelated additions. Confirm history behavior against controller design.
- Shuffle affects context, not explicit additions. Repeat-one persists until explicit next/play; repeat-context does not duplicate user additions indefinitely.
- Proposed Previous: restart current after a short elapsed threshold, otherwise history; tune threshold after review.
- User-selected unavailable tracks fail explicitly. Automatic progression cannot spin through hundreds of failing entries.

**D06 output:** `d` proposed as local output/volume/mute controls. This is a proposed narrowing of prior device semantics, not approval of remote Spotify Connect controls. Output loss reflects actual paused/stopped state and offers retry/output selection. Library browsing remains usable.

## 6. Keyboard and focus
The earlier shortcut proposal above is historical; the implemented reference is
[README — Keyboard](../README.md#keyboard) and in-app **h** Help. Uppercase and
function-key shortcut aliases are retired. Enter activates a selection; `l` opens
Library, and `q` opens Queue, not quit.

| Context | Policy |
|---|---|
| Browsing | j/k or arrows move; Enter opens or plays; Backspace immediately returns to the previous page, including from Artist song focus (empty history does nothing). Esc/Delete leave Artist song focus first, then return to page history; on Library Esc clears the saved filter. |
| Browsing and artwork | Space play/pause, n/p next/previous, brackets seek, +/- volume, x shuffle, r repeat, y visual modes; l Library, c context, q Queue, s saved search, f artwork, d logs, h Help, m settings/actions. |
| Visible selection | a selected artist, e enqueue, t sort, v preview; these do not act on hidden selections. |
| Text editors | Printable keys stay text; Backspace edits, Enter submits, Esc cancels. Typing never starts provider work. |
| Settings/actions | m opens a stable ten-item menu. Home/End and j/k/arrows move without requests; Enter activates. Disabled entries explain why. Child Esc returns to menu; menu Esc returns to artwork/browser. URI submission exits and navigates. Authorization requires explicit confirmation; disconnected library authorization is disabled. |
| Help/errors/choices | Bottom interaction panel; j/k/arrows and PgUp/PgDown navigate. Enter/Esc closes Help/errors. |
| Logs and non-text panels | Backspace closes the panel/artwork/logs rather than navigating the underlying page; Esc also closes. Diagnostics Home pauses following at the top, End resumes following. |
| Quit | Ctrl-Q or Ctrl-C quits from any view or input, with cleanup. |

The menu order is Connect playback, Authorize saved library, Refresh current page,
Mark playlist for weekly validation, Open Spotify URI, Lyrics source, Lyrics earlier
(100ms), Lyrics later (100ms), Reset lyrics delay, Error details. Lyrics source and
synchronized timing controls explain unavailability when disabled. Search covers
saved/local data, not the global Spotify catalogue. Help is the complete grouped
reference; no permanent shortcut footer is added.

Page history is account-scoped and bounded to 32 locations; successful routes retain the previous page's selection, filter, sort and cached contents. `l` saves the current page for return with Backspace. Repeating the same destination does not add another entry or reset its cursor. Hidden lists receive no actions; page changes alone never start playback.

## 7. Fullscreen artwork composition — historical D05 proposal
```text
┌───────────────────────────────────────────────────────────────────┐
│                                                                   │
│                    ┌──────────────────────┐                       │
│                    │                      │                       │
│                    │    CENTERED ART      │                       │
│                    │                      │                       │
│                    └──────────────────────┘                       │
│                                                                   │
│                         Title · Artist                            │
│ 01:24 ━━━━━━━━━━━━━━━●──────────────────────────────────── 04:10   │
│ f/Esc Back · Space Pause · n/p next/previous · +/- volume          │
└───────────────────────────────────────────────────────────────────┘
```
This wireframe is a historical D05 proposal; the implemented fullscreen artwork uses **f**, and Esc restores the prior page/focus/selection. Transport remains available; page navigation dismisses artwork before acting on a visible selection.

Missing art retains deliberate placeholder/details. Track changes clear or visibly label old art; no stale placement on resize/toggle/quit. Hidden visual work is paused. Artwork is not repurposed for deferred MilkDrop.

## 8. Orthogonal state and feedback
Keep independent axes: auth capabilities; playback idle/preparing/playing/paused/ended/output-lost/failed; resource presence/freshness/scheduling; page/history/focus/text/overlays/artwork/size. A library429 is not an audio failure. A spectrum problem does not erase the library. Results carry account/generation identity.

Reserve a quiet content status row; no layout jumps or repeated retry toasts.

| Situation | Presentation |
|---|---|
| Fresh local data | immediate content; last-checked info available without permanent warning |
| Due/running update | existing data + `Updating in background…` |
|429 with deadline | existing data + `Updates paused · retry in …` |
| Quota without useful deadline | `Library updates limited`; no invented countdown |
| Offline | `Offline · showing saved library`; audio readiness separately truthful |
| Missing local data / failure | explicit `No saved copy available`, safe reason and eligible retry |
| Reauthorization | one actionable state, no browser loop |
| Output lost | paused/stopped truth + Retry / Choose output |
| New generation | quiet update indication; preserve meaningful selection |
| Corrupt image | placeholder; input/playback still work |

No cached data removal when refresh starts; no promise that a retry succeeds. Weekly policy D07 needs schedule/freshness tradeoff review, not manual-only refresh.

## 9. Setup, unlock and privacy — D08
Actual kit offers a passphrase vault and app-local unlock surface, not an established OS-keyring adapter. Propose shared encrypted storage with player-specific namespace and TUI-owned masked input, or explicitly choose an OS-keyring adapter. No silent plaintext downgrade or competing stdin prompt.

One coherent setup wizard may contain separate playback/library grants if genuinely required; label capabilities/account clearly. No Spotify-password or embedded client-secret prompt. Waiting/denial/cancel/timeout/partial readiness/unsupported playback are distinct. Quit retains approved persistence; logout removes credentials and private references according to the chosen policy. See [Auth](AUTHENTICATION.md).

## 10. Before release
Validate wide/medium/narrow/tiny wireframes and Unicode/long labels; text/overlay/selected-versus-playing routing; context/explicit queue/history/repeat/shuffle and refresh while playing; actual Ghostty pixels/graphics lifecycle and PTY input/quit; offline/429/auth/output-loss fixtures; real engine local initiation and shutdown.

A fixture UI is useful but not a playable product. G1 stack/source choice is complete; engine/auth, licensing/native audio/PCM and the proposed MVP/UX defaults remain gates.

## 11. Remaining review choices
D01 paused startup; D02 track/context/queue semantics; D03 no Valkey initially; D04 overview/focused pages and local/remote search; D05 F4 composition; D06 local outputs first; D07 weekly-check scheduling/fallback; D08 unlock/storage/logout behavior. All are proposals awaiting review. Confirmed header, foreground playback, stack, keyboard/density and MilkDrop deferral are not reopened.
