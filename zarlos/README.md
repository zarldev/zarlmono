# zarlOS

zarlOS is the umbrella for OS-level tools and first-party desktop applications.
The applications remain independently buildable binaries; they share infrastructure
with the rest of zarlmono through `zkit`, not through each other's internals.

```text
zarlos/
├── go.mod                  # github.com/zarldev/zarlmono/zarlos
├── cmd/zarlos/             # system helper: version, fetch, health, theme, palette
└── apps/
    ├── zarlchat/           # separate Go module: WhatsApp messaging TUI
    └── zarlplayer/         # separate Go module: foreground music player
```

Application module paths are `github.com/zarldev/zarlmono/zarlos/apps/<app>`.
Reusable TUI, appearance, image, credential and lifecycle functionality belongs in
`zkit`. OS-specific integration belongs here. Application domain logic stays in
the owning app. Add future applications under `apps/` as their own modules when
separate dependency/build boundaries are useful.

## Build and verify

From the **zarlmono root**, using the Go version declared in `go.work`:

```sh
go tool task zarlos:check  # checksums, build, vet and tests for all three modules
go tool task race:zarlos   # race tests for all three modules

# Build without installing or connecting an account:
go build -o bin/zarlos ./zarlos/cmd/zarlos
go build -o bin/zarlchat ./zarlos/apps/zarlchat
go build -o bin/zarlplayer ./zarlos/apps/zarlplayer
```

To install the system helper, use `go tool task zarlos` (unchanged `$BIN_DIR`,
default `~/.local/bin`). For the desktop apps use `go tool task zarlchat` or
`go tool task zarlplayer`. These build as the invoking non-root user in a
temporary directory, then install to `/usr/local/bin` by default without
launching the apps. Set `ZARLOS_APP_BIN_DIR` to choose another destination,
including a path with spaces. A writable destination is installed without sudo;
otherwise only the final `install -D` command uses `sudo -A` (configure sudo
askpass if prompted). Existing directory permissions are not changed. The apps
also retain their own Makefiles, which build into local `bin/` directories.

The root `go.work` explicitly registers all three modules. A command such as
`go test -C zarlos ./...` **does not cross into the nested app modules**. Root
build/vet/test/lint tasks and CI enumerate them separately.

The apps currently use shared packages newer than their pinned `zkit v0.22.0`
release. Build with workspace mode enabled; standalone module publication and
`go install ...@version` need a compatible published zkit version first. No
committed local `replace` directives or app-local `go.work` files are needed.

### Platform dependencies

The current apps target Linux. The player requires CGO, a C toolchain,
`pkg-config`, and development libraries for ALSA, Ogg, Vorbis, FLAC and mpg123.
On Debian/Ubuntu these are `libasound2-dev libogg-dev libvorbis-dev libflac-dev
libmpg123-dev`. Control tests also require `dbus-daemon`: they start and stop
private session buses rather than using the desktop bus or skipping coverage.
CI installs these prerequisites for player builds and suite race tests.
Playback uses PulseAudio or PipeWire's PulseAudio server; authentication uses
the desktop Secret Service keyring. Offline tests do not require account pairing.

See [chat documentation](apps/zarlchat/README.md) and
[player documentation](apps/zarlplayer/README.md) for runtime requirements,
optional media tools, offline demos and explicitly initiated authentication.
The system helper integrates with the existing desktop configuration. `zarlos theme`
stages an embedded, versioned installer and its eight theme assets into a temporary
directory, runs it with a two-minute deadline, then removes that directory. It does
not execute a script from a home-relative ricing checkout.

### System-helper display and theme commands

`zarlos fetch` centers the configured fastfetch logo and information block. It
accepts only `--pipe`, `--logo none`, `--logo-padding-top 0..1000`, and help;
configuration, module, command and arbitrary passthrough options are rejected.
The display process is bounded to 30 seconds and canceled on interrupt or SIGTERM.
For advanced fastfetch options use `command fastfetch ...` to bypass the shell's
`fastfetch='zarlos fetch'` alias.

Use `zarlos theme --dry-run` to inspect planned changes before `zarlos theme`.
The installer backs up changed files and prints the backup directory. Recovery
currently uses the versioned shell installer, not a `zarlos theme --restore`
subcommand:

```sh
bash zarlos/cmd/zarlos/theme_assets/install-night-instrument-cli.sh --restore /path/to/backup
```

Restore refuses to overwrite files changed after installation unless explicitly
passed `--force`. Run it from a retained source checkout; the staged installation
copy is temporary. Optional verification still lives in the separate ricing
checkout (`~/src/ricing/verify-night-instrument-cli.sh`) and is not bundled or
invoked by the helper.

## Migration and runtime state

Sources were imported from the standalone `zarlchat`, `zarlplayer` and
`zarlos/zarlos` directories. Their original directories are retained as backups;
new development belongs here. Binaries, Python caches and `.zarlcode` session
metadata were not imported. Historical design records in each app's `docs/`
directory describe earlier decisions; the current layout is documented here and
in the app READMEs.

The system-helper import preserves the external copy's subprocess deadlines,
child exit-code propagation and CLI regression tests. Follow-up cleanup fixes
lint findings and migrates tests to external packages without removing their
scenarios. Player CLI composition now lives in `internal/cli` behind an in-process
`Run` entry point. The nested modules are covered by the repository's full-tree
test-policy check; remaining findings are not exempted or silently disabled.

Application names, data-directory defaults, keyring identities and appearance
app identifiers are unchanged. No credentials, chat history, media caches,
installed binaries or running services are migrated or modified. Workspace-scoped
appearance preferences still depend on the selected working directory; pass the
same `--workspace` value to retain that scope when launching from a new location.
The chat focus/launch script resolves its app-local binary relative to the script;
existing desktop shortcuts must be updated separately if they use the old path.

## Licensing

Preserve each application's dependency notices. In particular, zarlplayer embeds
GPLv3 go-librespot components: see [NOTICE](apps/zarlplayer/NOTICE.md) and the
bundled [license](apps/zarlplayer/LICENSES/go-librespot-GPL-3.0.txt). The repository's
MIT license does not make the combined player executable MIT-only. Distribution
and release automation are not part of this source migration.
