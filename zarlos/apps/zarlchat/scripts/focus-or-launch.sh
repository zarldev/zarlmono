#!/bin/sh
# Used by the Niri shortcut: focus zarlchat if open, otherwise launch it.
set -eu

windows=$(niri msg --json windows)
window_id=$(printf '%s\n' "$windows" | jq -r '
    [.[] | select(.app_id == "com.mitchellh.ghostty" and .title == "zarlchat · WhatsApp")]
    | first | .id // empty
')

if [ -n "$window_id" ]; then
    exec niri msg action focus-window --id "$window_id"
fi

exec ghostty -e "${ZARLCHAT_BINARY:-/usr/local/bin/zarlchat}" --workspace "$HOME"
