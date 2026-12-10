# Notch session usage implementation plan

**Goal:** Clicking a visible quota badge switches the notch widget between quota and current per-session token rates. The rest of the overlay stays click-through.

1. Add an optional application port for recent token usage. Wire Codex and Kimi through Fx. Test the adapters on synthetic journals: Codex cumulative differences minus cache reads; Kimi only per-step usage records, not parallel telemetry. Keep the samples local and read bounded tails. Normalize token deltas in a rolling five-minute window to tk/h; distinguish missing data from measured zero.
2. Poll recent usage only while alt mode is selected, independently of quota refresh. Format a bounded list sorted by rate, with provider marks, real session titles, and bars relative to the highest displayed rate.
3. Give each visible badge a nonactivating hit target. Toggle immediately, retain the hover behavior on either mode, and keep the main panel click-through. Verify the mode, layout, and click bounds offscreen in AppKit and run the complete Go test suite.
