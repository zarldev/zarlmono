> Design record. The user subsequently authorized a standalone build in `~/src/zarlplayer`, not in the monorepo. See [current implementation status](IMPLEMENTATION.md). Live authentication/testing still requires an explicit user action.

# Playback engine review — source evidence and selection gate

**Revision:** 0.3 — aligned with confirmed Charm v2 + Ultraviolet/shared-kit baseline  
**Status:** source review only; no engine selection or runtime compatibility claim  
**Candidate:** `github.com/devgianlu/go-librespot` at `bd3fa7407eb1ab595295446e1be50cb9663e69cb`

## Recommendation
Evaluate library-level session/player/transport components behind our own controller/adapter. Do not launch a detached daemon or treat a REST bridge as equivalent to a single-process player. The foreground TUI must initiate local audio without another Spotify app and stop it on quit.

The chosen UI lineage is now settled: zarlcode's Charm v2 + Ultraviolet, with Go1.27.0 in the inspected workspace. Engine embedding, auth, license/native packaging and PCM/shutdown still need a separately authorized proof-of-concept. See [reference stack](REFERENCE_STACK.md).

## Verified source capabilities and gaps
| Area | Evidence | Consequence |
|---|---|---|
| Session | `session.NewSessionFromOptions`, `Session.Close`, getters | In-process primitives; network construction off UI thread |
| Controls | `player.NewPlayer`, `SetPrimaryStream`, Play/Pause/Stop/SeekMs/SetVolume/ReopenOutput | Low-level audio controls exist; acknowledgement/error behavior needs testing |
| Context/queue | Higher-level URI/context/next/previous/queue orchestration resides largely in daemon code | Real application-controller work remains; not just binding a TUI to a complete player facade |
| Events/position | `Receive()` coarse events with stream generation; local `PositionMs()` | Progress need not poll Spotify Web API; reconcile local position/ticker with actual engine |
| Shutdown | Close submits a command rather than guaranteeing synchronous join; events must remain drained | Prove observable completion, no blocked event loop/audio/goroutine leaks |
| Output/decoders | PulseAudio support; native codec/CGO dependencies | One executable is not automatically pure-Go/fully static |
| Spectrum | No public custom-output factory in reviewed player; pipe backend has latency/flush limitations | Validate a small output seam or in-process pipe/sink; no helper daemon or fake PCM |
| License | root GNU GPL version3 | Review combined distribution with MIT shared kit; no automatic whole-monorepo relicensing or unqualified MIT-only executable claim |

## Auth evidence
- Credential variants include stored/token/interactive/device authorization. App owns persistence; don't copy daemon plaintext state.json.
- Engine uses its own built-in Spotify playback/session client identity, not automatically the user's public API registration.
- Candidate device/pairing flow is engine-specific/internal-client behavior, not a universal documented public Web API grant. It requires user approval on a browser-capable device; target-account/Premium/protocol support remains untested.
- Interactive helper binds `:<port>` and accepts code without our required callback checks. Do not embed unchanged; evaluate secure app-managed flow/credential injection if selected.
- `Session.Username()` delegates to the authenticated access point. Do not infer it is empty just because an OAuth token omits username; establish canonical mapping to public API identity.
- Reusable session/login renewal differs from public OAuth refresh-token lifecycle. No automatic assumption of one credential for every capability.
- Some source log paths expose internal token material; redact/audit dependency logging too.
- Source structure suggests local initiation is possible, but no live run proved that the target account/content works without another Spotify client.

## Required later spike
1. License/distribution and native decoder dependency review against actual shared kit.
2. Minimal in-process session/player adapter pinned to the reviewed revision, no daemon/API-server requirement; validate Go1.27/reference stack resolution.
3. Deliberately selected supported auth flow with secure storage, cancellation, account binding, credential reuse/revocation and no leaked listeners/tokens.
4. Initiate a known track/context locally with no other app, and surface restricted/unsupported account/content honestly.
5. Context/queue/history/end-of-track/rapid command orchestration; late playback generations cannot overwrite current state.
6. Audible seek/volume/position/output-disconnect/reopen correctness.
7. Stop/Close/event-drain completion under queued commands/full channels/pending network; owned audio/resources disappear on UI exit.
8. Separate real PCM spectrum seam benchmark; account for pipe buffering/delay/flush if used. Audio never waits for visuals.

## Pinned sources
- [go.mod](https://github.com/devgianlu/go-librespot/blob/bd3fa7407eb1ab595295446e1be50cb9663e69cb/go.mod)
- [LICENSE](https://github.com/devgianlu/go-librespot/blob/bd3fa7407eb1ab595295446e1be50cb9663e69cb/LICENSE)
- [session/session.go](https://github.com/devgianlu/go-librespot/blob/bd3fa7407eb1ab595295446e1be50cb9663e69cb/session/session.go)
- [session/getters.go](https://github.com/devgianlu/go-librespot/blob/bd3fa7407eb1ab595295446e1be50cb9663e69cb/session/getters.go)
- [session/oauth2.go](https://github.com/devgianlu/go-librespot/blob/bd3fa7407eb1ab595295446e1be50cb9663e69cb/session/oauth2.go)
- [player/player.go](https://github.com/devgianlu/go-librespot/blob/bd3fa7407eb1ab595295446e1be50cb9663e69cb/player/player.go)

Verification: public source/subagent investigation and parent review of session/player/module/license code. No engine build, installation, credential access, live auth or playback test. G1 reference selection is satisfied; G2/G3 engine-selection gates remain open.
