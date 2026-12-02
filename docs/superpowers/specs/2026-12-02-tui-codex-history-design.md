# Codex history in the TUI

## Goal

Replace example sessions in `ass run` with local Codex history. Keep the existing Bubble Tea split, row, status bar and Glamour preview. No new UI dependency, provider integration, or write to session logs.

## Approaches

- Chosen: load the list from SessionGetterUseCase; inspect only the selected session asynchronously. Show the real message count after a successful inspection.
- Not chosen: scan every transcript for counts at startup, or duplicate the current screen in a new entrypoint.

## Behavior

- Left columns: agent, native session ID, start date, project (CWD basename), message count, size. Unknown values show `—`. Take size from the existing filesystem stat. Never read every transcript to populate the list.
- Right pane: the selected session's messages, tool calls and results in source order. Use the existing Markdown renderer for assistant messages and plain text for tool output. Keep existing focus, scrolling, preview and tool toggles.
- Load list and inspection in Bubble Tea commands. Cancel superseded inspections and ignore their results, even if a repository completes after cancellation. Hidden preview does not load an unseen selection; reopening it loads that selection. Empty, loading and error states must not display unrelated demo data.
- Pass existing application use cases through Fx at the CLI composition root. Keep provider storage out of the TUI and reusable widgets independent of application types.
