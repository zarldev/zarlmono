# zarlchat

A WhatsApp-first, foreground messaging TUI with catalogue-driven ANSI/BBS chrome.
Go + Bubble Tea v2, with shared zkit themes, chrome, and terminal-image primitives.

**Status: first runnable implementation, verified offline.** The real whatsmeow
adapter is wired in, but account pairing, live history, delivery, reconnect and
real media downloads still need testing with your account. This is **not yet a
verified ZapZap replacement**. ZapZap and its credentials are untouched.

## Build and run

Requires Linux and Go 1.27. This app is part of the zarlOS suite at
`zarlos/apps/zarlchat`, with its own Go module. The monorepo's root `go.work`
selects the shared `zkit` packages; no sibling checkout is needed.

```sh
cd ~/src/zarlmono/zarlos/apps/zarlchat
make build
./bin/zarlchat --demo                  # offline; no account/files/network
./bin/zarlchat                         # restores history and connects your linked account
./bin/zarlchat --disconnected          # optional: do not automatically resume
./bin/zarlchat --demo --no-native-images
./bin/zarlchat --demo --snapshot       # fixed-size text rendering; no TTY needed
```

Keep workspace mode enabled when building from this checkout: the app uses
shared packages newer than its pinned `zkit` release. Independent installation
with `GOWORK=off` needs a published `zkit` version containing those packages.
Do not commit local `replace` directives to `go.mod`.

### First connection

1. Run without `--demo`, then press **c**.
2. Read the unofficial-client and local-storage notice; Enter accepts, Esc cancels.
   The terminal must fit the notice (at least 76×18).
3. On your phone, choose **WhatsApp → Linked devices → Link a device**, then scan
   the QR. Enlarge the terminal if instructed; QR codes are never clipped.
4. Conversations arrive from the history WhatsApp supplies and incoming messages.
   Full history is not guaranteed. Linked accounts reconnect after sleep or a dropped link.
5. Ctrl-Q disconnects and quits. There is no background receiver or daemon.

An already-linked account restores its local history and connects automatically
on startup. `--disconnected` disables automatic resume. A fresh or expired profile
does not create a device or start QR pairing automatically; press **c** to link.
After a previously authenticated connection drops, the foreground UI retires stale
sockets and retries with exponential backoff (1–30 seconds between failures).
Esc while browsing offline pauses automatic recovery; **c** starts an explicit retry.
Logout/revocation, account restrictions, outdated clients and refused/replaced
sessions stop automatic recovery. It never starts QR pairing or retries message sends.
Retained messages are account-scoped and restored before network login, so a
connection failure does not hide the locally saved conversation. This version
keeps up to 100 messages per chat and 6400 per account. Messages discarded by the
older memory-only version cannot be reconstructed locally; any additional older
history must come from WhatsApp's device/history sync.
After revocation, restart before relinking. The upstream client deletes revoked
device sessions; if server-side cleanup fails, use a separate `--data-dir` rather
than deleting an unknown profile. Unlink this companion device on your phone to
revoke its access.

## Appearance

`--theme NAME` applies a session-only palette. Without it, appearance inherits the
shared family theme (`ansi-bbs`) through global → app → workspace overrides. The
shared preference is stored only on explicit save in the user config directory at
`zarl/appearance.db`, separate from WhatsApp's account profile. `--list-themes`,
`--theme-info`, and `--version` do not start an account. `--workspace PATH` selects
an absolute workspace identity (default: current directory), never `--data-dir`.

Use `--theme NAME --theme-scope=global|app|workspace` to save an explicit choice
without opening an account. Use `--theme-inherit=global|app|workspace` to reset
one override; `--theme-info` reports effective name/source and configured scopes.
Ctrl-T opens the scoped picker, even while composing: Up/Down previews, Tab cycles
save scope, Enter saves, `r` removes that scope's override, and Esc restores the
original view without saving. The picker shows effective/source, target scope and
preview name. Other shortcut letters remain ordinary input while composing.
Inherited palettes refresh through a low-frequency local command scheduled by the UI tick;
explicit `--theme` remains a session override until a picker save/reset.
`--ascii` switches only new chrome glyphs, not received messages or image previews.
`NO_COLOR=1` removes truecolor escapes from chat chrome and text; half-block image
previews and pairing QR rendering are not covered.

The supplied nine-line ASCII zarlchat logo remains intact, framed by one blank row
above and below plus a thin rule when room permits. On smaller screens just the thin
rule remains. The selected-chat preview stays directly above the composer, with
picture, name and private/group context. Conversation selection colors the whole
sidebar row, while its pointer and unread count remain distinct from focus/activity.
The keyboard-focused pane uses a stronger accent selection background; inactive
selections remain subdued. Its heading also shows `[active]`, including with
`NO_COLOR`, without changing avatar identity colors or the selected item.
The connection icon (● linked, ○ offline, ◇ demo) sits at bottom-right in the single
status/error row; messages are clipped before its reserved cells. Pane headings are
plain lowercase labels. Small chat and sender pictures sit beside their names;
private or missing pictures use contrasting initials on stable identity-coloured
tiles. The same ID keeps its colour in sidebar and messages; `NO_COLOR` keeps these
fallback tiles plain. Incoming names use normal foreground, outgoing names use the
accent, unread/delivered states use success colour, captions/times are subdued,
and failures use error colour. Photos and video thumbnails remain inline with
messages, not in a separate attachment-only page.

## Controls

| Key | Action |
|---|---|
| Mouse wheel over a pane | Scroll that pane without clicking, changing focus, or selecting another chat/message |
| Left click on a conversation/message | Select the visible item and focus its pane; inline photos/videos activate their viewer/player |
| Left click on an inline photo/video or video play label | Open the photo viewer or play the selected video; captions and reactions remain selection-only |
| Left click inside the image viewer | Close the image and return to history, including while loading or fullscreen |
| `r` while browsing | Retry a bounded earlier-history/reaction refresh from the linked phone |
| Tab / Shift-Tab | Toggle conversations and history; never enter composer |
| j/k or arrows | Select conversation or message |
| PageUp / PageDown | Move eight conversations/messages |
| Home / End in timeline | First / latest message |
| `/` | Filter conversation names and available local previews |
| Enter in conversations or history | Open composer (including on photos and videos) |
| `v` on selected message | View the selected photo or play the video |
| `i` / `f` on selected message | Open the selected photo (alias for `v`) |
| Enter in composer | Send once |
| Alt-Enter / Shift-Enter | Newline, where supported by the terminal |
| Left / Right / Home / End | Edit the draft |
| `f` while viewing | Toggle fullscreen image |
| Esc | Close photo, stop video playback, leave composer for history, or cancel connection |
| `c` | Connection notice and linking |
| `?` | Help |
| Ctrl-T | Open appearance picker: Up/Down preview, Tab scope, Enter save, `r` inherit, Esc cancel |

Wheel scrolling follows the pointer over visible history or conversations, even
while composing in the other pane. History moves by three rows per notch (including
inside long messages); conversations move by one card. Scrolling to the bottom
resumes following new messages. Keyboard navigation returns to the selected item.
Headers, separators, the composer and modal/photo content are not scroll targets.
Left-click names, avatars or previews to select a conversation at its current
scroll position; click message text or reactions to select that message. Clicking
the visible inline photo (or its pending placeholder) opens its viewer. Clicking a
video thumbnail or its play label starts local playback using mpv/ffplay. Clicking
inside the image viewer closes it without activating an attachment underneath.
Captions, reactions, avatars and padding in history remain selection-only. Clicks
preserve per-chat drafts and never send. Composing remains explicit.

Shortcut letters are ordinary text while composing. Drafts are per conversation.
Pasted text is sanitized, bounded and never automatically sent. Pending sends are
not retried automatically: an uncertain result tells you to check your phone.

## Images and visual reuse

- Palette selection uses the shared `zkit/tui/theme` catalogue; chrome uses `zkit/tui/chrome`.
- PNG transport, owned Kitty image IDs/placement and half-block sampling were
  extracted from zarlplayer into **`zkit/tui/termimage`**. zarlplayer now delegates
  those operations to the same package; its music layout and two-slot image cache
  remain player-specific.
- Kitty/Ghostty: multiple small native previews directly in the timeline, plus
  full photo expansion, placement reuse, resize re-upload and owned-ID cleanup.
- Other terminals or `--no-native-images`: truecolor half-block previews.
- Embedded thumbnails appear immediately, then visible photos are upgraded to
  validated native PNGs up to a 2048-pixel edge. Catmull–Rom downsampling preserves
  detail; the tiny embedded thumbnail is not the final native rendition.
- Photos, video bodies/posters and profile pictures all use **`Backend.Get`**:
  memory → private SQLite cache → bounded, deduplicated provider work. Cache hits
  survive restart, and a failed refresh keeps a usable local copy. See
  [media flow](docs/MEDIA_FLOW.md) for policies, limits and lifecycle ownership.
- Native images and avatars use source-pixel cropping at viewport edges. They do
  not switch to block art merely because part of a card is scrolled out of view.
- Full photos have a 32 MiB source-transfer and 24-megapixel decoded limit; native
  prepared PNGs are bounded to 4 MiB. JPEG/PNG/GIF/WebP are supported (first GIF
  frame). The durable asset cache is capped at 256 MiB / 512 entries.
- WhatsApp-authorized user/self/chat/group pictures are loaded only for visible
  items. Unavailable/private avatars are normal negative cache results, not errors
  or scraped replacement pictures.
- **Local videos:** select a video message and press Enter. The player prefers mpv
  and falls back to `ffplay`. Video bodies download only on activation, are bounded
  to 64 MiB and are reused from the same local asset cache on later activation.
  Playback receives a seekable anonymous memory FD with restricted protocols.
  Esc, changing chats and quitting cancel/reap the process; no temporary playback
  file is created. Unlike the older version, validated full media is now cached
  deliberately in the private profile for reuse.

## Privacy and limits

The default profile is `$XDG_DATA_HOME/zarlchat` or `~/.local/share/zarlchat`.
Override with `--data-dir /private/path`. Construction and demo mode do not read
session files. Normal startup opens an existing profile to resume its linked
account; fresh profiles are created only after explicit linking consent.

- Session keys, contact/conversation metadata, retained message bodies, previews,
  attachment references and bounded cached full media/profile pictures are stored
  in the private SQLite profile.
  **The database is not encrypted at rest.** Use encrypted storage and protect
  backups. Directories must be owned by you and mode 0700; session files must be
  private regular files, not symlinks or hardlinks. The CLI uses a 0077 umask.
- Drafts, pairing QR codes and the anonymous playback buffer remain in memory.
  Upstream raw retry/decrypted-event buffers are disabled. Message history and
  validated full media are deliberately retained locally. OS swap and crash dumps
  are outside the app's secret-memory guarantees.
- The live view retains 64 chats × 100 messages, at most 8000 characters per
  message, and 256 cached attachment references. Older attachment references can
  be loaded back from retained history when requested.
- Unread counts are local/session-only. Opening a chat does not send read receipts.
  Incoming delivery/read receipt support is basic, not per-member group tracking.
- Disappearing/view-once text and images are represented by placeholders rather
  than cached. Known privacy-mode conversations conservatively require replying
  on the phone, and that restriction is retained in conversation metadata. This
  is not full disappearing-message synchronization. Revokes redact retained
  entries; a bounded cache cannot enforce every historical privacy event.
- WhatsApp-confirmed LID→phone mappings are used when available; identifiers can
  still appear split if a mapping arrives after messages were already indexed.
- Reconnect after transient sleep/network loss is owned by foreground UI commands,
  not an upstream/background retry loop. The immediate post-pairing reconnect is
  owned by the connection command. Operations use cancellation and callbacks are
  joined on exit; whatsmeow does not expose a complete join for every internal
  worker, so live shutdown under traffic remains a verification item.
- No raw protocol logging, analytics, clipboard access, notifications or desktop
  configuration changes. No Signal or Discord code.

Received emoji reactions appear below their target as emoji/count summaries. Live
plain/encrypted reactions and embedded history snapshots are merged by actor and
sender timestamp; updates and empty-text removals survive restart. Pending reactions
can arrive before a target. Actor states (including removal tombstones) are bounded
to 128 per message and 16384 per account. Revoked/private targets remain redacted.
Encrypted community reactions require the original message secret to be available.
History decoding accepts both flattened reaction snapshots and typed reaction
add-ons, including encrypted ones when message secrets are available. Missing
sender times remain unversioned snapshots: they display, but cannot override a
known timestamped update/removal. Server timestamps are not compared as sender clocks.

While connected, opening a retained non-private conversation schedules one quiet
history overlap request per session (not while filtering or in a modal). `r` retries
explicitly while browsing; it is ordinary text in the composer/search input. The
phone is asked for at most 50 messages preceding a real latest cached message.
The anchor itself is excluded. The phone may be offline or return incomplete
reaction metadata, so this is best effort, not a promise of complete recovery.
No fabricated message IDs/timestamps, relinking or user-message retries are used.

**Not implemented:** sending attachments, starting an arbitrary new contact chat,
voice-note playback, live calls, sticker rendering, sending reactions, quoted replies,
edits and full-text history search. Video playback uses a separate local player
window rather than decoding moving video inside terminal cells. Long
messages wrap, but timeline navigation is currently message-based. Keep the phone
or ZapZap available for these actions and for first-account testing.

whatsmeow is unofficial: provider changes can break access, and use may carry
account-policy risk. See [upstream](https://github.com/tulir/whatsmeow).

## Verification

```sh
go test -race ./...
go vet ./...
make build
python3 scripts/smoke_terminal.py bin/zarlchat
ZARLCHAT_TEST_FFPLAY=1 go test ./internal/media
ZARLCHAT_UI_GALLERY=/tmp/zarlchat-gallery go test ./internal/ui -run TestVisualGallery
```

The tests exercise bounded state, deduplication, receipts, text safety, draft
isolation, consent, Unicode editing, responsive layout, stale image results,
image limits and private-profile rejection. PTY smoke covers native graphics,
portable previews, fullscreen reuse, resize, compose, disconnected startup,
consent cancellation and alternate-screen restoration. It reaps every process
and uses temporary directories; it never links an account or sends real messages.

Before daily use, manually verify linking, incoming/outgoing messages, phone
history, groups, real photos, suspend/resume, uncertain send handling, identity
changes, revocation and quitting under traffic. A PTY protocol test is not proof
of pixel appearance in your actual Ghostty window.
