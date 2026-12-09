# zarlplayer

A standalone foreground music player in the **zarlOS application suite** — **not a spotify_player port**. Its Go module is `github.com/zarldev/zarlmono/zarlos/apps/zarlplayer`. It uses Charm v2 + Ultraviolet plus zkit's theme, vault, application-lifecycle and terminal-image packages. The monorepo's root `go.work` selects the shared `zkit` source; no sibling checkout or app-local workspace file is needed. Run the commands below from this directory with workspace mode enabled.

**Status: runnable implementation.** The production TUI reads through `music.Service.Get` and starts playback through `PlayEntity`; the typed retrieval boundary, local caches, opt-in read-only saved-library connector and LRCLIB fallback are implemented. Offline fixtures exercise these paths. **Live pairing, saved-library grant/API compatibility, native/LRCLIB lyrics coverage and audible playback have not been verified on your account; no real provider request was made for this documentation update.** The demo opens no audio/network connection.

## Run

From this directory:

```sh
./bin/zarlplayer --demo  # offline UI/artwork/keyboard fixture; NO AUDIO
./bin/zarlplayer         # restores a remembered session; fresh profiles stay disconnected
```

Build `bin/zarlplayer` before running it (binaries are not checked in):

```sh
go build -o bin/zarlplayer .
```

Go1.27 and native ogg/vorbis/FLAC/mpg123/ALSA development/runtime libraries are required for this build. Audio output uses PulseAudio (including PipeWire's PulseAudio server). The binary dynamically links native decoder libraries; it is not dependency-free or fully static.

## First real connection — user initiated

1. A fresh profile stays disconnected. At startup, only a known account's stored playback session is restored through the profile-scoped desktop Secret Service keyring; startup never initiates pairing or plays a track.
2. Press **m**, choose **Connect playback**, and press Enter to explicitly pair. The normal keyring-backed flow needs no application vault passphrase: follow the Spotify pairing URL/code and approve using the desired Premium account. Nothing launches a sign-in until you request it.
3. Saved playlist references are discovered in the background with bounded rootlist requests. Select one and press Enter to open it; Enter on a track starts it.
4. To open a Spotify track, album or playlist link/URI, press **m**, choose **Open Spotify URI**, and submit it.
5. Quit globally with **Ctrl-Q** or **Ctrl-C**. Playback is owned by the foreground application and stops with it.

Playback sessions are stored directly in the profile-scoped OS Secret Service keyring, not a plaintext credential file or an app-vault passphrase required on every connection. If the desktop keyring is locked or unavailable, the player shows a clear restore/save warning; unlock the desktop keyring and retry, or explicitly connect once if an old session is unrecoverable. Legacy `credentials/session.enc` is retained and migrates only when its previously remembered old unlock secret is already available. No automatic plaintext fallback occurs.

For revoked/unusable stored playback credentials, start with `--reauthorize`, then select **Connect playback** from **m**. This skips automatic restore and requests a new grant **only after that explicit selection**; it does not authenticate at startup. Existing credentials remain until successful authorization. Use `--data-dir /path/to/profile` for an isolated account/profile; keyring entries are profile-scoped. No existing spotify_player/RIFF/zarlcode credentials are imported.

The engine's supported pairing/session flow is not a general public Spotify Web API device grant. Saved albums and followed artists instead use a separate opt-in Web API connector; it does not rotate through first-party or other client IDs, or use ncspot fallback to escape throttling. Provider restrictions and protocol changes can still prevent playback/library access.

## Saved library Web API — separate opt-in grant

After connecting playback, on Library press **m**, select **Authorize saved library**, then explicitly confirm to request read-only saved-library authorization. The player displays a copyable URL: copy it and open it manually in your browser. Press **Esc** to cancel (a child panel returns to the menu). The item is disabled while disconnected, with a reason to connect first. The app never automatically opens a browser or starts library authentication. This separate grant requests only `user-library-read` and `user-follow-read`; it uses no client secret. Its grant is stored in a separate encrypted desktop-keyring namespace, leaving playback credentials untouched.

The supplied public client ID defaults to `6c09532250a04dbb9abeef3470fc631d`; override it with `--library-client-id`. The exact registered loopback redirect defaults to `http://127.0.0.1:8989/library/oauth/callback`; override it with `--library-redirect-uri` only for a redirect registered to your client. There is no fallback to first-party or other client IDs. The connector reads `/v1/me/albums` for user-saved albums and `/v1/me/following?type=artist` for followed artists. Selecting an artist reads their own albums, singles and compilations through `GET /v1/artists/{id}/albums`, excluding guest appearances. Normal browsing consumes all known local pages immediately through Get's reported source layer; uncached provider pages load on demand, up to ten releases per request with a 100-page / 1000-release safety bound. These releases are not added to saved albums. Account mismatches fail closed; HTTP403 means access denied, not an empty library. Live account access is not exercised by offline tests.

Appearance: `--theme NAME` selects a session palette from the shared catalogue (`--list-themes` lists names). Without it, the effective palette inherits global → app (`zarlplayer`) → app/workspace overrides, falling back to `ansi-bbs`; `--theme-info` shows the effective source. `--theme-scope global|app|workspace --theme NAME` saves an override, and `--theme-inherit global|app|workspace` removes one. `ctrl+t` opens the common picker in browsing (not editors or overlays): up/down previews, tab changes target scope, enter saves, `r` resets the target, and Esc restores the complete original palette. `--ascii` changes new rules, markers and strips only; Unicode is the default. `NO_COLOR` disables SGR in the shared chrome, not legacy metadata, progress or artwork rendering.

## Keyboard


| Key | Action |
|---|---|
| j/k or arrows | move in focused list; Home/End move to first/last menu item |
| Backspace | Return immediately to the previous browsing page (even from Artist song focus); no-op with empty history. Close non-text panels/artwork/logs, or delete in text editors |
| Esc / Delete | Close panels or leave Artist song focus first, then return to the previous page; on Library, Esc clears the saved filter |
| Enter | open playlist, play selected track, activate selected menu item or submit editor; `l` is Library, not activation |
| l / c / q / s | Library / current playing context / Queue / saved search (Home filters saved items, elsewhere searches cached tracks) |
| f / d / h | fullscreen artwork / fullscreen runtime logs / context-grouped Help; Esc returns to the prior view |
| m | settings/actions menu; opening and moving through it make no requests. Disabled items explain why. Esc in a child returns to menu; Esc in menu returns to artwork/browser |
| Space / n / p | play/pause / next track / previous track |
| [ / ] | seek backward/forward 5s |
| + / = / - | per-application volume ±5, never system master volume |
| x / r | context shuffle / repeat |
| a / e | selected item's credited artist / enqueue selected track, in browsing only; artist choices use j/k, Enter and Esc |
| Ctrl-E | queue the selected track next without interrupting current playback; browsing only |
| t / v | sort the focused artist/album list (A–Z → Z–A → original) / toggle selection preview |
| y | cycle spectrum → lyrics → both → None → spectrum in browsing/artwork |
| Tab / Shift-Tab / left / right | change Home panes or Artist album/song focus; Esc leaves Artist song focus first |
| PgUp / PgDown | scroll Help/error/choice panels or page visible lyrics |
| Wheel over lyrics / Ctrl-G | scroll visible lyrics by three lines / resume synchronized follow |
| Ctrl-Q / Ctrl-C | quit globally, including inputs; uppercase/function-key aliases are retired |

The **m** menu has a stable order: **Connect playback**, **Authorize saved library**, **Refresh current page**, **Mark playlist for weekly validation**, **Open Spotify URI**, **Lyrics source**, **Lyrics earlier (100ms)**, **Lyrics later (100ms)**, **Reset lyrics delay**, **Error details**. Choose with j/k or arrows and Enter. Lyrics controls require their relevant mode/timing; source availability is explained when disabled. URI submission exits the menu and navigates. Authorization requires explicit confirmation. Text editors accept ordinary shortcut letters as text and do not start requests while typing.

Runtime logging is a bounded, in-memory, sanitized diagnostic stream (1000 entries / 1 MiB), read through `Get(LOGS, "runtime", LocalOnly)` only while **d** is open (at most twice per second). The independent fullscreen view shows timestamps, severity, component/operation, controlled message and optional status/retry/cache provenance, including actual lyrics-source 503; dropped entries are counted. Ambiguous provider work is labelled `provider`, not assumed Spotify. Scrolling or Home pauses following; End resumes. There are no raw SDK logs, stdout logging or persisted log file. Logs diagnose failures; they do not make an optional lyrics 503 succeed or alter playback or the browsing/artwork view beneath diagnostics. Opening diagnostics cancels unfinished image/lyrics reads, which resume on return without discarding already loaded artwork. Unsupported services show “logs unavailable”; an empty stream shows “no runtime logs yet”.

Lyrics diagnostics name the actual source even when no document was returned: `requesting fallback lyrics` precedes a real LRCLIB attempt, and a failed fallback distinguishes `no cached lyrics` from `using cached lyrics`. For these entries, `cached` means usable lyric content is retained; `local` alone may mean only the provider's failure/backoff record was read from SQLite. A cached Spotify403 skips another Spotify request but does not prevent an eligible LRCLIB attempt.

Timeouts and transport failures have distinct safe diagnostics (`fallback request timed out` / `fallback request failed`), with no fabricated HTTP status or raw network error text. Their classification and source-specific retry time survive SQLite reopen. Existing older generic transient records remain unknown rather than being guessed to be timeouts. A transient fallback failure backs off for one minute independently of the native denial; the failed source's deadline is retained separately from the next opportunity to try another source. Changing or reading the lyrics view does not renew either deadline or bypass a server 429.

LRCLIB HTTP 429 and 503 responses also establish a **profile-wide provider cooldown** in SQLite, shared across tracks and account switches without sharing lyric documents. Both statuses honour the existing bounded `Retry-After` seconds/date parser (one minute when absent/invalid; the parser's existing 24-hour upper bound remains). Track changes, repeated reads and fallback-setting toggles do not shorten or renew that deadline. LRCLIB wire admission is serialized and rechecks the cache/cooldown after waiting, so concurrent tracks do not burst after a denial. Fresh cached lyrics still win; stale cached text remains available with an honest refresh warning. Native lyrics are independent and can still succeed. This reduces avoidable requests but cannot eliminate first-time rate limits or repair an upstream outage.

The production boundary is `music.Service` (`Get`, `PlayEntity`, `Action`, `Snapshot`, `Connect`), not direct provider/HTTP/SQL calls or provider parsing in the TUI. `Get` supports album, track, artist, playlist, collection, lyrics and artwork with typed values and `ReadState` coverage (`Parts`, layer, ready/pending/partial/stale/unavailable, validation times and sanitized `Problem` including retry/provenance). `LocalOnly` never admits provider I/O; `PreferLocal` uses fresh local data before bounded refresh; `Revalidate` requests validation but does not discard a good stale result on failure. Callers request only needed parts: `Get(TRACK)` assembles track/album/artists/artwork reference and the *known* lyrics component shape; unrequested or not-yet-loaded lyrics may remain pending, and refusal does not fabricate lyrics. `Snapshot.Details` carries the same assembled track shape for playback. UI selection preview uses local Get first; provider admission is explicit, not a web fallback in the rendering path. See [data flow](docs/DATA_FLOW.md).

Orchestration, typed retrieval, playback coordination and white-box tests now live in `internal/music/service`, not a monolithic `internal/app` service. `internal/app` builds runtime configuration, locks, database and providers, wires MPRIS and owns shutdown. `internal/music` defines domain types and read ports: `LibraryProvider` handles reads, while `LibraryAuthorizer` is optional for providers that support grants. The service does not import concrete providers, playback, library authorization or keyring implementations (AST import tests guard this). `internal/providers/spotify` adapts native raw metadata and constructs the saved-library client, `internal/providers/lrclib` implements the lyrics client, and `internal/providers/demo` holds fixtures. Provider-specific private wire modules remain behind the Spotify adapter, not necessarily in one physical folder; `internal/assets` owns raw artwork assets. The offline `alternative:track:one` fixture proves typed metadata Get, cached lyrics and PlayEntity without Spotify IDs/wire. For focused tests use `go test -race ./internal/music/service`.

`n`/`p` and OS media controls provide next/previous. `e` appends the selected track to the queue; **Ctrl-E** puts it first among queued additions without interrupting current playback or resuming paused audio. Repeated Ctrl-E actions put the most recent selection first; existing queued tracks (including duplicates) retain their order. These additions play before the remaining context. After success the bottom bar confirms `enqueued: Artist — Title` or `queued next: Artist — Title` (title only when the artist is unknown). The dispatched track supplies the message even if selection moves; failed actions retain error feedback. Both selection actions are browsing-only; editors, artwork and other panels keep their own focus. Search, URI entry, artist choices, Help, errors, lyrics-source settings and authorization reuse the bottom selection area; closing a panel restores the preview and cached images. Help/errors/choices page within the panel. Long authorization URLs may expand the panel within screen bounds. Text editors keep ordinary shortcut letters as text, show the end of long input, and never start network work merely from typing. Saved-library authorization requires menu selection and explicit confirmation; it never launches a browser automatically.

**a** uses verified artist IDs from track credits (or one explicit bounded track-metadata lookup when needed), never a name search or follow action. On Home's artists column it opens the selected followed artist; on saved albums it opens only an unambiguous single credited artist with a known ID and name. For ambiguous albums, open a track first. This shortcut does not change playback; artwork and text inputs retain their own keys.

The loaded-track header keeps artwork, PCM spectrum/lyrics, labelled metadata and
playback progress in its media band. Plain focused/inactive headings lead into the
browser panes. The final row holds status/error text on the left and compact per-app
volume and theme-colored connection indicators on the right: ● connected, ○ offline,
◇ demo. Connection state uses icons rather than repeated words; Help explains the
legend. Narrow screens retain the connection glyph while shortening message text
and omitting the volume cluster when necessary. Full shortcut lists live in Help.

The normal header reserves the same rows while idle, playing and paused. Progress
replaces the idle band's bottom divider instead of inserting rows above the browser;
there is no separate obsolete top progress-header divider. Compact layouts keep
shuffle/repeat feedback in the status row when no higher-priority message is present.

A first native cover upload is transmitted without placing it; the previous image stays visible until the complete replacement has been sent and placed. Only then is the old placement removed (or old main-image pixels freed). Already uploaded covers remain placement-only on revisits. This changes terminal command ordering, not retrieval/cache policy or image quality; actual terminal visuals still require user-side verification.

When no track is loaded, the original nine-line Slant Relief zarlamp wordmark is
centered by the shared logo band: one blank row above and below, then one thin rule.
Library pane headings follow directly, matching chat's spacing and heading grammar.
Narrow screens use a one-line identity without reserving a tall empty banner. Idle
feedback such as “nothing playing” uses the status row; paused tracks retain their
loaded media header. Preview visibility still follows `v`.

On startup, the browser restores the last successfully played track and its saved context row from account-scoped SQLite. It restores selection only—no playback, queue replay or authentication is started. Duplicate tracks keep their exact occurrence. A fresh profile stays on Home, and any navigation/input before the local read completes wins over the restore.

Ghostty/Kitty artwork pixels are reused during navigation and **f** artwork toggles. Main and selection images use disjoint IDs; deletion uses Kitty's owned-ID `d=i`/`d=I`, never global `d=a/A`. Resize triggers an immediate and a 150ms settled reupload. Non-overlapping bottom editors keep header artwork visible; expanded panels hide only overlapping placements and retain their pixels for reuse. Other terminals use a text fallback. Fullscreen artwork keeps progress on row0, divider on row1, and `Artist - Album - Song` on row2; volume and connection remain in the bottom status row. **Row3 is blank**, then artwork starts at row4 with spectrum/lyrics filling the remaining space beneath it. Unlabelled Label/Released values overlay the image's lower-right with a small local theme-backed contrast surface; no full-width footer fill is added. Playlist titles remain centered, with album captions `Artist - Album`. Actual terminal appearance remains untested.

Artwork selection chooses the largest valid rendition actually supplied by native or Web API metadata, using dimensions and native size hints rather than taking the first image. It does not invent high-resolution URLs or upscale cached source pixels before sending them to the terminal. The existing 2048×2048 / 4-million-pixel decode safety limit remains; the terminal performs display scaling. The selected entity's canonical `Get` result supplies its metadata and artwork together; a later pane/snapshot lookup does not replace the cover. Newly observed playback metadata is persisted by the service and reused through that same boundary.

Colour roles come from the effective shared catalogue palette: neutral bold titles, muted labels, a readable selection surface, distinct focus accents, success for active playback, secondary duration/release accents, recoverable-warning colours and error colours for hard command/playback failures. A selected playing row keeps its selection treatment and activity marker rather than losing selection to the playing colour. Ordinary song titles and dates do not use warning colours. Panel headings and metadata preserve case-sensitive key hints and actual music/lyric text.

Shared chrome supplies plain pane headings, thin selection/activity markers, original-logo framing and a right-reserved status row. Selection colours span the text row while artwork retains its resource colours. Page and album titles remain neutral bold, and the focused pane retains its accent. Header and selection metadata share release/label roles. Help section headings and readable panel hints use the same restrained hierarchy without a permanent shortcut footer.

Font family, size and rendering remain terminal settings; this pass does not alter Ghostty or desktop-wide fonts. The TUI uses normal/bold weight and colour rather than assuming variable text sizes or requiring icon-font navigation glyphs. For an offline cell-rendering gallery, run `ZARLPLAYER_UI_GALLERY=/tmp/zarlplayer-ui-gallery go test ./internal/ui -run TestVisualGallery -count=1`. Fixture rendering is not a substitute for checking native artwork and font appearance in the actual terminal.

**y** cycles spectrum → lyrics → both → None → spectrum in normal and artwork views. None leaves the audio area blank and makes no lyric requests. With active lyric HTTP 503, only real PCM spectrum fills the audio area, including both mode; the HTTP diagnostic stays in the bottom status/error panel and cached lyric documents are retained internally. Without PCM there are no fabricated bars. In both mode the normal header shares a horizontal band, artwork → metadata → lyrics → spectrum, with no audio pane beneath the artwork. Compact lyrics keeps track/artist context above its text in the remaining lane, without moving the browser. Fullscreen artwork puts large artwork above equal-width lyrics (left) and real PCM spectrum (right). A requested lyrics part reads cached Spotify/LRCLIB documents before provider I/O; merely hovering a track does not request lyrics. Native Spotify `/color-lyrics/v2/track/{id}` is private, not a public Web API endpoint. When unavailable/refused, separately rate-limited LRCLIB is enabled by default where configured; it receives title, artist, album and duration, never Spotify credentials or track ID. **m → Lyrics source** opens the per-account local fallback setting; disabling it cancels active fallback requests. Fresh native text takes priority; stale normalized text remains available after source failure internally. HTTP 503 does not fail track metadata or audio. The **m** lyrics earlier/later/reset actions adjust synchronized highlighting by 100 ms per step, clamped to ±5000 ms. The effective lyric time is position minus offset. Preferences persist in account/track/source-scoped SQLite rows separate from provider lines; provider refresh does not erase them. UI applies changes immediately and coalesces owned writes for 150 ms, flushing on close within two seconds, without another Get or provider request. Unsynchronized lyrics instead page with PgUp/PgDown. Instrumental and unavailable results remain explicit. Provider coverage is unverified outside fake offline responses; authorization remains explicit through the menu.
Visible lyrics can be manually paged with PgUp/PgDown or scrolled with the wheel over the lyrics pane, including unsynchronized or stalled lyrics. Manual scrolling pauses synchronized auto-follow while retaining current-line highlighting; Ctrl-G resumes follow. Wheel events outside the lyrics pane do not change lyrics, and text/panel overlays retain their own inputs.

The Get-owned lyrics flight has a bounded 20-second lifetime, with independent eight-second native and fallback source budgets. A native source timeout can fall through while the overall request remains alive; user cancellation stops both sources. Missing fields in a partial playing-track snapshot are filled only from the same stored track identity before lookup. Failure ends in a typed temporary/unavailable state, not a permanently pending pane. The offline UI regression exercises the actual `Get(TRACK, LyricsPart)` notification path, a cached native403, the LRCLIB parser and store reopen, not only the direct lyrics adapter.

In normal browsing (not fullscreen artwork), selection uses **fixed five-row artwork plus a separate sixth duration row** above status/footer. The original PNG always fits the same ten-column by five-row box, regardless of known duration or item type; it never shrinks when a clock is shown. Known duration is centered beneath the art in the secondary accent; unknown stays blank. A complete matching album track snapshot may supply the album total. Beside it, track title, artist, album, label and release date occupy separate aligned rows; selection previews no longer show `added:` or `saved:`. Labels are muted; release date has its own secondary-accent value, never appended to the label. Generic “artist”/“album” type words and routine playlist counts are hidden. One divider separates the strip from lists. **v** hides it without discarding cached artwork; input editors keep `v` as text. Small terminals omit the preview when fewer than 22 rows or 30 columns are available. RAM/native/disk caches remain bounded, full PNG quality is retained, and list scroll lookahead still shows three upcoming rows when space permits.

Track views use `#`, `title`, `artist`, `album`, optional `added`, and `duration` columns. Artist and album share the available width instead of being fixed to twelve characters. Added times are relative, such as `3h ago` or `2w ago`, with approximate 30-day months and 365-day years; future timestamps use `in …`. The column hides when every date is unknown or space is constrained. Added dates are entry-specific, including duplicate tracks, not global track metadata. The playing track has a distinct colour/play marker. Unsupported/unavailable placeholder rows are hidden from browsing and the context started there without deleting the underlying snapshot.

Opened album track lists give titles priority rather than using the playlist's repeated-metadata allocation. With no added-date column, the title has 32 cells at 80 columns, 48 at 100, and 60 at 120; the number column grows only as needed. Artist, album and duration remain visible where space permits. Playlist views keep their wider artist/album allocation.

The Home view has independent **playlists / artists / albums** columns, sourced from actual followed/saved membership rather than playlist metadata. Artists and albums default to case-insensitive alphabetical order; **t** cycles A–Z, Z–A and original order without changing the highlighted item's identity. Playlist order and album track order are untouched. Opening an artist shows their own album-level credited releases, not guest appearances. The heading remains **albums**. All reads use the same typed `Get` boundary, which returns `ReadState.Layer`. When that layer is memory or SQLite, the TUI immediately consumes additional locally available pages through the same `Get` contract with `LocalOnly` policy. A local miss stops that expansion without HTTP; provider pages remain demand-driven near the end of the list. Sorting covers the loaded catalog only until all provider pages have been obtained. Cached pages remain available during a cooldown, without bypassing it. The right-hand **tracks** pane follows the selected album on terminals at least 70 cells wide, using the same cache/store-first Get contract; browsing does not play, follow or change playback. Narrow screens retain one album column. Failed refreshes retain valid pages or an honest saved-album fallback, and Home albums remain saved-only. A successful new page-zero check invalidates older pages for freshness without deleting prior complete data; Spotify supplies no verified delta feed. No alternate identities or endpoint probes are used.

For comparison, RIFF v14's SpotifyDomain uses the official `get_an_artists_albums` API and ApiService `cached_paginated` offset/limit requests. Neither application is immune to rate limits. Zarlamp consumes known local pages without requiring scrolling, while missing remote pages use the documented maximum of ten releases per request and remain demand-driven. A genuine first request may still receive HTTP 429; the observed account-wide cooldown persists and applies to later artists.

## Mouse browsing

The wheel scrolls the list under the pointer by three rows without changing
keyboard focus, selection, preview target or playback. Library and Catalog Search
columns, artist albums and loaded album songs, and track/search/queue tables have
independent viewports. Browsing near the loaded end can request another page
through the same bounded cache/cooldown-aware path as keyboard browsing.

Left-click a row to select it and focus its pane; click that already-selected row
again to open or play it, just like Enter. A column-heading click changes focus
only. Keyboard list navigation returns to following the selected row. Empty
padding, separators, status/footer and the preview are not activation targets.

Lyrics retain their existing pointer-wheel scrolling and follow controls. Help
and error panels accept wheel scrolling over their text body, but clicks cannot
activate dialogs, authorization, input editors or settings. Mouse input does not
seek, change volume, close artwork, or click through an overlay. Right clicks,
releases and pointer movement alone do nothing. All keyboard controls remain.

## Desktop media controls

Normal mode registers `org.mpris.MediaPlayer2.zarlplayer` on the user session bus for OS Next/Previous/Play/Pause, seek, metadata and per-player volume. It does not replace another owner of that name. `+`/`-`, MPRIS volume and PulseAudio/PipeWire per-stream volume notifications refer to this app's stream, not the system master volume. `--no-mpris` disables registration; demo and isolated PTY smoke tests never register on the live desktop bus. Physical media-key routing and live mixer behavior still require user-side verification.

MPRIS exports already-cached artwork as a private local `file://` PNG (at most 8 MiB), using only `Get(ARTWORK, LocalOnly)`: it never starts an artwork download. Cache misses back off up to 30 seconds; the current remote image URL remains the fallback until a local image is ready. Track/account changes invalidate the previous export. Normal shutdown joins the worker and removes its temporary directory; a forced kill can leave that private temporary file for OS cleanup.

The companion `../ricing/player/README.md` documents the optional Niri/Ghostty launch-or-focus shortcut (**Mod+Alt+M**), reversible installer and explicit Action Deck listening/visualizer actions. These require separate desktop deployment. The active spectrum-only bar and Z control-centre icon are preserved; custom media-widget priority does not change Noctalia's native media-key routing.

## Search — local first

Press **s** (or **m → Search**) and submit your query with Enter. Search checks
local data first: on Library it filters saved playlists, artists and albums across
all columns; if none match, it checks cached tracks. Other pages start with the
cached-track search. A local hit stays local and makes no catalog request.

Only when there are no browsable local matches does the same search automatically
fall back to Spotify's full artist/album/track catalog, including unsaved artists.
**/** is a compatibility alias for this same workflow, not a separate online mode.
Empty/canceled/invalid queries and failed local reads do not start a catalog
request. Changing pages, accounts or searches discards obsolete results.

Tab or left/right changes the result column. Enter opens an artist's releases or
an album, or plays a selected track; **e** queues a selected track. Backspace
returns to the source/query/results and cursor after browsing. Further catalog
pages are requested only as you deliberately browse near the loaded results.

Live catalog search reuses the existing read-only Web API authorization: connect
playback, then **m → Authorize saved library** if prompted. It does not add scopes,
follow artists, save albums or mutate library membership. Each request returns
up to ten items per type; paging stops at Spotify's offset limit. Search pages
are account-scoped, cloned and cached only in bounded RAM for one minute; query
text is not written to SQLite request/backoff keys or metadata logs. Existing
Web API cooldowns apply across queries. Demo mode searches its offline track
fixtures only. Live Spotify access still requires your explicit account test.

## Cache and request behavior

- SQLite at `<data-dir>/library.sqlite` stores account-isolated, complete context track snapshots atomically; failed refresh retains the last successful contents and does not advance freshness. New full album/track context writes default to seven-day validation, ordinary playlists to one hour, and explicitly weekly playlists to seven days. Existing saved-playlist metadata-index validation is 30 minutes; saved-album/followed-artist catalogs and artist album pages validate after 24 hours.
- Cached content appears first during one coalesced refresh. Missing snapshots trigger bounded fetching; menu Refresh cannot bypass server cooldowns. Saved-playlist index and full snapshots are separate, so a newly discovered playlist is not false empty. An unchanged native revision skips item download. If the before/after revision changes during a resolve, that job retries once after a short cancelable delay, without storing mixed pages. A second change or any permission/network failure retains the last valid cached snapshot and warning; missing revisions and HTTP errors are not automatically retried by this mechanism.
- Track metadata is deduplicated by account and track URI: a bounded 512-entry memory cache is followed by SQLite `track_metadata`, then native batches of up to 50 for only missing or stale objects (seven-day TTL). Complete validated batches are saved as they succeed, even if a later batch fails; no partial context is published. Reused tracks can be served across contexts and restarts. Old context rows can backfill missing object metadata; `AddedAt` stays on the individual context entry, not the reusable track object. Corrupt rows are treated as misses and repaired; SQL timestamps are monotonic, so older refreshes cannot overwrite newer data.
- Artist album pages are stored separately as verified account-scoped SQLite pages. Normal UI fetches only the requested 10-item page, starting at offset zero; a fresh page needs zero provider requests. A successful page-zero refresh makes older pages stale for freshness decisions but does not discard the previous complete catalog as a failure fallback. Only a truly complete replacement may supersede that catalog. The legacy bounded full-catalog compatibility path compares complete membership with SQL to upsert changed rows and remove missing releases; the artist endpoint is **not** a verified delta feed and cannot stop at the first known album. Context track rows likewise upsert changed entries only. TTL validation still requires occasional provider requests.
- An artist's **albums** view requests their albums, singles and compilations—not Spotify's `appears_on` guest-appearance group. A release qualifies only when that artist is actually credited at album level; joint releases remain included. The Home saved-albums collection is unchanged. Release-only pages have a distinct cache scope so old guest-appearance pagination offsets cannot be reused against the narrower query. A verified complete legacy catalog can be filtered locally without a request; a partial legacy page stays an explicitly incomplete fallback until refreshed.
- Explicit **y** requests use bounded RAM and SQLite lyrics caches. Spotify and LRCLIB documents, failures and retry deadlines are keyed separately by account/source; a Spotify 403 does not suppress independent fallback. Cached lyric records include normalized `OffsetMS`/`OffsetSet` from separate local preferences; these are not provider timestamps or new source requests. The account's fallback setting is local SQLite data, defaulting to enabled when configured and unset. Successful documents are fresh for 24 hours; stale text remains available during refresh and on failures. A 404 backs off one hour, 403 five minutes, 429 its persisted Retry-After. Exact metadata/track identity is checked before caching. Disabling LRCLIB stops lookups and cached publication but retains documents on disk. Raw response bodies/error strings and tokens are not persisted. Plain lyrics/music metadata and timing preferences live in SQLite; credentials/OAuth tokens remain only in OS-keyring namespaces.
- HTTP429 Retry-After is respected, not made impossible. Saved-catalog and artist cooldowns persist per item; an observed Web API429 also establishes an account-wide SQLite API cooldown, so moving to another artist or selecting menu Refresh does not bypass it. Fresh cached data remains usable. The native service-host cooldown JSON is an additional separate guard. Metadata waits do not hold the audio-control mutex. Initial concurrent requests or a previously unobserved server limit can still produce a429.
- Shared `operations.Manager` limits admitted resource jobs to 64 across context/native metadata, track, lyrics, artist pages and saved catalogs; artwork has its own asset path. A foreground last-waiter release cancels its job unless explicitly retained for background/SWR work. Resource deadlines are scoped, not universal timeouts: context and track 30 seconds, lyrics 20 seconds (native and fallback eight seconds each), artist pages 40 seconds, native playlist index 30 seconds, saved catalog 60 seconds, asset load 10 seconds and artwork HTTP eight seconds. Local budget expiration is a typed retrieval timeout with a one-minute SQLite `operation_backoff`, distinct from persisted actual HTTP cooldowns; cancellation is not a timeout and capacity rejection is not a fabricated HTTP 404. Token admission is cancellation-aware without holding an owner mutex across HTTP/keyring calls.
- Collection and playlist pending results carry `Updated` completion notifications; the browser uses one owned await rather than a two-second polling loop. Selection preview does not set its own negative TTL; known failed selections latch until intent changes, avoiding repeated Get at 30 Hz, while service policy owns `RetryAt`.
- Artwork is stored as one prepared asset: original PNG pixels plus versioned metadata (dimensions, byte hash and the fixed text fallback), linked by the music record's saved artwork reference. The fallback is prepared once from the decoded ingest pixels—not generated by the TUI while scrolling. After restart, a valid matching prepared record is loaded without decoding or recompressing the PNG. Older image-only cache entries are prepared once locally without another download; missing or damaged prepared metadata is repaired from a valid local image. The 1 GiB budget includes image and metadata bytes and counts their pair as one asset. Memory holds up to 64 assets / 32 MiB of raw PNGs; the disk cache in `<data-dir>/artwork` defaults to **1024 MiB (1 GiB) / 8192 assets**, with LRU touches at most hourly. Set `--artwork-cache-mib` (16..8192) and `--artwork-cache-entries` (1..65536) to change it; `0` uses defaults. Background playlist/album warming prepares only on-demand referenced covers within the budget, through the same owner. It does not crawl the account or download audio. Eviction removes each image and its metadata together.
- Selection submits one entity `Get` immediately with its metadata and artwork projection (and tracks for the artist album pane). Both views consume that same normalized result. `Result.Artwork` contains validated full pixels, dimensions and stored prepared fallback rows, or an explicit unavailable/partial component. The preview merely retrieves these rows for text-only terminals; native Kitty/Ghostty still receives the original full-resolution PNG, never the text fallback. Runtime cell fitting and native protocol encoding remain presentation work cached per asset/geometry. Within the service, RAM and prepared disk hits bypass the 150 ms cancelable network quiet period; only a missing asset waits before HTTP, and disk is rechecked before downloading.
- Volume commands touch only the app stream. Independent playlist polling may report a background refresh failure; its original cause is retained and labelled as playlist refresh, not a volume failure. Warnings use the message lane in the final row, beside compact volume and connection indicators at bottom-right. **d** uses a dedicated logs-only heading and navigation hint, not a permanent shortcut footer. Foreground command and playback failures take precedence; **m → Error details** opens complete refresh details when available.
- Playlist names/descriptions are converted to bounded plain display text: tags/comments are removed, entities decoded, script/style contents omitted. No HTML/XML is executed or rendered; stored metadata is unchanged. The image loader separately validates real PNG/JPEG bytes and rejects markup responses.
- A per-data-directory lock prevents a second player from creating duplicate audio/schedulers.

Default data: `$XDG_DATA_HOME/zarlplayer` or `~/.local/share/zarlplayer`; `--data-dir` chooses an isolated profile. Playback session secrets live in the profile-scoped desktop Secret Service keyring; a legacy encrypted `session.enc` may remain for migration. Music metadata and cached lyrics themselves are not encrypted. Closing is not logout; account-private data remains cached. Separate logout/purge UI is not implemented yet.

## Current limits — intentionally explicit

- Real playback pairing/audio/account compatibility remains to be tested by you; no live test was performed automatically. The separate saved-library grant and API compatibility are likewise untested until you explicitly select and confirm **Authorize saved library** after connecting playback.
- Spectrum bars come from both channels of a bounded decoded-PCM tap: a 2048-sample Hann-windowed FFT with 50% overlap and 28 logarithmic bands, producing up to 43 PCM-derived updates/second at 44.1kHz; UI sampling is 30Hz. Sub-bin-width frequency bands interpolate neighbouring measured magnitudes rather than remaining permanently blank. There is no fabricated animation, silence floor or system-wide recording. Paused, silent or stale data is blank, and the offline demo has no audio-derived bars. Live timing/appearance still needs verification on the user's terminal.
- Global Spotify artist/album/track search is implemented through the opt-in read-only Web API grant; live access remains unverified. Likes/writes, remote-device transfer and richer settings are not implemented. A 403 remains access denied, not confirmed empty; no automatic authentication or credentials change is performed. Native private Spotify lyrics 403 is likewise not fixed by the optional LRCLIB source.
- Queue view currently shows explicit additions; the selected context continues automatically after those additions. Full context/history presentation and persistent paused-session restoration are follow-ups.
- Context resolution is bounded to1000 items /40 pages. Unsupported items retain placeholder positions in cached snapshots but are hidden from track views and their playable context.
- Weekly policy uses seven days from last successful validation, not a timezone-aware provider update calendar yet.
- Low-level engine session/player components are embedded; no daemon process or REST bridge is launched. Upstream exposes no public native-loop join; the app synchronously stops output and joins its own workers/drainer. Live shutdown behavior still needs verification with audio active.
- MilkDrop/projectM and advanced playlist editing remain deferred. Spotify lyrics depend on native capability, permission and track coverage; LRCLIB is optional, community-maintained and has no guaranteed coverage/licensing. No live Spotify or LRCLIB lyrics requests were performed in offline verification.

## Verification

```sh
go test ./internal/operations ./internal/library ./internal/music/service ./internal/ui
go test -race ./internal/operations ./internal/music/service ./internal/ui
go test -race ./...
go vet ./...
go build -o bin/zarlplayer .
python3 scripts/smoke_terminal.py bin/zarlplayer
dbus-run-session -- env ZARLPLAYER_TEST_DBUS=1 go test -race ./internal/mpris
python3 scripts/test_pulse_regression.py
```

Tests use temporary SQLite/vault fixtures, fake keyring commands, synthetic PCM tones/silence and local mock HTTP servers, not Spotify credentials. MPRIS integration tests run only on a private `dbus-run-session` bus. The PTY harness checks the staged binary's tables, artwork upload reuse/fullscreen placement, input focus (including retired shortcuts as ordinary typed text), preview labels, browse back, jump-to-current, app-volume keys, menu navigation and disabled reasons, resize, instance exclusion, disconnected startup, Ctrl-Q quit and terminal restoration; lyrics/spectrum smoke is offline only, not a Spotify or LRCLIB provider test. It always reaps its child processes and passes `--no-mpris`. Live access and visual behavior remain unverified.
The external `github.com/jfreymuth/pulse` v0.1.3 dependency is resolved to the repository's [scoped playback patch](../../../third_party/pulse/PATCHES.md). It conserves server-granted byte credit across track-change stop/flush/restart, fences stale reads, and avoids blocking protocol replies on audio reads. The replacement also applies with `GOWORK=off`; a standalone module archive does not contain the sibling fork, so build from this repository rather than assuming independent `go install ...@version` support. The Pulse regression script runs black-box tests against a private synthetic protocol server, including the exact 4320192/4194304 buffer case, 128-byte restart, repeated track-style resets, stale EOF and shutdown. These checks do not establish audible live playback or account compatibility.

Design: [PRD](docs/PRD.md), [architecture](docs/ARCHITECTURE.md), [UX](docs/UI_UX.md), [authentication](docs/AUTHENTICATION.md), [implementation status](docs/IMPLEMENTATION.md).

See [NOTICE.md](NOTICE.md) and `LICENSES/` for GPLv3 engine and native-dependency distribution considerations before redistributing a combined executable.
