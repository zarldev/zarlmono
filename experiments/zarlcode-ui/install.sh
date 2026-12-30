#!/bin/sh
# Install the desktop only. Never replace the zarlcode terminal client.
set -eu
fail() { printf '%s\n' "$*" >&2; exit 1; }
[ "$#" -le 1 ] || fail 'Usage: ./install.sh [menu-workspace]'
workspace=$(cd -- "${1:-$HOME}" && pwd -P)
cd -- "$(dirname -- "$0")"
bin=$HOME/.local/bin
data=${XDG_DATA_HOME:-$HOME/.local/share}
app=$bin/zarlcode-v2
entry=$data/applications/zarlcode-v2.desktop
icon=$data/icons/hicolor/scalable/apps/zarlcode-v2.svg
# Exec uses desktop-entry quoting, not shell interpolation. Reject characters
# requiring special escaping instead of emitting a broken launcher.
case "$bin" in /*) ;; *) fail 'HOME must be absolute' ;; esac
case "$data" in /*) ;; *) fail 'XDG_DATA_HOME must be absolute' ;; esac
case "$app$workspace" in *[!a-zA-Z0-9_./@\ +:-]*) fail 'Unsupported character in launcher path' ;; esac
for file in "$app" "$entry" "$icon"; do
    if [ -e "$file" ] || [ -L "$file" ]; then
        [ -f "$file" ] && [ ! -L "$file" ] && [ -f "$entry" ] &&
            grep -Fxq 'X-Zarlcode-V2-Managed=true' "$entry" || fail "Refusing to replace $file"
    fi
done

export GOWORK=off
modules=$(go list -mod=readonly -m -f '{{.Path}} {{.Version}}{{if .Replace}} replaced{{end}}' github.com/zarldev/zarlmono/zarlcode github.com/zarldev/zarlmono/zkit)
[ "$modules" = 'github.com/zarldev/zarlmono/zarlcode v0.27.1
github.com/zarldev/zarlmono/zkit v0.27.1' ] || fail "Unexpected desktop dependencies: $modules"
headers=${GHOSTTY_INCLUDE:-../../build/desktop/ghostty-1.4.0/include}
[ -r "$headers/ghostty/vt/terminal.h" ] || fail 'Set GHOSTTY_INCLUDE to the Ghostty 1.4.0 include directory'
export CPATH="$headers${CPATH:+:$CPATH}" CGO_LDFLAGS_ALLOW='^-l:libghostty-vt\.so\.0$'
mkdir -p "$bin" "${entry%/*}" "${icon%/*}"
stage=$(mktemp -d "$bin/.zarlcode-v2.XXXXXXXX")
trap 'rm -f -- "$stage/app" "$stage/entry.desktop"; rmdir -- "$stage"' EXIT
trap 'exit 1' HUP INT TERM
go build -mod=readonly -tags ghostty -o "$stage/app" ./cmd/zarlcode-desktop
go version -m "$stage/app" | awk '
    $1 == "path" { app = $2 == "github.com/zarldev/zarlmono/experiments/zarlcode-ui/cmd/zarlcode-desktop" }
    $1 == "dep" && $2 == "github.com/zarldev/zarlmono/zarlcode" { code = $3 == "v0.27.1" }
    $1 == "dep" && $2 == "github.com/zarldev/zarlmono/zkit" { kit = $3 == "v0.27.1" }
    $1 == "=>" { replaced = 1 }
    $2 == "-tags=ghostty" { ghostty = 1 }
    END { exit !(app && code && kit && ghostty && !replaced) }
' || fail 'Desktop build metadata verification failed'
cat > "$stage/entry.desktop" <<EOF
[Desktop Entry]
Type=Application
Name=Zarlcode V2
Comment=Open the Zarlcode desktop workbench
Exec="$app"
Path=$workspace
Icon=zarlcode-v2
Terminal=false
Categories=Development;IDE;
X-Zarlcode-V2-Managed=true
EOF
if command -v desktop-file-validate >/dev/null 2>&1; then
    desktop-file-validate "$stage/entry.desktop"
fi
install -m 0644 zarlcode-v2.svg "$icon"
mv -fT "$stage/app" "$app"
install -m 0644 "$stage/entry.desktop" "$entry"
printf 'Installed %s\nMenu: Zarlcode V2 (%s)\n' "$app" "$workspace"
