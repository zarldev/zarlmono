# zarlcode Desktop · Carbon Copy

The desktop sends turns through zarlcode’s `engine.LiveRunner`. Each session owns one runner and keeps its own target and conversation context. No provider request is sent on launch. The initial target is `openai-codex` / `gpt-6-luna` until you choose another route.

## Sessions

- Run `./run.sh` without replay flags. Use your existing zarlcode sign-in (`zarlcode keys oauth openai-codex` if needed). Settings and credential management use the installed zarlcode state store; there is no desktop passphrase dialog yet.
- Check the workspace shown above the conversation. The launcher uses the directory from which you invoked it; `-workspace /absolute/project/path` overrides it. This directory is the initial shell working directory, not a filesystem boundary when the shell sandbox is off.
- The composer grows from two to six lines. **Enter** sends, **Shift+Enter** inserts a new line and **Ctrl+Enter** still submits. When slash suggestions are visible, **Enter** selects the highlighted suggestion. The harness enforces Plan mode, workspace scope and guardrails. **Stop** cancels the visible turn without undoing completed tool effects. **Esc** dismisses suggestions first; in a nonempty draft it leaves the editor before a second **Esc** stops the turn. Retry starts another turn, not a rollback.
- **Ctrl+B** toggles the session sidebar, **Ctrl+K** searches commands and sessions, and **Ctrl+N** starts a new session. The sidebar also collapses on narrow windows. Use the corresponding Command shortcuts on macOS.
- The **×** beside the sidebar session count, **Ctrl+W**, and `/close` close the selected session without deleting saved history or removing a worktree. Stop live turns, processes and terminals first. Closing the last session opens a blank composer. Discarding unsaved draft or retry state requires confirmation.
- In the conversation composer, drop images or use **Attach images** (`/attach`, **Ctrl+Shift+U**) on Linux/macOS. Use `/paste-image` for a screenshot if the host provides an asynchronous image clipboard. You can attach a generated image from its expanded preview. Review or remove attachments before sending. Up to four PNG, JPEG, GIF or WebP images (16 MiB total, 16 megapixels per image) are held in the draft. Image turns require a message and a vision-capable route. The queue accepts text only, so wait for earlier work to finish and send the image draft explicitly.
- The **Sub-agents** indicator beside the composer reports delegation for the current turn. Select it to open Agents and inspect child activity.
- **Ctrl+O** or the Zarlcode mark opens Sessions. Search open conversations across workspaces and saved history in the current workspace. **Running only** includes managed jobs that outlive their turn. **Needs attention** isolates failures, unsaved names and paused queues. **Unread results** finds background completions. Select a single attention result to open the relevant evidence or recovery control without submitting anything. **Esc** returns to the workbench; `-skip-start` bypasses the picker once.
- **Ctrl+.** and **Ctrl+Shift+.** cycle forward and backward through open sessions in sidebar order. The window remembers each session’s draft, reading position, valid text selection and inspector context. **Latest** catches up when new output arrives while you are reading. These bookmarks are not saved across restarts.
- **Ctrl+Shift+J** goes to the next session needing attention. **Ctrl+Shift+G** cycles through failed calls in this session. **Ctrl+Shift+B** goes Back in the current session’s inspector. **Ctrl+L** focuses the composer. All six navigation actions are available in **Ctrl+K** and remappable (`session.next`, `session.previous`, `session.attention`, `inspector.next-failure`, `inspector.back`, `draft.focus`). Existing custom bindings take precedence over these defaults.
- The footer’s **tokens** readout or `/usage` shows session usage, the active model and any reported retry, rate-limit or compaction notice. Each successful turn saves cumulative tokens and provider-reported charges alongside its transcript. Totals include reported parent, child, retry and compactor attempts; cached input is not added twice. A continuation includes its source history, so do not sum related session totals. Unsaved turns are not checkpointed independently.
- `*` indicates incomplete token data. Older sessions may have missing totals, and unreported cost is not zero. Costs are shown separately by currency, without conversion, estimated prices or a claim of invoice accuracy. The desktop reads the shared usage snapshot and adds its own optional metadata for provider totals and charges. Another client rewriting the snapshot may omit this metadata. Remaining root context is a rough live estimate (4 bytes per token of sampled history), not a billing measure or guaranteed input budget.
- **Ctrl+O → bell** or `/alerts` toggles Linux notifications for this window only (off by default, requires `/usr/bin/notify-send`). A background session newly needing attention triggers a generic notice without names, paths, prompts or output. Simultaneous alerts are grouped; use **Needs attention** for the list.
- **Summary** in Activity, Changes or Review, or `/recap`, opens the session review. Each recorded path groups navigable revisions, with agent and model attribution only when known. Follow checks, failed calls, plan or job links and use **Back** to return. A recorded check with exit 0 is not proof of test count or file coverage. Missing or unrecognized evidence is never treated as a passing check. Live Git state remains separate.
- Send `/name API cleanup` in the conversation composer to rename the session locally without calling a model. `/name`, **F2** and the sidebar pencil open the name editor. Names can contain up to 72 characters. A name given before the first turn is kept on first save. Renaming a running conversation updates its displayed title immediately and saves the label after the turn settles. An explicit rename of a resumed conversation before its first follow-up changes the saved source label, not its messages.
- **New session** starts a separate history. Conversations can run concurrently; each owns its follow-up queue, stop and retry actions. Completed turns use the zarlcode store. A follow-up to a resumed session creates a separate continuation, leaving its saved source untouched.
- **Ctrl+O → Recovery** is off by default. Enable it to reopen the launch workspace’s tabs in order, selected session, text drafts and preferred pane widths. This takes effect on the next launch, even with Skip on startup. Other workspaces and isolated worktrees, attachments, live jobs, retry state and queues are excluded. Nothing is automatically sent or replayed. If a history can't be resumed, its draft opens separately with an unavailable-history label. Use the terminal client for histories requiring recovery, attachment drafts or an incompatible target.
- Opt-in snapshots include **plain text** in your user config directory (`zarlcode-desktop/recovery/<workspace hash>/window.json`, mode 0600). One window per launch workspace can own the file. Limit: 32 tabs, 2 MiB. Recovery updates after edits and flushes on normal close; a crash can lose recent edits. **Recovery on → Turn off and remove** deletes this snapshot, not saved conversations. A corrupt file is left untouched until you choose to remove it.
- Closing the window checks all tabs and asks before interrupting work or losing input. **Cancel** keeps working; if a recovery save fails, correct the problem and retry or cancel. **Processes → Stop…** confirms one managed job and requests TERM (the manager can escalate to KILL after five seconds). **Draft restart request** and a failed child’s **Draft follow-up** only prepare text for review. The harness has no direct restart or individual child cancellation/retry. The composer Stop still acts on the entire turn.
- **Workspace** in the header, **Ctrl+Shift+I** or `/worktree` chooses the execution root for a new session, not the current one. From a parent directory choose a trusted project from its immediate subfolders. **← Projects** returns to the parent. Selecting a project in the Git inspector alone does not change the execution root.
- **Use shared workspace** uses the displayed folder as-is. Alternatively choose a registered checkout, or confirm **New isolated worktree** to create a new branch and checkout from the selected project's committed HEAD. Isolation does not copy uncommitted edits or untracked files. Sessions using the same checkout still share their files.

## Settings

- Open the full settings view from the launcher, sidebar, command palette or **Ctrl+,**. Search by name or persisted key. **Esc** returns to your draft without applying pending changes. **Ctrl+S** or **apply** saves them together. **reset** stages removal of an override. Workspace preferences take priority over global ones.
- **providers** shows registered backends and stored credential presence, not a reachability or sign-in test. Manage secrets and OAuth through zarlcode. No credentials are shown. **models & routing** offers offline catalog entries and exact model IDs. Selecting a main provider or model enables **follow zarlcode settings** for new sessions; these shared settings also affect the terminal client. Turn it off for the original desktop target. Changing the defaults does not retarget existing runners. To change an idle conversation after the first turn, click the footer model or use `/model` (**Ctrl+Shift+M**). The harness checks compatibility with retained history before switching; other sessions and defaults are unaffected.
- **Guardrails → Shell sandbox** controls new agent sessions (including direct Bash, nested Bash and background jobs) and new terminal shells. `ZARLCODE_SANDBOX` takes priority over workspace and global settings. Linux defaults to off. With Zkit v0.27.1, turning the sandbox off also lets native file tools read and write outside the workspace under your OS account’s permissions. Turning it on requires a working sandbox and keeps native file tools workspace-scoped. Start a new session after changing it, or exit and reopen an existing terminal.
- **credential protection** applies to every workspace. Finish any running turn and save or discard ordinary edits first. The separate confirmation dialog uses the vault service to migrate stored keys. Turning protection off stores credentials in plaintext. The passphrase entered here is used only for migration; it does not unlock future sessions.

## Run

From this directory, with Go 1.27.5, cgo, a C toolchain, GTK4 and WebKitGTK 6 development packages, and a working OpenGL desktop:

```sh
./run.sh -workspace /absolute/path/to/project  # live zarlcode harness
./run.sh -replay             # paused synthetic replay
./run.sh -play
# Stress case: 2,500 historical calls × four tool events, then 1,000 new calls
./run.sh -history 2500 -calls 1000 -play
```

`./run.sh` and the desktop `go.work` use the engine and Zkit runner in this checkout. To compare the published versions pinned in `go.mod`, run `GOWORK=off ./run.sh -replay`. The installer still uses only those releases. Direct Bash streams live previews; nested Bash reports starts and settled results. Pass `-mono /path/to/font.ttf` to override the fontconfig selection.

### Install for your Linux account

With `libghostty-vt.so.0` installed, run this from the desktop module. Set `GHOSTTY_INCLUDE` to the absolute path of the Ghostty 1.4.0 headers if they are not in `../../build/desktop/ghostty-1.4.0/include`.

```sh
./install.sh /absolute/path/to/project
zarlcode-v2                         # use the current directory
zarlcode-v2 -workspace /other/path  # override it for this launch
```

The installer checks both released module versions and the compiled binary before replacing `~/.local/bin/zarlcode-v2`. The **Zarlcode V2** application-menu entry opens the directory passed to `install.sh` (default: your home directory). Re-run the installer to update. The `zarlcode` terminal client is separate. To uninstall, remove that V2 executable plus `applications/zarlcode-v2.desktop` and `icons/hicolor/scalable/apps/zarlcode-v2.svg` under `${XDG_DATA_HOME:-$HOME/.local/share}`. This leaves session data untouched.

## Live controls

- Assistant replies, saved plans and recognized Markdown reads render as styled text. Drag across chat or inspector text and use **Ctrl+C** or **copy selection**. A code block’s header copies the whole block. Prompts, shell logs, diffs and raw payloads stay literal.
- **Ctrl+J** shows or hides the inspector; **Ctrl+E** expands or restores it. **Live** follows activity. Click a group or press Enter to fold the whole batch or shell run. Click **pin** to inspect a specific call without changing disclosure. **Input** and **Output** show structured details; **Raw** shows redacted payloads. Bash previews are cumulative snapshots, not terminal bytes. Settled tool data is capped at 64 KiB; the harness has its own limits.
- **Plan** shows the live steps, saved plan activity and errors instead of putting those operations in chat. **Changes** lists recorded paths; **Diff** and **File** show the last recorded patch and post-edit contents. These are snapshots of recorded changes, not a filesystem watcher for arbitrary shell effects.
- **Processes** (**Ctrl+P**) lists the current session’s harness-managed background jobs, running first. Select one for PID, command, bounded stdout and stderr, and exit status. Reading the tail does not advance the agent’s output cursor. This is not a system process monitor.
- Use **Launch call** to inspect the exact invocation and **Logs** to return. **Open preview** appears when that process has reported a local address. In Preview, the logs link returns to the source job, not the newest one. Each visited log has its own reading position and **New output** control.
- **Preview** embeds a local web application without the desktop service bridge. `●` means a running job printed a loopback URL; `·` means a local address was suggested. These hints are not health checks. Open the tab before starting a server to follow the first detected page, or enter `http://127.0.0.1:8765` and choose **open**. The visible page reloads 400 ms after the latest recorded edit, even mid-reply. **Pause** stops automatic reloads; **resume** catches up. A reload resets browser state. Use **reload** for shell-only changes not recorded by the harness. Top-level navigation stays on the selected origin. Use trusted local apps only: JavaScript is enabled, and the page may load subresources.
- **Ctrl+O** counts distinct recorded diff paths. Older missing counts are recovered from available history for a bounded set of recent sessions; `? files` means the count could not be verified. Shell-only changes may not be recorded.
- During a run, **Enter** queues a follow-up with the harness. **View next** changes the preview, not the execution order. Edit or remove the displayed message. If the runner takes a message during editing, **Add to draft** appends the edit without sending. After a successful turn, remaining input is promoted exactly once through the harness reservation. After interruption, **Resume queue** runs the oldest queued message and keeps the separate draft.
- With the Linux Ghostty build, click **terminal** or press **Ctrl+T** to open or focus the same Bash PTY. Its label shows the actual sandbox mode. Type directly, use arrows for history, Tab for completion and Ctrl+C to interrupt. Use **Ctrl+Shift+C/V** for selection copy and safe single-line paste. The shell stays alive across tab switches. Use `exit` or Ctrl+D to end it, then click the tab to start again. Agent commands never run through this pane.

### Inspecting a turn

- The strip above the composer shows the current action, a working indicator and elapsed time during a turn. **Plan N/M** opens the reported step list, not an estimated time remaining. The footer shows model, last duration and workflow. With an active runner, click **Plan** or **Build** to request the other mode. Applied mode changes appear in the footer, not as chat rows. Failed requests remain inspectable.
- Drag either divider or focus it and use Left/Right (Shift for larger steps). Escape cancels a drag. Expand and restore preserve independent inspector widths until the window closes.
- **Activity → Tool calls** cycles between **In order**, **By tool** (same tool together, first-seen order) and **Summary** (one expandable group per activity block). The choice affects only this session's display, never execution. Use **Ctrl+K** to choose a mode directly, or `/ordered`, `/by-tool` and `/summary`.
- In **Agents**, select a run to see its purpose, reported model, latest call and related runs. The **Checks**, **Changed files** and **Failures** links show evidence attributed to that run only. Use the Back arrow or **Ctrl+Shift+B** to return to the selected run.
- **Run details** opens the matching entry in **Agents**, including a bounded result preview and reported iteration/token usage. Restored turns and children are marked recorded; missing timing and usage are not reconstructed. The horizontal bars share a time axis. Use left/right in the list to move to a parent/child. **Review run** limits activity to this run. Activate a call to pin the details, including coordination calls hidden in chat. **Logs** opens the corresponding managed background process. **Compare** keeps one run as a baseline for another; **handoff** appends a summary and evidence references to your draft without sending. A successful single-operation wrapper shows only its child (including an edit with its diff). **Back to batch** opens the wrapper. Multi-operation batches and wrapper errors remain inspectable as groups.
- **Plan** shows active and remaining steps in Focus, the original list under All steps, saved documents under Markdown, and linked update history and failures under Operations. These views never change the execution mode.
- **Review** filters changes, failed calls and shell results. **Checks** or `/checks` lists recognized test commands with recorded exit evidence, not inferred test success. Select a result to see its recorded evidence and activate **Inspect** to pin that call.
- **Generated image** rows start collapsed. Click a row or press Enter to view its PNG inline. Expand another image or click again to close it. The preview reads the current workspace file on demand, including after resume; it never regenerates the image. Limits: 16 MiB, 8 megapixels, and 8192 pixels per side.
- Edit and write rows start collapsed. Expand to reveal the inline diff link. **Changes** groups recorded paths by folder. Click folders or use Left/Right to fold or expand. Up/Down selects a row; Enter opens the selected file in the reader. The toolbar’s vertical arrows move between files. When a path has several edits, use the arrows beside **Rev** to move through recorded revisions. **Diff** and **File** use the same selected snapshot, not the current checkout. Opening **Changes** returns to the latest revision of the pinned path. After resume, saved diffs remain available even when file contents were not recorded.
- **Git** performs a separate, local read-only inspection when opened or refreshed. Open a trusted worktree root, or select an immediate child worktree if your launch directory is not a repository. **Worktrees** returns to that list. This does not change the session or terminal root. **In Git** and **recorded** connect current and recorded diffs by exact path. Staged and unstaged revisions have separate entries; untracked contents and submodule changes are not loaded. **Copy diff** copies the displayed, bounded and redacted preview, not an apply-ready patch. This is not a sandbox for untrusted repositories.
- In a desktop-managed isolated worktree, **Compare base** shows the net tracked changes since its starting commit, including subsequent commits and local changes. Use **Return to Git** to resume normal staged and unstaged review. Comparing does not integrate commits or remove the checkout.
- **Catalog** discovers skill and agent definitions from the released profile loaders. **Use in draft** inserts a name, not a profile body or an execution grant. The tool list reports observations, not all available tools.

### Local commands and user shortcuts

Type `/` to show matching commands without leaving the composer. Choose with Up/Down and Enter or click; Escape dismisses suggestions before stopping a run. Tab opens the filtered palette for a command prefix.

- `/skill NAME` previews a local skill in Catalog; `/agent NAME` selects an agent definition. Type the space to see matching names. Tab completes the name; Enter opens it. **Use in draft** adds a request for the named profile, not the instructions. A local preview never dispatches a tool. Run details list successful `skill_load` calls separately.
- `/activity` and `/preview` show the live activity and local browser views.

 Send `/` or `/help` in the workbench composer for local commands. Exact aliases `/agents`, `/review`, `/failures`, `/skills`, `/profiles`, `/tools`, `/catalog`, `/git`, `/changes`, `/plan`, `/processes`, `/settings`, `/recent` and `/new` run without a model call. Other text, including unknown commands, follows normal prompt handling when sent. The launcher prompt is not a command field.

At startup, the desktop reads optional JSON objects from `zarlcode-desktop/` under the OS user configuration directory (on Linux, `$XDG_CONFIG_HOME` or `~/.config`). Each file is limited to 16 KiB, except `profile.json` (64 KiB). Use regular files, not symlinks. Invalid files or conflicting overrides must be corrected before startup.

- `prompts.json`: `{"review":"Review the proposed changes and identify missing tests."}` adds `/prompt.review` and a palette entry. Names use lowercase letters, digits and dashes and start with a letter. Templates insert literal draft text for review, never execute or submit it.
- `keybindings.json`: `{"inspector.agents":"Ctrl+Shift+A","inspector.git":"F8","prompt.review":"F9"}` (with the template above). Use an empty string to remove a shortcut. Standard editor, submit, settings and terminal chords are reserved. Use **Ctrl+K** by default to see effective bindings.
- `panels.json`: `{"sources":"read grep glob","edits":"edit write write_append"}` adds `/panel.sources` and `/panel.edits`. Each panel filters this session by exact tool names, with at most 32 names per entry. It never starts a tool. Use the same slug rules as prompts.
- `theme.json`: `{"primary":"#ACC7D0","focus":"#FF583A"}` overrides startup colors. Accepted keys are `background`, `surface`, `subtle`, `selection`, `text`, `muted`, `primary`, `accent`, `success`, `warning`, `danger`, `border` and `focus`. Select a base palette with `-theme carbon` (default), `-theme light` or `-theme high-contrast`. Presets and overrides apply to live and replay windows on startup.
- The desktop header uses `///` in Carbon and no mark in Light or High Contrast. Add `"headerMark":"none"` or `"headerMark":"slashes"` to the same `theme.json` object to override the preset. The mark uses the `primary` color. Relaunch to apply.
- `profile.json`: `{"global":{"order":{"command.inspector.git":-10}},"workspaces":{"/absolute/project":{"labels":{"command.inspector.git":"Local Git"},"keybindings":{"inspector.git":"F8"}}}}`. Labels and ordering use Catalog IDs. Bare command IDs configure shortcuts. Global and then exact workspace profiles override legacy shortcuts. No profiles are loaded from project files.
- `extensions/review-kit.json`: `{"version":1,"name":"review-kit","enabled":true,"prompts":[{"slug":"draft","text":"Review the changes"}],"panels":[{"slug":"files","tools":["edit","write"]}]}` registers `/prompt.review-kit.draft` and `/panel.review-kit.files`. Only explicitly enabled, data-only contributions are supported; no native code or permissions are loaded.

### Linux Ghostty build

The launcher detects Fedora's `/usr/lib/libghostty-vt.so.0` and the matching v1.4.0 headers at `../../build/desktop/ghostty-1.4.0/include`. For a fresh checkout with that runtime, from this directory:

```sh
git clone --depth 1 --filter=blob:none --sparse --branch v1.4.0 https://github.com/ghostty-org/ghostty.git ../../build/desktop/ghostty-1.4.0
git -C ../../build/desktop/ghostty-1.4.0 sparse-checkout set include
export GOWORK="$PWD/go.work"
export CGO_LDFLAGS_ALLOW='^-l:libghostty-vt\.so\.0$'
go test -tags ghostty -race ./...
```

The untagged build omits only the user PTY. Agent shell output does not require Ghostty.

## Replay only

`-replay`, `-play`, `-history` or `-calls` select the synthetic workbench instead of chat. This path does not open the credential service, contact a provider or execute commands.

1. Press **play** if paused. Each group starts overlapping synthetic operations, streams cumulative previews and settles children before the parent. Counts refer to the current turn only.
2. Choose **inspect first failure**, then **diff**. The failure's proposed change stays pinned while new calls arrive. Select a row with the mouse or use the focused list's keyboard controls. Collapse hides child rows; expand restores them.
3. Type a local draft. Click **live** to jump to the tail. Pause/resume keeps your position. **Esc** during playback stops; **restart** starts a fresh run. Reset returns to ready without clearing the draft. On narrow windows use **inspector** and **back to activity**.

## Verification

```sh
export GOWORK="$PWD/go.work"
go list -f '{{.ImportPath}} {{.Dir}}' github.com/zarldev/zarlmono/zarlcode/engine github.com/zarldev/zarlmono/zkit/agent/runner
GOWORK=off go mod tidy -diff
GOWORK=off go test -count=1 ./...  # release compatibility
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./internal/...
go test ./internal/replay -run '^$' -bench BenchmarkBurst -benchmem -benchtime=5x
go test ./internal/ui -run '^$' -bench BenchmarkFramePrep -benchmem -benchtime=400x
# Optional Cairo reference previews, not native GPU screenshots
mkdir -p /tmp/zarlcode-previews
ZARLCODE_PREVIEW_DIR=/tmp/zarlcode-previews go test -count=1 ./internal/ui -run TestRenderStates
```

The replay feeds `transcript.Reducer.Apply` in order and indexes tool occurrences by append position with a unique canonical entry ID. Each tick applies at most four tool events; history is not cloned for rendering. FluidUI VirtualList draws a fixed-height visible range and the inspector holds one result. The group projection uses the four-call fixture structure, not a general live execution tree. Full thread snapshots are for checkpoint verification only.

On a Ryzen 9 7950X3D, Fedora 44, Go 1.27.5, the 1280×830 reference-renderer measurement of update + layout averaged 2.02 ms/frame with no history and 1.97 ms/frame with 10,000 historical tool events (400 iterations). Allocations remained substantial at about 190 KB/frame. The reducer-only 1,000-call burst took about 6.8 ms excluding history setup and pacing. These are local observations, not pass/fail thresholds. The native application opened on GTK4 with OpenGL hardware verification on an RTX 4090.

Before adopting the renderer, measure actual scrolling FPS, p95 input-to-display latency, memory across long repeated runs, accessibility and text input on real desktops. Check macOS separately.
