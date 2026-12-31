#!/bin/sh
# Run the desktop with the harness from the same checkout.
set -eu
workspace=$(pwd -P)
cd "$(dirname "$0")"
# Ignore unrelated parent workspaces. Opt out for release comparisons.
if [ "${GOWORK:-}" != off ]; then
    export GOWORK="$PWD/go.work"
fi
if command -v fc-match >/dev/null 2>&1; then
    font=$(fc-match -f '%{file}' 'JetBrainsMono Nerd Font Mono:style=Regular')
    if [ -r "$font" ]; then
        set -- -mono "$font" "$@"
    fi
fi
# The Fedora runtime ships the versioned library without a development symlink.
if [ -r /usr/lib/libghostty-vt.so.0 ] && [ -r ../../build/desktop/ghostty-1.4.0/include/ghostty/vt/terminal.h ]; then
    export CGO_LDFLAGS_ALLOW='^-l:libghostty-vt\.so\.0$'
    exec go run -mod=readonly -tags ghostty ./cmd/zarlcode-desktop -workspace "$workspace" "$@"
fi
exec go run -mod=readonly ./cmd/zarlcode-desktop -workspace "$workspace" "$@"
