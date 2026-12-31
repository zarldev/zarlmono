#!/bin/sh
# Keep the prototype independent of the production workspace.
set -eu
workspace=$(pwd -P)
cd "$(dirname "$0")"
# Never substitute the parent monorepo's checkout for released dependencies.
export GOWORK=off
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
