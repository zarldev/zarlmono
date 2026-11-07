# Implementation status and migration

Originally built as a standalone project in `~/src/zarlplayer`, this application now lives in `zarlmono/zarlos/apps/zarlplayer`, module `github.com/zarldev/zarlmono/zarlos/apps/zarlplayer`. It remains a standalone binary with its own `go.mod`; the root monorepo `go.work` selects shared zkit packages. Earlier design records describe the pre-migration layout and proposals; see the app README and [suite README](../../../README.md) for current usage.

Implemented: Charm v2/Ultraviolet UI, zkit theme/lifecycle/encrypted vault, foreground native session/audio adapter, selected context plus explicit additions, local controls/auto-next, saved-playlist index discovery, SQLite complete snapshots, stale-while-automatic-refresh/coalescing, explicit weekly policy, native batched track metadata, revision checks, persisted per-host cooldown, cached artwork, F4, saved search and offline demo.

Still unverified: live pairing, target Premium account/protocol/permissions, actual audible output/seek/volume and shutdown with active audio. No live login/API test or credential migration was run. Still missing: actual PCM spectrum, remote search/library writes/device transfer, full queue/context display, persistent paused-session restore, logout/purge UI and calendar-aware weekly scheduling. See README for exact behavior and user-run verification.

Dependencies are pinned in go.mod/go.sum. Workspace builds use the monorepo's zkit source without a committed local replacement; the apps currently require shared packages newer than their pinned zkit release. Native codecs are dynamically linked; go-librespot is GPLv3. Review NOTICE/license obligations before distribution. No existing Spotify player was replaced or stopped.
