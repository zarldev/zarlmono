> Design record. The user subsequently authorized a standalone build in `~/src/zarlplayer`, not in the monorepo. See [current implementation status](IMPLEMENTATION.md). Live authentication/testing still requires an explicit user action.

# AUTHENTICATION — Personal Music Player

**Revision:** current implementation notes for session storage and consent
**Status:** implemented paths described below; live compatibility remains unverified
**Related:** [PRD](PRD.md) · [Architecture](ARCHITECTURE.md) · [Reference stack](REFERENCE_STACK.md) · [Engine review](ENGINE_REVIEW.md) · [Decisions](DECISIONS.md)

## 1. Authentication must supply capabilities
The foreground application owns local audio. Library access and native playback are distinct capabilities. Public Web API login alone does not prove native streaming; an engine session does not prove access to every public endpoint.

Offer one coherent setup experience, without promising a universal token/consent step before proving the engine/data adapter. Do not inherit the old custom-client + ncspot fallback + streaming-client arrangement. No reauthentication or identity rotation to escape429s.

## 2. Actual shared-kit facilities
The user confirmed the inspected zarlcode Charm v2 + Ultraviolet stack. Local source access and major-version intent are resolved.

The current native playback engine uses a profile-scoped OS Secret Service keyring directly for reusable session credentials. The shared `zkit/vault` Argon2id/AES-256 AEAD primitive and old app-local masked unlock UI describe legacy/design facilities, not the normal playback path. Legacy encrypted `credentials/session.enc` is retained and migrated only when the old unlock secret is already remembered and accessible; it is never downgraded to plaintext. If unrecoverable, one explicit Spotify connection may be necessary; there is no recurring application vault passphrase.

The separate saved-library Web API connector uses its own keyring namespace. Neither it nor the playback engine imports another application's vault.

## 3. Credential purposes
| Purpose | Mechanism | Persistence |
|---|---|---|
| Public library API | legitimate registered app, PKCE/S256 when required by approved data features | protected access/refresh tokens with account/client/purpose binding |
| Embedded audio session | chosen engine's supported grant/session flow | protected reusable session credentials, distinct from public refresh tokens |
| Protocol/client internals | reviewed engine implementation | only required material; no unrestricted logging |

Playback pairing does not authorize saved albums/followed artists: the implemented separate read-only library Web API grant is explicitly requested with Home **B**, then **Enter**, and is account-bound. No fallback identities are used.

## 4. First run / restart
Current flow: launch locks the data directory, loads the last known account and only then attempts automatic restoration of an existing native playback session from the profile-scoped desktop keyring. A fresh/unknown account stays disconnected. Restore never pairs, opens a browser, or starts playback. A locked/unavailable keyring yields a visible warning to unlock the desktop keyring or explicitly connect once, not an application-passphrase request. Pressing **L** explicitly initiates native playback connection/pairing if needed; normal keyring mode bypasses the app-vault prompt. `--reauthorize` skips startup restore and requests a new grant only after explicit **L**, retaining prior credentials until successful authorization.

The separate saved-library grant still requires explicit **B**, then **Enter** on Home. It is not supplied by native playback pairing, and the player never starts library consent automatically. A mismatched account cannot inherit another user's cache. Quit retains credentials; logout/purge UI remains unimplemented.

## 5. Separate saved-library Web API consent
The current library flow displays a copyable URL for manual browser opening; it does not launch a browser or authenticate on startup. It requests `user-library-read` and `user-follow-read` separately from playback.

1. Deliberate client registration/redirect. Native public client: **no embedded app secret or Spotify-password prompt**.
2. Random verifier/state per attempt; S256.
3. Bind before opening browser, explicit `127.0.0.1` or `[::1]` only, never wildcard/LAN. Follow Spotify's current exact-redirect/loopback dynamic-port rules; `localhost` is disallowed.
4. Display a copyable URL for the user to open manually; credentials are entered only on Spotify's site.
5. Validate method/path, matching unconsumed state, code/error cardinality and one-shot attempt. Bound bytes, connection/read time and whole attempt; safely ignore favicon requests. Denial/cancel/timeout closes listener and invalidates the attempt.
6. Exchange code with exact redirect/verifier over TLS. Callback receipt is not final success until exchange completes.
7. Resolve account/granted capabilities; atomically persist secrets; close listener.
8. UI messages, not a competing stdin prompt/direct stdout writer. Any manual callback entry uses identical validation and never enters logs/history.

Use a visible Cancel and a bounded few-minute attempt, not repeated automatic browser launch. Shared OAuth is a pattern to review/extract, not a reason to reuse Codex endpoints/account formats.

The implemented separate grant requests only `user-library-read` and `user-follow-read`. Additional playlist writes, likes, remote control and email are not requested. A public `streaming` scope does not prove native-engine playback compatibility.

## 6. Native playback authorization — implemented, live unverified
The selected native engine supports Spotify URL/code pairing on explicit **L**. This is engine-specific, not a universal public Web API grant; server/account/Premium compatibility still requires a user-initiated live test. Native session storage uses the profile-scoped Secret Service keyring directly and preserves `session.enc` solely as a conditional migration source when its previously remembered unlock is available. Its session is distinct from public Web API refresh tokens. Playback client identity is engine protocol behavior, not an identity-rotation fallback after429. The app owns the foreground engine/audio lifetime; no daemon or plaintext session fallback is used.

## 7. Secret storage and renewal
Partition credentials by provider/client/account/purpose. The current native session is stored directly in the profile-scoped desktop Secret Service keyring, not ordinary music SQLite, artwork, preferences, logs or a new plaintext file. The saved-library grant has a separate encrypted keyring namespace and remains user-initiated. A locked/unavailable keyring surfaces a warning; it does not trigger a recurring app-vault passphrase or invisible plaintext fallback. The old encrypted `session.enc` may remain but migrates only with its previously remembered unlock already available.

Public access-token expiry comes from `expires_in`; renew ahead with bounded skew and single-flight refresh. Persist replacement refresh tokens atomically; retain the existing one when a response omits replacement.

Current Spotify docs: Developer Dashboard refresh tokens expire six months from authorization; access-token renewal does not extend that lifetime. Access tokens are generally one hour, with response expiry authoritative. Support deliberate reauthorization, and do not apply that policy blindly to engine session blobs.

| Signal | Behavior |
|---|---|
| Network/offline | retain usable credentials/local data; bounded reconnect; no browser loop |
|401 | one coordinated safe refresh/retry; repeated rejection → deliberate reauth |
| `invalid_grant`/revocation | disable rejected credential and request authorization; do not wipe unrelated state blindly |
|403 | permission/allowlist/capability error; no blanket identity fallback |
|429/quota | scheduler cooldown; no reauth or identity rotation |
| Restricted/unsupported audio | truthful playback capability error, not disguised as library-token failure |

A library outage need not stop healthy native audio. Cached metadata does not imply audio readiness. Never replay ambiguous mutations blindly after renewal.

Quit stops audio/workers and retains approved persistence. Logout/purge UI is not yet implemented; a future account change must fence late old-account results. No automatic import of spotify_player/RIFF/zarlcode secrets.

## 8. Validation and remaining gates
Validate locked/missing keyring, legacy migration with/without remembered unlock, no startup pairing, explicit L/reauthorize semantics, separate B consent, account mismatch, cooldown and secret redaction. No live credentials, keyring authorization, Spotify network call or audio playback were exercised for this documentation update.

Dependency logs should continue to be audited: no code/verifier/token/session blob belongs in logs, arguments, error chains, diagnostics or exported state. Test UI states for waiting/cancel, denial/timeout, missing scopes, wrong account, reconnect and unsupported playback.

Sources: [actual reference](REFERENCE_STACK.md), [pinned engine review](ENGINE_REVIEW.md), and official docs:
- https://developer.spotify.com/documentation/web-api/tutorials/code-pkce-flow
- https://developer.spotify.com/documentation/web-api/concepts/redirect_uri
- https://developer.spotify.com/documentation/web-api/tutorials/refreshing-tokens
- https://developer.spotify.com/documentation/web-api/concepts/quota-modes

No actual credential was read/exchanged and no login was launched for this documentation update. Legacy player callback defects were studied as pitfalls, not a template to copy.
