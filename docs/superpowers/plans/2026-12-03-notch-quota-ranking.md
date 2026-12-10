# Notch activity ranking and quota overview

**Goal:** Reserve the two wings for the highest recent token rates and show every quota provider in the expanded view.

**Architecture:** Reuse the local session-rate scan for ranking, with recent prompts as fallback; don't make quota availability a precondition for an active wing. Send quota sections separately from wings to AppKit. Keep minute refreshes for active providers and request inactive quota only when the quota view expands, throttled to one attempt per minute. A serial worker fetches quotas without blocking local rate updates.

- [x] Reproduce the dropped third quota and fixed wing order in menubar tests, including re-ranking without quota requests and hover fetching inactive providers.
- [x] Separate wing selection from quota details in `quota.go`, wire the existing session usage sampler into ranking in `usage.go` and `panel_darwin.go`.
- [x] Pass flat quota sections through `panel.h`; render them independently and request a refresh from the AppKit hover callback in `panel_darwin.m`. Leave the Bubble Tea widget unchanged.
- [x] Document behavior and run the complete race suite, macOS build, and a cgo quota-bridge smoke test. Leave the existing daemon running; visual behavior is not checked.
