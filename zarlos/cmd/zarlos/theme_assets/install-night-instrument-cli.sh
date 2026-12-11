#!/usr/bin/env bash
# Install the Night Instrument CLI theme: bat, delta, fzf, eza, btop, fastfetch.
# Reversible. Run --dry-run first to preview, or --restore <dir> to roll back.
set -euo pipefail

REPO_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLI_DIR="$REPO_DIR/night-instrument-theme/cli"
STATE_DIR="${XDG_STATE_HOME:-$HOME/.local/state}/ricing/night-instrument-cli"

DRY_RUN=0
RESTORE_DIR=""
FORCE=0

usage() {
    cat <<'EOF'
Usage: install-night-instrument-cli.sh [--dry-run]
       install-night-instrument-cli.sh --restore <backup-dir> [--force]

Installs theme/config files for bat, delta, fzf, eza, btop and fastfetch and
enables delta as the git pager via a single include in ~/.gitconfig.

  --dry-run         print planned changes without writing anything
  --restore <dir>   roll back a previous install from its backup directory
  --force           with --restore, overwrite files changed since install
EOF
}

while [[ $# -gt 0 ]]; do
    case "$1" in
        --dry-run) DRY_RUN=1; shift ;;
        --restore) RESTORE_DIR="$2"; shift 2 ;;
        --force) FORCE=1; shift ;;
        -h|--help) usage; exit 0 ;;
        *) echo "unknown argument: $1" >&2; usage; exit 2 ;;
    esac
done

sha() { sha256sum "$1" | awk '{print $1}'; }

# source-relative-to-CLI_DIR : absolute-destination
FILES=(
    "bat/night-instrument.tmTheme:$HOME/.config/bat/themes/night-instrument.tmTheme"
    "bat/config:$HOME/.config/bat/config"
    "delta/themes.gitconfig:$HOME/.config/delta/themes.gitconfig"
    "shell/night-instrument-cli.sh:$HOME/.bashrc.d/night-instrument-cli.sh"
    "btop/night-instrument.theme:$HOME/.config/btop/themes/night-instrument.theme"
    "btop/btop.conf:$HOME/.config/btop/btop.conf"
    "fastfetch/config.jsonc:$HOME/.config/fastfetch/config.jsonc"
    "fastfetch/zarlcode.logo:$HOME/.config/fastfetch/zarlcode.logo"
)

GIT_INCLUDE="~/.config/delta/themes.gitconfig"

require_tools() {
    local missing=() t
    for t in bat delta fzf eza btop fastfetch; do
        command -v "$t" >/dev/null 2>&1 || missing+=("$t")
    done
    if (( ${#missing[@]} > 0 )); then
        echo "Missing tools: ${missing[*]}" >&2
        echo "Install with: sudo dnf install -y bat git-delta fzf eza btop fastfetch" >&2
        exit 1
    fi
}

do_install() {
    local ts bk manifest
    ts="$(date +%Y%m%d-%H%M%S)"
    bk="$STATE_DIR/$ts"
    manifest="$bk/manifest.tsv"

    if (( DRY_RUN )); then
        echo "[dry-run] backup would go to: $bk"
    else
        mkdir -p "$bk"
    fi

    local entry src dest state
    for entry in "${FILES[@]}"; do
        src="$CLI_DIR/${entry%%:*}"
        dest="${entry#*:}"
        [[ -f "$src" ]] || { echo "missing source file: $src" >&2; exit 1; }
        if [[ -e "$dest" ]]; then state=present; else state=absent; fi

        if (( DRY_RUN )); then
            printf '[dry-run] install %s -> %s (%s)\n' "$src" "$dest" "$state"
            continue
        fi

        mkdir -p "$(dirname "$dest")"
        if [[ $state == present ]]; then
            mkdir -p "$bk$(dirname "$dest")"
            cp -p "$dest" "$bk$dest"
        fi
        cp "$src" "$dest"
        printf 'file\t%s\t%s\t%s\n' "$dest" "$state" "$(sha "$src")" >> "$manifest"
        echo "installed: $dest"
    done

    # Enable delta as the git pager through a single, easily-removed include.
    local have
    have="$(git config --global --get-all include.path 2>/dev/null || true)"
    if [[ "$have" == *"$GIT_INCLUDE"* ]]; then
        echo "git include already present: $GIT_INCLUDE"
    elif (( DRY_RUN )); then
        printf '[dry-run] git config --global --add include.path "%s"\n' "$GIT_INCLUDE"
    else
        git config --global --add include.path "$GIT_INCLUDE"
        printf 'gitinclude\t%s\n' "$GIT_INCLUDE" >> "$manifest"
        echo "added git include: $GIT_INCLUDE"
    fi

    if (( DRY_RUN )); then
        echo "[dry-run] bat cache --build"
        return
    fi

    bat cache --build >/dev/null 2>&1 || true
    echo
    echo "Installed. Backup: $bk"
    echo "Optional verify (separate ricing checkout): ~/src/ricing/verify-night-instrument-cli.sh"
    printf 'Restore from a retained zarlmono checkout: bash zarlos/cmd/zarlos/theme_assets/install-night-instrument-cli.sh --restore %q\n' "$bk"
}

do_restore() {
    local manifest="$RESTORE_DIR/manifest.tsv"
    [[ -f "$manifest" ]] || { echo "no manifest.tsv in $RESTORE_DIR" >&2; exit 1; }

    local kind dest state srcsha backup
    while IFS=$'\t' read -r kind dest state srcsha; do
        case "$kind" in
            file)
                if [[ ! -e "$dest" ]]; then
                    echo "skip (already gone): $dest"
                elif [[ "$(sha "$dest")" == "$srcsha" ]]; then
                    if [[ $state == present ]]; then
                        backup="$RESTORE_DIR$dest"
                        [[ -f "$backup" ]] || { echo "missing backup: $backup" >&2; exit 1; }
                        cp -p "$backup" "$dest"
                        echo "restored: $dest"
                    else
                        rm -f "$dest"
                        echo "removed:  $dest"
                    fi
                elif (( FORCE )); then
                    if [[ $state == present ]]; then
                        cp -p "$RESTORE_DIR$dest" "$dest"
                    else
                        rm -f "$dest"
                    fi
                    echo "forced:   $dest"
                else
                    echo "skip (changed since install, use --force to overwrite): $dest"
                fi
                ;;
            gitinclude)
                if git config --global --unset include.path "$dest" 2>/dev/null; then
                    echo "removed git include: $dest"
                else
                    echo "git include not present: $dest"
                fi
                ;;
        esac
    done < "$manifest"

    bat cache --build >/dev/null 2>&1 || true
    echo "Restore complete from $RESTORE_DIR"
}

if [[ -n "$RESTORE_DIR" ]]; then
    do_restore
else
    require_tools
    do_install
fi
