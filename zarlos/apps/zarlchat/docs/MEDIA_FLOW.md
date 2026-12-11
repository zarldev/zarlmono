# Media flow

The UI reads photos, video posters, videos and profile pictures through one typed
boundary:

```text
UI owned command → Backend.Get(MediaRef, MediaQuery)
  → WhatsApp account / identity / revocation fence
  → assets.Store
      memory → private SQLite prepared asset → admitted provider fetch
  → MediaResult{Asset, State{Layer, Status, Problem, NextCheck}}
```

This follows zarlplayer's local-first retrieval design, not a second downloader
inside the renderer. `View` performs no HTTP/SQL, provider parsing, image decoding
or PNG encoding. Photo enlargement, inline enrichment and video playback use the
same account/ref keys and cache as their earlier requests.

## Policies and coverage

- `LocalOnly` never admits provider work. A local miss is not a remote 404.
- `PreferLocal` uses valid resident/durable data before provider admission.
- `Revalidate` can request validation, but cannot bypass an observed retry deadline.
- `MediaState` distinguishes memory/local/provider, ready/stale/unavailable and
  sanitized failure/retry information. A failed refresh keeps a good local asset.
- Photo/video attachment identities are immutable within their account/message.
  Avatar identities are account/person-qualified, with shared-group context kept
  separately for the authorized profile query.

## Preparation and presentation

Provider bytes are decoded and validated once. Native photo PNGs retain up to a
2048-pixel edge (4 MiB prepared-byte ceiling); downsampling uses Catmull–Rom, not
the previous 160-pixel nearest-neighbour thumbnail. A separate small fallback PNG
is stored alongside the native bytes and metadata in the same transaction. Cache
reopen verifies version, hash and dimensions; it decodes only the small fallback.

Embedded message thumbnails appear immediately while the full photo is obtained
through Get. They are not the permanent native rendition. Video posters remain
local/embedded previews: displaying one never downloads the full video body.

Kitty/Ghostty uploads and placements are separate. A partially visible photo or
avatar uses a source-pixel crop and stays native rather than becoming block art.
Shared `zkit/tui/termimage` helpers own the protocol encoding. The chat writer owns
only visible IDs and removes only those IDs on navigation, overlays and exit.

Each sender and sidebar chat has a small profile picture beside its name. Real
pictures use WhatsApp's authorized profile-picture API; missing/private pictures
use quiet initials. The same Get/cache path handles chat/group/self/user pictures.

## Budgets and ownership

| Boundary | Limit |
|---|---:|
| Shared admitted asset jobs | 4, including cancelled workers not yet returned |
| Photo / video / avatar operation | 30 s / 90 s / 10 s |
| HTTP transfer | Context-specific bound, including encrypted-media overhead |
| Photo source / decoded pixels | 32 MiB / 24 million pixels |
| Video payload | 64 MiB |
| Profile picture source | 2 MiB / 1 million decoded pixels |
| Native prepared photo | 2048 edge, 4 MiB PNG |
| Resident asset store | 96 entries / 96 MiB (including fallback pixels) |
| Durable asset store | 512 entries / 256 MiB |
| UI prepared photo cache | 32 entries / 128 MiB (native upload strings included) |
| Avatar freshness / absent-avatar retry | 30 minutes / 5 minutes |
| Ordinary provider failure retry | At least 1 minute; provider deadlines can be longer |

One keyed flight is shared by joiners; the first admission owns its deadline.
Last-waiter release cancels it, and a cancelled job remains owned until its worker
returns. Completion results remain available to all joined waiters even if the
resident LRU changes. Close cancels and joins all asset work before SQLite closes.
Revocation deletes cached attachment media and history, with retained tombstones
preventing historical replay. Profile-picture events invalidate cached avatars.

## Failure handling

SDK download errors are translated once at the provider boundary. Actual size,
timeout, HTTP refusal/expiry, integrity, missing-reference and network failures
are distinct; signed URLs and media keys never enter diagnostics. HTTPS redirects
are allowed only among bounded WhatsApp CDN destinations, rather than rejected
unconditionally. The SDK's normal byte-download/decryption path is used behind a
bounded HTTP transport, avoiding the old custom seekable download-file path.

An expired remote attachment with no local copy cannot be fabricated or repaired
by raising a size limit. The UI reports that specific condition; an already cached
copy remains usable without another download.

## Privacy

Cached full photos, videos, small previews and authorized profile pictures are
stored in the private account-scoped SQLite profile. The profile is not encrypted
at rest; use encrypted storage and protect backups. This is a deliberate change
from the older memory-only full-download behavior. No account/session files or
real user media were read by development verification.
