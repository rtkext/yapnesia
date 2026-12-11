# Usage guide

[Back to the README](../README.md)

## Where history comes from

History and transcript search work without credentials or network access. Codex stores ordinary JSONL rollouts, including archives, under `CODEX_HOME` (defaults to `~/.codex`). Kimi Code stores its session index, metadata, and per-agent journals under `KIMI_CODE_HOME` (defaults to `~/.kimi-code`).

OpenCode supports the V1 and V2 SQLite schemas, including inline and split transcripts. The default is `~/.local/share/opencode/opencode.db`, or `$XDG_DATA_HOME/opencode/opencode.db` if set. Use `OPENCODE_DB` to override the file. If the default database is absent and no override is set, the adapter reads pre-SQLite JSON history from the same directory's `storage/` tree. It reads one store only and does not migrate files, read credentials, or launch OpenCode.

Antigravity reads the native SQLite session catalogs in `~/.gemini/antigravity` and `~/.gemini/antigravity-cli` through private temporary snapshots (up to 256 MiB per store, including the WAL). This keeps SQLite from creating sidecar files in the agent stores. Filter the two sources with `:fa antigravity` or `:fa antigravity-cli`. Preview and search use the local JSONL transcript when available. Some CLI transcripts contain only user prompts; legacy protobuf history and conversation database blobs are not decoded. Neither Antigravity source contributes to `:stats`; the shared Antigravity quota is fetched through the CLI.

The list is ordered by most recent activity, not session start. At startup the browser shows the newest rows from the local index, then loads the rest in the background. The first run fills an empty index in batches. The browser checks providers again every five minutes and keeps the selected session when it moves in the list. When the preview is visible, the selected transcript is checked directly against the provider every four seconds; hiding the preview stops those checks.

The list marks subagents with `[s]`. Those with a recorded parent appear under it in a group that starts collapsed. A subagent without a known parent stays in the main list. Message counts become available after a session is opened.

The Codex catalog hides sessions that only contain housekeeping records when the complete file fits in the existing scan sample. Short conversations and parents of visible subagents stay visible. The underlying journals are not changed.

## Controls

- `Tab` or `Shift+Tab`: switch focus between the list and the preview.
- `h` / `←`: focus the session list. `l` / `→`: focus the preview when it is visible.
- Left click: focus a pane; clicking a list row also selects that session.
- `j` / `↓` and `k` / `↑`: move down or up in the session list or scroll the focused preview one line at a time.
- `gg` / `G`: jump to the beginning / end of the focused pane, including a linked file open on the left.
- `Space`: expand or collapse the selected group when the list is focused.
- Mouse wheel over either pane: scroll without changing the selected session or keyboard focus.
- Drag the divider between the list and the preview to change their widths. The transcript wraps to the new width on release.
- Drag across preview text to select it. Press `y` to copy in terminals that allow OSC 52 clipboard writes, or `Esc` to clear the selection.
- `PgUp`/`PgDn`: scroll the transcript.
- `Enter` with list focus: open the resume selector for the selected session.
- `Enter` with preview focus: list links from agent Markdown. Choose with arrows and press Enter to open. Esc returns to the session list.
- `/`: search by title and project as you type. Enter keeps the query and searches transcript messages in the background. Esc cancels the draft.

Press `:` to open the command line, then Enter to run a command:

- `:help`: show keyboard shortcuts and commands. Scroll with ↑↓, `j`/`k`, PgUp/PgDn, or the mouse wheel. Esc returns to the selected session.
- `:config`: show table and provider settings in one list. Use ↑↓ to navigate and Enter to edit the selected field. In the editor, Enter saves and Esc cancels. Esc closes the settings list.
- `:resume`: open the selected session's resume selector from either pane.
- `:related`: find sessions connected to the selected one.
- `:search`: search completed or open tasks in the local index.
- `:delete`: open a confirmation to permanently remove the selected main session and its subagents.
- `:stats`: open an adaptive dashboard with token totals, input cache hit rate, daily average, and usage shares by agent and project. Use Tab or Shift+Tab to move between filters, Enter to open a selector, ↑↓ to scroll, and Esc to go back. Type to search models, agents, or projects.
- `:usage`: open the Codex, Kimi Code, and Antigravity quota popup. `:quota` still works as an alias. Press `r` to refresh, `↑`/`↓` or `k`/`j` to scroll, or `Esc` to close it.
- `:c`: clear search and restore activity order.
- `:fa codex`: show only sessions from the named agent, ignoring case. Use `:fa` or `:fa ""` to clear the filter.
- `:p`: show or hide the preview. It starts closed on first launch, gives the list the full width when hidden, and remembers the last choice in `~/.config/yapnesia/config.toml`.
- `:o`: show or hide nonempty tool calls and results.
- `:q`: quit. Ctrl+C still interrupts the application.

## macOS quota widget

In a graphical macOS session, a cgo build starts one detached widget when you open the TUI. Closing the TUI or its terminal leaves the widget running. It isn't registered as a login item. Left-click the menu bar item for details; right-click or Control-click and choose **Quit Yapnesia Widget** to stop it. On a notched display the menu bar item remains available as a compact icon.

| CLI | What it does |
| --- | --- |
| `yapnesia daemon start` (or `yapnesia daemon`) | Start it if enabled, or report its current PID |
| `yapnesia daemon status` | Show whether the widget is running and its PID |
| `yapnesia daemon stop` | Stop it until the next TUI launch or manual start |
| `yapnesia daemon disable` | Stop it and save the opt-out |

The PID is written to `~/Library/Caches/yapnesia/widget/widget.pid` while the widget runs and is removed on normal shutdown. Use the CLI or menu to stop the widget rather than signaling a PID read from disk.

To opt out, set **macOS widget** to `false` in `:config`, or set this in `~/.config/yapnesia/config.toml`:

```toml
[widget]
enabled = false
```

Saving in `:config` applies the change immediately. If you edit the file directly to turn the widget off, the process exits within a few seconds. To restore autostart, set `enabled = true` again. This setting is independent of the **Quota widget** at the bottom of the TUI.

## Search

### Session list search

`/docker` matches a substring regardless of case. With wildcards the pattern matches the whole title, path, or message: `/%docker%build%` finds `docker` followed by `build`. `%` matches any number of characters, `_` matches one, and `\%` or `\_` matches a literal wildcard character.

Search ranks matches ahead of other sessions without hiding rows or changing the selected preview. Press Enter to search transcript snapshots; sessions not yet indexed are searched directly in provider history. A local trigram index narrows candidates when the pattern contains a literal of at least three characters. The same matcher verifies results, including wildcard and case rules. Short patterns, snapshots not yet in the trigram index, and very large transcripts still use the exact scan.

Search uses the current session catalog and the same normalized messages as the preview. Adapters omit their own injected context: Codex uses content provenance when available; Kimi also removes leading hook results and system reminders without dropping the prompt after them.

`:related` shows the selected session’s recorded parent, direct subagents, and recent sessions with the same recorded working directory. It only reads the local catalog and leaves exact search ranking alone. Use the arrows to select, Enter to jump, or Esc to close. Historical search and related-session lookup are application use cases; no MCP server or network access is enabled by these features.

### Historical task search

Enter `:search` to open the indexed-history search workspace. Type a query and press **Enter**; edit it and press **Enter** again to replace the results. Matching episodes are grouped by session, with provider colors and the same activity-time format as the main list. The lower pane previews the matching episodes of the selected session.

Use **Tab** or **Shift+Tab** to move between the query, results and preview, or click a pane. **Enter** from the results or preview opens the full transcript at the best match; **Esc** returns to the search. Use a literal file path or a backticked symbol to match an exact code reference. The regular `/` session search is unchanged.

Episode boundaries use local rules. An explicit task change starts another episode; ambiguous follow-ups stay together, and the end of a transcript does not mark a task complete. The background index uses cached transcripts and may show partial results while indexing or syncing providers. No model or network is required for episode search.

## Provider settings

In `:config`, scroll down to a provider’s section. Leave the binary or history field blank for **Auto**. Saving an edit writes it to `~/.config/yapnesia/config.toml`; **F5** rechecks saved paths and CLI versions. The **restart required** label means that saved paths differ from the paths configured when this instance started. Restart `yapnesia` (or its daemon) to use the new paths.

Manual paths may be absolute or start with `~/`. A missing binary does not prevent reading local history. Use the provider's data directory for Codex, Kimi Code, or Antigravity; OpenCode accepts its data directory or a SQLite database file. Antigravity Desktop only has a history setting. Antigravity CLI can browse a custom store, but its native resume and delete operations require its default store. OpenCode legacy JSON can resume only from the native `opencode` data directory layout.

### Upgrading from `ass`

If you're upgrading from `ass`, close the old app and its daemon first. `yapnesia` doesn't delete or migrate the old files. To keep your table and provider settings, copy the old configuration without replacing an existing one:

```sh
(
  umask 077
  old="$HOME/.config/ass/config.toml"
  new="$HOME/.config/yapnesia/config.toml"
  if [ -f "$old" ] && [ ! -e "$new" ] && [ ! -L "$new" ]; then
    mkdir -p "$HOME/.config/yapnesia" && cp -n "$old" "$new"
  fi
)
```

If you had a saved OpenRouter key, enter it again in `:config` (or keep using `OPENROUTER_API_KEY`). There is no need to copy the old SQLite cache: the new cache is rebuilt from the same provider histories.

### Session columns

Settings are stored in `$HOME/.config/yapnesia/config.toml`:

```toml
[table]
columns = ["agent", "session", "date", "project", "msgs", "size"]
date_mode = "timestamp"
date_format = "02-01-06 15:04"
```

Reorder the entries to change the table layout or remove entries to hide those columns. A narrow list shows the first two configured columns if they fit. Without a file, the app uses the defaults above and writes the file only when you save.

`date_mode = "relative"` shows how long ago the session was last updated (for example, `5m ago`) and ignores `date_format`. In `timestamp` mode, `date_format` is a Go time layout. Use `02-01-06` for a date without a time, or `2006-01-02 15:04:05 MST` for seconds and a time zone. Older configs without these keys use the defaults above.

## Resume a session

The resume selector supports main sessions from Codex, Kimi Code, OpenCode, and Antigravity CLI (`agy --conversation <id>`). Antigravity desktop sessions can be viewed but not resumed. Use an OpenCode binary compatible with the selected history; custom SQLite filenames require a version that supports `OPENCODE_DB`. Subagent sessions can be viewed but not resumed or copied as resume commands. **Resume CLI** exits the browser and starts the agent in the original project directory in the same terminal. **Copy resume** sends a shell-ready command to the clipboard in terminals that support OSC 52 and keeps the browser open. Esc cancels.

## Delete a session

Select a main session and run `:delete`. The confirmation shows its agent, title, ID, and project when known. Press Enter to **Delete** or Esc to close without deleting. After a confirmed deletion, the list, transcript, and search results refresh.

Supported providers are Codex, OpenCode V2, and Antigravity CLI, with a compatible installed CLI and a history store that it can verify. OpenCode V1, legacy JSON, and V2 sessions with matching V1 copies are not supported. Neither are Kimi Code, Antigravity Desktop, or direct deletion of a subagent. Close the conversation in its agent before deleting it. `yapnesia` does not edit the agents' databases directly or undo project changes. This is not a secure erase: Antigravity CLI may retain transcript snapshots and user artifacts, and an independent Desktop copy may remain visible.

## Preview links

Click a link in the transcript or open it from the keyboard picker. Web links open in the default browser. A local text link opens a read-only, scrollable file view on the left; Esc restores the list and selection. Relative paths use the session's working directory, and `main.go:42` or `main.go#L42` jumps to a line. Local symlinks are resolved before applying the same regular-text and 256 KiB preview limits. The file view supports arrow keys and mouse-wheel scrolling.

## Local session index

The index is a private, rebuildable SQLite cache, not the source of truth. It stores session metadata, compressed normalized transcripts, and timestamped token usage. On macOS it lives under `~/Library/Caches/yapnesia/session-index/`; on Linux it uses `${XDG_CACHE_HOME:-~/.cache}/yapnesia/session-index/`. To rebuild it, close the browser and remove that cache directory. This does not touch provider history. A session removed outside `yapnesia` can stay in the cache if the provider cannot confirm the deletion; rebuilding discards those rows. If a live preview read fails, the preview labels the last known transcript instead of treating the session as deleted.

## Session statistics

`:stats` aggregates indexed token usage without rereading session logs on every query. The index is populated from local Codex and Kimi Code journals and OpenCode’s SQLite or legacy JSON history without contacting any provider. OpenCode uses V2 if the selected database contains both SQLite schemas. Its totals include context compaction and cache reads but exclude copied fork history.

Select the last 7, 30, or 90 days or all available history. The model, agent, and project filters apply to all metrics and breakdowns. Daily average includes days without usage and is unavailable for All time. If the dashboard reports incomplete coverage, press `i` for details.

Total tokens includes cached input. Cache hit rate divides cached input by input tokens with known cache accounting; `—` means the rate is unavailable. Statistics include both plain and compressed (`.jsonl.zst`) Codex rollouts. The popup shows `Incomplete` while the first usage pass is in progress or if some history cannot be read or counted.

## Account quotas

Run `yapnesia usage` to print the same quota details once to stdout without opening the TUI. Interactive terminals show usage bars and colors; pipes and files still get the plain report. OpenRouter billing appears when configured. An unavailable provider is marked `inactive` without hiding the other readings.

`:usage` overlays the session browser with progress bars showing the used percentage and time to reset for the windows each account reports. On Codex Free, a single monthly window replaces the earlier paid windows. Kimi Code shows its shared monthly pool; older accounts may also report `7d`. The popup checks on open, once a minute while open, and on `r`. If live refresh fails, the provider shows `inactive` and keeps its last known reading.

Set `quota_widget = true` in `:config` (saved under `[table]` in `~/.config/yapnesia/config.toml`) to show remaining quota at the right edge of the status bar. It checks every minute and only includes agents prompted in the last 15 minutes, using the same window selection as the notch widget. `*` marks a historical reading or one kept after a refresh error. The widget is off by default; `:usage` works either way.

Agent logos are shown when Kitty graphics, Unicode placeholders, and true color are supported. Other terminals display colored agent initials.

The view uses the existing Codex sign-in to read ChatGPT usage. If that fails it tries the local `codex app-server`, then falls back to a timestamped historical reading from recent rollout logs. HTTP 429 pauses live checks and does not trigger an app-server request. The view does not run an interactive `/status` probe.

The Codex section of `:usage` and the expanded macOS quota widget also show available reset credits and the nearest expiry, when known. This separate, read-only OAuth request is cached per account for up to ten minutes. If it fails, regular window readings still work and the credits line is omitted.

Kimi reads the regional Kimi Code `/coding/v1/usages` API directly. Set `KIMI_CODE_API_KEY` to a key from the Kimi Code Console (not Moonshot Open Platform). With a key, `KIMI_CODE_BASE_URL` can select either official region (`https://api.kimi.com/coding/v1` or `https://api.kimi.ai/coding/v1`); otherwise the saved managed provider or China default is used. Without a key, the app reads the Kimi CLI access token for the configured region without refreshing or writing credentials.

The Antigravity quota uses one `agy usage --json` request with the CLI's existing sign-in. It shows the reported five-hour and weekly windows separately for each model group. Compact widgets show the tightest known window across the groups, not an average. A prompt in either the Desktop app or CLI activates the same badge when using the shared local sign-in. Explicit ADC, quota-project, or CLI model-provider settings keep activity CLI-only; `yapnesia` does not read Google credentials or query Desktop quotas. Opening `:usage` queries all quota providers even when their history is inactive.

In `:config`, open **OpenRouter → API key** and press **Tab** to select the type before pasting the key. **API key** shows that key's remaining USD budget and reset period, or `no limit configured` if it has no cap. **Management API key** shows the OpenRouter account balance in USD instead. Both readings appear in `yapnesia usage`, `:usage`, and the expanded macOS quota widget, not in compact badges or Alt mode.

Input is masked. The key and its type are saved separately from `config.toml`, unencrypted in `~/.config/yapnesia/openrouter.key` with permissions `0600`. An existing untyped key is still an **API key**. A saved key takes precedence over `OPENROUTER_API_KEY`; save an empty value to return to the environment variable. The next `:usage` open uses the change without restarting the TUI. Restart any running daemon to apply the change there.

## macOS quota widget

Run `yapnesia daemon` (or `go run ./cmd/yapnesia daemon`) in a graphical macOS session with cgo enabled. It starts without a Dock icon, does not configure login startup, and stops on Ctrl+C or SIGTERM.

The widget starts on the main display. It uses content-sized wings on a hardware notch and a native macOS menu bar item on a display without a notch. The menu bar item does not draw over application windows. If the notch display disconnects, the widget uses the menu bar until the notch display returns.

The two badges show the active providers with the highest combined non-cache-read token rate over the last five minutes. The leader appears on the left. The wings fit their labels and meet the hardware notch without a gap. A prompt in the last 15 minutes also qualifies a provider. If token rates tie or are unavailable, the most recent prompt comes first. Codex, Kimi Code, and OpenCode provide token rates. Antigravity uses the latest user prompt across its Desktop and CLI catalogs in shared sign-in mode. The daemon samples local rates every 30 seconds; it does not call an API for the ranking.

Compact quotas choose the lower known percentage from `5h` and `7d`. They show `mo` instead when the monthly quota is exhausted or no shorter window has a known percentage. When a provider has no quota reading, its wing shows `—` next to its icon. Percentages are red at 10% or less and yellow above 10% through 30%. Above 30%, the notch uses green and the menu bar uses the system text color. Historical readings use `*` and dimming on the notch and a **last reading** note in the menu bar details.

With no active harnesses, the widget shows known quotas in order of most recent use, or **Idle** when it has no readings. It does not poll quota or OpenRouter in the background while idle.

Hover near the notch or click the menu bar item to see **all supported quotas**, including providers outside the two badges. Each section shows the quota windows, remaining percentages, and local reset times. Antigravity windows are grouped by model. The daemon checks active accounts at most once a minute. Opening the overview can refresh inactive accounts, with the same one-minute minimum between requests. OpenCode has no account quota; OpenRouter billing appears separately.

Click a notch badge to switch between quotas and session activity. In the menu bar popover, choose **Limits** or **Sessions**. This mode shows up to five Codex, Kimi Code, and OpenCode session groups, ranked by their combined token rate. Each row rolls active subagents into their parent; `(+2)` means two active subagents. If the parent's title is unavailable, the row uses its ID. A dash means no reading, and `≥` means some group members have no reading yet. Rates appear as `tk/h`. Entering this mode requests an immediate local sample; after that, the daemon continues sampling every 30 seconds.
