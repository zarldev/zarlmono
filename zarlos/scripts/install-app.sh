#!/usr/bin/env bash
set -euo pipefail

case "${1:-}" in
  zarlchat|zarlplayer) app=$1 ;;
  *) echo 'usage: install-app.sh zarlchat|zarlplayer' >&2; exit 2 ;;
esac
if [ "$#" -ne 1 ]; then
  echo 'usage: install-app.sh zarlchat|zarlplayer' >&2
  exit 2
fi
uid=$(id -u)
if [ "$uid" -eq 0 ]; then
  echo 'build and invoke this installer as a normal user, not root' >&2
  exit 1
fi

cd "$(dirname "${BASH_SOURCE[0]}")/../.."
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
trap 'exit 129' HUP

printf 'building: %s (as uid %s)\n' "$app" "$uid"
go -C "zarlos/apps/$app" build -trimpath -o "$stage/$app" .

dest=${ZARLOS_APP_BIN_DIR:-/usr/local/bin}
printf 'installing: %s/%s\n' "$dest" "$app"
if [ -d "$dest" ] && [ -w "$dest" ]; then
  install -m 0755 "$stage/$app" "$dest/$app"
elif [ ! -e "$dest" ] && mkdir -p -- "$dest" 2>/dev/null; then
  install -m 0755 "$stage/$app" "$dest/$app"
else
  sudo -A install -D -m 0755 "$stage/$app" "$dest/$app"
fi
printf 'installed: %s\n' "$dest/$app"
