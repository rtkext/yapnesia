# Native quota status item

Replace the notchless floating panel with an AppKit status item. The compact item uses the existing quota/session snapshot, and a click opens a transient native popover with Limits and Sessions. Leave the physical notch geometry, hover gestures, display return policy and collector alone.

- [x] Reproduce desktop overlap at the AppKit routing boundary with a synthetic notchless screen.
- [x] Replace the floating layout in `internal/entrypoint/menubar`; verify click-only details, Idle, and cleanup when returning to the notch.
- [x] Update the README and placement spec; run the macOS build, vet, and race tests.

The offscreen AppKit probe failed before the change because a notchless display ordered an overlay in front. It passed after the change: one status item, no hover popover, click-anchored details, a local-only Sessions action, Idle, and removal on return to a physical notch. The macOS build, vet, and race suite passed. No live desktop or display reconnect was exercised.
