# TUI column settings

## Behavior

Type `:config` and press Enter to open a full-screen settings page. Edit the array of column IDs: its order is the display order, and omitted columns are hidden. Enter saves and returns to the session list with the new layout applied; Esc cancels and restores the previous screen without writing. Save errors keep the draft open.

Settings live in `$HOME/.config/ass/config.toml`:

```toml
[table]
columns = ["agent", "session", "date", "project", "msgs", "size"]
```

A missing file uses the array above without writing it until a save. Reject empty arrays, unknown IDs, and duplicates. If the file cannot be loaded, show the error and keep session browsing available with defaults; do not overwrite malformed files or silently drop unsupported keys. Write valid settings atomically so a failed save does not alter the previous file or the active layout.

## Approaches

The editable array was chosen over a list with visibility toggles and reorder keys: it exposes the exact order directly with less UI. Only the columns are editable in this version, not the entire TOML file. The TOML encoder may normalize formatting on save.

## Boundaries

- The TUI owns command dispatch, the settings screen, and layout. Reuse the existing row component and put any new reusable input in `pkg/tui`; keep settings-specific code in the app.
- The application use case owns column defaults and validation and calls the settings repository port. It has no dependency on Bubble Tea or TOML.
- The infrastructure repository resolves the home path, decodes and writes TOML, and is wired into the use case through the existing Fx modules.
