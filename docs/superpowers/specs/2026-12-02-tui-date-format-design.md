# Configurable session activity time

## Settings

Extend the existing `$HOME/.config/ass/config.toml` table settings:

```toml
[table]
columns = ["agent", "session", "date", "project", "msgs", "size"]
date_mode = "timestamp"
date_format = "02-01-06 15:04"
```

`date_mode` accepts `timestamp` or `relative`. `date_format` accepts any nonempty, single-line Go time layout; for example, `02-01-06` shows only the date and `2006-01-02 15:04:05 MST` includes seconds and the zone. The default above produces `dd-mm-yy hh:mm` in local time. Go layouts use the reference date rather than placeholder letters. Existing files containing only `columns` remain valid and get the defaults for both new keys.

## Display and editing

- The `DATE` column uses the session's last known activity time (`ModifiedAt`, falling back to `StartedAt`), not the time of the last catalog poll. `relative` ignores the layout and displays elapsed time such as `5m ago`, `2h ago`, or `3d ago`; it treats a future time as current. An unknown time is `—` in either mode. Refresh elapsed labels on a UI timer without rereading session files.
- Fit the date column to the rendered value within the available pane width, truncating if necessary. Do not change sort order, selection, or the timestamps inside the preview.
- In `:config`, use Tab or Shift+Tab to switch between the existing column array, the mode, and the layout. Enter validates and saves the whole draft and applies it immediately; Esc cancels it. An invalid draft stays open and does not change the file or active settings.

## Approaches and boundaries

Use the chosen arbitrary layout rather than the fixed `date` and `datetime` presets. Go's native `time.Format` exposes the full layout syntax without a separate parser or dependency. The use case owns defaults and validation, the TOML repository keeps atomic writes and backward compatibility, and the TUI owns editing and rendering.
