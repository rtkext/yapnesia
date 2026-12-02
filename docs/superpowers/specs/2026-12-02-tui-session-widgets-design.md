# Agent Session TUI widgets

## Goal

Replace the demo's ad-hoc display with reusable list rows, a Powerline-style status bar, and a read-only transcript preview with the readability of Codex CLI. Keep the existing Bubble Tea application and demo data.

## Approaches

- **Chosen:** Model User, Agent and Tool as separate display blocks. Use Glamour for Agent Markdown, Bubbles Viewport for scrolling, and small `pkg/tui` components for presentation and layout.
- **Not chosen:** Render the entire conversation as one Markdown document. It is simpler initially but loses role-specific layouts and collapsible tool output. Writing our own Markdown renderer or porting Codex's Rust TUI is out of scope.

## Components and behavior

- **Row:** Render any number of cells, with independent foreground/background and optional column width. Clip by terminal cell width. The demo supplies `agent`, `session`, `date`, `project`, `msgs`, `size`. The demo may omit secondary metadata at narrow widths; the shared row has no knowledge of those fields.
- **StatusBar:** Render caller-provided, replaceable text/style segments on the bottom line. Use contrasting backgrounds and separators that do not require a patched font. The demo updates selection and preview state immediately.
- **Preview:** Show a separate label and optional timestamp for User and Agent blocks and a compact labeled Tool summary. Render Agent Markdown including lists, tables and code fences; render User text and Tool output as plain text. Tool output starts collapsed. `o` toggles the tool output in the selected transcript. `PgUp`/`PgDn` scroll the preview without moving the list selection. Re-render from Markdown source at the pane width, keep scrolling in bounds on resize, and reset to the top when a different session is selected.
- `p` hides/shows the preview; when hidden, the list gets the full width and the status bar remains visible. Existing move and quit keys stay intact.

## Boundaries

Reusable widgets live in `pkg/tui` and never import `ass/internal`. Domain mapping and sample content live in `internal/entrypoint/tui`. Treat transcript content as read-only data, not terminal instructions: strip raw terminal control sequences before styling. No real history integration, streaming, interactive agent input, or command execution in this slice.

Use the Charm v2 libraries with the existing Bubble Tea v2 API. [Glamour v2.0.0 requires Go 1.25.8](https://raw.githubusercontent.com/charmbracelet/glamour/v2.0.0/go.mod); align `go.mod`, the Docker builder and the README minimum to `1.25.8` when adding it.
