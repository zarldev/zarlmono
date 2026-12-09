# Local Pulse playback patch

Base: `github.com/jfreymuth/pulse v0.1.3`, module checksum
`h1:bc5TdxiB8E+2INnFjFWWgyfgXtz2IyNNNCX+Wt/ZD14=`.
The production Go sources, examples, upstream README and MIT license were copied
from that release; upstream tests were not imported. Application-owned public-API
regressions live in `zarlos/apps/zarlplayer/internal/playback/pulse*_test.go`.

## Changes

- Playback credit belongs to the server stream, not to a track or local running
  state: `CreatePlaybackStreamReply.Missing + sum(REQUEST.Length) - bytes sent`.
  Stop, EOF, pause and flush retain unspent credit. Start never invents a new
  target-buffer grant. This prevents accumulated overfeeding when go-librespot
  stops/flushes/restarts the same output for a new track.
- One source reader worker runs per stream. Protocol notifications accumulate
  credit without waiting for that worker. A generation fence rejects obsolete
  read results, including errors/EOF. A submission gate orders already-committed
  writes before Stop returns, without holding state/credit locks over socket I/O.
  Pause/resume retains the same generation and buffers valid in-flight samples;
  an EOF tail remains playable when the corked stream resumes.
- STARTED notification is nonblocking; Start waits also end on stop, EOF/error,
  close or connection loss. Immediate post-create grants survive registration.
- `PlaybackStream.Done` provides an explicit worker-completion wait path. Volume
  workers start only after successful construction and terminate on close/loss.
- Protocol callback installation is synchronized; every terminal read-loop error
  notifies the owner. Packet write failures, including short header/payload
  writes, close the transport and reject subsequent packets. `proto.Client.Done`
  exposes protocol-reader completion for an explicit owner wait path.
- The fork requires the repository's Go 1.27 toolchain. Recording, formats and
  unrelated protocol schemas retain their upstream implementation.

## Borrowed reader and shutdown contract

Pulse borrows `Reader`; it cannot forcibly cancel arbitrary user code inside
`Read`. Stop invalidates results without waiting for that call. Close stops new
reads and returns without waiting for an in-progress borrowed read. The reader's
owner must arrange for it to return before awaiting `Done`. There are no detached
per-read goroutines or periodic stream-restart workarounds. This patch does not
claim to repair go-librespot's independent source-cancellation limitations.

## Integration and verification

`zarlos/apps/zarlplayer/go.mod` replaces the external module with this directory,
so repository builds resolve the fix with or without workspace mode. This is not
a published fork: a standalone zarlplayer module archive does not contain its
sibling `third_party` directory. Build/distribute from the repository and retain
this source and license; use a published patched dependency before promising
standalone `go install module@version` support.

From the repository root:

```sh
python3 zarlos/apps/zarlplayer/scripts/test_pulse_regression.py
GOWORK=off go vet -C third_party/pulse -structtag=false -unsafeptr=false ./...
go test -C zarlos/apps/zarlplayer -race ./...
```

The fork-only vet invocation excludes inherited numeric protocol-version tags
and the upstream format adapters' `reflect.SliceHeader` conversions. Those
upstream implementations were not rewritten for this playback fix; unrestricted
fork vet still reports them. App vet/lint retain their configured checks.

Regressions use a private synthetic protocol server and a private absent cookie,
not the desktop audio server, user profiles or provider accounts. Passing those
checks is not a claim of audible live playback verification.
