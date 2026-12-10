# Daemon usage collection and widget placement

`ass daemon` keeps collecting usage from active harnesses even when the widget changes displays or has no rows to show. The macOS widget renders the most recent snapshot. It does not own timers, quota repositories, or credentials.

## Approaches

- **Selected: one process, separate components.** The CLI starts a platform-independent Go collector and the AppKit presenter. An in-memory channel passes completed snapshots to the presenter. Both components share the daemon lifecycle, not each other's dependencies.
- **Not selected: a separate widget process and IPC.** That would allow separate launches but require a socket, reconnect and version handling, and a second lifecycle. Independent launch is not a requirement.

## Collection

Before this change, `menubar.Run` started both polling loops. Move collection and its tests into `internal/application/usecases`; keep AppKit startup, screen handling, and formatting in `internal/entrypoint/menubar`. The CLI wires both sides and passes the existing quota, activity, token-usage, and OpenRouter readers to the collector. Keep `ass usage`, `:usage`, and their refresh behavior unchanged.

- Publish an immutable snapshot with provider identity, activity, observed quota windows and their freshness, recent local session usage, and an optional OpenRouter reading. Do not send credentials, transport errors or formatted UI rows. A failed read does not replace a successful observation or turn an unknown value into zero.
- Publish the newest snapshot without blocking behind a slow renderer. The consumer may skip intermediate snapshots. Cancellation stops reads and timers and closes delivery; display changes do not restart collection.
- Reuse the current activity signals: a recent prompt or a positive recent token rate. Check locally every 30 seconds; refresh quotas for active accounts at most once a minute, subject to provider backoff. Preserve the existing five-minute window for rates and fifteen-minute window for prompts. Local updates must be publishable while a network request is in flight.
- Opening details can request a one-shot quota refresh through the collector, including inactive accounts, with the same throttling and no overlapping requests to an account. It cannot change the background cadence. A session-activity toggle reads locally on request; there is no separate GUI-owned five-second timer.
- A compact idle indicator or cached quota must not qualify an account or OpenRouter for background network polling. Preserve independent handling of the key budget and account balance.

## Idle display

When no harness is active, keep the widget visible. Use the existing compact window rules to present the last known quota values in order of most recent prompt. Mark historical readings on the notch and in the native menu bar details. If there are no usable values, show one neutral idle indicator rather than blank wings or a fake zero. It must remain possible to open details. An active provider always outranks an idle one. Rank active providers by recent token rate, breaking ties by prompt recency.

## Automatic placement

Adapt Agent Sessions' automatic placement and return-on-reconnect behavior (`AgentSessions/QuotaStrip/QuotaMeterPlacementResolver.swift`, `QuotaMeterPresentationCoordinator.swift`). Use the display's actual cutout geometry from `NSScreen.safeAreaInsets` and its two auxiliary top areas instead of treating every built-in display as notched.

| Target display | Surface |
| --- | --- |
| Physical notch | Existing content-sized wings and hover details |
| No notch | A native `NSStatusItem`; click to open a transient popover with Limits and Sessions. No floating panel or virtual ears. |
| No display during an active daemon session | Hide native surfaces; keep collection and the latest snapshot |

Use the current placement while its display is still available. Initially choose the main display. If a notched display disappears, use an available display and remember the previous one; return to its notch when it reconnects. The system places the menu bar item and anchors the popover to the copy the user clicked. Screen-configuration notifications affect placement only. Use one presentation mode at a time; no manual placement settings, separate widget process, or additional polling loop in this change.

## Verification

- With synthetic providers, verify activity-driven refresh, idle without automatic network requests, on-demand refresh throttling, retention of readings, and delivery while a provider is slow. Exercise collector cancellation without AppKit.
- Verify idle with and without cached quota, correct staleness and zero states, and return to active ranking.
- Test placement for notched and notchless displays, disconnect and reconnect, and no displays. Build the macOS binary and validate both surfaces with synthetic data. Report physical lid and external-display verification separately.
