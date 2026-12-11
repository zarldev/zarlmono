# Handoff: make Mod+Alt+C focus existing zarlchat

> Source route update: the helper is `~/src/zarlmono/zarlos/apps/zarlchat/scripts/focus-or-launch.sh`. It focuses the same Ghostty app ID/title, and launches `/usr/local/bin/zarlchat` (or `ZARLCHAT_BINARY` for isolated tests), rather than a repository-local build. The source Niri binding in `~/src/ricing/niri/config.kdl` invokes that helper via `sh -c`; no live `~/.config/niri` deployment or live shortcut test was performed here. The account below records the earlier handoff, not the current deployment state.

## Request and authorization

The user wants Niri's **Mod+Alt+C** shortcut to focus an already-open zarlchat window instead of launching a second instance that fails because the profile is locked. If no window exists, launch it normally. The user explicitly authorized changing the shortcut. Complete this from a session with access to `/home/bruno/.config/niri`, for example one scoped to `/home/bruno`.

## Completed work

Created `/home/bruno/src/zarlchat/scripts/focus-or-launch.sh`. It:

- Queries `niri msg --json windows`.
- Uses `jq` to match the exact title `zarlchat · WhatsApp` and app ID `com.mitchellh.ghostty`.
- Focuses the first matching window with `niri msg action focus-window --id ID`.
- Otherwise launches `ghostty -e "$HOME/src/zarlchat/bin/zarlchat" --workspace "$HOME"`.
- Exits instead of launching if querying Niri fails.

Invoke the script using `sh`; it does not need executable permissions.

Verification completed:

- Shell syntax check passed.
- Temporary mock tests passed for existing window, absent window, unrelated title, and IPC failure.
- Live invocation successfully focused the existing zarlchat window. Its ID was 28 then; query again rather than assuming that ID remains valid.

## Historical remaining work (source binding now updated; live deployment pending)

1. Inspect applicable instructions, current config, and the helper before editing. Preserve unrelated user changes.
2. Back up `/home/bruno/.config/niri/config.kdl`.
3. Replace only its `Mod+Alt+C` binding with:

   ```kdl
   Mod+Alt+C repeat=false hotkey-overlay-title="zarlchat" { spawn "sh" "-c" "exec sh \"$HOME/src/zarlmono/zarlos/apps/zarlchat/scripts/focus-or-launch.sh\""; }
   ```

   The old binding was at line 90 and read:

   ```kdl
   Mod+Alt+C repeat=false hotkey-overlay-title="zarlchat" { spawn "sh" "-c" "exec ghostty -e \"$HOME/src/zarlchat/bin/zarlchat\" --workspace \"$HOME\""; }
   ```

4. Validate the config using the installed Niri CLI; consult `niri validate --help` for supported options. Niri normally reloads configuration automatically.
5. Verify the binding and, if practical, test focusing the existing window without spawning another instance. Do not close the user's applications. Tell the user the shortcut is ready to try.

## Previous access blocker

The prior workspace could not access the live Niri config. This source-only update also did not read or mutate `~/.config/niri` or `~/.local`; a separately authorized deployment is needed to activate the source binding. Do not bypass the workspace guard with shell access.

## Diagnosis and scope

The user confirmed the original failure was another running instance. Profile permissions were correct:

```text
bruno:bruno 700 /home/bruno/.local/share/zarlchat
bruno:bruno 600 /home/bruno/.local/share/zarlchat/session.db
bruno:bruno 600 /home/bruno/.local/share/zarlchat/session.lock
```

A normal-user zarlchat process held the profile's exclusive FLOCK. Do not change profile ownership or permissions, weaken locking, or run zarlchat as root.

The UI replaces all connection failures with `Connection stopped · c to retry; inspect profile permissions if needed`. Improving that diagnostic is outside this shortcut request.
