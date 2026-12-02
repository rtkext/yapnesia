# ass — Agent Session

Terminal browser for local Codex sessions, with a session list and a Markdown transcript preview. It reads ordinary JSONL rollouts from `CODEX_HOME` (defaults to `~/.codex`), including archived sessions, and requires no external services at runtime. The SESSION column marks only subagents with `[s]`. It prefers a saved thread name, then a short user request with injected context removed, then an assistant reply or a tool name. Message counts become available after a session is opened.

The list is ordered newest activity first, not by session start. The DATE column shows that activity date. While the TUI is open the catalog refreshes every five minutes and keeps the selected session when it moves in the list. When the preview is visible, the selected transcript is checked for changes every four seconds; hiding the preview stops those checks.

Subagents with a recorded parent appear under it in a group that starts collapsed. A subagent without a known parent stays in the main list.

The Codex catalog hides sessions that only contain housekeeping records when the complete file fits in the existing scan sample. Short conversations and parents of visible subagents stay visible. The underlying journals are not changed.

## Run locally

Use Go 1.25.8 or later. Go uses your existing `~/.netrc` (or the file set by `NETRC`) for authentication to `git.p.rtsl.onl`.

```bash
export GOPRIVATE=git.p.rtsl.onl
export GOAUTH=netrc
export GOPROXY=https://goproxy.cn,direct
go mod download
make run
```

- `Tab` or `Shift+Tab`: switch focus between the list and the preview.
- Left click: focus a pane; clicking a list row also selects that session.
- `↑`/`↓` or `j`/`k`: select a session or scroll the focused preview one line at a time.
- `Space`: expand or collapse the selected group when the list is focused.
- Click a pane to focus it, or click a list row to select it. Mouse wheel over the preview: scroll without moving keyboard focus.
- Drag the divider between the list and the preview to change their widths. The transcript wraps to the new width on release.
- `PgUp`/`PgDn`: scroll the transcript.
- `/`: search by title and project as you type. Enter keeps the query and searches transcript messages in the background. Esc cancels the draft.

Press `:` to open the command line, then Enter to run a command:

- `:config`: open settings. Tab or Shift+Tab switches fields, Enter saves and applies, and Esc cancels.
- `:quota`: show Codex account time windows. Esc returns to the session browser.
- `:c`: clear search and restore activity order.
- `:fa codex`: show only sessions from the named agent, ignoring case. Use `:fa` or `:fa ""` to clear the filter.
- `:p`: show or hide the preview; hiding it gives the list the entire width.
- `:o`: show or hide nonempty tool calls and results.
- `:q`: quit. Ctrl+C still interrupts the application.

Run `go run ./cmd/ass --help` to see the CLI commands.

See [ENV.md](ENV.md) for the scaffold's optional logging settings.

## Codex quota

`:quota` shows the remaining percentage and time to reset for the 5-hour and 7-day windows when reported. It checks on open, then once a minute while the view is open.

The view uses the existing Codex sign-in to read ChatGPT usage. If that fails it tries the local `codex app-server`, then falls back to a timestamped historical reading from recent rollout logs. HTTP 429 pauses live checks and does not trigger an app-server request. The view does not run an interactive `/status` probe.

## macOS notch widget

Run `ass daemon` (or `go run ./cmd/ass daemon`) in a graphical macOS session with cgo enabled. It starts without a Dock icon, does not configure login startup, and stops on Ctrl+C or SIGTERM.

The widget shows the first two providers with known quota, one on each side of the notch. Each label shows its lower available remaining percentage, for example `[C] 42% 7d` on the left or `5h 73% [A]` on the right. If `5h` is missing, it shows `7d`. Only Codex is wired today, so the right side is empty. The readings refresh on startup and once a minute; `*` marks a historical or last-known reading after a failed refresh.

The widget measures both sides from the screen's unobscured menu-bar areas. On a screen without a notch it uses a small gap in the middle of the menu bar.

## Search sessions

`/docker` matches a substring regardless of case. With wildcards the pattern matches the whole title, path, or message: `/%docker%build%` finds `docker` followed by `build`. `%` matches any number of characters, `_` matches one, and `\%` or `\_` matches a literal wildcard character.

Search ranks matches ahead of other sessions without hiding rows or changing the selected preview. It reads transcripts only after Enter; no search index or database is required.

Search uses the filtered session catalog. Codex housekeeping records do not produce transcript matches. When Codex identifies the parts of a mixed message, only user input is searched and used for the derived title.

## Session columns

Settings are stored in `$HOME/.config/ass/config.toml`:

```toml
[table]
columns = ["agent", "session", "date", "project", "msgs", "size"]
date_mode = "timestamp"
date_format = "02-01-06 15:04"
```

Reorder the entries to change the table layout or remove entries to hide those columns. A narrow list shows the first two configured columns if they fit. Without a file, the app uses the defaults above and writes the file only when you save.

`date_mode = "relative"` shows how long ago the session was last updated (for example, `5m ago`) and ignores `date_format`. In `timestamp` mode, `date_format` is a Go time layout. Use `02-01-06` for a date without a time, or `2006-01-02 15:04:05 MST` for seconds and a time zone. Older configs without these keys use the defaults above.
