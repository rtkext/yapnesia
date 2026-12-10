# Stats Dashboard Implementation Plan

**Goal:** Adapt :stats to the reference while retaining the existing keyboard-driven modal.

1. Exercise wide, narrow and scrolled dashboard states; test the coverage details round trip and daily average.
2. Keep the existing Bubble Tea state and picker in stats.go. Move display into stats_view.go and reuse the shared popup and progress widgets. Add a reusable exact-width segmented bar for the agent legend.
3. Verify regression tests and full race suite. Document the controls and do not change token collection.
