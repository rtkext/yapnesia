# Session statistics in the TUI

`:stats` opens a popup over the session browser. On opening, it shows the last 30 days with no model, agent, or project filter. The period selector offers 7, 30, and 90 days and all time. Use Tab or Shift+Tab to move between selectors, then Enter to open one. Search by typing in the model, agent, or project selector; use the arrows and Enter to choose. Esc closes the selector first, then the popup.

## What the popup shows

- **Total tokens:** input plus output, including cached input. Do not count reasoning tokens twice when they are already part of output.
- **Cache hit rate:** cached input divided by all input from records with known cache accounting. Show `—` if there is no measurable denominator.
- **Usage by agent** and **Usage by project:** token totals in descending order. Show only the last directory name in the project breakdown. Identify projects by their full paths and distinguish same-named folders in the project selector.

The period and the three filters apply together to both metrics and both breakdowns. The date range uses the timestamp of each usage record, not the session's last modification. No separate fresh-token, cached-token, or session-count metric in this version.

## Approach

Read local Codex and Kimi usage logs offline rather than extending the short-window rate widget, which reads only recent records and excludes cache reads. Do not add a persistent index for the first version. Provider repositories interpret the journal formats and avoid double-counting; the stats use case applies the filters and aggregates the metrics.

Load the period asynchronously and reuse its data when the other filters change. Cancel obsolete loads and distinguish no matching usage from incomplete data. Reuse the existing popup renderer and keep any reusable selector in `pkg/tui`.
