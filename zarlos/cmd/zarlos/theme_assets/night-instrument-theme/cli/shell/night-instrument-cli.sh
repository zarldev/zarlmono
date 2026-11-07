# Night Instrument CLI — managed by the ricing profile.
# Loaded automatically by ~/.bashrc via the ~/.bashrc.d/* loop.

# fzf: palette + sane defaults.
export FZF_DEFAULT_OPTS="--height=40% --layout=reverse --border=rounded --color=bg:#03060b,bg+:#10131b,fg:#e5edf1,fg+:#e5edf1,hl:#b8a9d9,hl+:#8aadf4,info:#7c8993,border:#39435a,prompt:#2a63be,pointer:#8aadf4,marker:#a1b99f,spinner:#96abb6,header:#8aadf4,gutter:#03060b,preview-bg:#070b13,preview-fg:#ccd2dc,scrollbar:#39435a"
export FZF_DEFAULT_COMMAND="fd --hidden --follow --exclude .git --exclude node_modules --type f"
export FZF_CTRL_T_COMMAND="$FZF_DEFAULT_COMMAND"

# eza: Night Instrument colours (truecolour ANSI, see cli/palette.md).
export EZA_COLORS="di=38;2;138;173;244:ln=38;2;152;203;191:ex=38;2;161;185;159:fi=38;2;229;237;241:or=38;2;219;133;141:da=38;2;124;137;147:sn=38;2;150;171;182:sb=38;2;124;137;147:uu=38;2;138;173;244:gu=38;2;138;173;244:ga=38;2;161;185;159:gm=38;2;215;184;120:gd=38;2;219;133;141:gv=38;2;150;171;182:*.md=38;2;184;169;217:*.json=38;2;215;184;120:*.toml=38;2;152;203;191:*.yml=38;2;152;203;191:*.yaml=38;2;152;203;191:*.tar=38;2;219;133;141:*.gz=38;2;219;133;141:*.zip=38;2;219;133;141:*.7z=38;2;219;133;141:*.xz=38;2;219;133;141:*.bz2=38;2;219;133;141:*.png=38;2;184;169;217:*.jpg=38;2;184;169;217:*.svg=38;2;152;203;191"

if [[ $- == *i* ]]; then
    # fzf shell integration (Ctrl-R history, Ctrl-T files, Alt-C cd) when present.
    for _fzf in /usr/share/fzf/shell/key-bindings.bash /usr/share/fzf/shell/completion.bash; do
        [[ -r "$_fzf" ]] && source "$_fzf"
    done
    unset _fzf

    # eza aliases. Icons are enabled via JetBrainsMono Nerd Font Mono.
    # Font installed to ~/.local/share/fonts/JetBrainsMonoNerdFont/ by the ricing profile.
    alias ls='eza --color=auto --icons=auto --group-directories-first'
    alias ll='eza -l --color=auto --icons=auto --group-directories-first --git --time-style=long-iso'
    alias la='eza -la --color=auto --icons=auto --group-directories-first --git --time-style=long-iso'
    alias lt='eza -l --tree --level=2 --color=auto --icons=auto --git'

    # Centered zarlOS fetch (fastfetch -> zarlos fetch).
    alias fastfetch='zarlos fetch'

    # Optional: coloured cat. Plain style = colour without line numbers.
    # alias cat='bat --paging=never --plain'
fi
