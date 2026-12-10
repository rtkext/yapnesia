# Adaptive :stats dashboard

Use the supplied dashboard as a composition reference, not a pixel match. Keep the existing centered Bubble Tea popup rather than turning :stats into a full-screen mode. Widen it with the terminal, up to 112 content columns. Keep the current filters, picker, loading/cancellation and keyboard navigation.

Put the period at the right of the title; display filters as chips that wrap as needed. Short terminals show the focused filter only. Show total tokens, cache hit rate and daily average in columns when space permits, otherwise as compact rows. Daily average is filtered total divided by the calendar days in the selected preset; All time has no known start and shows a dash.

Show one stacked agent bar using branded colors, with labeled totals and shares below. Project bars show the fraction of total filtered usage. Narrow terminals omit the project bar but retain numbers. Scroll the body while keeping controls, coverage warning and keyboard help visible. Press i to read error details; i or Esc goes back without changing filters. Do not change data collection or add mouse-only controls.
